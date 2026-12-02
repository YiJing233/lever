import SwiftUI

/// Native upright conversation timeline container with:
/// - iOS 26+ Liquid Glass `.floatingTopBar` / `.floatingBottomBar` (`safeAreaBar` + `.soft` scroll edge blur)
/// - Native `.scrollDismissesKeyboard(.interactively)` and rock-solid keyboard safe-area layout
/// - Frame-0 bottom opening via `.defaultScrollAnchor(.bottom, for: .initialOffset)` with top alignment for short chats
/// - Smooth critically-damped bottom following, prepend reading-position preservation,
///   per-conversation scroll restoration, and clean unread-start landing.
struct TimelineScaffold<ScrollContent: View, TopBar: View, BottomBar: View>: View {
    var conversationKey: String
    var orderedViewIDs: [String]
    var latestToken: String? = nil
    var followRequest: Int
    var animatedFollowRequest: Int = 0
    var animateNewArrivals: Bool = false
    var isInitialLoadComplete: Bool = true
    var prependRequest: Int = 0
    var expectingPrepend: Bool = false
    var holdBottomFollow: Bool = false
    var anchorTargetID: String? = nil
    var anchorRequest: Int = 0
    var tapDismissKeyboardEnabled: Bool = false
    var onTapDismissKeyboard: (() -> Void)? = nil
    var onUserScrollInteraction: (() -> Void)? = nil
    var onAnchorFinished: ((String) -> Void)? = nil
    var onSaveScrollState: ((String, SavedTimelineScrollState) -> Void)? = nil
    @ViewBuilder var scrollContent: () -> ScrollContent
    @ViewBuilder var topBar: () -> TopBar
    @ViewBuilder var bottomBar: () -> BottomBar

    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    @State private var initialBottomAnchor: UnitPoint?
    @State private var position: ScrollPosition
    @State private var following: Bool
    @State private var initialContentVisible: Bool
    @State private var showDelayedHoldingSkeleton = false
    @State private var farFromBottom = false
    @State private var unseen = false
    @State private var tracker = ScrollTracker()

    init(
        conversationKey: String,
        orderedViewIDs: [String],
        latestToken: String? = nil,
        followRequest: Int,
        animatedFollowRequest: Int = 0,
        animateNewArrivals: Bool = false,
        isInitialLoadComplete: Bool = true,
        prependRequest: Int = 0,
        expectingPrepend: Bool = false,
        holdBottomFollow: Bool = false,
        anchorTargetID: String? = nil,
        anchorRequest: Int = 0,
        tapDismissKeyboardEnabled: Bool = false,
        onTapDismissKeyboard: (() -> Void)? = nil,
        onUserScrollInteraction: (() -> Void)? = nil,
        onAnchorFinished: ((String) -> Void)? = nil,
        onSaveScrollState: ((String, SavedTimelineScrollState) -> Void)? = nil,
        @ViewBuilder scrollContent: @escaping () -> ScrollContent,
        @ViewBuilder topBar: @escaping () -> TopBar,
        @ViewBuilder bottomBar: @escaping () -> BottomBar
    ) {
        self.conversationKey = conversationKey
        self.orderedViewIDs = orderedViewIDs
        self.latestToken = latestToken
        self.followRequest = followRequest
        self.animatedFollowRequest = animatedFollowRequest
        self.animateNewArrivals = animateNewArrivals
        self.isInitialLoadComplete = isInitialLoadComplete
        self.prependRequest = prependRequest
        self.expectingPrepend = expectingPrepend
        self.holdBottomFollow = holdBottomFollow
        self.anchorTargetID = anchorTargetID
        self.anchorRequest = anchorRequest
        self.tapDismissKeyboardEnabled = tapDismissKeyboardEnabled
        self.onTapDismissKeyboard = onTapDismissKeyboard
        self.onUserScrollInteraction = onUserScrollInteraction
        self.onAnchorFinished = onAnchorFinished
        self.onSaveScrollState = onSaveScrollState
        self.scrollContent = scrollContent
        self.topBar = topBar
        self.bottomBar = bottomBar

        if let targetID = anchorTargetID {
            _initialBottomAnchor = State(initialValue: nil)
            _position = State(initialValue: ScrollPosition(id: targetID, anchor: .top))
            _following = State(initialValue: false)
            _initialContentVisible = State(initialValue: true)
        } else if holdBottomFollow {
            _initialBottomAnchor = State(initialValue: nil)
            _position = State(initialValue: ScrollPosition())
            _following = State(initialValue: false)
            _initialContentVisible = State(initialValue: orderedViewIDs.isEmpty)
        } else {
            _initialBottomAnchor = State(initialValue: .bottom)
            _position = State(initialValue: ScrollPosition(edge: .bottom))
            _following = State(initialValue: true)
            _initialContentVisible = State(initialValue: true)
        }
    }

