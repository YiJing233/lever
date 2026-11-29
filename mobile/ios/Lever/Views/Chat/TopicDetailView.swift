import PhotosUI
import SwiftUI
import UniformTypeIdentifiers

/// Scheme A Full-Screen Topic View:
/// - Pushed onto NavigationStack with native left-edge swipe-back (`InteractivePopEnabler`) & Liquid Glass tab bar auto-hide
/// - Zero-stutter isolated right-edge interactive drawer (`RightEdgeDrawerOverlay`) for switching Topics & Chats
/// - Dedicated per-topic paginated loading (`loadTopic` / `loadOlderTopicRuns`) for instant open even on 300MB+ chats
/// - Full Desktop-aligned Composer: Multi-provider Model Picker + Starred Models + Provider & Effort Icons + Photos/Files + `@` Mention + `/` Skills & Commands
struct TopicDetailView: View {
    @Bindable var store: LeverStore
    let route: TopicRoute
    var onSelectTopic: (TopicRoute) -> Void = { _ in }
    var onSelectChat: (ChatRoute) -> Void = { _ in }
    var onStartNewChat: (ChatRoute) -> Void = { _ in }
    var onBottomBarHeightChange: ((CGFloat) -> Void)? = nil

    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase
    @State private var isDrawerOpen = false
    @State private var isVisible = false
    @State private var replyText = ""
    @State private var selectedProviderId: String?
    @State private var selectedModelId: String?
    @State private var selectedEffort: String?
    @State private var selectedSpeed: String?
    @State private var showModelPicker = false
    @State private var showExpandedComposer = false
    @State private var activePeekItem: DelegationPeekItem? = nil
    @State private var inspectingAgentRef: CreatedAgentRef? = nil
    @State private var visibleRunLimit = 25
    @State private var isSending = false
    @State private var inlineError: String?
    @State private var followRequest = 0
    @State private var animatedFollowRequest = 0
    @State private var prependRequest = 0
    @State private var initialLoadFinished = false
    @State private var arrivalState = TimelineArrivalState()
    @State private var openUnreadBaseline: OpenUnreadBaseline?
    @State private var pendingUnread: PendingUnreadStart?
    @State private var unreadAnchorID: String?
    @State private var unreadAnchorRequest = 0
    @State private var unreadAnchorMeasurement: TimelineAnchorMeasurement?
    @State private var awaitingFreshUnreadFetch = true

    // Attachments, `@` Mentions, `/` Skills, `/after` & Queue Editing
    @State private var draftAttachments: [DraftAttachmentItem] = []
    @State private var draftReferences: [MessageReference] = []
    @State private var afterRunIds: [String]? = nil
    @State private var showWaitRunPicker = false
    @State private var editingQueuedRun: ArchiveRecord? = nil
    @State private var preEditDraft: ComposerDraft? = nil
    @State private var showPhotoPicker = false
    @State private var pickedPhotos: [PhotosPickerItem] = []
    @State private var showFileImporter = false
    @State private var showMentionSheet = false
    @State private var suggestionDismissed = false

    @State private var inputFocused = false
    @State private var composerController = MarkdownEditorController()

    private var isComposerEmpty: Bool {
        replyText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            && !composerController.hasMarkedText
    }

    init(
        store: LeverStore,
        route: TopicRoute,
        onSelectTopic: @escaping (TopicRoute) -> Void = { _ in },
        onSelectChat: @escaping (ChatRoute) -> Void = { _ in },
        onStartNewChat: @escaping (ChatRoute) -> Void = { _ in },
        onBottomBarHeightChange: ((CGFloat) -> Void)? = nil
    ) {
        self.store = store
        self.route = route
        self.onSelectTopic = onSelectTopic
        self.onSelectChat = onSelectChat
        self.onStartNewChat = onStartNewChat
        self.onBottomBarHeightChange = onBottomBarHeightChange
        let key = store.topicDraftKey(deviceId: route.deviceId, topicId: route.topicId)
        if let draft = store.composerDraft(forKey: key) {
            _replyText = State(initialValue: draft.text)
            _draftReferences = State(initialValue: draft.references)
            _draftAttachments = State(initialValue: draft.attachments.map(DraftAttachmentItem.fromPersisted))
            _afterRunIds = State(initialValue: draft.afterRunIds)
        }

        let snap = store.timelineSnapshot(deviceId: route.deviceId, chatId: route.chatId, isPrivate: route.isPrivate)
        let initialTopic = snap.topics.first(where: { $0.id == route.topicId })
        let initialIndexSess = store.mergedIndex(for: route.deviceId).first {
            $0.kind == "session" && $0.id == route.topicId
        }
        let serverRead = initialIndexSess?.readSequence ?? 0
        let preReadCursor = store.effectiveReadCursor(
            deviceId: route.deviceId,
            sessionId: route.topicId,
            serverReadSequence: serverRead
        )
        let unreadSeq = max(initialTopic?.unreadSequence ?? 0, initialIndexSess?.unreadSequence ?? 0)
        _openUnreadBaseline = State(initialValue: OpenUnreadBaseline(
            sessionId: route.topicId,
            readCursor: preReadCursor
        ))
        if unreadSeq > preReadCursor {
            var pending = PendingUnreadStart(
                sessionId: route.topicId,
                readCursor: preReadCursor,
                unreadSequence: unreadSeq
            )
            let cachedRuns = Self.resolvedContiguousRuns(store: store, route: route, topic: initialTopic)
            let match = pickFirstUnreadRun(runs: cachedRuns, readCursor: preReadCursor)
            if match.matched, let target = match.run {
                pending.alignedRunId = target.id
                _unreadAnchorID = State(initialValue: target.id)
                _unreadAnchorRequest = State(initialValue: 1)
                if let idx = cachedRuns.firstIndex(where: { $0.id == target.id }) {
                    let needed = cachedRuns.count - idx
                    if needed > 25 {
                        _visibleRunLimit = State(initialValue: needed)
                    }
                }
            }
            _pendingUnread = State(initialValue: pending)
        }
    }

    private var activeDraftKey: String {
        store.topicDraftKey(deviceId: route.deviceId, topicId: route.topicId)
    }

    private var parentChatKey: String {
        store.chatKey(deviceId: route.deviceId, chatId: route.chatId, isPrivate: route.isPrivate)
    }

    private var agentRecord: ArchiveRecord? {
        store.agentRecord(deviceId: route.deviceId, agentId: route.agentId)
    }

    private var agentName: String {
        if let title = agentRecord?.title, !title.isEmpty { return title }
        return "Agent"
    }

    private var agentSeed: String {
        "\(route.deviceId):\(route.agentId)"
    }

    private var topic: TopicSummary? {
        let snap = store.timelineSnapshot(deviceId: route.deviceId, chatId: route.chatId, isPrivate: route.isPrivate)
        return snap.topics.first(where: { $0.id == route.topicId })
    }

    private var chatDelegations: ChatDelegationsSpec? {
        store.timelineSnapshot(deviceId: route.deviceId, chatId: route.chatId, isPrivate: route.isPrivate).delegations
    }

    private var localChildRequestsByRun: [String: [ArchiveRecord]] {
        var map: [String: [ArchiveRecord]] = [:]
        for req in store.chatRecordsByKey[parentChatKey] ?? [] where req.kind == "request" {
            if let rid = req.runId {
                map[rid, default: []].append(req)
            }
        }
        return map
    }

    private var topicSessionDelegations: [DelegatedRunSpec] {
        guard let outgoing = chatDelegations?.outgoing, !outgoing.isEmpty else { return [] }
        let topicRunIds = Set(contiguousRuns.map(\.id))
        var out: [DelegatedRunSpec] = []
        for (parentRunId, list) in outgoing {
            if topicRunIds.contains(parentRunId) {
                out.append(contentsOf: list)
            } else {
                out.append(contentsOf: list.filter { $0.parentSessionId == route.topicId })
            }
        }
        return out
    }

    private var topicTitle: String {
        if let title = topic?.title.trimmingCharacters(in: .whitespacesAndNewlines),
           !title.isEmpty,
           title != "独立话题" {
            return title
        }
        if let idxTitle = store.mergedIndex(for: route.deviceId)
            .first(where: { $0.kind == "session" && $0.id == route.topicId })?
            .title?.trimmingCharacters(in: .whitespacesAndNewlines),
           !idxTitle.isEmpty {
            return idxTitle
        }
        return "话题"
    }

    private var isLoadingTopic: Bool {
        store.isLoadingTopic(deviceId: route.deviceId, chatId: route.chatId, isPrivate: route.isPrivate, topicId: route.topicId)
    }

    private var topicLoadError: String? {
        store.topicLoadError(deviceId: route.deviceId, chatId: route.chatId, isPrivate: route.isPrivate, topicId: route.topicId)
    }

    private var hasMoreRemote: Bool {
        store.hasMoreTopicRuns(deviceId: route.deviceId, chatId: route.chatId, isPrivate: route.isPrivate, topicId: route.topicId)
    }

    private var isLoadingOlder: Bool {
        store.isLoadingOlderTopic(deviceId: route.deviceId, chatId: route.chatId, isPrivate: route.isPrivate, topicId: route.topicId)
    }

