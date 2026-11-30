import SwiftUI

enum TimelineScrollSpace {
    static let name = "lever.timeline.scroll.content"
}

struct TimelineAnchorMeasurement: Equatable {
    let id: String
    let minY: CGFloat
}

extension View {
    /// Marks the scroll content container (including its top/bottom padding) so target rows
    /// can measure their exact content-space `minY` without firing callbacks during 120Hz scroll frames.
    func timelineScrollContentSpace() -> some View {
        coordinateSpace(name: TimelineScrollSpace.name)
    }

    /// Observes content-space `minY` only for the active anchor target row, placed inside `.background`
    /// so the row's structural identity and internal `@State` are never reset when targeting changes.
    func timelineScrollTarget(
        id: String,
        activeTargetID: String?,
        onMeasure: @escaping (TimelineAnchorMeasurement) -> Void
    ) -> some View {
        let isTarget = (activeTargetID == id)
        return background {
            if isTarget {
                Color.clear
                    .onGeometryChange(for: CGFloat.self) { proxy in
                        proxy.frame(in: .named(TimelineScrollSpace.name)).minY
                    } action: { minY in
                        onMeasure(TimelineAnchorMeasurement(id: id, minY: minY))
                    }
            }
        }
    }
}

/// Keeps a chat or topic timeline anchored at the bottom until the user scrolls away,
/// lands unread openings cleanly at the start of the first unread turn,
/// preserves reading position when older turns prepend at the top, and avoids fighting
/// user gestures or re-evaluating views during 120Hz scroll frames.
struct TimelineScrollAnchor: ViewModifier {
    var conversationKey: String = ""
    let firstID: String?
    var lastID: String? = nil
    var latestToken: String? = nil
    let followRequest: Int
    var animatedFollowRequest: Int = 0
    var animateNewArrivals: Bool = false
    var prependRequest: Int = 0
    var expectingPrepend: Bool = false
    var holdBottomFollow: Bool = false
    var anchorTargetID: String? = nil
    var anchorRequest: Int = 0
    var anchorMeasurement: TimelineAnchorMeasurement? = nil
    var onUserScrollInteraction: (() -> Void)? = nil
    var onAnchorFinished: ((String) -> Void)? = nil

    private let anchorTopInset: CGFloat = 12
    private let anchorSettleDuration: Duration = .milliseconds(550)
    private let anchorMaxSettleDuration: Duration = .milliseconds(2000)

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var position: ScrollPosition
    @State private var following: Bool
    @State private var farFromBottom = false
    @State private var unseen = false
    @State private var tracker = ScrollTracker()

    init(
        conversationKey: String = "",
        firstID: String?,
        lastID: String? = nil,
        latestToken: String? = nil,
        followRequest: Int,
        animatedFollowRequest: Int = 0,
        animateNewArrivals: Bool = false,
        prependRequest: Int = 0,
        expectingPrepend: Bool = false,
        holdBottomFollow: Bool = false,
        anchorTargetID: String? = nil,
        anchorRequest: Int = 0,
        anchorMeasurement: TimelineAnchorMeasurement? = nil,
        onUserScrollInteraction: (() -> Void)? = nil,
        onAnchorFinished: ((String) -> Void)? = nil
    ) {
        self.conversationKey = conversationKey
        self.firstID = firstID
        self.lastID = lastID
        self.latestToken = latestToken
        self.followRequest = followRequest
        self.animatedFollowRequest = animatedFollowRequest
        self.animateNewArrivals = animateNewArrivals
        self.prependRequest = prependRequest
        self.expectingPrepend = expectingPrepend
        self.holdBottomFollow = holdBottomFollow
        self.anchorTargetID = anchorTargetID
        self.anchorRequest = anchorRequest
        self.anchorMeasurement = anchorMeasurement
        self.onUserScrollInteraction = onUserScrollInteraction
        self.onAnchorFinished = onAnchorFinished
        let deferBottom = holdBottomFollow || anchorTargetID != nil
        _position = State(initialValue: deferBottom ? ScrollPosition() : ScrollPosition(edge: .bottom))
        _following = State(initialValue: !deferBottom)
    }

    private struct Metrics: Equatable {
        let scrollY: CGFloat
        let contentHeight: CGFloat
        let viewportHeight: CGFloat