    private struct Metrics: Equatable {
        let conversationKey: String
        let firstID: String?
        let lastID: String?
        let scrollY: CGFloat
        let contentHeight: CGFloat
        let viewportHeight: CGFloat

        init(conversationKey: String, firstID: String?, lastID: String?, geometry: ScrollGeometry) {
            self.conversationKey = conversationKey
            self.firstID = firstID
            self.lastID = lastID
            scrollY = geometry.contentOffset.y + geometry.contentInsets.top
            contentHeight = geometry.contentSize.height
            // In SwiftUI ScrollGeometry, containerSize already reflects the inset-adjusted
            // visible viewport (visibleRect.height - contentInsets.top - contentInsets.bottom).
            viewportHeight = max(0, geometry.containerSize.height)
        }

        var maxScrollY: CGFloat { max(0, contentHeight - viewportHeight) }
        var distanceFromBottom: CGFloat { max(0, maxScrollY - scrollY) }
        var isNearBottom: Bool { distanceFromBottom <= 36 }
        var isFarFromBottom: Bool { distanceFromBottom > 240 }
    }

    @MainActor
    private final class ScrollTracker {
        var scrolling = false
        var programmaticAnimating = false
        var followTask: Task<Void, Never>?
        var anchorVerifyTask: Task<Void, Never>?
        var revealFailsafeTask: Task<Void, Never>?
        var holdingSkeletonTask: Task<Void, Never>?
        var lastMetrics: Metrics?
        var lastFirstID: String?
        var lastLastID: String?
        var lastFollowRequest: Int?
        var lastAnimatedFollowRequest: Int?
        var lastPrependRequest: Int?
        var lastAnchorRequest: Int?
        var allowPrependUntil: ContinuousClock.Instant?
        var prependBottomDistance: CGFloat?
        var prependDeadline: ContinuousClock.Instant?
        var preferAnimatedFollowUntil: ContinuousClock.Instant?
        var suppressFollowUntil: ContinuousClock.Instant?
        var animatedScrollTargetY: CGFloat?
        var activeAnchorID: String?
        var anchorAppliedOnInit = false
        var cachedKey: String = ""
        var cachedOrderedIDs: [String] = []
        var mostlyVisibleIDs: [String] = []
        var anyVisibleIDs: [String] = []
    }

    private func setWithoutAnimation(_ update: () -> Void) {
        var tx = Transaction()
        tx.disablesAnimations = true
        withTransaction(tx) {
            update()
        }
    }

    private func canCompensatePrepend() -> Bool {
        if expectingPrepend { return true }
        if let until = tracker.allowPrependUntil, ContinuousClock.now < until {
            return true
        }
        return false
    }

    private func isPreferAnimatedFollowActive() -> Bool {
        if let until = tracker.preferAnimatedFollowUntil, ContinuousClock.now < until {
            return true
        }
        return false
    }

    private func isAnimationInFlight() -> Bool {
        tracker.programmaticAnimating
            || (tracker.suppressFollowUntil.map { ContinuousClock.now < $0 } ?? false)
    }

    private func isAlreadyAnimatingTo(maxScrollY: CGFloat) -> Bool {
        guard isAnimationInFlight(), let targetY = tracker.animatedScrollTargetY else { return false }
        return abs(targetY - maxScrollY) <= 1.5
    }

    private func detachBottomEdgeIfSettled(metrics: Metrics) {
        guard following,
              !tracker.scrolling,
              !tracker.programmaticAnimating,
              !holdBottomFollow,
              tracker.activeAnchorID == nil,
              position.edge == .bottom,
              metrics.maxScrollY > 0.5,
              metrics.distanceFromBottom <= 2 else {
            return
        }
        setWithoutAnimation {
            position.scrollTo(y: metrics.maxScrollY)
        }
    }

