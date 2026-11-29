import SwiftUI

/// Dedicated global Search page pushed from `FeedView`:
/// - Auto-focused search input with an explicit `取消` exit button (plus native swipe-back)
/// - Default empty-query state presents recent Topics & Chats chronologically across all Agents
///   with a compact inline filter (`全部` / `话题` / `对话`) and optional multi-device switcher
/// - Non-empty query runs local FTS5 full-text search across Agents, Chats, Topics, and Messages
struct SearchView: View {
    @Bindable var store: LeverStore
    let initialDeviceId: String?
    let onOpenChat: (ChatRoute) -> Void
    let onOpenTopic: (TopicRoute) -> Void

    @Environment(\.dismiss) private var dismiss
    @FocusState private var searchFocused: Bool
    @State private var didAutoFocus = false
    @State private var searchText = ""
    @State private var selectedDeviceId: String?
    @State private var recentFilter: RecentFilter = .all
    @State private var searchHits: [GlobalSearchHit] = []
    @State private var completedSearchQuery = ""
    @State private var isSearching = false
    @Namespace private var recentFilterNamespace

    private enum RecentFilter: String, CaseIterable, Identifiable {
        case all = "全部"
        case topic = "话题"
        case chat = "对话"
        var id: String { rawValue }
    }

    private struct SearchTaskKey: Hashable {
        let query: String
        let revision: Int
    }

    init(
        store: LeverStore,
        initialDeviceId: String?,
        onOpenChat: @escaping (ChatRoute) -> Void,
        onOpenTopic: @escaping (TopicRoute) -> Void
    ) {
        self.store = store
        self.initialDeviceId = initialDeviceId
        self.onOpenChat = onOpenChat
        self.onOpenTopic = onOpenTopic
        _selectedDeviceId = State(initialValue: initialDeviceId)
    }

    private var hasMultipleDevices: Bool {
        store.hostDevices.count > 1
    }

    private var activeSelectedDeviceId: String? {
        guard let id = selectedDeviceId,
              store.hostDevices.contains(where: { $0.id == id }) else {
            return nil
        }
        return id
    }

    private var showDeviceBadge: Bool {
        hasMultipleDevices && activeSelectedDeviceId == nil
    }