        init(_ geometry: ScrollGeometry) {
            scrollY = geometry.contentOffset.y + geometry.contentInsets.top
            contentHeight = geometry.contentSize.height
            // In SwiftUI ScrollGeometry, containerSize already represents the inset-adjusted
            // visible viewport (visibleRect.height - contentInsets.top - contentInsets.bottom).
            viewportHeight = max(0, geometry.containerSize.height)
        }

        var maxScrollY: CGFloat { max(0, contentHeight - viewportHeight) }
        var distanceFromBottom: CGFloat { max(0, maxScrollY - scrollY) }
        var isNearBottom: Bool { distanceFromBottom <= 32 }
        var isFarFromBottom: Bool { distanceFromBottom > 240 }
    }

    @MainActor
    private final class ScrollTracker {
        var scrolling = false
        var programmaticAnimating = false
        var followTask: Task<Void, Never>?
        var anchorSettleTask: Task<Void, Never>?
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
        var anchorApplied = false
        var anchorDeadline: ContinuousClock.Instant?
        var anchorHardDeadline: ContinuousClock.Instant?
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

    private func isAlreadyAnimatingTo(maxScrollY: CGFloat) -> Bool {
        let inFlight = tracker.programmaticAnimating
            || (tracker.suppressFollowUntil.map { ContinuousClock.now < $0 } ?? false)
        guard inFlight, let targetY = tracker.animatedScrollTargetY else { return false }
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
        position.scrollTo(y: metrics.maxScrollY)
    }