    var body: some View {
        ScrollView {
            scrollContent()
                .padding(.horizontal, 15)
                .padding(.top, 12)
                .padding(.bottom, 16)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .defaultScrollAnchor(.top, for: .alignment)
        .defaultScrollAnchor(initialBottomAnchor, for: .initialOffset)
        .scrollDismissesKeyboard(.interactively)
        .scrollPosition($position)
        .opacity(initialContentVisible ? 1 : 0)
        .background(LeverTheme.canvas)
        .contentShape(Rectangle())
        .simultaneousGesture(
            TapGesture().onEnded {
                guard tapDismissKeyboardEnabled else { return }
                onTapDismissKeyboard?()
            },
            isEnabled: tapDismissKeyboardEnabled
        )
        .onScrollTargetVisibilityChange(idType: String.self, threshold: 0.35) { ids in
            tracker.mostlyVisibleIDs = ids
        }
        .onScrollTargetVisibilityChange(idType: String.self, threshold: 0.01) { ids in
            tracker.anyVisibleIDs = ids
        }
        .onScrollPhaseChange { _, phase, context in
            handleScrollPhaseChange(phase: phase, geometry: context.geometry)
        }
        .onScrollGeometryChange(for: Metrics.self) { geometry in
            Metrics(
                conversationKey: conversationKey,
                firstID: orderedViewIDs.first,
                lastID: orderedViewIDs.last,
                geometry: geometry
            )
        } action: { _, new in
            handleScrollGeometryChange(new)
        }
        .overlay(alignment: .top) {
            if showDelayedHoldingSkeleton && !initialContentVisible {
                ConversationLoadingSkeleton(message: "正在定位未读消息…")
                    .padding(.horizontal, 15)
                    .padding(.top, 12)
                    .allowsHitTesting(false)
            }
        }
        .overlay(alignment: .bottomTrailing) {
            if initialContentVisible && !following && farFromBottom {
                Button {
                    Haptics.light()
                    onUserScrollInteraction?()
                    goToBottom(animated: true)
                } label: {
                    scrollToBottomGlyph
                        .overlay(alignment: .topTrailing) {
                            if unseen {
                                Circle()
                                    .fill(LeverTheme.runningEmerald)
                                    .frame(width: 7, height: 7)
                            }
                        }
                }
                .buttonStyle(.plain)
                .accessibilityLabel(unseen ? "回到底部，有新消息" : "回到底部")
                .padding(12)
                .transition(.scale(scale: 0.84).combined(with: .opacity))
            }
        }
        .animation(
            reduceMotion ? .easeOut(duration: 0.15) : .spring(response: 0.26, dampingFraction: 0.88),
            value: initialContentVisible && !following && farFromBottom
        )
        .floatingTopBar {
            topBar()
        }
        .floatingBottomBar {
            bottomBar()
        }
        .background(LeverTheme.canvas)
        .onAppear {
            tracker.cachedKey = conversationKey
            tracker.cachedOrderedIDs = orderedViewIDs
            tracker.lastFirstID = orderedViewIDs.first
            tracker.lastLastID = orderedViewIDs.last
            tracker.lastFollowRequest = followRequest
            tracker.lastAnimatedFollowRequest = animatedFollowRequest
            tracker.lastPrependRequest = prependRequest
            tracker.lastAnchorRequest = anchorRequest
            if let initialTarget = anchorTargetID {
                tracker.activeAnchorID = initialTarget
                tracker.anchorAppliedOnInit = true
                scheduleAnchorVerification(targetID: initialTarget, wasAppliedOnInit: true)
            } else if !initialContentVisible {
                armRevealFailsafe(.milliseconds(2500), scheduleHoldingSkeleton: holdBottomFollow)
            }
        }
        .onDisappear {
            persistCurrentScrollState(forKey: conversationKey, orderedIDs: orderedViewIDs)
            cancelTasks()
        }
        .onChange(of: conversationKey) { oldKey, _ in
            resetForConversationSwitch(previousKey: oldKey)
        }
        .onChange(of: orderedViewIDs) { oldIDs, newIDs in
            handleOrderedIDsChanged(oldIDs: oldIDs, newIDs: newIDs)
        }
        .onChange(of: prependRequest) { _, new in
            tracker.lastPrependRequest = new
            tracker.allowPrependUntil = ContinuousClock.now.advanced(by: .milliseconds(1500))
        }
        .onChange(of: expectingPrepend) { old, active in
            if active || old {
                tracker.allowPrependUntil = ContinuousClock.now.advanced(by: .milliseconds(1500))
            }
        }
        .onChange(of: latestToken) { old, new in
            guard old != nil, old != new else { return }
            if holdBottomFollow || tracker.activeAnchorID != nil {
                return
            }
            if following && !tracker.scrolling {
                if let m = tracker.lastMetrics,
                   m.conversationKey == conversationKey,
                   m.maxScrollY > 0.5,
                   m.distanceFromBottom > 1.5,
                   !isAlreadyAnimatingTo(maxScrollY: m.maxScrollY) {
                    follow(animated: animateNewArrivals)
                }
            } else if !following {
                // Bottom growth from live streaming shouldn't trigger top-prepend compensation.
                if let targetBottomDist = tracker.prependBottomDistance,
                   let m = tracker.lastMetrics,
                   m.conversationKey == conversationKey {
                    let expectedH = targetBottomDist + m.scrollY
                    if m.contentHeight > expectedH {
                        tracker.prependBottomDistance = m.contentHeight - m.scrollY
                    }
                }
                if !unseen { unseen = true }
            }
        }
        .onChange(of: followRequest) { _, new in
            tracker.lastFollowRequest = new
            tracker.lastFirstID = orderedViewIDs.first
            tracker.lastLastID = orderedViewIDs.last
            goToBottom(animated: false)
        }
        .onChange(of: animatedFollowRequest) { _, new in
            tracker.lastAnimatedFollowRequest = new
            tracker.lastFirstID = orderedViewIDs.first
            tracker.lastLastID = orderedViewIDs.last
            goToBottom(animated: true)
        }
        .onChange(of: anchorRequest) { _, _ in
            syncAnchorRequestIfNeeded()
        }
        .onChange(of: anchorTargetID) { _, newTarget in
            if newTarget == nil && tracker.activeAnchorID != nil {
                cancelAnchor(notifyFinished: false)
            } else if let newTarget, newTarget != tracker.activeAnchorID {
                armAnchor(targetID: newTarget, applyImmediately: true)
            }
        }
        .onChange(of: holdBottomFollow) { _, holding in
            if holding {
                tracker.followTask?.cancel()
                tracker.followTask = nil
                tracker.prependBottomDistance = nil
                tracker.prependDeadline = nil
                tracker.allowPrependUntil = nil
                tracker.preferAnimatedFollowUntil = nil
                tracker.suppressFollowUntil = nil
                tracker.animatedScrollTargetY = nil
                if following { following = false }
                if unseen { unseen = false }
            } else {
                syncAnchorRequestIfNeeded()
                if let activeID = tracker.activeAnchorID {
                    scheduleAnchorVerification(targetID: activeID, wasAppliedOnInit: tracker.anchorAppliedOnInit)
                } else {
                    revealContentIfHidden()
                }
            }
        }
    }

    @ViewBuilder
    private var scrollToBottomGlyph: some View {
        let icon = Image(systemName: "arrow.down")
            .font(.system(size: 14, weight: .semibold))
            .foregroundStyle(LeverTheme.inkPrimary)
            .frame(width: 38, height: 38)
        if #available(iOS 26.0, *) {
            icon.glassEffect(.regular.interactive(), in: Circle())
        } else {
            icon
                .background(.regularMaterial, in: Circle())
                .overlay(Circle().strokeBorder(LeverTheme.hairlineStrong, lineWidth: 0.5))
                .shadow(color: Color.black.opacity(0.08), radius: 8, x: 0, y: 2)
        }
    }