    private var trimmedQuery: String {
        searchText.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private func matchesRecentFilter(_ item: RecentConversationItem) -> Bool {
        switch recentFilter {
        case .all: return true
        case .topic: return item.kind == .topic
        case .chat: return item.kind == .chat
        }
    }

    private var allDeviceMatchingRecentCount: Int {
        store.recentConversations(deviceId: nil)
            .filter(matchesRecentFilter)
            .count
    }

    private var recentItems: [RecentConversationItem] {
        let scoped = store.recentConversations(deviceId: activeSelectedDeviceId)
        return Array(scoped.filter(matchesRecentFilter).prefix(60))
    }

    private var filteredSearchHits: [GlobalSearchHit] {
        guard let deviceId = activeSelectedDeviceId else { return searchHits }
        return searchHits.filter { $0.deviceId == deviceId }
    }

    var body: some View {
        ScrollView {
            LazyVStack(spacing: 0) {
                if trimmedQuery.isEmpty {
                    recentSection
                } else {
                    searchResultsSection
                }
            }
            .padding(.bottom, 24)
        }
        .background(LeverTheme.canvas)
        .scrollDismissesKeyboard(.interactively)
        .safeAreaInset(edge: .top, spacing: 0) {
            searchHeader
        }
        .modifier(SoftBottomScrollEdgeModifier())
        .toolbar(.hidden, for: .navigationBar)
        .background(InteractivePopEnabler())
        .onChange(of: store.hostDevices) { _, hosts in
            if let current = selectedDeviceId, !hosts.contains(where: { $0.id == current }) {
                selectedDeviceId = nil
            }
        }
        .task {
            guard !didAutoFocus else { return }
            didAutoFocus = true
            try? await Task.sleep(for: .milliseconds(80))
            if !Task.isCancelled {
                searchFocused = true
            }
        }
        .task(id: SearchTaskKey(query: trimmedQuery, revision: store.dataVersion)) {
            guard !trimmedQuery.isEmpty else {
                searchHits = []
                completedSearchQuery = ""
                isSearching = false
                return
            }
            isSearching = true
            do { try await Task.sleep(for: .milliseconds(40)) } catch { return }
            let hits = await store.globalSearch(query: trimmedQuery)
            if !Task.isCancelled {
                searchHits = hits
                completedSearchQuery = trimmedQuery
                isSearching = false
            }
        }
    }

    // MARK: - Top Search Bar + Cancel + Optional Device Filter

    private var searchHeader: some View {
        VStack(spacing: 10) {
            HStack(spacing: 10) {
                HStack(spacing: 8) {
                    Image(systemName: "magnifyingglass")
                        .font(.system(size: 14, weight: .medium))
                        .foregroundStyle(LeverTheme.inkTertiary)

                    TextField("搜索 Agent、对话、话题或消息", text: $searchText)
                        .font(.system(size: 14.5))
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .submitLabel(.search)
                        .focused($searchFocused)
                        .onSubmit {
                            searchFocused = false
                        }

                    if !searchText.isEmpty {
                        Button {
                            searchText = ""
                            searchFocused = true
                        } label: {
                            Image(systemName: "xmark.circle.fill")
                                .font(.system(size: 15))
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("清除搜索内容")
                    }
                }
                .padding(.horizontal, 12)
                .frame(height: 36)
                .background(LeverTheme.surfaceInset)
                .clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous))

                Button {
                    Haptics.light()
                    searchFocused = false
                    dismissKeyboard()
                    dismiss()
                } label: {
                    Text("取消")
                        .font(.system(size: 15, weight: .medium))
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .fixedSize()
                        .padding(.vertical, 6)
                        .padding(.horizontal, 2)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("取消搜索")
            }

            if hasMultipleDevices {
                DeviceFilterStrip(
                    hosts: store.hostDevices,
                    selectedDeviceId: $selectedDeviceId
                )
            }
        }
        .padding(.horizontal, 16)
        .padding(.top, 8)
        .padding(.bottom, 10)
        .background(LeverTheme.surface)
        .overlay(alignment: .bottom) {
            Rectangle().fill(LeverTheme.hairline).frame(height: 0.5)
        }
    }

    // MARK: - Recent Topics & Chats Section

    @ViewBuilder
    private var recentSection: some View {
        let items = recentItems
        HStack(spacing: 8) {
            Text("最近话题与对话")
                .font(.system(size: 12.5, weight: .semibold))
                .foregroundStyle(LeverTheme.inkTertiary)

            Spacer(minLength: 8)

            recentKindToggle
        }
        .padding(.horizontal, 16)
        .padding(.top, 12)
        .padding(.bottom, 8)

        if items.isEmpty {
            VStack(spacing: 8) {
                Image(systemName: "clock")
                    .font(.system(size: 28, weight: .light))
                    .foregroundStyle(LeverTheme.inkTertiary)

                Text(emptyRecentTitle)
                    .font(.system(size: 14, weight: .medium))
                    .foregroundStyle(LeverTheme.inkSecondary)

                if activeSelectedDeviceId != nil {
                    let allCount = allDeviceMatchingRecentCount
                    if allCount > 0 {
                        Button("在全部设备中查看 (\(allCount))") {
                            Haptics.light()
                            withAnimation(.spring(response: 0.28, dampingFraction: 0.86)) {
                                selectedDeviceId = nil
                            }
                        }
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .padding(.horizontal, 12)
                        .padding(.vertical, 6)
                        .background(LeverTheme.surfaceInset, in: Capsule())
                        .buttonStyle(.plain)
                        .padding(.top, 4)
                    }
                }
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 64)
            .padding(.horizontal, 24)
        } else {
            Rectangle()
                .fill(LeverTheme.hairline)
                .frame(height: 0.5)

            ForEach(Array(items.enumerated()), id: \.element.id) { idx, item in
                RecentConversationRow(
                    item: item,
                    showDeviceBadge: showDeviceBadge,
                    store: store,
                    onTap: {
                        openRecentItem(item)
                    }
                )

                if idx < items.count - 1 {
                    Rectangle()
                        .fill(LeverTheme.hairline)
                        .frame(height: 0.5)
                        .padding(.leading, 68)
                        .background(LeverTheme.surface)
                }
            }

            Rectangle()
                .fill(LeverTheme.hairline)
                .frame(height: 0.5)
        }
    }

    private var emptyRecentTitle: String {
        switch recentFilter {
        case .all: return "暂无最近的话题或对话"
        case .topic: return "暂无最近的话题"
        case .chat: return "暂无最近的对话"
        }
    }

    private var recentKindToggle: some View {
        HStack(spacing: 2) {
            ForEach(RecentFilter.allCases) { option in
                let selected = recentFilter == option
                Button {
                    guard recentFilter != option else { return }
                    Haptics.light()
                    withAnimation(.spring(response: 0.26, dampingFraction: 0.86)) {
                        recentFilter = option
                    }
                } label: {
                    Text(option.rawValue)
                        .font(.system(size: 12, weight: selected ? .semibold : .medium))
                        .foregroundStyle(selected ? LeverTheme.inkPrimary : LeverTheme.inkSecondary)
                        .padding(.horizontal, 10)
                        .frame(height: 24)
                        .background {
                            if selected {
                                Capsule()
                                    .fill(LeverTheme.segmentedThumb)
                                    .overlay(
                                        Capsule()
                                            .strokeBorder(LeverTheme.hairlineStrong, lineWidth: 0.5)
                                    )
                                    .shadow(color: Color.black.opacity(0.05), radius: 2, x: 0, y: 1)
                                    .matchedGeometryEffect(id: "recentFilterPill", in: recentFilterNamespace)
                            }
                        }
                        .contentShape(Capsule())
                }
                .buttonStyle(.plain)
            }
        }
        .padding(2)
        .background(LeverTheme.surfaceInset, in: Capsule())
        .overlay(
            Capsule()
                .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
        )
    }

    // MARK: - Search Results Section

    @ViewBuilder
    private var searchResultsSection: some View {
        let hits = filteredSearchHits
        if hits.isEmpty && (isSearching || completedSearchQuery != trimmedQuery) {
            ProgressView()
                .tint(LeverTheme.inkTertiary)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 64)
        } else if hits.isEmpty {
            VStack(spacing: 8) {
                Image(systemName: "magnifyingglass")
                    .font(.system(size: 28, weight: .light))
                    .foregroundStyle(LeverTheme.inkTertiary)
                Text("未找到与「\(trimmedQuery)」相关的内容")
                    .font(.system(size: 14, weight: .medium))
                    .foregroundStyle(LeverTheme.inkSecondary)
                if activeSelectedDeviceId != nil && !searchHits.isEmpty {
                    Button("在全部设备中查看 (\(searchHits.count))") {
                        Haptics.light()
                        withAnimation(.spring(response: 0.28, dampingFraction: 0.86)) {
                            selectedDeviceId = nil
                        }
                    }
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(LeverTheme.inkPrimary)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 6)
                    .background(LeverTheme.surfaceInset, in: Capsule())
                    .buttonStyle(.plain)
                    .padding(.top, 4)
                }
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 64)
            .padding(.horizontal, 24)
        } else {
            HStack {
                Text("搜索结果 (\(hits.count))")
                    .font(.system(size: 12.5, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkTertiary)
                Spacer()
            }
            .padding(.horizontal, 16)
            .padding(.top, 12)
            .padding(.bottom, 8)

            Rectangle()
                .fill(LeverTheme.hairline)
                .frame(height: 0.5)

            ForEach(Array(hits.enumerated()), id: \.element.id) { idx, hit in
                Button {
                    openSearchHit(hit)
                } label: {
                    HStack(spacing: 12) {
                        AgentAvatarView(
                            name: hit.agentName,
                            avatar: hit.avatar,
                            avatarSpec: hit.avatarSpec,
                            deviceId: hit.deviceId,
                            store: store,
                            seed: "\(hit.deviceId):\(hit.agentId)",
                            size: 40
                        )
                        VStack(alignment: .leading, spacing: 3) {
                            HStack(spacing: 6) {
                                Text(highlighted(hit.title))
                                    .font(.system(size: 15, weight: .medium))
                                    .foregroundStyle(LeverTheme.inkPrimary)
                                    .lineLimit(1)

                                Text(hit.kind.rawValue)
                                    .font(.system(size: 10.5, weight: .semibold))
                                    .foregroundStyle(LeverTheme.inkSecondary)
                                    .padding(.horizontal, 6.5)
                                    .padding(.vertical, 2)
                                    .background(LeverTheme.surfaceInset)
                                    .clipShape(Capsule())
                                    .fixedSize()

                                if showDeviceBadge && !hit.deviceName.isEmpty {
                                    Text(hit.deviceName)
                                        .font(.system(size: 10.5, weight: .medium))
                                        .foregroundStyle(LeverTheme.inkTertiary)
                                        .lineLimit(1)
                                        .padding(.horizontal, 6)
                                        .padding(.vertical, 1.5)
                                        .background(LeverTheme.surfaceInset, in: Capsule())
                                }

                                Spacer(minLength: 4)

                                if !hit.timeText.isEmpty {
                                    Text(hit.timeText)
                                        .font(.system(size: 11.5).monospacedDigit())
                                        .foregroundStyle(LeverTheme.inkTertiary)
                                        .fixedSize()
                                }
                            }

                            Text(searchHitSubtitle(hit))
                                .font(.system(size: 13))
                                .foregroundStyle(LeverTheme.inkTertiary)
                                .lineLimit(1)
                        }
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 11)
                    .background(LeverTheme.surface)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)

                if idx < hits.count - 1 {
                    Rectangle()
                        .fill(LeverTheme.hairline)
                        .frame(height: 0.5)
                        .padding(.leading, 68)
                        .background(LeverTheme.surface)
                }
            }

            Rectangle()
                .fill(LeverTheme.hairline)
                .frame(height: 0.5)
        }
    }