    func body(content: Content) -> some View {
        content
            .scrollPosition($position)
            .onScrollPhaseChange { _, phase, context in
                let isActivePhase = phase == .interacting || phase == .decelerating || phase == .tracking
                let wasScrolling = tracker.scrolling
                let wasProgrammaticAnimating = tracker.programmaticAnimating
                tracker.scrolling = isActivePhase
                tracker.programmaticAnimating = (phase == .animating)
                let m = Metrics(context.geometry)
                tracker.lastMetrics = m

                if isActivePhase {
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
                    let atBottom = m.distanceFromBottom <= 24
                    if following != atBottom { following = atBottom }
                    if atBottom && unseen { unseen = false }
                } else if wasProgrammaticAnimating && phase == .idle {
                    tracker.suppressFollowUntil = nil
                    tracker.animatedScrollTargetY = nil
                    if following && m.maxScrollY > 0.5 && m.distanceFromBottom > 2 {
                        follow(animated: animateNewArrivals)
                    }
                }
                if farFromBottom != m.isFarFromBottom { farFromBottom = m.isFarFromBottom }
            }
            .onScrollGeometryChange(for: Metrics.self, of: Metrics.init) { _, new in
                let prev = tracker.lastMetrics
                tracker.lastMetrics = new
                if farFromBottom != new.isFarFromBottom { farFromBottom = new.isFarFromBottom }

                if tracker.scrolling {
                    if let prev, new.scrollY < prev.scrollY - 2 {
                        if following { following = false }
                    } else if new.distanceFromBottom <= 24 {
                        if !following { following = true }
                        if unseen { unseen = false }
                    } else if !new.isNearBottom {
                        if following { following = false }
                    }
                    return
                }

                if let prevReq = tracker.lastFollowRequest, prevReq != followRequest {
                    tracker.lastFollowRequest = followRequest
                    tracker.lastFirstID = firstID
                    tracker.lastLastID = lastID
                    goToBottom(animated: false)
                    return
                } else if tracker.lastFollowRequest == nil {
                    tracker.lastFollowRequest = followRequest
                }

                if let prevAnimReq = tracker.lastAnimatedFollowRequest, prevAnimReq != animatedFollowRequest {
                    tracker.lastAnimatedFollowRequest = animatedFollowRequest
                    tracker.lastFirstID = firstID
                    tracker.lastLastID = lastID
                    goToBottom(animated: true)
                    return
                } else if tracker.lastAnimatedFollowRequest == nil {
                    tracker.lastAnimatedFollowRequest = animatedFollowRequest
                }

                syncAnchorRequestIfNeeded()

                if applyAnchorIfReady(metrics: new) {
                    tracker.lastFirstID = firstID
                    tracker.lastLastID = lastID
                    return
                }

                if holdBottomFollow {
                    tracker.lastFirstID = firstID
                    tracker.lastLastID = lastID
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

                // Detect prepended older items on the exact layout pass before onChange(of: firstID) fires,
                // strictly gated to explicit load-older actions so background refreshes or tail-window slides
                // never trigger spurious scrollTo(y:) jumps.
                if let prevFirst = tracker.lastFirstID, let curFirst = firstID, prevFirst != curFirst {
                    tracker.lastFirstID = curFirst
                    if !following, let prev, canCompensatePrepend(), new.contentHeight > prev.contentHeight + 1 {
                        tracker.prependBottomDistance = prev.contentHeight - prev.scrollY
                        tracker.prependDeadline = ContinuousClock.now.advanced(by: .milliseconds(700))
                    }
                } else if tracker.lastFirstID == nil, let curFirst = firstID {
                    tracker.lastFirstID = curFirst
                }

                var tailItemAppended = false
                if let prevLast = tracker.lastLastID, let curLast = lastID, prevLast != curLast {
                    tracker.lastLastID = curLast
                    if animateNewArrivals {
                        tailItemAppended = true
                    }
                } else if tracker.lastLastID == nil, let curLast = lastID {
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
                            position.scrollTo(y: targetY)
                            return
                        }
                    }
                }

                if following && new.maxScrollY > 0.5 {
                    if new.distanceFromBottom > 2 {
                        if !isAlreadyAnimatingTo(maxScrollY: new.maxScrollY) {
                            if isPreferAnimatedFollowActive() || tailItemAppended {
                                tracker.followTask?.cancel()
                                tracker.followTask = nil
                                performScrollToBottom(animated: true, spring: true, metrics: new)
                            } else {
                                follow(animated: animateNewArrivals)
                            }
                        }
                    } else {
                        detachBottomEdgeIfSettled(metrics: new)
                    }
                }
            }
            .onChange(of: conversationKey) { _, _ in
                resetForConversationSwitch()
            }
            .onChange(of: firstID) { old, new in
                if old == nil && new != nil && following && !holdBottomFollow && tracker.activeAnchorID == nil {
                    tracker.lastFirstID = new
                    tracker.lastLastID = lastID
                    if isPreferAnimatedFollowActive() {
                        performScrollToBottom(animated: true, spring: true, metrics: tracker.lastMetrics)
                    } else {
                        follow(immediate: true, animated: false)
                    }
                } else if new == nil {
                    tracker.lastFirstID = nil
                    tracker.lastLastID = nil
                }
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
                    if let m = tracker.lastMetrics, m.maxScrollY > 0.5, m.distanceFromBottom > 1.5 {
                        if !isAlreadyAnimatingTo(maxScrollY: m.maxScrollY) {
                            follow(animated: animateNewArrivals)
                        }
                    }
                } else if !following {
                    // Bottom growth from live streaming shouldn't trigger top-prepend compensation.
                    if let targetBottomDist = tracker.prependBottomDistance, let m = tracker.lastMetrics {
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
                tracker.lastFirstID = firstID
                tracker.lastLastID = lastID
                goToBottom(animated: false)
            }
            .onChange(of: animatedFollowRequest) { _, new in
                tracker.lastAnimatedFollowRequest = new
                tracker.lastFirstID = firstID
                tracker.lastLastID = lastID
                goToBottom(animated: true)
            }
            .onChange(of: anchorTargetID) { _, newTarget in
                if newTarget == nil && tracker.activeAnchorID != nil {
                    cancelAnchor(notifyFinished: false)
                }
            }
            .onChange(of: anchorRequest) { _, _ in
                syncAnchorRequestIfNeeded()
                applyAnchorIfReady()
            }
            .onChange(of: anchorMeasurement) { _, _ in
                syncAnchorRequestIfNeeded()
                applyAnchorIfReady()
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
                    applyAnchorIfReady()
                }
            }
            .overlay(alignment: .bottomTrailing) {
                if !following && farFromBottom {
                    Button {
                        Haptics.light()
                        onUserScrollInteraction?()
                        goToBottom(animated: true)
                    } label: {
                        scrollToBottomGlyph
                            .overlay(alignment: .topTrailing) {
                                if unseen { Circle().fill(LeverTheme.runningEmerald).frame(width: 7, height: 7) }
                            }
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(unseen ? "回到底部，有新消息" : "回到底部")
                    .padding(12)
                    .transition(.scale(scale: 0.84).combined(with: .opacity))
                }
            }
            .animation(reduceMotion ? .easeOut(duration: 0.15) : .spring(response: 0.26, dampingFraction: 0.84), value: !following && farFromBottom)
            .onDisappear {
                tracker.followTask?.cancel()
                tracker.followTask = nil
                tracker.anchorSettleTask?.cancel()
                tracker.anchorSettleTask = nil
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

    private func resetForConversationSwitch() {
        tracker.followTask?.cancel()
        tracker.followTask = nil
        tracker.anchorSettleTask?.cancel()
        tracker.anchorSettleTask = nil
        tracker.scrolling = false
        tracker.programmaticAnimating = false
        tracker.lastFirstID = firstID
        tracker.lastLastID = lastID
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
        tracker.anchorApplied = false
        tracker.anchorDeadline = nil
        tracker.anchorHardDeadline = nil

        if farFromBottom { farFromBottom = false }
        if unseen { unseen = false }

        let deferBottom = holdBottomFollow || anchorTargetID != nil
        following = !deferBottom
        var tx = Transaction()
        tx.disablesAnimations = true
        withTransaction(tx) {
            if deferBottom {
                position = ScrollPosition()
            } else {
                position = ScrollPosition(edge: .bottom)
            }
        }
        if let target = anchorTargetID {
            armAnchor(targetID: target)
            applyAnchorIfReady()
        }
    }

    private func syncAnchorRequestIfNeeded() {
        if let prev = tracker.lastAnchorRequest {
            guard prev != anchorRequest else { return }
        }
        tracker.lastAnchorRequest = anchorRequest
        if let target = anchorTargetID {
            armAnchor(targetID: target)
        } else {
            cancelAnchor(notifyFinished: false)
        }
    }

    private func armAnchor(targetID: String) {
        tracker.followTask?.cancel()
        tracker.followTask = nil
        tracker.prependBottomDistance = nil
        tracker.prependDeadline = nil
        tracker.allowPrependUntil = nil
        tracker.anchorSettleTask?.cancel()
        tracker.anchorSettleTask = nil
        tracker.activeAnchorID = targetID
        tracker.anchorApplied = false
        tracker.anchorDeadline = nil
        tracker.anchorHardDeadline = nil
        if following { following = false }
        if unseen { unseen = false }
        if !holdBottomFollow {
            // Bounded safety deadline in case the target row disappears before measuring.
            let now = ContinuousClock.now
            tracker.anchorHardDeadline = now.advanced(by: anchorMaxSettleDuration)
            tracker.anchorDeadline = now.advanced(by: .milliseconds(1500))
            scheduleAnchorSettle()
        }
    }

    @discardableResult
    private func applyAnchorIfReady(metrics overrideMetrics: Metrics? = nil) -> Bool {
        guard !tracker.scrolling, let targetID = tracker.activeAnchorID else { return false }
        let now = ContinuousClock.now
        if !holdBottomFollow,
           let deadline = tracker.anchorDeadline,
           now >= deadline {
            finishAnchor(metrics: overrideMetrics ?? tracker.lastMetrics)
            return false
        }
        guard let m = overrideMetrics ?? tracker.lastMetrics,
              m.viewportHeight > 0.5,
              let meas = anchorMeasurement,
              meas.id == targetID else {
            if !holdBottomFollow && tracker.anchorDeadline == nil {
                tracker.anchorHardDeadline = now.advanced(by: anchorMaxSettleDuration)
                tracker.anchorDeadline = now.advanced(by: .milliseconds(1500))
                scheduleAnchorSettle()
            }
            return true
        }
        let desiredY = max(0, min(m.maxScrollY, meas.minY - anchorTopInset))
        let needsScroll = !tracker.anchorApplied || abs(m.scrollY - desiredY) > 1
        if needsScroll {
            position.scrollTo(y: desiredY)
        }
        if !tracker.anchorApplied {
            tracker.anchorApplied = true
            if !holdBottomFollow {
                let hard = tracker.anchorHardDeadline ?? now.advanced(by: anchorMaxSettleDuration)
                tracker.anchorHardDeadline = hard
                tracker.anchorDeadline = min(hard, now.advanced(by: anchorSettleDuration))
                scheduleAnchorSettle()
            }
        } else if !holdBottomFollow {
            if tracker.anchorDeadline == nil {
                let hard = tracker.anchorHardDeadline ?? now.advanced(by: anchorMaxSettleDuration)
                tracker.anchorHardDeadline = hard
                tracker.anchorDeadline = min(hard, now.advanced(by: anchorSettleDuration))
                scheduleAnchorSettle()
            } else if needsScroll, let hard = tracker.anchorHardDeadline {
                tracker.anchorDeadline = min(hard, now.advanced(by: anchorSettleDuration))
            }
        }
        return true
    }

    private func scheduleAnchorSettle() {
        tracker.anchorSettleTask?.cancel()
        tracker.anchorSettleTask = Task { @MainActor in
            while !Task.isCancelled {
                guard let deadline = tracker.anchorDeadline else { return }
                let now = ContinuousClock.now
                if now >= deadline { break }
                do { try await Task.sleep(for: now.duration(to: deadline)) } catch { return }
            }
            guard !Task.isCancelled else { return }
            tracker.anchorSettleTask = nil
            if !holdBottomFollow {
                finishAnchor(metrics: tracker.lastMetrics)
            }
        }
    }

    private func finishAnchor(metrics: Metrics?) {
        let finishedID = tracker.activeAnchorID
        tracker.anchorSettleTask?.cancel()
        tracker.anchorSettleTask = nil
        tracker.activeAnchorID = nil
        tracker.anchorApplied = false
        tracker.anchorDeadline = nil
        tracker.anchorHardDeadline = nil
        if let m = metrics {
            let atBottom = m.distanceFromBottom <= 24
            if following != atBottom { following = atBottom }
            if farFromBottom != m.isFarFromBottom { farFromBottom = m.isFarFromBottom }
        }
        if let finishedID {
            onAnchorFinished?(finishedID)
        }
    }

    private func cancelAnchor(notifyFinished: Bool) {
        let previousID = tracker.activeAnchorID
        tracker.anchorSettleTask?.cancel()
        tracker.anchorSettleTask = nil
        tracker.activeAnchorID = nil
        tracker.anchorApplied = false
        tracker.anchorDeadline = nil
        tracker.anchorHardDeadline = nil
        if notifyFinished, let previousID {
            onAnchorFinished?(previousID)
        }
    }

    private func performScrollToBottom(
        animated: Bool,
        spring: Bool,
        metrics: Metrics?,
        pinEdge: Bool = false
    ) {
        if animated && !reduceMotion {
            tracker.animatedScrollTargetY = metrics?.maxScrollY
            let holdMs = spring ? 400 : 190
            tracker.suppressFollowUntil = ContinuousClock.now.advanced(by: .milliseconds(holdMs))
            withAnimation(spring ? .spring(duration: 0.36, bounce: 0.08) : .easeOut(duration: 0.16)) {
                if let metrics {
                    position.scrollTo(y: metrics.maxScrollY)
                } else {
                    position.scrollTo(edge: .bottom)
                }
            }
        } else {
            tracker.suppressFollowUntil = nil
            tracker.animatedScrollTargetY = nil
            if !pinEdge, let metrics, metrics.maxScrollY > 0.5 {
                position.scrollTo(y: metrics.maxScrollY)
            } else {
                position.scrollTo(edge: .bottom)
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
        if animated {
            tracker.preferAnimatedFollowUntil = ContinuousClock.now.advanced(by: .milliseconds(550))
            if let m = tracker.lastMetrics, m.maxScrollY > 0.5, m.distanceFromBottom > 1.5 {
                performScrollToBottom(animated: true, spring: true, metrics: m)
            }
        } else {
            tracker.preferAnimatedFollowUntil = nil
            if tracker.lastMetrics.map({ $0.maxScrollY > 0.5 }) ?? true {
                performScrollToBottom(animated: false, spring: false, metrics: nil, pinEdge: true)
            }
        }
    }

    private func follow(immediate: Bool = false, animated: Bool = false) {
        if immediate {
            tracker.followTask?.cancel()
            tracker.followTask = nil
            if following && !tracker.scrolling,
               tracker.lastMetrics.map({ $0.maxScrollY > 0.5 && $0.distanceFromBottom > 1.5 }) ?? true {
                performScrollToBottom(animated: animated, spring: animated, metrics: tracker.lastMetrics)
            }
            return
        }
        guard tracker.followTask == nil else { return }
        tracker.followTask = Task { @MainActor in
            do { try await Task.sleep(for: .milliseconds(60)) } catch { return }
            tracker.followTask = nil
            if following && !tracker.scrolling,
               let m = tracker.lastMetrics,
               m.maxScrollY > 0.5,
               m.distanceFromBottom > 1.5 {
                let useSpring = isPreferAnimatedFollowActive()
                performScrollToBottom(animated: animated || useSpring, spring: useSpring, metrics: m)
            }
        }
    }
}