    // MARK: - Scroll Event Handling

    private func handleScrollPhaseChange(phase: ScrollPhase, geometry: ScrollGeometry) {
        let isActivePhase = phase == .interacting || phase == .decelerating || phase == .tracking
        let wasScrolling = tracker.scrolling
        let wasProgrammaticAnimating = tracker.programmaticAnimating
        tracker.scrolling = isActivePhase
        tracker.programmaticAnimating = (phase == .animating)

        let m = Metrics(
            conversationKey: conversationKey,
            firstID: orderedViewIDs.first,
            lastID: orderedViewIDs.last,
            geometry: geometry
        )
        tracker.lastMetrics = m

        if isActivePhase {
            revealContentIfHidden()
            cancelAnchor(notifyFinished: true)
            tracker.prependBottomDistance = nil
            tracker.prependDeadline = nil
            tracker.preferAnimatedFollowUntil = nil
            tracker.suppressFollowUntil = nil
            tracker.animatedScrollTargetY = nil
            tracker.followTask?.cancel()
            tracker.followTask = nil
            if !m.isNearBottom && following {
                following = false
            }
            onUserScrollInteraction?()
        } else if wasScrolling {
            let atBottom = m.distanceFromBottom <= 28
            if following != atBottom { following = atBottom }
            if atBottom && unseen { unseen = false }
            persistCurrentScrollState(forKey: conversationKey, orderedIDs: orderedViewIDs)
        } else if wasProgrammaticAnimating && phase == .idle {
            tracker.suppressFollowUntil = nil
            tracker.animatedScrollTargetY = nil
            if following && m.maxScrollY > 0.5 && m.distanceFromBottom > 2 {
                follow(animated: animateNewArrivals)
            }
            persistCurrentScrollState(forKey: conversationKey, orderedIDs: orderedViewIDs)
        }

        if farFromBottom != m.isFarFromBottom {
            farFromBottom = m.isFarFromBottom
        }
    }