    private static func resolvedContiguousRuns(store: LeverStore, route: TopicRoute, topic: TopicSummary?) -> [ArchiveRecord] {
        guard let runs = topic?.runs else { return [] }
        if let floor = store.topicContiguousMinSequence(
            deviceId: route.deviceId,
            chatId: route.chatId,
            isPrivate: route.isPrivate,
            topicId: route.topicId
        ) {
            let filtered = runs.filter { ($0.sequence ?? Int64.max) >= floor }
            if !filtered.isEmpty { return filtered }
        }
        return runs
    }

    private var contiguousRuns: [ArchiveRecord] {
        Self.resolvedContiguousRuns(store: store, route: route, topic: topic)
    }

    private var unreadEvalToken: String {
        let runs = contiguousRuns
        let maxUnread = runs.compactMap(\.unreadSequence).max() ?? 0
        return "\(runs.count)|\(runs.first?.id ?? "")|\(runs.last?.id ?? "")|\(maxUnread)|\(awaitingFreshUnreadFetch)|\(hasMoreRemote)|\(isLoadingOlder)|\(topicLoadError ?? "")"
    }

    private struct DisplayRun: Identifiable {
        let id: String
        let run: ArchiveRecord
    }

    private var visibleRuns: [ArchiveRecord] {
        let runs = contiguousRuns
        if runs.count <= visibleRunLimit { return runs }
        return Array(runs.suffix(visibleRunLimit))
    }

    private var displayRuns: [DisplayRun] {
        visibleRuns.map { run in
            DisplayRun(id: store.stableViewID(for: "run:\(run.id)"), run: run)
        }
    }

    private var displayedRunViewIDs: [String] {
        displayRuns.map(\.id)
    }

    private var remainingOlderCount: Int {
        max(0, contiguousRuns.count - visibleRunLimit)
    }

    private var topicReadToken: String? {
        guard let uSeq = topic?.unreadSequence, uSeq > 0 else { return nil }
        return "\(route.topicId):\(uSeq)"
    }

    private var latestRunToken: String? {
        guard let last = visibleRuns.last else { return nil }
        let itemsLen = (last.items ?? []).reduce(0) { $0 + $1.displayText.count }
        return "\(last.id)|\(last.status ?? "")|\(itemsLen)|\(last.stepCount ?? 0)|\(last.error?.count ?? 0)"
    }

    private struct ComposerDefaults {
        let providerId: String?
        let modelId: String?
        let effort: String?
        let speed: String
        let badgeText: String
        let isRemembered: Bool
    }

    private var latestTopicRunSequence: Int64 {
        topic?.runs.compactMap(\.sequence).max() ?? 0
    }

    private var composerDefaults: ComposerDefaults {
        if let remSess = store.rememberedSessionSelection(
            deviceId: route.deviceId,
            sessionId: route.topicId,
            latestRunSequence: latestTopicRunSequence
        ) {
            return ComposerDefaults(
                providerId: remSess.provider.isEmpty ? nil : remSess.provider,
                modelId: remSess.model.isEmpty ? nil : remSess.model,
                effort: remSess.effort,
                speed: remSess.speed,
                badgeText: "上次选择",
                isRemembered: true
            )
        }
        if topic?.model?.isEmpty == false {
            return ComposerDefaults(
                providerId: topic?.provider ?? agentRecord?.provider,
                modelId: topic?.model,
                effort: topic?.effort,
                speed: topic?.speed ?? "",
                badgeText: "当前话题模型",
                isRemembered: false
            )
        }
        if let remAgent = store.rememberedAgentSelection(
            deviceId: route.deviceId,
            agentId: route.agentId,
            agentRecord: agentRecord
        ) {
            return ComposerDefaults(
                providerId: remAgent.provider.isEmpty ? nil : remAgent.provider,
                modelId: remAgent.model.isEmpty ? nil : remAgent.model,
                effort: remAgent.effort,
                speed: remAgent.speed,
                badgeText: "上次选择",
                isRemembered: true
            )
        }
        return ComposerDefaults(
            providerId: agentRecord?.provider,
            modelId: agentRecord?.model,
            effort: agentRecord?.effort,
            speed: agentRecord?.resolvedSpeed ?? "",
            badgeText: "Agent 默认模型",
            isRemembered: false
        )
    }

    private var resolvedComposerModel: ResolvedComposerModel {
        let defs = composerDefaults
        return ResolvedComposerModel.resolve(
            providers: store.providerCatalogs(deviceId: route.deviceId, fallbackAgent: agentRecord),
            fallbackAgent: agentRecord,
            selectedProviderId: selectedProviderId,
            selectedModelId: selectedModelId,
            selectedEffort: selectedEffort,
            selectedSpeed: selectedSpeed,
            defaultProviderId: defs.providerId,
            defaultModelId: defs.modelId,
            defaultEffort: defs.effort,
            defaultSpeed: defs.speed
        )
    }

    private var effectiveProviderId: String? {
        resolvedComposerModel.providerId
    }

    private var effectiveProviderCatalog: ProviderCatalog? {
        resolvedComposerModel.providerCatalog
    }

    private var activeTrigger: ComposerTrigger? {
        guard !suggestionDismissed else { return nil }
        return ComposerTrigger.detect(in: replyText)
    }

    private var isWaitingAfter: Bool {
        afterRunIds != nil
    }

    private var waitableRunCandidates: [WaitableRunCandidate] {
        store.listWaitableRuns(
            deviceId: route.deviceId,
            currentRoots: agentRecord?.workspaceRoots ?? [],
            excludeSessionId: route.topicId,
            excludeRunId: editingQueuedRun?.id
        )
    }

    private var resolvedWaitingDependencies: [String: RunDependency] {
        var map: [String: RunDependency] = [:]
        for dep in editingQueuedRun?.waitingOn ?? [] {
            map[dep.runId] = dep
        }
        return map
    }

    private var activeTopicRun: ArchiveRecord? {
        topic?.activeRun
    }

    private var resumableTopicRun: ArchiveRecord? {
        topic?.resumableRun
    }

    private var canSendWithPausedQueue: Bool {
        resumableTopicRun?.status == "paused" && topic?.queuePaused == true
    }

    private var isTopicFollowUp: Bool {
        editingQueuedRun == nil && (activeTopicRun != nil || (!(topic?.queuedRuns ?? []).isEmpty && !canSendWithPausedQueue))
    }

    private var canSteerTopic: Bool {
        guard isTopicFollowUp,
              !isWaitingAfter,
              !draftReferences.contains(where: isLeverMCPReference),
              let active = activeTopicRun,
              (active.canSteer == true || active.steerPending == true),
              (active.status == "starting" || active.status == "running") else {
            return false
        }
        if let ap = active.provider, !ap.isEmpty, let ep = effectiveProviderId, !ep.isEmpty, ap != ep {
            return false
        }
        return true
    }

    private var topicTimelineContent: some View {
        VStack(alignment: .leading, spacing: 14) {
            if let topic {
                if visibleRuns.isEmpty {
                    emptyTimeline(for: topic)
                } else {
                    if remainingOlderCount > 0 || hasMoreRemote {
                        earlierHistoryButton
                    }

                    let items = displayRuns
                    let viewIDs = items.map(\.id)
                    let lastRunId = contiguousRuns.last?.id
                    ForEach(Array(items.enumerated()), id: \.element.id) { idx, item in
                        let shouldAnimate = arrivalState.shouldAnimateEntrance(
                            for: item.id,
                            at: idx,
                            in: viewIDs,
                            isVisible: isVisible,
                            isLoadingOlder: isLoadingOlder
                        )
                        topicRunRow(
                            item: item,
                            topic: topic,
                            canRetry: item.run.id == lastRunId,
                            shouldAnimate: shouldAnimate
                        )
                    }
                }
                Color.clear.frame(height: 6).id("topic-bottom")
            } else {
                ConversationLoadingSkeleton(message: "正在从电脑同步话题消息…")
            }
        }
        .padding(.horizontal, 15)
        .padding(.top, 12)
        .padding(.bottom, 16)
        .timelineScrollContentSpace()
    }