    // MARK: - Helpers & Navigation

    private func searchHitSubtitle(_ hit: GlobalSearchHit) -> AttributedString {
        if hit.kind == .agent {
            return highlighted(hit.subtitle)
        }
        if hit.subtitle.isEmpty {
            return AttributedString(hit.agentName)
        }
        var combined = AttributedString("\(hit.agentName) · ")
        combined.append(highlighted(hit.subtitle))
        return combined
    }

    private func highlighted(_ text: String) -> AttributedString {
        var value = AttributedString(text)
        for word in trimmedQuery.split(whereSeparator: \.isWhitespace) {
            var remainder = value.startIndex..<value.endIndex
            while let match = value[remainder].range(of: String(word), options: [.caseInsensitive, .diacriticInsensitive]) {
                value[match].inlinePresentationIntent = .stronglyEmphasized
                value[match].foregroundColor = LeverTheme.inkPrimary
                remainder = match.upperBound..<value.endIndex
            }
        }
        return value
    }

    private func openRecentItem(_ item: RecentConversationItem) {
        Haptics.light()
        searchFocused = false
        dismissKeyboard()
        if let topicId = item.topicId {
            onOpenTopic(TopicRoute(
                deviceId: item.deviceId,
                agentId: item.agentId,
                chatId: item.chatId,
                isPrivate: item.isPrivate,
                topicId: topicId
            ))
        } else {
            onOpenChat(ChatRoute(
                deviceId: item.deviceId,
                agentId: item.agentId,
                chatId: item.chatId,
                isPrivate: item.isPrivate,
                initialTopicId: nil
            ))
        }
    }