    private func handleScrollGeometryChange(_ new: Metrics) {
        guard new.conversationKey == conversationKey else { return }
        let prev = tracker.lastMetrics
        tracker.lastMetrics = new

        if farFromBottom != new.isFarFromBottom {
            farFromBottom = new.isFarFromBottom
        }

        if tracker.scrolling {
            if let prev, new.scrollY < prev.scrollY - 2 {
                if following { following = false }
            } else if new.distanceFromBottom <= 28 {
                if !following { following = true }
                if unseen { unseen = false }
            } else if !new.isNearBottom {
                if following { following = false }
            }
            return
        }

        if let prevReq = tracker.lastFollowRequest, prevReq != followRequest {
            tracker.lastFollowRequest = followRequest
            tracker.lastFirstID = orderedViewIDs.first
            tracker.lastLastID = orderedViewIDs.last
            goToBottom(animated: false)
            return
        } else if tracker.lastFollowRequest == nil {
            tracker.lastFollowRequest = followRequest
        }

        if let prevAnimReq = tracker.lastAnimatedFollowRequest, prevAnimReq != animatedFollowRequest {
            tracker.lastAnimatedFollowRequest = animatedFollowRequest
            tracker.lastFirstID = orderedViewIDs.first
            tracker.lastLastID = orderedViewIDs.last
            goToBottom(animated: true)
            return
        } else if tracker.lastAnimatedFollowRequest == nil {
            tracker.lastAnimatedFollowRequest = animatedFollowRequest
        }

        syncAnchorRequestIfNeeded()

        if holdBottomFollow || tracker.activeAnchorID != nil {
            tracker.lastFirstID = orderedViewIDs.first
            tracker.lastLastID = orderedViewIDs.last
            return
        }

        if expectingPrepend {
            tracker.allowPrependUntil = ContinuousClock.now.advanced(by: .milliseconds(1500))
        }
        if let prevPrepend = tracker.lastPrependRequest, prevPrepend != prependRequest {
            tracker.lastPrependRequest = prependRequest
            tracker.allowPrependUntil = ContinuousClock.now.advanced(by: .milliseconds(1500))
        } else if tracker.lastPrependRequest == nil {
            tracker.lastPrependRequest = prependRequest
        }

        // Preserve reading position when older turns prepend at the top.
        if let prevFirst = tracker.lastFirstID, let curFirst = orderedViewIDs.first, prevFirst != curFirst {
            tracker.lastFirstID = curFirst
            if !following,
               let prev,
               prev.conversationKey == new.conversationKey,
               canCompensatePrepend(),
               new.contentHeight > prev.contentHeight + 1 {
                tracker.prependBottomDistance = prev.contentHeight - prev.scrollY
                tracker.prependDeadline = ContinuousClock.now.advanced(by: .milliseconds(700))
            }
        } else if tracker.lastFirstID == nil, let curFirst = orderedViewIDs.first {
            tracker.lastFirstID = curFirst
        }

        var tailItemAppended = false
        if let prevLast = tracker.lastLastID, let curLast = orderedViewIDs.last, prevLast != curLast {
            tracker.lastLastID = curLast
            if animateNewArrivals {
                tailItemAppended = true
            }
        } else if tracker.lastLastID == nil, let curLast = orderedViewIDs.last {
            tracker.lastLastID = curLast
        }

        if let targetBottomDist = tracker.prependBottomDistance {
            let expired = tracker.prependDeadline.map { ContinuousClock.now >= $0 } ?? true
            if expired {
                tracker.prependBottomDistance = nil
                tracker.prependDeadline = nil
            } else {
                let targetY = max(0, new.contentHeight - targetBottomDist)
                if abs(new.scrollY - targetY) > 1 {
                    setWithoutAnimation {
                        position.scrollTo(y: targetY)
                    }
                    return
                }
            }
        }

        if following && new.maxScrollY > 0.5 {
            if new.distanceFromBottom > 1.5 {
                if !isAlreadyAnimatingTo(maxScrollY: new.maxScrollY) {
                    let viewportChanged = prev.map {
                        $0.conversationKey == new.conversationKey && abs(new.viewportHeight - $0.viewportHeight) > 0.5
                    } ?? false
                    let contentChanged = prev.map {
                        $0.conversationKey == new.conversationKey && abs(new.contentHeight - $0.contentHeight) > 1.0
                    } ?? true

                    if tailItemAppended || isPreferAnimatedFollowActive() {
                        tracker.followTask?.cancel()
                        tracker.followTask = nil
                        // If a critically-damped follow is already in flight and the bottom target shifted
                        // slightly (e.g. composer shrank after clearing text or server refined pending height),
                        // smoothly retarget without restarting a heavy spring.
                        let quickRetarget = isAnimationInFlight()
                        performScrollToBottom(
                            animated: true,
                            duration: quickRetarget ? 0.14 : 0.28,
                            useCriticallyDampedSpring: !quickRetarget,
                            metrics: new
                        )
                    } else if viewportChanged && !contentChanged {
                        // Keyboard show/hide or composer multiline growth/shrink: keep the newest message
                        // pinned cleanly above the composer without 60ms lag or spring bounce.
                        tracker.followTask?.cancel()
                        tracker.followTask = nil
                        let viewportDelta = prev.map { abs(new.viewportHeight - $0.viewportHeight) } ?? 0
                        if viewportDelta > 60 {
                            performScrollToBottom(
                                animated: true,
                                duration: 0.24,
                                useCriticallyDampedSpring: false,
                                metrics: new
                            )
                        } else {
                            performScrollToBottom(
                                animated: false,
                                duration: 0,
                                useCriticallyDampedSpring: false,
                                metrics: new
                            )
                        }
                    } else if !animateNewArrivals {
                        tracker.followTask?.cancel()
                        tracker.followTask = nil
                        performScrollToBottom(
                            animated: false,
                            duration: 0,
                            useCriticallyDampedSpring: false,
                            metrics: new
                        )
                    } else {
                        follow(animated: true)
                    }
                }
            } else {
                detachBottomEdgeIfSettled(metrics: new)
            }
        }
    }