    @ViewBuilder
    private func emptyTimeline(for topic: TopicSummary) -> some View {
        if isLoadingTopic || !initialLoadFinished {
            ConversationLoadingSkeleton(message: "正在从电脑同步话题消息…")
        } else if let loadErr = topicLoadError {
            VStack(spacing: 12) {
                Text("加载话题失败")
                    .font(.system(size: 15, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkPrimary)
                Text(loadErr)
                    .font(.system(size: 12.5))
                    .foregroundStyle(LeverTheme.inkTertiary)
                    .multilineTextAlignment(.center)
                Button(action: retryTopicLoad) {
                    Text("重试")
                        .font(.system(size: 13.5, weight: .semibold))
                        .foregroundStyle(LeverTheme.surface)
                        .padding(.horizontal, 18)
                        .frame(height: 34)
                        .background(LeverTheme.inkPrimary)
                        .clipShape(Capsule())
                }
                .buttonStyle(.plain)
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 56)
        } else if !(topic.queuedRuns.isEmpty) {
            VStack(spacing: 8) {
                Image(systemName: "clock")
                    .font(.system(size: 26, weight: .light))
                    .foregroundStyle(LeverTheme.inkTertiary)
                Text("话题消息排队等待中")
                    .font(.system(size: 14.5, weight: .medium))
                    .foregroundStyle(LeverTheme.inkSecondary)
                Text("可在下方队列卡片中查看前置任务、编辑或立即运行")
                    .font(.system(size: 12.5))
                    .foregroundStyle(LeverTheme.inkTertiary)
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 56)
        } else {
            VStack(spacing: 8) {
                ConversationIconView(kind: .topic, size: 28)
                    .foregroundStyle(LeverTheme.inkTertiary)
                Text("暂无话题消息")
                    .font(.system(size: 14.5, weight: .medium))
                    .foregroundStyle(LeverTheme.inkSecondary)
                Text("在下方输入内容即可继续此话题")
                    .font(.system(size: 12.5))
                    .foregroundStyle(LeverTheme.inkTertiary)
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 64)
        }
    }

    private var earlierHistoryButton: some View {
        HStack {
            Spacer()
            Button(action: loadEarlierTopicHistory) {
                HStack(spacing: 6) {
                    if isLoadingOlder {
                        ProgressView()
                            .scaleEffect(0.68)
                            .tint(LeverTheme.inkSecondary)
                    } else {
                        Image(systemName: "arrow.up")
                            .font(.system(size: 11, weight: .semibold))
                    }
                    Text(
                        isLoadingOlder
                            ? "正在加载更早的消息…"
                            : (remainingOlderCount > 0 ? "加载更早的 \(remainingOlderCount) 轮消息" : "加载更早的云端历史消息")
                    )
                    .font(.system(size: 12, weight: .medium))
                }
                .foregroundStyle(LeverTheme.inkSecondary)
                .padding(.horizontal, 14)
                .padding(.vertical, 7)
                .background(LeverTheme.surfaceInset)
                .clipShape(Capsule())
            }
            .buttonStyle(.plain)
            .disabled(isLoadingOlder)
            Spacer()
        }
    }

    private var topicBottomBar: some View {
        VStack(spacing: 6) {
            if let err = inlineError, !err.isEmpty {
                HStack(spacing: 8) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(.system(size: 12))
                    Text(err)
                        .font(.system(size: 12.5))
                        .lineLimit(2)
                    Spacer()
                    Button {
                        inlineError = nil
                    } label: {
                        Image(systemName: "xmark")
                            .font(.system(size: 11, weight: .bold))
                    }
                    .buttonStyle(.plain)
                }
                .foregroundStyle(LeverTheme.unreadRed)
                .padding(.horizontal, 12)
                .padding(.vertical, 8)
                .composerGlassSurface(cornerRadius: 14, tint: LeverTheme.unreadRed.opacity(0.14))
                .padding(.horizontal, 12)
                .transition(.move(edge: .bottom).combined(with: .opacity))
            }

            if !topicSessionDelegations.isEmpty {
                ActiveDelegationsBarView(
                    store: store,
                    parentDeviceId: route.deviceId,
                    sessionDelegations: topicSessionDelegations,
                    localChildRequestsByRun: localChildRequestsByRun,
                    onPeek: { dRun in
                        activePeekItem = .fromRun(dRun)
                    },
                    onStopOne: { dRun in
                        Task {
                            await store.stopDelegationRun(
                                deviceId: route.deviceId,
                                chatId: route.chatId,
                                isPrivate: route.isPrivate,
                                run: dRun
                            )
                        }
                    },
                    onStopAll: {
                        Task {
                            await store.stopAllSessionDelegations(
                                deviceId: route.deviceId,
                                chatId: route.chatId,
                                isPrivate: route.isPrivate,
                                sessionId: route.topicId
                            )
                        }
                    }
                )
                .transition(.move(edge: .bottom).combined(with: .opacity))
            }

            topicQueuedBar

            topicComposer
        }
        .animation(.easeOut(duration: 0.2), value: inlineError != nil)
    }