    private func openSearchHit(_ hit: GlobalSearchHit) {
        Haptics.light()
        searchFocused = false
        dismissKeyboard()
        if let tid = hit.topicId, let cid = hit.chatId {
            onOpenTopic(TopicRoute(
                deviceId: hit.deviceId,
                agentId: hit.agentId,
                chatId: cid,
                isPrivate: hit.isPrivate,
                topicId: tid
            ))
        } else {
            onOpenChat(ChatRoute(
                deviceId: hit.deviceId,
                agentId: hit.agentId,
                chatId: hit.chatId,
                isPrivate: hit.isPrivate,
                initialTopicId: nil
            ))
        }
    }
}

private struct RecentConversationRow: View {
    let item: RecentConversationItem
    let showDeviceBadge: Bool
    let store: LeverStore
    let onTap: () -> Void

    private var secondarySummary: String {
        if item.hasDraft, let draft = item.draftPreview, !draft.isEmpty {
            return "\(item.agentName) · \(draft)"
        }
        let cleaned = stripMarkdownPreview(item.preview)
        if !cleaned.isEmpty && cleaned != item.title {
            return "\(item.agentName) · \(cleaned)"
        }
        switch item.kind {
        case .topic:
            if !item.chatTitle.isEmpty && item.chatTitle != item.title {
                return "\(item.agentName) · \(item.chatTitle)"
            }
            return item.agentName
        case .chat:
            if item.topicCount > 0 {
                return "\(item.agentName) · \(item.topicCount) 个话题"
            }
            return item.agentName
        }
    }