    private func handleOrderedIDsChanged(oldIDs: [String], newIDs: [String]) {
        guard conversationKey == tracker.cachedKey else { return }
        tracker.cachedOrderedIDs = newIDs
        if oldIDs.isEmpty && !newIDs.isEmpty {
            tracker.lastFirstID = newIDs.first
            tracker.lastLastID = newIDs.last
            if let target = anchorTargetID ?? tracker.activeAnchorID {
                armAnchor(targetID: target, applyImmediately: true)
            } else if holdBottomFollow {
                hideContentForInitialLanding(failsafe: .milliseconds(2500), scheduleHoldingSkeleton: true)
            } else if following {
                revealContentIfHidden()
                if isPreferAnimatedFollowActive() {
                    performScrollToBottom(
                        animated: true,
                        duration: 0.28,
                        useCriticallyDampedSpring: true,
                        metrics: tracker.lastMetrics
                    )
                } else {
                    setWithoutAnimation {
                        position.scrollTo(edge: .bottom)
                    }
                }
            }
        } else if newIDs.isEmpty {
            tracker.lastFirstID = nil
            tracker.lastLastID = nil
            revealContentIfHidden()
        } else if !following,
                  oldIDs.last != newIDs.last,
                  !holdBottomFollow,
                  tracker.activeAnchorID == nil {
            if !unseen { unseen = true }
        }
    }

    // MARK: - Anchor, Bottom Navigation & State Persistence

    private func syncAnchorRequestIfNeeded() {
        if let prev = tracker.lastAnchorRequest {
            guard prev != anchorRequest else { return }
        }
        tracker.lastAnchorRequest = anchorRequest
        if let target = anchorTargetID {
            armAnchor(targetID: target, applyImmediately: true)
        } else {
            cancelAnchor(notifyFinished: false)
        }
    }

    private func armAnchor(targetID: String, applyImmediately: Bool) {
        tracker.followTask?.cancel()
        tracker.followTask = nil
        tracker.prependBottomDistance = nil
        tracker.prependDeadline = nil
        tracker.allowPrependUntil = nil
        tracker.anchorVerifyTask?.cancel()
        tracker.anchorVerifyTask = nil
        tracker.activeAnchorID = targetID
        tracker.anchorAppliedOnInit = !applyImmediately
        if following { following = false }
        if unseen { unseen = false }
        if applyImmediately {
            setWithoutAnimation {
                position.scrollTo(id: targetID, anchor: .top)
            }
        }
        if !initialContentVisible {
            armRevealFailsafe(.milliseconds(180), scheduleHoldingSkeleton: false)
        }
        scheduleAnchorVerification(targetID: targetID, wasAppliedOnInit: !applyImmediately)
    }

    private func scheduleAnchorVerification(targetID: String, wasAppliedOnInit: Bool) {
        tracker.anchorVerifyTask?.cancel()
        tracker.anchorVerifyTask = Task { @MainActor in
            // Allow one layout pass so LazyVStack materializes target neighborhood.
            do { try await Task.sleep(for: .milliseconds(28)) } catch { return }
            guard !Task.isCancelled, !tracker.scrolling, tracker.activeAnchorID == targetID else { return }

            if orderedViewIDs.contains(targetID) && !tracker.anyVisibleIDs.contains(targetID) {
                setWithoutAnimation {
                    position.scrollTo(id: targetID, anchor: .top)
                }
                do { try await Task.sleep(for: .milliseconds(28)) } catch { return }
                guard !Task.isCancelled, !tracker.scrolling, tracker.activeAnchorID == targetID else { return }
            }

            if !wasAppliedOnInit || !initialContentVisible {
                revealContentIfHidden()
            }

            guard !holdBottomFollow else { return }
            do { try await Task.sleep(for: .milliseconds(160)) } catch { return }
            guard !Task.isCancelled, !tracker.scrolling, tracker.activeAnchorID == targetID, !holdBottomFollow else { return }
            finishAnchor()
        }
    }

    private func finishAnchor() {
        let finishedID = tracker.activeAnchorID
        tracker.anchorVerifyTask?.cancel()
        tracker.anchorVerifyTask = nil
        tracker.activeAnchorID = nil
        tracker.anchorAppliedOnInit = false
        revealContentIfHidden()
        if let m = tracker.lastMetrics, m.conversationKey == conversationKey {
            let atBottom = m.distanceFromBottom <= 28
            if following != atBottom { following = atBottom }
            if farFromBottom != m.isFarFromBottom { farFromBottom = m.isFarFromBottom }
        }
        persistCurrentScrollState(forKey: conversationKey, orderedIDs: orderedViewIDs)
        if let finishedID {
            onAnchorFinished?(finishedID)
        }
    }