    private var topicScrollView: some View {
        ScrollView {
            topicTimelineContent
        }
        .scrollDismissesKeyboard(.interactively)
        .background(LeverTheme.canvas)
        .contentShape(Rectangle())
        .simultaneousGesture(
            TapGesture().onEnded {
                guard inputFocused, isComposerEmpty else { return }
                dismissComposerKeyboard()
            },
            isEnabled: inputFocused && isComposerEmpty
        )
        .modifier(TimelineScrollAnchor(
            firstID: displayedRunViewIDs.first,
            lastID: displayedRunViewIDs.last,
            latestToken: latestRunToken,
            followRequest: followRequest,
            animatedFollowRequest: animatedFollowRequest,
            animateNewArrivals: arrivalState.baselineEstablished,
            prependRequest: prependRequest,
            expectingPrepend: isLoadingOlder,
            holdBottomFollow: pendingUnread != nil,
            anchorTargetID: unreadAnchorID,
            anchorRequest: unreadAnchorRequest,
            anchorMeasurement: unreadAnchorMeasurement,
            onUserScrollInteraction: {
                pendingUnread = nil
                openUnreadBaseline = nil
            },
            onAnchorFinished: { finishedID in
                if pendingUnread == nil && unreadAnchorID == finishedID {
                    unreadAnchorID = nil
                    unreadAnchorMeasurement = nil
                }
            }
        ))
        .floatingTopBar {
            topicHeader
        }
        .floatingBottomBar {
            topicBottomBar
                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height in
                    onBottomBarHeightChange?(height)
                }
        }
        .background(LeverTheme.canvas)
    }

    var body: some View {
        let layout = ZStack(alignment: .trailing) {
            topicScrollView

            RightEdgeDrawerOverlay(
                isOpen: $isDrawerOpen,
                store: store,
                deviceId: route.deviceId,
                agentId: route.agentId,
                agentName: agentName,
                agentAvatar: agentRecord?.avatar,
                agentAvatarSpec: agentRecord?.avatarSpec,
                currentChatId: nil,
                currentTopicId: route.topicId,
                onDismissKeyboard: {
                    dismissKeyboardOnNavigation()
                },
                onSelectTopic: { item in
                    guard item.id != route.topicId || item.chatId != route.chatId || item.isPrivate != route.isPrivate else { return }
                    persistCurrentDraft(immediate: true)
                    store.recordLastExitedChat(deviceId: route.deviceId, agentId: route.agentId, chatId: item.chatId)
                    store.prepareTopicForOpen(
                        deviceId: route.deviceId,
                        chatId: item.chatId,
                        isPrivate: item.isPrivate,
                        topicId: item.id
                    )
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.14) {
                        onSelectTopic(TopicRoute(
                            deviceId: route.deviceId,
                            agentId: route.agentId,
                            chatId: item.chatId,
                            isPrivate: item.isPrivate,
                            topicId: item.id
                        ))
                    }
                },
                onSelectChat: { item in
                    persistCurrentDraft(immediate: true)
                    store.recordLastExitedChat(deviceId: route.deviceId, agentId: route.agentId, chatId: item.id)
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.14) {
                        onSelectChat(ChatRoute(
                            deviceId: route.deviceId,
                            agentId: route.agentId,
                            chatId: item.id,
                            isPrivate: item.isPrivate,
                            initialTopicId: nil
                        ))
                    }
                },
                onStartNewChat: {
                    persistCurrentDraft(immediate: true)
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.14) {
                        onStartNewChat(ChatRoute(
                            deviceId: route.deviceId,
                            agentId: route.agentId,
                            chatId: nil,
                            isPrivate: false,
                            initialTopicId: nil
                        ))
                    }
                }
            )
        }
        .background(InteractivePopEnabler(isEnabled: !isDrawerOpen))
        .chatLinkHandling(ChatLinkContext(
            device: store.devices.first { $0.id == route.deviceId },
            agentId: route.agentId,
            agentName: agentName,
            agentRoots: agentRecord?.workspaceRoots ?? [],
            primaryRootId: agentRecord?.primaryRootId
        ))
        .toolbar(.hidden, for: .navigationBar)

        let loading = layout
        .onAppear {
            isVisible = true
            reconcileArrivalState()
            store.activeChatKey = store.chatKey(deviceId: route.deviceId, chatId: route.chatId, isPrivate: route.isPrivate)
            store.activeTopicId = route.topicId
            store.recordLastExitedChat(deviceId: route.deviceId, agentId: route.agentId, chatId: route.chatId)
            markTopicRead()
        }
        .task {
            markTopicRead()
            await store.loadTopic(
                deviceId: route.deviceId,
                chatId: route.chatId,
                isPrivate: route.isPrivate,
                topicId: route.topicId
            )
            initialLoadFinished = true
            if !Task.isCancelled {
                finishFreshUnreadFetch()
                markTopicRead()
            }
            await store.loadComposerMeta(
                deviceId: route.deviceId,
                agentId: route.agentId,
                chatId: route.chatId,
                sessionId: route.topicId,
                providerId: effectiveProviderId
            )
        }
        .onChange(of: displayedRunViewIDs) { _, _ in
            reconcileArrivalState()
        }
        .onChange(of: initialLoadFinished) { _, _ in
            reconcileArrivalState()
        }
        .onChange(of: unreadEvalToken) { _, _ in
            advanceUnreadStart()
        }
        .onChange(of: selectedProviderId) { _, newProvider in
            Task {
                await store.loadComposerMeta(
                    deviceId: route.deviceId,
                    agentId: route.agentId,
                    chatId: route.chatId,
                    sessionId: route.topicId,
                    providerId: newProvider
                )
            }
        }

        let trackingDraft = loading
        .onChange(of: replyText) { _, _ in
            suggestionDismissed = false
            persistCurrentDraft(immediate: false)
        }
        .onChange(of: draftReferences) { _, _ in
            persistCurrentDraft(immediate: false)
        }
        .onChange(of: afterRunIds) { _, _ in
            persistCurrentDraft(immediate: false)
        }
        .onChange(of: store.draftDiscardToken) { _, _ in
            if store.composerDraft(forKey: activeDraftKey) == nil,
               currentDraftPayload().shouldPersist(isChatComposer: false) {
                editingQueuedRun = nil
                preEditDraft = nil
                replyText = ""
                draftReferences = []
                draftAttachments = []
                afterRunIds = nil
                suggestionDismissed = false
            }
        }
        .onDisappear {
            isVisible = false
            dismissKeyboardOnNavigation()
            persistCurrentDraft(immediate: true)
            if store.activeTopicId == route.topicId {
                store.activeTopicId = nil
            }
        }
        .onChange(of: topicReadToken) { _, _ in
            markTopicRead()
        }
        .onChange(of: scenePhase) { _, newPhase in
            if newPhase != .active {
                persistCurrentDraft(immediate: true)
                store.recordLastExitedChat(deviceId: route.deviceId, agentId: route.agentId, chatId: route.chatId)
            }
            markTopicRead()
        }

        let pickingAttachments = trackingDraft
        .photosPicker(
            isPresented: $showPhotoPicker,
            selection: $pickedPhotos,
            maxSelectionCount: max(1, 8 - draftAttachments.count),
            matching: .images
        )
        .onChange(of: pickedPhotos) { _, items in
            guard !items.isEmpty else { return }
            let captured = items
            pickedPhotos = []
            handlePickedPhotos(captured)
        }
        .fileImporter(
            isPresented: $showFileImporter,
            allowedContentTypes: [.item],
            allowsMultipleSelection: true
        ) { result in
            if case .success(let urls) = result {
                handlePickedFiles(urls)
            }
        }

        return pickingAttachments
        .sheet(isPresented: $showMentionSheet) {
            MentionPickerSheetView(
                store: store,
                deviceId: route.deviceId,
                currentAgentId: route.agentId,
                currentSessionId: route.topicId
            ) { ref in
                appendReference(ref, replacingRange: nil)
            }
            .presentationDetents([.medium, .large])
            .presentationDragIndicator(.visible)
            .presentationContentInteraction(.scrolls)
        }
        .sheet(isPresented: $showWaitRunPicker) {
            WaitRunPickerSheet(
                deviceId: route.deviceId,
                store: store,
                candidates: waitableRunCandidates,
                selectedIds: Binding(
                    get: { afterRunIds ?? [] },
                    set: { afterRunIds = $0 }
                )
            )
            .presentationDetents([.medium, .large])
            .presentationDragIndicator(.visible)
            .presentationContentInteraction(.scrolls)
        }
        .sheet(isPresented: $showModelPicker) {
            let defs = composerDefaults
            ModelPickerSheetView(
                store: store,
                deviceId: route.deviceId,
                agentId: route.agentId,
                defaultProviderId: defs.providerId ?? agentRecord?.provider,
                defaultModelId: defs.modelId ?? agentRecord?.model,
                defaultEffort: defs.effort,
                defaultSpeed: defs.speed,
                defaultBadgeText: defs.badgeText,
                fallbackAgent: agentRecord,
                selectedProviderId: $selectedProviderId,
                selectedModelId: $selectedModelId,
                selectedEffort: $selectedEffort,
                selectedSpeed: $selectedSpeed,
                onSelectionChanged: { provider, model, effort, speed in
                    store.saveComposerSelection(
                        deviceId: route.deviceId,
                        agentId: route.agentId,
                        sessionId: route.topicId,
                        baseRunSequence: latestTopicRunSequence,
                        provider: provider,
                        model: model,
                        effort: effort,
                        speed: speed,
                        agentRecord: agentRecord
                    )
                }
            )
            .presentationDetents([.fraction(0.72), .large])
            .presentationDragIndicator(.visible)
            .presentationContentInteraction(.scrolls)
        }
        .sheet(isPresented: $showExpandedComposer) {
            let defs = composerDefaults
            let hasUploading = draftAttachments.contains(where: \.isUploading)
            let hasUploadedAttachments = draftAttachments.contains(where: { $0.uploaded != nil })
            let canSendNow = !isSending
                && !hasUploading
                && (!replyText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || hasUploadedAttachments)
            ExpandedComposerSheetView(
                store: store,
                deviceId: route.deviceId,
                agentId: route.agentId,
                currentSessionId: route.topicId,
                placeholder: "继续回复此话题，支持 Markdown 语法、/ 命令或 @ 引用…",
                allowModeCommands: false,
                text: $replyText,
                composeNewTopic: nil,
                workingCopies: [],
                selectedWorkingCopyId: .constant(nil),
                attachments: draftAttachments,
                references: draftReferences,
                onRemoveAttachment: { id in
                    draftAttachments.removeAll { $0.id == id }
                    persistCurrentDraft(immediate: true)
                },
                onRemoveReference: { id in
                    draftReferences.removeAll { $0.id == id }
                    persistCurrentDraft(immediate: true)
                },
                onPickedPhotos: { items in
                    handlePickedPhotos(items)
                },
                onPickedFiles: { urls in
                    handlePickedFiles(urls)
                },
                onSelectMention: { ref, range in
                    appendReference(ref, replacingRange: range, refocusInline: false)
                },
                onSelectSkill: { skill, range in
                    appendReference(skill, replacingRange: range, refocusInline: false)
                },
                onSelectSlashCommand: { cmd, range in
                    applySlashCommand(cmd, replacingRange: range, refocusInline: false)
                },
                modelState: resolvedComposerModel,
                defaultProviderId: defs.providerId ?? agentRecord?.provider,
                defaultModelId: defs.modelId ?? agentRecord?.model,
                defaultEffort: defs.effort,
                defaultSpeed: defs.speed,
                defaultBadgeText: defs.badgeText,
                fallbackAgent: agentRecord,
                selectedProviderId: $selectedProviderId,
                selectedModelId: $selectedModelId,
                selectedEffort: $selectedEffort,
                selectedSpeed: $selectedSpeed,
                onModelSelectionChanged: { provider, model, effort, speed in
                    store.saveComposerSelection(
                        deviceId: route.deviceId,
                        agentId: route.agentId,
                        sessionId: route.topicId,
                        baseRunSequence: latestTopicRunSequence,
                        provider: provider,
                        model: model,
                        effort: effort,
                        speed: speed,
                        agentRecord: agentRecord
                    )
                },
                isSending: isSending,
                canSend: canSendNow,
                onSend: {
                    sendReply()
                }
            )
            .presentationDetents([.large])
            .presentationDragIndicator(.visible)
        }
        .sheet(item: $activePeekItem) { peek in
            DelegationPeekSheetView(
                store: store,
                parentDeviceId: route.deviceId,
                parentChatId: route.chatId,
                parentIsPrivate: route.isPrivate,
                item: peek,
                onEnterFullConversation: { targetDev, target, isTopic in
                    store.pendingNavigationRoute = ChatRoute(
                        deviceId: targetDev,
                        agentId: target.agentId,
                        chatId: target.chatId,
                        isPrivate: false,
                        initialTopicId: isTopic ? target.sessionId : nil
                    )
                }
            )
        }
        .sheet(item: $inspectingAgentRef) { ref in
            AgentProfileSheetView(
                store: store,
                deviceId: route.deviceId,
                agentId: ref.agentId
            )
        }
    }

    // MARK: - Subviews

    @ViewBuilder
    private func topicRunRow(
        item: DisplayRun,
        topic: TopicSummary,
        canRetry: Bool,
        shouldAnimate: Bool
    ) -> some View {
        let run = item.run
        RunTurnView(
            run: run,
            requests: topic.requestsByRun[run.id] ?? [],
            agentName: agentName,
            agentAvatar: agentRecord?.avatar,
            agentAvatarSpec: agentRecord?.avatarSpec,
            deviceId: route.deviceId,
            store: store,
            agentId: route.agentId,
            agentRoots: agentRecord?.workspaceRoots ?? [],
            primaryRootId: agentRecord?.primaryRootId,
            agentSeed: agentSeed,
            isBusy: isSending,
            isSessionCleared: topic.isCleared,
            canRetry: canRetry,
            lazySteps: store.runSteps(deviceId: route.deviceId, runId: run.id),
            isLoadingSteps: store.isLoadingRunSteps(deviceId: route.deviceId, runId: run.id),
            onLoadSteps: { runId in
                let expected = run.stepCount ?? 0
                Task {
                    await store.loadRunSteps(deviceId: route.deviceId, runId: runId, expectedCount: expected)
                }
            },
            onAnswer: { req, ans, allowRun in
                handleAnswer(request: req, answer: ans, allowRun: allowRun)
            },
            onCancelTimeout: { reqId in
                handleCancelTimeout(requestId: reqId)
            },
            onStop: { runId in
                handleStop(runId: runId)
            },
            onPause: { runId in
                handleRunAction(runId: runId, kind: "pause")
            },
            onResume: { runId in
                handleRunAction(runId: runId, kind: "resume")
            },
            onRetry: { runId in
                handleRunAction(runId: runId, kind: "retry")
            },
            onResolveUnknown: { runId in
                handleRunAction(runId: runId, kind: "resolve_unknown")
            },
            onOpenRunDependency: { dep in
                openRunDependency(dep)
            },
            delegatedRuns: chatDelegations?.outgoing?[run.id] ?? [],
            localChildRequestsByRun: localChildRequestsByRun,
            onPeekDelegation: { peek in
                activePeekItem = peek
            },
            onStopDelegation: { dRun in
                Task {
                    await store.stopDelegationRun(
                        deviceId: route.deviceId,
                        chatId: route.chatId,
                        isPrivate: route.isPrivate,
                        run: dRun
                    )
                }
            },
            onAnswerRemoteDelegation: { dRun, req, ans, allowRun in
                guard let rowId = dRun.remoteRowId else { return }
                let finalAns = ans ?? RequestAnswer(allow: true, optionId: nil, answers: nil)
                Task {
                    await store.answerRemoteDelegationRequest(
                        parentDeviceId: route.deviceId,
                        chatId: route.chatId,
                        isPrivate: route.isPrivate,
                        remoteRowId: rowId,
                        requestId: req.id,
                        answer: finalAns,
                        allowRun: allowRun
                    )
                }
            },
            onOpenCreatedAgent: { ref in
                store.pendingNavigationRoute = ChatRoute(
                    deviceId: route.deviceId,
                    agentId: ref.agentId,
                    chatId: nil,
                    isPrivate: false,
                    initialTopicId: nil
                )
            },
            onInspectCreatedAgent: { ref in
                inspectingAgentRef = ref
            }
        )
        .equatable()
        .timelineItemEntrance(
            animate: shouldAnimate,
            anchor: .bottomTrailing,
            highlightCornerRadius: nil
        )
        .timelineScrollTarget(
            id: run.id,
            activeTargetID: unreadAnchorID,
            onMeasure: { unreadAnchorMeasurement = $0 }
        )
        .id(item.id)
    }

    @ViewBuilder
    private var topicQueuedBar: some View {
        if let topic, !topic.queuedRuns.isEmpty || (topic.queuePaused && !topic.isCleared) {
            QueuedMessagesBarView(
                runs: topic.queuedRuns,
                activeRun: topic.activeRun,
                queuePaused: topic.queuePaused && !topic.isCleared,
                deviceId: route.deviceId,
                store: store,
                allowTopicBranch: true,
                disabled: isSending,
                editingRunId: editingQueuedRun?.id,
                onResumeQueue: {
                    Task {
                        do {
                            try await store.resumeQueue(deviceId: route.deviceId, chatId: route.chatId, isPrivate: route.isPrivate, sessionId: route.topicId)
                        } catch {
                            inlineError = error.localizedDescription
                        }
                    }
                },
                onSteer: { run in
                    handleQueueAction(run: run, action: "send", steerRunId: topic.activeRun?.id)
                },
                onRunNow: { run in
                    handleQueueAction(run: run, action: "run_now")
                },
                onEdit: { run in
                    beginEditingQueuedRun(run)
                },
                onRemove: { run in
                    handleQueueAction(run: run, action: "remove")
                },
                onBranchTopicWithReference: { run in
                    handleBranchQueuedRunToTopic(run: run)
                },
                onOpenDependency: { dep in
                    openRunDependency(dep)
                }
            )
            .transition(.move(edge: .bottom).combined(with: .opacity))
        }
    }

    // MARK: - Header

    private var topicHeader: some View {
        let hasOtherUnreadTopics = store.agentDrawerData(deviceId: route.deviceId, agentId: route.agentId)
            .activeTopics.contains { $0.id != route.topicId && $0.isUnread }
        let isTopicPinned = topic?.isPinned ?? store.isTopicPinned(deviceId: route.deviceId, topicId: route.topicId)
        let delSource = topic?.delegationSource ?? chatDelegations?.sources?[route.topicId] ?? chatDelegations?.source

        return VStack(spacing: 2) {
            ConversationTopBar(
                title: topicTitle,
                isSyncing: isLoadingTopic || !initialLoadFinished,
                device: store.devices.first { $0.id == route.deviceId },
                agentId: route.agentId,
                agentName: agentName,
                agentRoots: agentRecord?.workspaceRoots ?? [],
                primaryRootId: agentRecord?.primaryRootId,
                chatId: route.chatId,
                sessionId: route.topicId,
                showDrawerUnreadDot: hasOtherUnreadTopics,
                isPinned: isTopicPinned,
                onTogglePin: {
                    store.toggleTopicPin(
                        deviceId: route.deviceId,
                        topicId: route.topicId,
                        title: topicTitle
                    )
                },
                onBack: {
                    dismissKeyboardOnNavigation()
                    dismiss()
                },
                onOpenDrawer: {
                    openDrawer()
                }
            )

            if let source = delSource {
                let targetDev = (source.deviceId?.isEmpty == false) ? source.deviceId! : route.deviceId
                let canJump = store.hostDevices.contains { $0.id == targetDev && !$0.revoked } && !source.chatId.isEmpty
                DelegationSourceBannerView(
                    source: source,
                    canNavigateBack: canJump,
                    onReturnToParent: {
                        store.pendingNavigationRoute = ChatRoute(
                            deviceId: targetDev,
                            agentId: source.agentId,
                            chatId: source.chatId,
                            isPrivate: false,
                            initialTopicId: source.topic == true ? source.sessionId : nil
                        )
                    }
                )
            }
        }
    }

    private func dismissComposerKeyboard() {
        inputFocused = false
        composerController.resignFocus()
    }

    private func dismissKeyboardOnNavigation() {
        inputFocused = false
        composerController.resignFocus()
        dismissKeyboard()
    }

    private func openDrawer() {
        dismissKeyboardOnNavigation()
        persistCurrentDraft(immediate: true)
        Haptics.light()
        isDrawerOpen = true
    }

    private func currentDraftPayload() -> ComposerDraft {
        ComposerDraft(
            text: replyText,
            composeNewTopic: true,
            workingCopyId: nil,
            references: draftReferences,
            attachments: draftAttachments.compactMap(\.persisted),
            afterRunIds: afterRunIds,
            updatedAt: Date().timeIntervalSince1970
        )
    }

    private func persistCurrentDraft(immediate: Bool = false) {
        guard editingQueuedRun == nil else { return }
        store.saveComposerDraft(
            currentDraftPayload(),
            forKey: activeDraftKey,
            isChatComposer: false,
            topicChatKey: parentChatKey,
            immediate: immediate
        )
    }

    // MARK: - Composer

    private var topicComposer: some View {
        VStack(spacing: 0) {
            if let trigger = activeTrigger {
                let mentionGroups: [(label: String, items: [MessageReference])] = {
                    if case .mention(_, let q) = trigger {
                        return store.mentionCandidates(
                            deviceId: route.deviceId,
                            currentAgentId: route.agentId,
                            currentSessionId: route.topicId,
                            query: q
                        )
                    }
                    return []
                }()
                ComposerSuggestionTray(
                    trigger: trigger,
                    skills: store.skills(deviceId: route.deviceId, agentId: route.agentId, providerId: effectiveProviderId),
                    slashCommands: effectiveProviderCatalog?.commands ?? [],
                    mentionGroups: mentionGroups,
                    allowModeCommands: false,
                    onSelectSkill: { skill in
                        if case .slash(let range, _) = trigger {
                            appendReference(skill, replacingRange: range)
                        }
                    },
                    onSelectSlashCommand: { cmd in
                        if case .slash(let range, _) = trigger {
                            applySlashCommand(cmd, replacingRange: range, refocusInline: true)
                        }
                    },
                    onSelectMention: { ref in
                        if case .mention(let range, _) = trigger {
                            appendReference(ref, replacingRange: range)
                        }
                    },
                    onDismiss: {
                        suggestionDismissed = true
                    }
                )
            }

            VStack(spacing: 8) {
                if editingQueuedRun != nil {
                    ComposerEditingQueuedBanner(onCancel: {
                        cancelEditingQueuedRun()
                    })
                }

                if let afterIds = afterRunIds {
                    AfterComposerBar(
                        selectedIds: afterIds,
                        candidates: waitableRunCandidates,
                        resolvedDependencies: resolvedWaitingDependencies,
                        onOpenPicker: {
                            dismissComposerKeyboard()
                            showWaitRunPicker = true
                        },
                        onRemoveRunId: { rid in
                            afterRunIds?.removeAll { $0 == rid }
                        },
                        onClearMode: {
                            afterRunIds = nil
                        }
                    )
                }

                ComposerAttachmentsAndRefsBar(
                    attachments: draftAttachments,
                    references: draftReferences,
                    deviceId: route.deviceId,
                    store: store,
                    mcpSupported: resolvedComposerModel.providerCatalog?.capabilities?.mcp != false,
                    onRemoveAttachment: { id in
                        draftAttachments.removeAll { $0.id == id }
                        persistCurrentDraft(immediate: true)
                    },
                    onRemoveReference: { id in
                        draftReferences.removeAll { $0.id == id }
                        persistCurrentDraft(immediate: true)
                    }
                )

                HStack(alignment: .top, spacing: 4) {
                    MarkdownComposerTextView(
                        text: $replyText,
                        isFocused: $inputFocused,
                        placeholder: editingQueuedRun != nil
                            ? "编辑排队消息…"
                            : (isWaitingAfter ? "输入等待目标完成后发送的消息…" : "继续回复此话题，输入 / 或 @…"),
                        isExpanded: false,
                        minHeight: 34,
                        maxHeight: 120,
                        controller: composerController
                    )

                    Button {
                        Haptics.light()
                        dismissComposerKeyboard()
                        showExpandedComposer = true
                    } label: {
                        Image(systemName: "arrow.up.left.and.arrow.down.right")
                            .font(.system(size: 12.5, weight: .medium))
                            .foregroundStyle(LeverTheme.inkTertiary)
                            .frame(width: 28, height: 28)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .padding(.top, 3)
                    .accessibilityLabel("扩大编辑")
                }

                HStack(spacing: 8) {
                    ComposerPlusMenu(
                        workingCopies: [],
                        selectedWorkingCopyId: .constant(nil),
                        onPickPhotos: {
                            dismissComposerKeyboard()
                            showPhotoPicker = true
                        },
                        onPickFiles: {
                            dismissComposerKeyboard()
                            showFileImporter = true
                        },
                        onInsertMention: {
                            dismissComposerKeyboard()
                            showMentionSheet = true
                        },
                        onInsertSlash: {
                            if replyText.isEmpty || replyText.last?.isWhitespace == true || replyText.last?.isNewline == true {
                                replyText.append("/")
                            } else {
                                replyText.append(" /")
                            }
                            suggestionDismissed = false
                            inputFocused = true
                        },
                        onStartAfter: editingQueuedRun == nil ? {
                            startAfterMode()
                        } : nil
                    )

                    Spacer()

                    let modelState = resolvedComposerModel
                    ComposerModelTriggerPill(
                        provider: modelState.providerCatalog,
                        providerId: modelState.providerId,
                        modelName: modelState.modelName,
                        effort: modelState.effort,
                        speed: modelState.speed,
                        action: {
                            Haptics.light()
                            dismissComposerKeyboard()
                            showModelPicker = true
                            Task {
                                await store.loadComposerMeta(
                                    deviceId: route.deviceId,
                                    agentId: route.agentId,
                                    chatId: route.chatId,
                                    sessionId: route.topicId,
                                    providerId: effectiveProviderId
                                )
                            }
                        }
                    )

                    let hasUploading = draftAttachments.contains(where: \.isUploading)
                    let hasUploadedAttachments = draftAttachments.contains(where: { $0.uploaded != nil })
                    let canSend = !isSending
                        && !hasUploading
                        && (!replyText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || hasUploadedAttachments)

                    ComposerTrailingActionControls(
                        isSending: isSending,
                        canSend: canSend,
                        isEditingQueued: editingQueuedRun != nil,
                        isWaitingAfter: isWaitingAfter && !(afterRunIds ?? []).isEmpty,
                        isFollowUp: isTopicFollowUp,
                        canSteer: canSteerTopic,
                        activeRun: activeTopicRun,
                        resumableRun: resumableTopicRun,
                        onSendDefault: {
                            sendReply(deliveryOverride: nil)
                        },
                        onSendSteer: {
                            sendReply(deliveryOverride: "steer")
                        },
                        onSendQueue: {
                            sendReply(deliveryOverride: "queue")
                        },
                        onInterruptActive: { active in
                            handleRunAction(runId: active.id, kind: active.canPause == true ? "pause" : "stop")
                        },
                        onRecoverResumable: { resumable in
                            handleRunAction(runId: resumable.id, kind: resumable.status == "paused" ? "resume" : "retry")
                        }
                    )
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 10)
            .composerGlassSurface(cornerRadius: 22)
            .padding(.horizontal, 12)
            .padding(.top, 4)
            .padding(.bottom, 8)
        }
    }

    // MARK: - Unread Start Alignment

    private func retryTopicLoad() {
        Haptics.light()
        initialLoadFinished = false
        Task {
            await store.loadTopic(
                deviceId: route.deviceId,
                chatId: route.chatId,
                isPrivate: route.isPrivate,
                topicId: route.topicId
            )
            initialLoadFinished = true
        }
    }

    private func loadEarlierTopicHistory() {
        Haptics.light()
        prependRequest &+= 1
        let prevRemaining = remainingOlderCount
        visibleRunLimit += 25
        if prevRemaining <= 25 && hasMoreRemote {
            Task {
                await store.loadOlderTopicRuns(
                    deviceId: route.deviceId,
                    chatId: route.chatId,
                    isPrivate: route.isPrivate,
                    topicId: route.topicId
                )
            }
        }
    }

    private func ensureRunVisible(runId: String, in runs: [ArchiveRecord]) {
        if let idx = runs.firstIndex(where: { $0.id == runId }) {
            let needed = runs.count - idx
            if visibleRunLimit < needed {
                visibleRunLimit = needed
            }
        }
    }

    private func requestUnreadAnchor(runId: String) {
        if unreadAnchorID != runId {
            unreadAnchorMeasurement = nil
        }
        unreadAnchorID = runId
        unreadAnchorRequest &+= 1
    }

    private func cancelUnreadStartForExplicitFollow() {
        pendingUnread = nil
        openUnreadBaseline = nil
        unreadAnchorID = nil
        unreadAnchorMeasurement = nil
    }

    private func finishFreshUnreadFetch() {
        awaitingFreshUnreadFetch = false
        if pendingUnread == nil, let baseline = openUnreadBaseline {
            let freshUnread = topic?.unreadSequence ?? 0
            if freshUnread > baseline.readCursor {
                pendingUnread = PendingUnreadStart(
                    sessionId: route.topicId,
                    readCursor: baseline.readCursor,
                    unreadSequence: freshUnread
                )
            }
        }
        openUnreadBaseline = nil
        advanceUnreadStart()
    }

    private func advanceUnreadStart() {
        guard var pending = pendingUnread else { return }
        let runs = contiguousRuns
        if let topicUnread = topic?.unreadSequence, topicUnread > pending.unreadSequence {
            pending.unreadSequence = topicUnread
        }
        let action = evaluateUnreadStart(
            pending: pending,
            runs: runs,
            awaitingFreshFetch: awaitingFreshUnreadFetch,
            hasMoreRemote: hasMoreRemote,
            loadError: topicLoadError
        )
        switch action {
        case .wait:
            pendingUnread = pending

        case .preAlign(let runId):
            ensureRunVisible(runId: runId, in: runs)
            if pending.alignedRunId != runId {
                pending.alignedRunId = runId
                requestUnreadAnchor(runId: runId)
            }
            pendingUnread = pending

        case .fetchEarlierPage(let preAlignRunId):
            if let runId = preAlignRunId {
                ensureRunVisible(runId: runId, in: runs)
                if pending.alignedRunId != runId {
                    pending.alignedRunId = runId
                    requestUnreadAnchor(runId: runId)
                }
            }
            if !isLoadingOlder {
                pending.pagesFetched += 1
                pendingUnread = pending
                Task {
                    await store.loadOlderTopicRuns(
                        deviceId: route.deviceId,
                        chatId: route.chatId,
                        isPrivate: route.isPrivate,
                        topicId: route.topicId
                    )
                }
            } else {
                pendingUnread = pending
            }

        case .alignAndFinish(let runId):
            ensureRunVisible(runId: runId, in: runs)
            if pending.alignedRunId != runId || unreadAnchorID != runId {
                requestUnreadAnchor(runId: runId)
            }
            pendingUnread = nil

        case .cancel:
            let neverAligned = pending.alignedRunId == nil && unreadAnchorID == nil
            pendingUnread = nil
            if neverAligned {
                followRequest &+= 1
            }
        }
    }

    // MARK: - Actions

    private func markTopicRead() {
        guard isVisible, scenePhase == .active else { return }
        guard let uSeq = topic?.unreadSequence, uSeq > 0 else { return }
        store.markSessionsRead(
            deviceId: route.deviceId,
            marks: [ReadMark(sessionId: route.topicId, sequence: uSeq)]
        )
    }

    private func buildSelection() -> ModelSelection? {
        let hasOverride = selectedProviderId != nil || selectedModelId != nil || selectedEffort != nil || selectedSpeed != nil
        guard hasOverride || composerDefaults.isRemembered else { return nil }
        let modelState = resolvedComposerModel
        let speed = selectedSpeed ?? modelState.speed
        return ModelSelection(
            provider: selectedProviderId ?? modelState.providerId ?? agentRecord?.provider,
            model: selectedModelId ?? modelState.modelId ?? agentRecord?.model,
            effort: selectedEffort ?? modelState.effort,
            fast: speed == "fast",
            speed: speed.isEmpty ? nil : speed,
            permission: nil
        )
    }

    private func appendReference(_ ref: MessageReference, replacingRange: Range<String.Index>?, refocusInline: Bool = true) {
        let token = "\(ref.kind == "skill" ? "$" : "@")\(ref.name) "
        if let range = replacingRange {
            replyText.replaceSubrange(range, with: token)
        } else if replyText.isEmpty || replyText.last?.isWhitespace == true || replyText.last?.isNewline == true {
            replyText.append(token)
        } else {
            replyText.append(" \(token)")
        }
        if !draftReferences.contains(where: { $0.id == ref.id }) {
            draftReferences.append(ref)
        }
        suggestionDismissed = true
        if refocusInline {
            inputFocused = true
        }
    }

    private func handlePickedPhotos(_ items: [PhotosPickerItem]) {
        let originDraftKey = activeDraftKey
        let chatKey = parentChatKey
        for (idx, item) in items.enumerated() {
            guard draftAttachments.count < 8 else { break }
            let draftId = UUID()
            draftAttachments.append(DraftAttachmentItem(
                id: draftId, fileName: "图片 \(idx + 1)", isImage: true,
                thumbnail: nil, uploaded: nil, isUploading: true, error: nil
            ))
            Task {
                guard let prepared = await ComposerMediaHelper.preparePhoto(item: item, index: idx + 1) else {
                    updateDraftAttachment(draftId) { $0.isUploading = false; $0.error = "读取图片失败" }
                    return
                }
                updateDraftAttachment(draftId) {
                    $0.thumbnail = prepared.thumbnail
                    $0.fileName = prepared.fileName
                }
                do {
                    let ref = try await store.uploadAttachment(
                        deviceId: route.deviceId,
                        chatId: route.chatId,
                        agentId: route.agentId,
                        fileName: prepared.fileName,
                        data: prepared.data
                    )
                    let persisted = PersistedDraftAttachment(
                        id: draftId,
                        fileName: prepared.fileName,
                        isImage: true,
                        uploaded: ref
                    )
                    if isVisible {
                        if draftAttachments.contains(where: { $0.id == draftId }) {
                            updateDraftAttachment(draftId) {
                                $0.uploaded = ref
                                $0.isUploading = false
                            }
                            persistCurrentDraft(immediate: true)
                        }
                    } else {
                        store.appendUploadedAttachmentToDraft(
                            persisted,
                            forKey: originDraftKey,
                            isChatComposer: false,
                            topicChatKey: chatKey
                        )
                    }
                } catch {
                    updateDraftAttachment(draftId) {
                        $0.isUploading = false
                        $0.error = error.localizedDescription
                    }
                }
            }
        }
    }

    private func handlePickedFiles(_ urls: [URL]) {
        let originDraftKey = activeDraftKey
        let chatKey = parentChatKey
        for url in urls {
            guard draftAttachments.count < 8 else { break }
            let draftId = UUID()
            let fallbackName = url.lastPathComponent.isEmpty ? "文件" : url.lastPathComponent
            draftAttachments.append(DraftAttachmentItem(
                id: draftId, fileName: fallbackName, isImage: false,
                thumbnail: nil, uploaded: nil, isUploading: true, error: nil
            ))
            Task {
                guard let prepared = await ComposerMediaHelper.prepareFile(url: url) else {
                    updateDraftAttachment(draftId) { $0.isUploading = false; $0.error = "文件超过 8MB 或不可读" }
                    return
                }
                updateDraftAttachment(draftId) {
                    $0.fileName = prepared.fileName
                    $0.thumbnail = prepared.thumbnail
                }
                do {
                    let ref = try await store.uploadAttachment(
                        deviceId: route.deviceId,
                        chatId: route.chatId,
                        agentId: route.agentId,
                        fileName: prepared.fileName,
                        data: prepared.data
                    )
                    let persisted = PersistedDraftAttachment(
                        id: draftId,
                        fileName: prepared.fileName,
                        isImage: false,
                        uploaded: ref
                    )
                    if isVisible {
                        if draftAttachments.contains(where: { $0.id == draftId }) {
                            updateDraftAttachment(draftId) {
                                $0.uploaded = ref
                                $0.isUploading = false
                            }
                            persistCurrentDraft(immediate: true)
                        }
                    } else {
                        store.appendUploadedAttachmentToDraft(
                            persisted,
                            forKey: originDraftKey,
                            isChatComposer: false,
                            topicChatKey: chatKey
                        )
                    }
                } catch {
                    updateDraftAttachment(draftId) {
                        $0.isUploading = false
                        $0.error = error.localizedDescription
                    }
                }
            }
        }
    }

    private func updateDraftAttachment(_ id: UUID, _ mutate: (inout DraftAttachmentItem) -> Void) {
        if let idx = draftAttachments.firstIndex(where: { $0.id == id }) {
            mutate(&draftAttachments[idx])
        }
    }

    private func reconcileArrivalState() {
        arrivalState.reconcile(
            viewIDs: displayedRunViewIDs,
            initialLoadFinished: initialLoadFinished,
            isVisible: isVisible,
            isLoadingOlder: isLoadingOlder
        )
    }

    private func startAfterMode() {
        Haptics.light()
        if afterRunIds == nil {
            let defaults = store.defaultWaitRunIds(from: waitableRunCandidates)
            afterRunIds = defaults
        }
        dismissComposerKeyboard()
        showWaitRunPicker = true
    }

    private func applySlashCommand(_ cmd: String, replacingRange range: Range<String.Index>, refocusInline: Bool) {
        switch cmd {
        case "after":
            replyText.replaceSubrange(range, with: "")
            suggestionDismissed = true
            startAfterMode()
        case "model":
            replyText.replaceSubrange(range, with: "")
            suggestionDismissed = true
            dismissComposerKeyboard()
            showModelPicker = true
            Task {
                await store.loadComposerMeta(
                    deviceId: route.deviceId,
                    agentId: route.agentId,
                    chatId: route.chatId,
                    sessionId: route.topicId,
                    providerId: effectiveProviderId
                )
            }
        default:
            replyText.replaceSubrange(range, with: "/\(cmd) ")
            suggestionDismissed = true
            if refocusInline {
                inputFocused = true
            }
        }
    }

    private func beginEditingQueuedRun(_ run: ArchiveRecord) {
        guard !isSending else { return }
        if editingQueuedRun == nil {
            preEditDraft = currentDraftPayload()
        }
        editingQueuedRun = run
        replyText = run.text ?? ""
        draftReferences = run.references ?? []
        draftAttachments = (run.attachments ?? []).map { att in
            DraftAttachmentItem(
                id: UUID(),
                fileName: att.name,
                isImage: att.isImage,
                thumbnail: nil,
                uploaded: att,
                isUploading: false,
                error: nil
            )
        }
        afterRunIds = (run.afterRunIds?.isEmpty == false) ? run.afterRunIds : nil
        if let p = run.provider, !p.isEmpty { selectedProviderId = p }
        if let m = run.model, !m.isEmpty { selectedModelId = m }
        if let e = run.effort, !e.isEmpty { selectedEffort = e }
        let sp = run.resolvedSpeed
        selectedSpeed = sp.isEmpty ? nil : sp
        inputFocused = true
    }

    private func cancelEditingQueuedRun() {
        editingQueuedRun = nil
        if let prev = preEditDraft {
            preEditDraft = nil
            replyText = prev.text
            draftReferences = prev.references
            draftAttachments = prev.attachments.map(DraftAttachmentItem.fromPersisted)
            afterRunIds = prev.afterRunIds
        } else {
            replyText = ""
            draftReferences = []
            draftAttachments = []
            afterRunIds = nil
        }
    }

    private func openRunDependency(_ dep: RunDependency) {
        dismissKeyboardOnNavigation()
        persistCurrentDraft(immediate: true)
        if dep.topic == true {
            guard dep.sessionId != route.topicId || dep.chatId != route.chatId else { return }
            onSelectTopic(TopicRoute(
                deviceId: route.deviceId,
                agentId: dep.agentId,
                chatId: dep.chatId,
                isPrivate: route.isPrivate,
                topicId: dep.sessionId
            ))
        } else if !dep.chatId.isEmpty {
            onSelectChat(ChatRoute(
                deviceId: route.deviceId,
                agentId: dep.agentId,
                chatId: dep.chatId,
                isPrivate: route.isPrivate,
                initialTopicId: nil
            ))
        }
    }

    private func sendReply(deliveryOverride: String? = nil) {
        let rawText = replyText
        let text = rawText.trimmingCharacters(in: .whitespacesAndNewlines)
        let uploadedRefs = draftAttachments.compactMap(\.uploaded)
        let uploadedIds = uploadedRefs.map(\.id)
        guard (!text.isEmpty || !uploadedIds.isEmpty), !isSending else { return }

        // 1. Editing an existing queued message in this topic
        if let editing = editingQueuedRun {
            Haptics.light()
            let selection = buildSelection()
            let savedAfterIds = afterRunIds
            let resolvedRefs = ComposerMediaHelper.resolveReferences(in: text, references: draftReferences)
            let savedPreEdit = preEditDraft

            isSending = true
            inlineError = nil
            Task {
                defer { isSending = false }
                do {
                    _ = try await store.sendMessage(
                        deviceId: route.deviceId,
                        agentId: route.agentId,
                        chatId: route.chatId,
                        isPrivate: route.isPrivate,
                        text: text,
                        mode: .topicReply(route.topicId),
                        selection: selection,
                        attachmentIds: uploadedIds.isEmpty ? nil : uploadedIds,
                        references: resolvedRefs.isEmpty ? nil : resolvedRefs,
                        delivery: "queue",
                        afterRunIds: savedAfterIds,
                        editRunId: editing.id
                    )
                    editingQueuedRun = nil
                    preEditDraft = nil
                    if let prev = savedPreEdit {
                        replyText = prev.text
                        draftReferences = prev.references
                        draftAttachments = prev.attachments.map(DraftAttachmentItem.fromPersisted)
                        afterRunIds = prev.afterRunIds
                    } else {
                        replyText = ""
                        draftReferences = []
                        draftAttachments = []
                        afterRunIds = nil
                    }
                } catch {
                    Haptics.error()
                    inlineError = error.localizedDescription
                }
            }
            return
        }

        // 2. Standard reply / follow-up steer / follow-up queue / `/after` wait send
        Haptics.light()
        let sourceDraftKey = activeDraftKey
        let chatKey = parentChatKey
        let selection = buildSelection()
        let savedAttachments = draftAttachments
        let savedReferences = draftReferences
        let savedAfterIds = (afterRunIds?.isEmpty == false) ? afterRunIds : nil
        let resolvedRefs = ComposerMediaHelper.resolveReferences(in: text, references: savedReferences)

        let effectiveDelivery: String? = {
            if let explicit = deliveryOverride { return explicit }
            if savedAfterIds != nil { return "queue" }
            if isTopicFollowUp { return canSteerTopic ? "steer" : "queue" }
            return nil
        }()
        let targetSteerRunId = (effectiveDelivery == "steer") ? activeTopicRun?.id : nil

        let shouldShowOptimisticTimeline = !isTopicFollowUp && savedAfterIds == nil && effectiveDelivery != "steer"
        var pendingId: String? = nil
        if shouldShowOptimisticTimeline {
            let existingRunCount = contiguousRuns.count
            if existingRunCount >= visibleRunLimit {
                visibleRunLimit += 1
            }
            let pending = store.beginPendingSend(
                deviceId: route.deviceId,
                agentId: route.agentId,
                chatId: route.chatId,
                isPrivate: route.isPrivate,
                text: text,
                mode: .topicReply(route.topicId),
                attachments: uploadedRefs,
                selection: selection
            )
            arrivalState.markSent(viewID: pending.stableViewID, highlight: false)
            pendingId = pending.localId
        }

        replyText = ""
        draftAttachments = []
        draftReferences = []
        afterRunIds = nil
        store.clearComposerDraft(
            forKey: sourceDraftKey,
            isChatComposer: false,
            preserveMode: false,
            topicChatKey: chatKey
        )
        cancelUnreadStartForExplicitFollow()
        animatedFollowRequest &+= 1
        isSending = true
        inlineError = nil

        Task {
            defer { isSending = false }
            do {
                _ = try await store.sendMessage(
                    deviceId: route.deviceId,
                    agentId: route.agentId,
                    chatId: route.chatId,
                    isPrivate: route.isPrivate,
                    text: text,
                    mode: .topicReply(route.topicId),
                    selection: selection,
                    attachmentIds: uploadedIds.isEmpty ? nil : uploadedIds,
                    references: resolvedRefs.isEmpty ? nil : resolvedRefs,
                    delivery: effectiveDelivery,
                    steerRunId: targetSteerRunId,
                    afterRunIds: savedAfterIds,
                    commandId: pendingId
                )
            } catch {
                Haptics.error()
                let restoredDraft = ComposerDraft(
                    text: rawText,
                    composeNewTopic: true,
                    workingCopyId: nil,
                    references: savedReferences,
                    attachments: savedAttachments.compactMap(\.persisted),
                    afterRunIds: savedAfterIds,
                    updatedAt: Date().timeIntervalSince1970
                )
                store.saveComposerDraft(
                    restoredDraft,
                    forKey: sourceDraftKey,
                    isChatComposer: false,
                    topicChatKey: chatKey,
                    immediate: true
                )
                replyText = rawText
                draftAttachments = savedAttachments
                draftReferences = savedReferences
                afterRunIds = savedAfterIds
                inlineError = error.localizedDescription
            }
        }
    }

    private func handleQueueAction(run: ArchiveRecord, action: String, steerRunId: String? = nil) {
        isSending = true
        inlineError = nil
        Task {
            defer { isSending = false }
            do {
                try await store.queueAction(
                    deviceId: route.deviceId,
                    chatId: route.chatId,
                    isPrivate: route.isPrivate,
                    sessionId: run.sessionId,
                    runId: run.id,
                    action: action,
                    steerRunId: steerRunId
                )
            } catch {
                inlineError = error.localizedDescription
            }
        }
    }

    private func handleBranchQueuedRunToTopic(run: ArchiveRecord) {
        isSending = true
        inlineError = nil
        let sel: ModelSelection? = (run.provider?.isEmpty == false) ? ModelSelection(
            provider: run.provider,
            model: run.model,
            effort: run.effort,
            fast: run.fast,
            speed: run.speed,
            permission: run.permission
        ) : nil
        Task {
            defer { isSending = false }
            do {
                let receipt = try await store.sendMessage(
                    deviceId: route.deviceId,
                    agentId: route.agentId,
                    chatId: route.chatId,
                    isPrivate: route.isPrivate,
                    text: run.text ?? "",
                    mode: .newTopic,
                    selection: sel,
                    attachmentIds: run.attachments?.map(\.id),
                    references: run.references,
                    delivery: "queue",
                    afterRunIds: run.afterRunIds,
                    editRunId: run.id,
                    referenceSource: true
                )
                if let newTopicId = receipt.sessionId, !newTopicId.isEmpty {
                    onSelectTopic(TopicRoute(
                        deviceId: route.deviceId,
                        agentId: route.agentId,
                        chatId: receipt.chatId ?? route.chatId,
                        isPrivate: route.isPrivate,
                        topicId: newTopicId
                    ))
                }
            } catch {
                inlineError = error.localizedDescription
            }
        }
    }

    private func handleCancelTimeout(requestId: String) {
        isSending = true
        inlineError = nil
        Task {
            defer { isSending = false }
            do {
                try await store.cancelRequestTimeout(
                    deviceId: route.deviceId,
                    chatId: route.chatId,
                    isPrivate: route.isPrivate,
                    requestId: requestId
                )
            } catch {
                inlineError = error.localizedDescription
            }
        }
    }

    private func handleAnswer(request: ArchiveRecord, answer: RequestAnswer?, allowRun: Bool) {
        cancelUnreadStartForExplicitFollow()
        followRequest &+= 1
        isSending = true
        inlineError = nil
        Task {
            defer { isSending = false }
            do {
                try await store.answerRequest(
                    deviceId: route.deviceId,
                    chatId: route.chatId,
                    isPrivate: route.isPrivate,
                    request: request,
                    answer: answer,
                    allowRun: allowRun
                )
            } catch {
                inlineError = error.localizedDescription
            }
        }
    }

    private func handleStop(runId: String) {
        handleRunAction(runId: runId, kind: "stop")
    }

    private func handleRunAction(runId: String, kind: String) {
        cancelUnreadStartForExplicitFollow()
        followRequest &+= 1
        isSending = true
        inlineError = nil
        Task {
            defer { isSending = false }
            do {
                switch kind {
                case "pause":
                    try await store.pauseRun(deviceId: route.deviceId, chatId: route.chatId, isPrivate: route.isPrivate, runId: runId)
                case "resume":
                    try await store.resumeRun(deviceId: route.deviceId, chatId: route.chatId, isPrivate: route.isPrivate, runId: runId)
                case "retry":
                    try await store.retryRun(deviceId: route.deviceId, chatId: route.chatId, isPrivate: route.isPrivate, runId: runId)
                case "resolve_unknown":
                    try await store.resolveUnknownRun(deviceId: route.deviceId, chatId: route.chatId, isPrivate: route.isPrivate, runId: runId)
                default:
                    try await store.stopRun(deviceId: route.deviceId, chatId: route.chatId, isPrivate: route.isPrivate, runId: runId)
                }
            } catch {
                inlineError = error.localizedDescription
            }
        }
    }
}