    var body: some View {
        Button(action: onTap) {
            HStack(spacing: 12) {
                AgentAvatarView(
                    name: item.agentName,
                    avatar: item.avatar,
                    avatarSpec: item.avatarSpec,
                    deviceId: item.deviceId,
                    store: store,
                    seed: "\(item.deviceId):\(item.agentId)",
                    size: 40
                )

                VStack(alignment: .leading, spacing: 3.5) {
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text(item.title)
                            .font(.system(size: 15, weight: item.isUnread ? .semibold : .medium))
                            .foregroundStyle(LeverTheme.inkPrimary)
                            .lineLimit(1)

                        Text(item.kind.rawValue)
                            .font(.system(size: 10.5, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .padding(.horizontal, 6.5)
                            .padding(.vertical, 2)
                            .background(LeverTheme.surfaceInset)
                            .clipShape(Capsule())
                            .fixedSize()

                        if showDeviceBadge && !item.deviceName.isEmpty {
                            Text(item.deviceName)
                                .font(.system(size: 10.5, weight: .medium))
                                .foregroundStyle(LeverTheme.inkTertiary)
                                .lineLimit(1)
                                .padding(.horizontal, 6)
                                .padding(.vertical, 1.5)
                                .background(LeverTheme.surfaceInset, in: Capsule())
                        }

                        Spacer(minLength: 4)

                        if !item.timeText.isEmpty {
                            Text(item.timeText)
                                .font(.system(size: 11.5).monospacedDigit())
                                .foregroundStyle(LeverTheme.inkTertiary)
                                .fixedSize()
                        }
                    }

                    HStack(alignment: .center, spacing: 5) {
                        if item.status == "approval" {
                            Circle()
                                .fill(LeverTheme.approvalAmberDot)
                                .frame(width: 6, height: 6)
                            Text("[待审批]")
                                .font(.system(size: 13, weight: .medium))
                                .foregroundStyle(LeverTheme.approvalAmber)
                                .fixedSize()
                        } else if item.status == "running" {
                            Circle()
                                .fill(LeverTheme.runningEmerald)
                                .frame(width: 6, height: 6)
                        } else if item.hasDraft {
                            Text("[草稿]")
                                .font(.system(size: 13, weight: .medium))
                                .foregroundStyle(LeverTheme.approvalAmber)
                                .fixedSize()
                        }

                        Text(secondarySummary)
                            .font(.system(size: 13))
                            .foregroundStyle(LeverTheme.inkTertiary)
                            .lineLimit(1)

                        Spacer(minLength: 6)

                        if item.isUnread {
                            Circle()
                                .fill(LeverTheme.unreadRed)
                                .frame(width: 6.5, height: 6.5)
                        } else if item.isCleared {
                            Image(systemName: "archivebox")
                                .font(.system(size: 10.5))
                                .foregroundStyle(LeverTheme.inkTertiary.opacity(0.65))
                                .accessibilityLabel("已清理")
                        }
                    }
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 11)
            .background(LeverTheme.surface)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }
}