    private func cancelAnchor(notifyFinished: Bool) {
        let previousID = tracker.activeAnchorID
        tracker.anchorVerifyTask?.cancel()
        tracker.anchorVerifyTask = nil
        tracker.activeAnchorID = nil
        tracker.anchorAppliedOnInit = false
        if notifyFinished, let previousID {
            onAnchorFinished?(previousID)
        }
    }

    private func performScrollToBottom(
        animated: Bool,
        duration: Double,
        useCriticallyDampedSpring: Bool,
        metrics: Metrics?,
        pinEdge: Bool = false
    ) {
        if animated && !reduceMotion {
            tracker.animatedScrollTargetY = metrics?.maxScrollY
            let holdMs = Int((duration * 1000).rounded()) + 40
            tracker.suppressFollowUntil = ContinuousClock.now.advanced(by: .milliseconds(holdMs))
            let animation: Animation = useCriticallyDampedSpring
                ? .spring(duration: duration, bounce: 0.0)
                : .easeOut(duration: duration)
            withAnimation(animation) {
                if let metrics {
                    position.scrollTo(y: metrics.maxScrollY)
                } else {
                    position.scrollTo(edge: .bottom)
                }
            }
        } else {
            tracker.suppressFollowUntil = nil
            tracker.animatedScrollTargetY = nil
            setWithoutAnimation {
                if !pinEdge, let metrics, metrics.maxScrollY > 0.5 {
                    position.scrollTo(y: metrics.maxScrollY)
                } else {
                    position.scrollTo(edge: .bottom)
                }
            }
        }
    }

    private func goToBottom(animated: Bool) {
        cancelAnchor(notifyFinished: true)
        tracker.prependBottomDistance = nil
        tracker.prependDeadline = nil
        tracker.allowPrependUntil = nil
        tracker.followTask?.cancel()
        tracker.followTask = nil
        following = true
        unseen = false
        revealContentIfHidden()
        let currentMetrics = (tracker.lastMetrics?.conversationKey == conversationKey) ? tracker.lastMetrics : nil
        if animated {
            tracker.preferAnimatedFollowUntil = ContinuousClock.now.advanced(by: .milliseconds(500))
            if let m = currentMetrics, m.maxScrollY > 0.5, m.distanceFromBottom > 1.5 {
                performScrollToBottom(
                    animated: true,
                    duration: 0.28,
                    useCriticallyDampedSpring: true,
                    metrics: m
                )
            }
        } else {
            tracker.preferAnimatedFollowUntil = nil
            if currentMetrics.map({ $0.maxScrollY > 0.5 }) ?? true {
                performScrollToBottom(
                    animated: false,
                    duration: 0,
                    useCriticallyDampedSpring: false,
                    metrics: nil,
                    pinEdge: true
                )
            }
        }
        onSaveScrollState?(conversationKey, SavedTimelineScrollState(isAtBottom: true, anchorViewID: nil))
    }

    private func follow(animated: Bool) {
        guard tracker.followTask == nil else { return }
        tracker.followTask = Task { @MainActor in
            do { try await Task.sleep(for: .milliseconds(50)) } catch { return }
            tracker.followTask = nil
            if following && !tracker.scrolling,
               let m = tracker.lastMetrics,
               m.conversationKey == conversationKey,
               m.maxScrollY > 0.5,
               m.distanceFromBottom > 1.5 {
                let useSpring = isPreferAnimatedFollowActive()
                performScrollToBottom(
                    animated: animated || useSpring,
                    duration: useSpring ? 0.26 : 0.14,
                    useCriticallyDampedSpring: useSpring,
                    metrics: m
                )
            }
        }
    }

    private func persistCurrentScrollState(forKey key: String, orderedIDs: [String]) {
        guard !key.isEmpty, let onSaveScrollState else { return }
        // Don't overwrite saved state while still waiting on an uncertain unread fetch.
        if holdBottomFollow && tracker.activeAnchorID == nil { return }
        if let activeID = tracker.activeAnchorID {
            onSaveScrollState(key, SavedTimelineScrollState(isAtBottom: false, anchorViewID: activeID))
            return
        }
        let dist = (tracker.lastMetrics?.conversationKey == key) ? (tracker.lastMetrics?.distanceFromBottom ?? 0) : 0
        if following || dist <= 40 || orderedIDs.isEmpty {
            onSaveScrollState(key, SavedTimelineScrollState(isAtBottom: true, anchorViewID: nil))
            return
        }
        let mostlySet = Set(tracker.mostlyVisibleIDs)
        if let topMostly = orderedIDs.first(where: { mostlySet.contains($0) }) {
            onSaveScrollState(key, SavedTimelineScrollState(isAtBottom: false, anchorViewID: topMostly))
            return
        }
        let anySet = Set(tracker.anyVisibleIDs)
        if let topAny = orderedIDs.first(where: { anySet.contains($0) }) {
            onSaveScrollState(key, SavedTimelineScrollState(isAtBottom: false, anchorViewID: topAny))
        }
    }

    private func resetForConversationSwitch(previousKey: String) {
        let outgoingIDs = (tracker.cachedKey == previousKey) ? tracker.cachedOrderedIDs : []
        persistCurrentScrollState(forKey: previousKey, orderedIDs: outgoingIDs)
        cancelTasks()
        tracker.cachedKey = conversationKey
        tracker.cachedOrderedIDs = orderedViewIDs
        tracker.scrolling = false
        tracker.programmaticAnimating = false
        tracker.lastMetrics = nil
        tracker.lastFirstID = orderedViewIDs.first
        tracker.lastLastID = orderedViewIDs.last
        tracker.lastFollowRequest = followRequest
        tracker.lastAnimatedFollowRequest = animatedFollowRequest
        tracker.lastPrependRequest = prependRequest
        tracker.lastAnchorRequest = anchorRequest
        tracker.allowPrependUntil = nil
        tracker.prependBottomDistance = nil
        tracker.prependDeadline = nil
        tracker.preferAnimatedFollowUntil = nil
        tracker.suppressFollowUntil = nil
        tracker.animatedScrollTargetY = nil
        tracker.activeAnchorID = nil
        tracker.anchorAppliedOnInit = false
        tracker.mostlyVisibleIDs = []
        tracker.anyVisibleIDs = []

        if farFromBottom { farFromBottom = false }
        if unseen { unseen = false }

        if let targetID = anchorTargetID {
            following = false
            revealContentIfHidden()
            setWithoutAnimation {
                position = ScrollPosition(id: targetID, anchor: .top)
            }
            tracker.activeAnchorID = targetID
            tracker.anchorAppliedOnInit = true
            scheduleAnchorVerification(targetID: targetID, wasAppliedOnInit: true)
        } else if holdBottomFollow {
            following = false
            setWithoutAnimation {
                position = ScrollPosition()
            }
            if orderedViewIDs.isEmpty {
                revealContentIfHidden()
            } else {
                hideContentForInitialLanding(failsafe: .milliseconds(2500), scheduleHoldingSkeleton: true)
            }
        } else {
            following = true
            revealContentIfHidden()
            setWithoutAnimation {
                position = ScrollPosition(edge: .bottom)
            }
        }
    }

    private func revealContentIfHidden() {
        tracker.revealFailsafeTask?.cancel()
        tracker.revealFailsafeTask = nil
        tracker.holdingSkeletonTask?.cancel()
        tracker.holdingSkeletonTask = nil
        if showDelayedHoldingSkeleton || !initialContentVisible {
            setWithoutAnimation {
                if showDelayedHoldingSkeleton { showDelayedHoldingSkeleton = false }
                if !initialContentVisible { initialContentVisible = true }
            }
        }
    }

    private func armRevealFailsafe(_ duration: Duration, scheduleHoldingSkeleton: Bool) {
        tracker.revealFailsafeTask?.cancel()
        tracker.holdingSkeletonTask?.cancel()
        if scheduleHoldingSkeleton {
            tracker.holdingSkeletonTask = Task { @MainActor in
                do { try await Task.sleep(for: .milliseconds(80)) } catch { return }
                guard !Task.isCancelled else { return }
                tracker.holdingSkeletonTask = nil
                if !initialContentVisible && holdBottomFollow && anchorTargetID == nil && tracker.activeAnchorID == nil && !orderedViewIDs.isEmpty {
                    showDelayedHoldingSkeleton = true
                }
            }
        }
        tracker.revealFailsafeTask = Task { @MainActor in
            do { try await Task.sleep(for: duration) } catch { return }
            guard !Task.isCancelled else { return }
            tracker.revealFailsafeTask = nil
            revealContentIfHidden()
        }
    }

    private func hideContentForInitialLanding(failsafe: Duration, scheduleHoldingSkeleton: Bool) {
        if initialContentVisible {
            setWithoutAnimation {
                initialContentVisible = false
            }
        }
        if !scheduleHoldingSkeleton && showDelayedHoldingSkeleton {
            setWithoutAnimation {
                showDelayedHoldingSkeleton = false
            }
        }
        armRevealFailsafe(failsafe, scheduleHoldingSkeleton: scheduleHoldingSkeleton)
    }

    private func cancelTasks() {
        tracker.followTask?.cancel()
        tracker.followTask = nil
        tracker.anchorVerifyTask?.cancel()
        tracker.anchorVerifyTask = nil
        tracker.revealFailsafeTask?.cancel()
        tracker.revealFailsafeTask = nil
        tracker.holdingSkeletonTask?.cancel()
        tracker.holdingSkeletonTask = nil
    }
}
