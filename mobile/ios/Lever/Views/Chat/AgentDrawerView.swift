import SwiftUI
import UIKit

/// Right-edge slide-over drawer inside ChatDetailView & TopicDetailView displaying the current Agent's
/// un-cleared Topics and Chats, with an interactive toggle to inspect and restore
/// cleared Topics and Chats (bidirectionally synced with Lever Desktop).
struct AgentDrawerView: View {
    @Bindable var store: LeverStore
    let deviceId: String
    let agentId: String
    let agentName: String
    let agentAvatar: String?
    let agentAvatarSpec: AvatarSpec?
    let currentChatId: String?
    var currentTopicId: String? = nil
    let onSelectTopic: (AgentDrawerTopicItem) -> Void
    let onSelectChat: (AgentDrawerChatItem) -> Void
    let onStartNewChat: () -> Void
    let onClose: () -> Void

    @State private var showCleared = false
    @State private var showQuietDelegations = false
    @State private var showProfileSheet = false
    @State private var duplicateTemplate: ArchiveRecord? = nil

    private var data: AgentDrawerData {
        store.agentDrawerData(deviceId: deviceId, agentId: agentId)
    }

    private var headerSubtitle: String {
        let rec = store.agentRecord(deviceId: deviceId, agentId: agentId)
        var parts: [String] = []
        if let m = rec?.model, !m.isEmpty {
            parts.append(compactModelDisplayName(m))
        } else if let p = rec?.provider, !p.isEmpty {
            parts.append(p)
        }
        if let rootName = rec?.workspaceRoots?.first?.displayName, !rootName.isEmpty {
            parts.append(rootName)
        }
        return parts.isEmpty ? "点击查看配置" : parts.joined(separator: " · ")
    }

    var body: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 16) {
                clearedToggleRow

                if let clearedCurrent = currentClearedTopic, !showCleared {
                    HStack(spacing: 8) {
                        Image(systemName: "archivebox")
                            .font(.system(size: 12.5, weight: .medium))
                            .foregroundStyle(LeverTheme.inkSecondary)
                        Text("当前话题已清理")
                            .font(.system(size: 13, weight: .medium))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .lineLimit(1)
                        Spacer(minLength: 4)
                        Button {
                            store.restoreSessions(
                                deviceId: deviceId,
                                sessionIds: [clearedCurrent.id],
                                banner: "已恢复此话题"
                            )
                        } label: {
                            Text("恢复")
                                .font(.system(size: 12, weight: .semibold))
                                .foregroundStyle(LeverTheme.inkPrimary)
                                .padding(.horizontal, 10)
                                .padding(.vertical, 5)
                                .background(LeverTheme.surfacePill)
                                .clipShape(Capsule())
                        }
                        .buttonStyle(.plain)
                    }
                    .padding(.horizontal, 10)
                    .padding(.vertical, 8)
                    .background(LeverTheme.surfaceElevated)
                    .clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous))
                    .overlay(
                        RoundedRectangle(cornerRadius: 11, style: .continuous)
                            .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                    )
                    .transition(.opacity)
                }

                // Section 1: Active (Un-cleared) Topics
                VStack(alignment: .leading, spacing: 6) {
                    HStack(spacing: 6) {
                        Text("未清理话题")
                            .font(.system(size: 12, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkTertiary)
                        Text("\(data.activeTopics.count)")
                            .font(.system(size: 11, weight: .medium).monospacedDigit())
                            .foregroundStyle(LeverTheme.inkTertiary)
                        Spacer()
                        Menu {
                            ForEach(TopicSortPreference.allCases) { option in
                                Button {
                                    Haptics.light()
                                    withAnimation(.spring(response: 0.28, dampingFraction: 0.86)) {
                                        store.topicSortPreference = option
                                    }
                                } label: {
                                    if store.topicSortPreference == option {
                                        Label(option.label, systemImage: "checkmark")
                                    } else {
                                        Text(option.label)
                                    }
                                }
                            }
                        } label: {
                            HStack(spacing: 3) {
                                Image(systemName: "arrow.up.arrow.down")
                                    .font(.system(size: 10, weight: .medium))
                                Text(store.topicSortPreference.label)
                                    .font(.system(size: 11, weight: .medium))
                            }
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .padding(.horizontal, 7)
                            .padding(.vertical, 3)
                            .background(LeverTheme.surfaceInset, in: Capsule())
                        }
                        .accessibilityLabel("话题排序方式：\(store.topicSortPreference.label)")
                    }
                    .padding(.horizontal, 4)
                    if data.activeTopics.isEmpty {
                        emptyRow("暂无未清理的话题")
                            .transition(.opacity)
                    } else {
                        ForEach(data.activeTopics) { item in
                            topicRow(item, clearedStyle: false)
                                .transition(.opacity)
                        }
                    }
                }

                // Section 2: Active Chat Containers (with un-cleared topics, active main session, draft, or currently open)
                VStack(alignment: .leading, spacing: 6) {
                    let hasNewChatDraft = data.newChatDraftKey != nil && data.newChatDraftPreview != nil
                    let activeChatList = visibleActiveChats
                    sectionHeader(title: "活跃对话", count: activeChatList.count + (hasNewChatDraft ? 1 : 0))
                    if !hasNewChatDraft && activeChatList.isEmpty {
                        emptyRow("暂无活跃对话")
                            .transition(.opacity)
                    } else {
                        if let newKey = data.newChatDraftKey, let newPreview = data.newChatDraftPreview {
                            newChatDraftRow(preview: newPreview, draftKey: newKey)
                        }
                        ForEach(activeChatList) { item in
                            chatRow(item, historyStyle: false)
                                .transition(.opacity)
                        }
                    }
                }

                // Optional Section 3 & 4: Cleared Topics & History Chats when toggle is ON
                if showCleared {
                    VStack(alignment: .leading, spacing: 6) {
                        sectionHeader(title: "已清理话题", count: data.clearedTopics.count)
                        if data.clearedTopics.isEmpty {
                            emptyRow("暂无已清理的话题")
                                .transition(.opacity)
                        } else {
                            ForEach(data.clearedTopics) { item in
                                topicRow(item, clearedStyle: true)
                                    .transition(.opacity)
                            }
                        }
                    }
                    .padding(.top, 2)

                    VStack(alignment: .leading, spacing: 6) {
                        sectionHeader(title: "历史对话", count: data.historyChats.count)
                        if data.historyChats.isEmpty {
                            emptyRow("暂无历史对话")
                                .transition(.opacity)
                        } else {
                            ForEach(data.historyChats) { item in
                                chatRow(item, historyStyle: true)
                                    .transition(.opacity)
                            }
                        }
                    }
                }

                if data.quietTotalCount > 0 {
                    VStack(alignment: .leading, spacing: 8) {
                        Button {
                            Haptics.light()
                            withAnimation(.spring(response: 0.28, dampingFraction: 0.86)) {
                                showQuietDelegations.toggle()
                            }
                        } label: {
                            HStack(spacing: 6) {
                                Image(systemName: "arrow.triangle.branch")
                                    .font(.system(size: 11.5, weight: .medium))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                                Text("静默后台协作")
                                    .font(.system(size: 12.5, weight: .medium))
                                    .foregroundStyle(LeverTheme.inkSecondary)
                                Text("\(data.quietTotalCount)")
                                    .font(.system(size: 11, weight: .semibold).monospacedDigit())
                                    .foregroundStyle(LeverTheme.inkSecondary)
                                    .padding(.horizontal, 6)
                                    .padding(.vertical, 1.5)
                                    .background(LeverTheme.surfaceInset, in: Capsule())
                                Spacer()
                                Image(systemName: showQuietDelegations ? "chevron.up" : "chevron.down")
                                    .font(.system(size: 11, weight: .semibold))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                            }
                            .padding(.horizontal, 4)
                            .padding(.vertical, 4)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)

                        if showQuietDelegations {
                            ForEach(data.quietTopics) { item in
                                topicRow(item, clearedStyle: true)
                            }
                            ForEach(data.quietChats) { item in
                                chatRow(item, historyStyle: true)
                            }
                        }
                    }
                    .padding(.top, 2)
                }
            }
            .padding(.horizontal, 14)
            .padding(.top, 4)
            .padding(.bottom, 16)
        }
        .scrollIndicators(.hidden)
        .drawerTopBar {
            drawerHeader
        }
        .floatingBottomBar {
            bottomActionBar
        }
        .background(LeverTheme.surface)
        .sheet(isPresented: $showProfileSheet) {
            AgentProfileSheetView(
                store: store,
                deviceId: deviceId,
                agentId: agentId,
                onDuplicateRequested: { tpl in
                    duplicateTemplate = tpl
                }
            )
        }
        .sheet(item: $duplicateTemplate) { tpl in
            CreateAgentSheetView(
                store: store,
                initialDeviceId: deviceId,
                initialTemplate: tpl
            )
        }
    }

    private var visibleActiveChats: [AgentDrawerChatItem] {
        guard !showCleared,
              let cid = currentChatId,
              !cid.isEmpty,
              !data.activeChats.contains(where: { $0.id == cid }) else {
            return data.activeChats
        }
        if let currentHistory = data.historyChats.first(where: { $0.id == cid }) {
            return [currentHistory] + data.activeChats
        }
        if let currentQuiet = data.quietChats.first(where: { $0.id == cid }) {
            return [currentQuiet] + data.activeChats
        }
        return data.activeChats
    }

    private var currentClearedTopic: AgentDrawerTopicItem? {
        guard let tid = currentTopicId, !tid.isEmpty else { return nil }
        return data.clearedTopics.first { $0.id == tid }
    }

    // MARK: - Header, Cleared Toggle & Native Liquid Glass Footer

    private var drawerHeader: some View {
        HStack(spacing: 10) {
            Button {
                Haptics.light()
                showProfileSheet = true
            } label: {
                HStack(spacing: 10) {
                    AgentAvatarView(
                        name: agentName,
                        avatar: agentAvatar,
                        avatarSpec: agentAvatarSpec,
                        deviceId: deviceId,
                        store: store,
                        seed: "\(deviceId):\(agentId)",
                        size: 34
                    )
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 4) {
                            Text(agentName)
                                .font(.system(size: 16, weight: .semibold))
                                .foregroundStyle(LeverTheme.inkPrimary)
                                .lineLimit(1)
                            Image(systemName: "chevron.right")
                                .font(.system(size: 11, weight: .semibold))
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                        Text(headerSubtitle)
                            .font(.system(size: 11.5))
                            .foregroundStyle(LeverTheme.inkTertiary)
                            .lineLimit(1)
                    }
                    Spacer(minLength: 4)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("查看或修改 Agent 配置")

            Button {
                Haptics.light()
                onClose()
            } label: {
                drawerCloseGlyph
            }
            .buttonStyle(.plain)
            .accessibilityLabel("关闭侧栏")
        }
        .padding(.horizontal, 14)
        .padding(.top, 14)
        .padding(.bottom, 10)
    }

    @ViewBuilder
    private var drawerCloseGlyph: some View {
        let icon = Image(systemName: "xmark")
            .font(.system(size: 12.5, weight: .semibold))
            .foregroundStyle(LeverTheme.inkSecondary)
            .frame(width: 32, height: 32)
        if #available(iOS 26.0, *) {
            icon.glassEffect(.regular.interactive(), in: Circle())
        } else {
            icon
                .background(LeverTheme.surfaceInset, in: Circle())
        }
    }

    private var clearedToggleRow: some View {
        HStack(spacing: 8) {
            Image(systemName: "archivebox")
                .font(.system(size: 12.5, weight: .medium))
                .foregroundStyle(LeverTheme.inkSecondary)
            Text("显示已清理")
                .font(.system(size: 13.5, weight: .medium))
                .foregroundStyle(LeverTheme.inkPrimary)
            if data.clearedTotalCount > 0 {
                Text("\(data.clearedTotalCount)")
                    .font(.system(size: 11, weight: .semibold).monospacedDigit())
                    .foregroundStyle(LeverTheme.inkSecondary)
                    .padding(.horizontal, 6)
                    .padding(.vertical, 2)
                    .background(LeverTheme.surfaceInset, in: Capsule())
            }
            Spacer(minLength: 8)
            Toggle("", isOn: Binding(
                get: { showCleared },
                set: { next in
                    Haptics.light()
                    withAnimation(.spring(response: 0.28, dampingFraction: 0.86)) {
                        showCleared = next
                    }
                }
            ))
            .labelsHidden()
            .tint(LeverTheme.switchTint)
        }
        .padding(.leading, 4)
        .padding(.vertical, 2)
    }

    @ViewBuilder
    private var bottomActionBar: some View {
        let canClearAny = data.clearableCount > 0
        if #available(iOS 26.0, *) {
            GlassEffectContainer(spacing: 10) {
                HStack(spacing: 10) {
                    Button {
                        withAnimation(.spring(response: 0.30, dampingFraction: 0.88)) {
                            store.clearAgentCompleted(
                                deviceId: deviceId,
                                agentName: agentName,
                                marks: data.clearableMarks,
                                readMarks: data.clearableReadMarks,
                                hasActive: data.hasActiveSessions,
                                hasPinned: data.hasPinnedTopics
                            )
                        }
                    } label: {
                        HStack(spacing: 5) {
                            Image(systemName: "archivebox")
                                .font(.system(size: 13, weight: .semibold))
                            Text(canClearAny ? "一键清理 (\(data.clearableCount))" : "一键清理")
                                .font(.system(size: 13.5, weight: .semibold))
                                .lineLimit(1)
                                .minimumScaleFactor(0.85)
                        }
                        .foregroundStyle(canClearAny ? LeverTheme.inkPrimary : LeverTheme.inkTertiary)
                        .frame(maxWidth: .infinity)
                        .frame(height: 44)
                        .contentShape(Capsule())
                    }
                    .buttonStyle(.plain)
                    .glassEffect(canClearAny ? .regular.interactive() : .regular, in: Capsule())
                    .disabled(!canClearAny)
                    .accessibilityLabel(canClearAny ? "一键清理 \(data.clearableCount) 个已完成会话" : "暂无可清理的已完成会话")

                    Button {
                        Haptics.light()
                        onStartNewChat()
                    } label: {
                        HStack(spacing: 5) {
                            Image(systemName: "plus")
                                .font(.system(size: 13.5, weight: .semibold))
                            Text("新建对话")
                                .font(.system(size: 13.5, weight: .semibold))
                                .lineLimit(1)
                        }
                        .foregroundStyle(LeverTheme.surface)
                        .frame(maxWidth: .infinity)
                        .frame(height: 44)
                        .contentShape(Capsule())
                    }
                    .buttonStyle(.plain)
                    .glassEffect(.regular.tint(LeverTheme.inkPrimary).interactive(), in: Capsule())
                }
            }
            .padding(.horizontal, 14)
            .padding(.top, 8)
            .padding(.bottom, 10)
        } else {
            HStack(spacing: 10) {
                Button {
                    withAnimation(.spring(response: 0.30, dampingFraction: 0.88)) {
                        store.clearAgentCompleted(
                            deviceId: deviceId,
                            agentName: agentName,
                            marks: data.clearableMarks,
                            readMarks: data.clearableReadMarks,
                            hasActive: data.hasActiveSessions,
                            hasPinned: data.hasPinnedTopics
                        )
                    }
                } label: {
                    HStack(spacing: 5) {
                        Image(systemName: "archivebox")
                            .font(.system(size: 13, weight: .semibold))
                        Text(canClearAny ? "一键清理 (\(data.clearableCount))" : "一键清理")
                            .font(.system(size: 13.5, weight: .semibold))
                            .lineLimit(1)
                            .minimumScaleFactor(0.85)
                    }
                    .foregroundStyle(canClearAny ? LeverTheme.inkPrimary : LeverTheme.inkTertiary)
                    .frame(maxWidth: .infinity)
                    .frame(height: 44)
                    .background(.ultraThinMaterial, in: Capsule())
                    .overlay(
                        Capsule()
                            .strokeBorder(LeverTheme.hairlineStrong, lineWidth: 0.5)
                    )
                    .shadow(color: Color.black.opacity(0.08), radius: 10, x: 0, y: 3)
                    .opacity(canClearAny ? 1 : 0.65)
                }
                .buttonStyle(.plain)
                .disabled(!canClearAny)
                .accessibilityLabel(canClearAny ? "一键清理 \(data.clearableCount) 个已完成会话" : "暂无可清理的已完成会话")

                Button {
                    Haptics.light()
                    onStartNewChat()
                } label: {
                    HStack(spacing: 5) {
                        Image(systemName: "plus")
                            .font(.system(size: 13.5, weight: .semibold))
                        Text("新建对话")
                            .font(.system(size: 13.5, weight: .semibold))
                            .lineLimit(1)
                    }
                    .foregroundStyle(LeverTheme.surface)
                    .frame(maxWidth: .infinity)
                    .frame(height: 44)
                    .background(LeverTheme.inkPrimary, in: Capsule())
                    .shadow(color: Color.black.opacity(0.12), radius: 10, x: 0, y: 3)
                }
                .buttonStyle(.plain)
            }
            .padding(.horizontal, 14)
            .padding(.top, 8)
            .padding(.bottom, 12)
        }
    }

    // MARK: - Section & Rows

    private func sectionHeader(title: String, count: Int) -> some View {
        HStack(spacing: 6) {
            Text(title)
                .font(.system(size: 12, weight: .semibold))
                .foregroundStyle(LeverTheme.inkTertiary)
            Text("\(count)")
                .font(.system(size: 11, weight: .medium).monospacedDigit())
                .foregroundStyle(LeverTheme.inkTertiary)
            Spacer()
        }
        .padding(.horizontal, 4)
    }

    private func emptyRow(_ text: String) -> some View {
        Text(text)
            .font(.system(size: 12.5))
            .foregroundStyle(LeverTheme.inkTertiary)
            .padding(.horizontal, 10)
            .padding(.vertical, 10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(LeverTheme.surfaceElevated.opacity(0.7))
            .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
    }

    private func topicRow(_ item: AgentDrawerTopicItem, clearedStyle: Bool) -> some View {
        let isCurrent = item.id == currentTopicId
        return HStack(spacing: 8) {
            Button {
                Haptics.light()
                onSelectTopic(item)
            } label: {
                HStack(spacing: 8) {
                    Circle()
                        .fill(topicDotColor(item, cleared: clearedStyle))
                        .frame(width: 6.5, height: 6.5)

                    VStack(alignment: .leading, spacing: 2.5) {
                        HStack(spacing: 5) {
                            Text(item.title)
                                .font(.system(size: 13.5, weight: (isCurrent || item.isUnread) ? .semibold : .medium))
                                .foregroundStyle(clearedStyle ? LeverTheme.inkSecondary : LeverTheme.inkPrimary)
                                .lineLimit(1)
                            if let badge = item.sourceBadge, !badge.isEmpty {
                                Text(badge)
                                    .font(.system(size: 9.5, weight: .medium))
                                    .foregroundStyle(LeverTheme.inkSecondary)
                                    .lineLimit(1)
                                    .padding(.horizontal, 5)
                                    .padding(.vertical, 1)
                                    .background(LeverTheme.surfaceInset, in: Capsule())
                            }
                        }

                        HStack(spacing: 5) {
                            if item.status == "approval" {
                                Text("待审批")
                                    .font(.system(size: 11, weight: .medium))
                                    .foregroundStyle(LeverTheme.approvalAmber)
                                if item.hasDraft {
                                    Text("· 草稿")
                                        .font(.system(size: 11, weight: .medium))
                                        .foregroundStyle(LeverTheme.approvalAmber)
                                }
                            } else if item.status == "running" {
                                Text("运行中")
                                    .font(.system(size: 11, weight: .medium))
                                    .foregroundStyle(LeverTheme.runningEmerald)
                                if item.hasDraft {
                                    Text("· 草稿")
                                        .font(.system(size: 11, weight: .medium))
                                        .foregroundStyle(LeverTheme.approvalAmber)
                                }
                            } else if let draftPreview = item.draftPreview, !draftPreview.isEmpty {
                                Text("[草稿]")
                                    .font(.system(size: 11, weight: .medium))
                                    .foregroundStyle(LeverTheme.approvalAmber)
                                    .fixedSize()
                                Text(draftPreview)
                                    .font(.system(size: 11))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                                    .lineLimit(1)
                            } else {
                                Text(item.chatTitle)
                                    .font(.system(size: 11))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                                    .lineLimit(1)
                            }
                            if !item.timeText.isEmpty && (item.status == "approval" || item.status == "running" || !item.hasDraft) {
                                Text("· \(item.timeText)")
                                    .font(.system(size: 11).monospacedDigit())
                                    .foregroundStyle(LeverTheme.inkTertiary)
                            }
                        }
                    }

                    Spacer(minLength: 4)

                    if item.isUnread {
                        Circle()
                            .fill(LeverTheme.unreadRed)
                            .frame(width: 6.5, height: 6.5)
                    } else if isCurrent {
                        Image(systemName: "checkmark")
                            .font(.system(size: 11, weight: .bold))
                            .foregroundStyle(LeverTheme.inkPrimary)
                    }
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)

            if clearedStyle {
                Button {
                    store.restoreSessions(deviceId: deviceId, sessionIds: [item.id], banner: "已恢复话题「\(item.title)」")
                } label: {
                    Text("恢复")
                        .font(.system(size: 11, weight: .semibold))
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .padding(.horizontal, 8)
                        .padding(.vertical, 4)
                        .background(LeverTheme.surfacePill)
                        .clipShape(Capsule())
                }
                .buttonStyle(.plain)
            } else if item.isPinned {
                Button {
                    withAnimation(.spring(response: 0.28, dampingFraction: 0.86)) {
                        store.toggleTopicPin(
                            deviceId: deviceId,
                            topicId: item.id,
                            title: item.title
                        )
                    }
                } label: {
                    Image(systemName: "pin.fill")
                        .font(.system(size: 10.5, weight: .semibold))
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .frame(width: 26, height: 22)
                        .background(LeverTheme.surfaceInset)
                        .clipShape(Capsule())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("取消置顶话题「\(item.title)」")
            } else if item.canClear {
                Button {
                    withAnimation(.spring(response: 0.30, dampingFraction: 0.88)) {
                        store.clearSingleTopic(
                            deviceId: deviceId,
                            topicId: item.id,
                            unreadSequence: item.unreadSequence
                        )
                    }
                } label: {
                    Text("清理")
                        .font(.system(size: 11, weight: .medium))
                        .foregroundStyle(LeverTheme.inkSecondary)
                        .padding(.horizontal, 8)
                        .padding(.vertical, 4)
                        .background(LeverTheme.surfaceInset)
                        .clipShape(Capsule())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("清理话题「\(item.title)」")
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 9)
        .background(isCurrent ? LeverTheme.surfaceInset : (clearedStyle ? LeverTheme.surfaceElevated.opacity(0.6) : LeverTheme.surfaceElevated))
        .clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 11, style: .continuous)
                .strokeBorder(isCurrent ? LeverTheme.hairlineStrong : LeverTheme.hairline, lineWidth: 0.5)
        )
        .contextMenu {
            Button {
                withAnimation(.spring(response: 0.28, dampingFraction: 0.86)) {
                    store.toggleTopicPin(
                        deviceId: deviceId,
                        topicId: item.id,
                        title: item.title
                    )
                }
            } label: {
                Label(
                    item.isPinned ? "取消置顶" : "置顶话题",
                    systemImage: item.isPinned ? "pin.slash" : "pin"
                )
            }
            if let dk = item.draftKey {
                Button(role: .destructive) {
                    let cKey = store.chatKey(deviceId: deviceId, chatId: item.chatId, isPrivate: item.isPrivate)
                    store.discardComposerDraft(forKey: dk, topicChatKey: cKey)
                } label: {
                    Label("放弃草稿", systemImage: "trash")
                }
            }
            if clearedStyle {
                Button {
                    store.restoreSessions(deviceId: deviceId, sessionIds: [item.id], banner: "已恢复话题「\(item.title)」")
                } label: {
                    Label("恢复话题", systemImage: "arrow.uturn.backward")
                }
            } else if item.canClear {
                Button {
                    withAnimation(.spring(response: 0.30, dampingFraction: 0.88)) {
                        store.clearSingleTopic(
                            deviceId: deviceId,
                            topicId: item.id,
                            unreadSequence: item.unreadSequence
                        )
                    }
                } label: {
                    Label("清理话题", systemImage: "archivebox")
                }
            }
        }
    }

    private func newChatDraftRow(preview: String, draftKey: String) -> some View {
        let isCurrent = currentChatId == nil && currentTopicId == nil
        return HStack(spacing: 8) {
            Button {
                Haptics.light()
                onStartNewChat()
            } label: {
                HStack(spacing: 8) {
                    Image(systemName: "pencil.line")
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(LeverTheme.approvalAmber)
                        .frame(width: 18)

                    VStack(alignment: .leading, spacing: 2.5) {
                        Text("新对话")
                            .font(.system(size: 13.5, weight: isCurrent ? .semibold : .medium))
                            .foregroundStyle(LeverTheme.inkPrimary)
                            .lineLimit(1)

                        HStack(spacing: 5) {
                            Text("[草稿]")
                                .font(.system(size: 11, weight: .medium))
                                .foregroundStyle(LeverTheme.approvalAmber)
                                .fixedSize()
                            Text(preview)
                                .font(.system(size: 11))
                                .foregroundStyle(LeverTheme.inkTertiary)
                                .lineLimit(1)
                        }
                    }

                    Spacer(minLength: 4)

                    if isCurrent {
                        Image(systemName: "checkmark")
                            .font(.system(size: 11, weight: .bold))
                            .foregroundStyle(LeverTheme.inkPrimary)
                    }
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 9)
        .background(isCurrent ? LeverTheme.surfaceInset : LeverTheme.surfaceElevated)
        .clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 11, style: .continuous)
                .strokeBorder(isCurrent ? LeverTheme.hairlineStrong : LeverTheme.hairline, lineWidth: 0.5)
        )
        .contextMenu {
            Button(role: .destructive) {
                store.discardComposerDraft(forKey: draftKey)
            } label: {
                Label("放弃草稿", systemImage: "trash")
            }
        }
    }

    private func chatRow(_ item: AgentDrawerChatItem, historyStyle: Bool) -> some View {
        let isCurrent = item.id == currentChatId
        return Button {
            Haptics.light()
            onSelectChat(item)
        } label: {
            HStack(spacing: 8) {
                ConversationIconView(kind: isCurrent ? .chatFilled : .chat, size: 14)
                    .foregroundStyle(isCurrent ? LeverTheme.inkPrimary : LeverTheme.inkTertiary)
                    .frame(width: 18)

                VStack(alignment: .leading, spacing: 2.5) {
                    HStack(spacing: 5) {
                        Text(item.title)
                            .font(.system(size: 13.5, weight: (isCurrent || item.hasMainUnread) ? .semibold : .medium))
                            .foregroundStyle(historyStyle ? LeverTheme.inkSecondary : LeverTheme.inkPrimary)
                            .lineLimit(1)
                        if let badge = item.sourceBadge, !badge.isEmpty {
                            Text(badge)
                                .font(.system(size: 9.5, weight: .medium))
                                .foregroundStyle(LeverTheme.inkSecondary)
                                .lineLimit(1)
                                .padding(.horizontal, 5)
                                .padding(.vertical, 1)
                                .background(LeverTheme.surfaceInset, in: Capsule())
                        }
                    }

                    HStack(spacing: 5) {
                        if !historyStyle && item.mainPendingCount > 0 {
                            Text("主对话待审批")
                                .font(.system(size: 11, weight: .medium))
                                .foregroundStyle(LeverTheme.approvalAmber)
                            if item.hasDraft {
                                Text("· 草稿")
                                    .font(.system(size: 11, weight: .medium))
                                    .foregroundStyle(LeverTheme.approvalAmber)
                            }
                        } else if !historyStyle && item.mainIsRunning {
                            Text("主对话运行中")
                                .font(.system(size: 11, weight: .medium))
                                .foregroundStyle(LeverTheme.runningEmerald)
                            if item.hasDraft {
                                Text("· 草稿")
                                    .font(.system(size: 11, weight: .medium))
                                    .foregroundStyle(LeverTheme.approvalAmber)
                            }
                        } else if !historyStyle, let draftPreview = item.draftPreview, !draftPreview.isEmpty {
                            Text("[草稿]")
                                .font(.system(size: 11, weight: .medium))
                                .foregroundStyle(LeverTheme.approvalAmber)
                                .fixedSize()
                            Text(draftPreview)
                                .font(.system(size: 11))
                                .foregroundStyle(LeverTheme.inkTertiary)
                                .lineLimit(1)
                        } else {
                            if item.topicCount > 0 {
                                let topicLabel = (!historyStyle && item.activeTopicCount > 0 && item.activeTopicCount < item.topicCount)
                                    ? "\(item.topicCount) 话题 · \(item.activeTopicCount) 未清理"
                                    : "\(item.topicCount) 话题"
                                Text(topicLabel)
                                    .font(.system(size: 11).monospacedDigit())
                                    .foregroundStyle(LeverTheme.inkTertiary)
                                    .lineLimit(1)
                            }
                            if !item.timeText.isEmpty {
                                Text(item.topicCount > 0 ? "· \(item.timeText)" : item.timeText)
                                    .font(.system(size: 11).monospacedDigit())
                                    .foregroundStyle(LeverTheme.inkTertiary)
                            }
                        }
                    }
                }

                Spacer(minLength: 4)

                if item.hasMainUnread {
                    Circle()
                        .fill(LeverTheme.unreadRed)
                        .frame(width: 6.5, height: 6.5)
                } else if isCurrent {
                    Image(systemName: "checkmark")
                        .font(.system(size: 11, weight: .bold))
                        .foregroundStyle(LeverTheme.inkPrimary)
                }
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .padding(.horizontal, 10)
        .padding(.vertical, 9)
        .background(isCurrent ? LeverTheme.surfaceInset : (historyStyle ? LeverTheme.surfaceElevated.opacity(0.6) : LeverTheme.surfaceElevated))
        .clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 11, style: .continuous)
                .strokeBorder(isCurrent ? LeverTheme.hairlineStrong : LeverTheme.hairline, lineWidth: 0.5)
        )
        .contextMenu {
            if let dk = item.draftKey {
                Button(role: .destructive) {
                    store.discardComposerDraft(forKey: dk)
                } label: {
                    Label("放弃草稿", systemImage: "trash")
                }
            }
            if !item.clearMarks.isEmpty {
                Button {
                    withAnimation(.spring(response: 0.30, dampingFraction: 0.88)) {
                        store.clearSessions(
                            deviceId: deviceId,
                            marks: item.clearMarks,
                            alsoMarkRead: item.clearReadMarks
                        )
                    }
                } label: {
                    Label("清理此对话已完成会话", systemImage: "archivebox")
                }
            }
        }
    }

    private func topicDotColor(_ item: AgentDrawerTopicItem, cleared: Bool) -> Color {
        if cleared { return LeverTheme.inkTertiary.opacity(0.45) }
        switch item.status {
        case "approval": return LeverTheme.approvalAmberDot
        case "running": return LeverTheme.runningEmerald
        case "unread": return LeverTheme.inkPrimary
        default: return item.hasDraft ? LeverTheme.approvalAmberDot : LeverTheme.inkTertiary.opacity(0.65)
        }
    }
}

private extension View {
    @ViewBuilder
    func drawerTopBar<Bar: View>(@ViewBuilder content: () -> Bar) -> some View {
        if #available(iOS 26.0, *) {
            self
                .scrollEdgeEffectStyle(.soft, for: .top)
                .safeAreaBar(edge: .top, spacing: 0) {
                    content()
                }
        } else {
            self
                .safeAreaInset(edge: .top, spacing: 0) {
                    content()
                        .background(LeverTheme.surface)
                }
        }
    }
}

// MARK: - Isolated 120fps Interactive Right-Edge Drawer Container

/// Shared stepless interactive drawer overlay for ChatDetailView & TopicDetailView.
/// Owns `progress` locally so 120fps dragging never re-evaluates the underlying timeline,
/// and uses a screen-scoped UIKit `UIPanGestureRecognizer` so pulling out and pushing back
/// track the finger 1:1 over both the drawer's `ScrollView` and the dimmed backdrop.
struct RightEdgeDrawerOverlay: View {
    @Binding var isOpen: Bool
    let store: LeverStore
    let deviceId: String
    let agentId: String
    let agentName: String
    let agentAvatar: String?
    let agentAvatarSpec: AvatarSpec?
    let currentChatId: String?
    var currentTopicId: String? = nil
    let onDismissKeyboard: () -> Void
    let onSelectTopic: (AgentDrawerTopicItem) -> Void
    let onSelectChat: (AgentDrawerChatItem) -> Void
    let onStartNewChat: () -> Void

    @State private var progress: CGFloat = 0
    @State private var isPresented = false
    @State private var isDragging = false
    @State private var dragStartProgress: CGFloat = 0

    private let drawerWidth: CGFloat = 312

    private var offsetX: CGFloat {
        (1 - progress) * drawerWidth
    }

    var body: some View {
        ZStack(alignment: .trailing) {
            if isPresented {
                Color.black
                    .opacity(0.32 * Double(progress))
                    .ignoresSafeArea()
                    .allowsHitTesting(isOpen || isDragging)
                    .onTapGesture {
                        close()
                    }
                    .zIndex(20)

                AgentDrawerView(
                    store: store,
                    deviceId: deviceId,
                    agentId: agentId,
                    agentName: agentName,
                    agentAvatar: agentAvatar,
                    agentAvatarSpec: agentAvatarSpec,
                    currentChatId: currentChatId,
                    currentTopicId: currentTopicId,
                    onSelectTopic: { item in
                        close()
                        onSelectTopic(item)
                    },
                    onSelectChat: { item in
                        close()
                        onSelectChat(item)
                    },
                    onStartNewChat: {
                        close()
                        onStartNewChat()
                    },
                    onClose: {
                        close()
                    }
                )
                .frame(width: drawerWidth)
                .offset(x: offsetX)
                .shadow(color: Color.black.opacity(0.18 * Double(progress)), radius: 24, x: -8, y: 0)
                .allowsHitTesting(isOpen)
                .zIndex(30)
            }
        }
        .background(
            DrawerPanGestureInstaller(
                drawerWidth: drawerWidth,
                isOpen: isOpen,
                currentProgress: progress,
                onBegin: handlePanBegan,
                onDelta: handlePanDelta,
                onEnd: handlePanEnded
            )
        )
        .onChange(of: isOpen) { _, newValue in
            guard !isDragging else { return }
            if newValue {
                if !isPresented || progress < 0.999 {
                    animateDrawer(open: true)
                }
            } else {
                if isPresented && progress > 0.001 {
                    animateDrawer(open: false)
                }
            }
        }
    }

    private func handlePanBegan() {
        isDragging = true
        let start: CGFloat = isOpen ? (progress > 0.001 ? progress : 1) : progress
        dragStartProgress = start
        if start < 0.05 {
            onDismissKeyboard()
            store.flushComposerDrafts()
        }
        var tx = Transaction()
        tx.disablesAnimations = true
        withTransaction(tx) {
            isPresented = true
            progress = start
        }
    }

    private func handlePanDelta(_ deltaX: CGFloat) {
        let clamped = max(0, min(1, progress - deltaX / drawerWidth))
        var tx = Transaction()
        tx.disablesAnimations = true
        withTransaction(tx) {
            progress = clamped
        }
    }

    private func handlePanEnded(_ deltaX: CGFloat, velocityX: CGFloat) {
        let current = max(0, min(1, progress - deltaX / drawerWidth))
        var tx = Transaction()
        tx.disablesAnimations = true
        withTransaction(tx) {
            progress = current
        }
        isDragging = false

        let targetOpen: Bool
        if velocityX < -350 {
            targetOpen = true
        } else if velocityX > 350 {
            targetOpen = false
        } else if dragStartProgress > 0.5 {
            targetOpen = current > 0.72
        } else {
            targetOpen = current > 0.26
        }

        let target: CGFloat = targetOpen ? 1 : 0
        let remaining = target - current
        let progressVelocity = -velocityX / drawerWidth
        let initialVelocity: Double
        if abs(remaining) > 0.04 {
            initialVelocity = max(-6, min(12, Double(progressVelocity / remaining)))
        } else {
            initialVelocity = 0
        }

        let shouldTriggerHaptic = targetOpen && !isOpen
        animateDrawer(open: targetOpen, initialVelocity: initialVelocity, hapticOnOpen: shouldTriggerHaptic)
    }

    private func animateDrawer(open: Bool, initialVelocity: Double = 0, hapticOnOpen: Bool = false) {
        if open {
            if hapticOnOpen {
                Haptics.light()
            }
            if !isPresented {
                var tx = Transaction()
                tx.disablesAnimations = true
                withTransaction(tx) {
                    progress = 0
                    isPresented = true
                    isOpen = true
                }
                DispatchQueue.main.async {
                    guard isOpen && !isDragging else { return }
                    withAnimation(.interpolatingSpring(duration: 0.30, bounce: 0.0, initialVelocity: initialVelocity)) {
                        progress = 1
                    }
                }
            } else {
                isOpen = true
                withAnimation(.interpolatingSpring(duration: 0.30, bounce: 0.0, initialVelocity: initialVelocity)) {
                    progress = 1
                }
            }
        } else {
            if progress <= 0.001 {
                isOpen = false
                progress = 0
                isPresented = false
                return
            }
            withAnimation(
                .interpolatingSpring(duration: 0.28, bounce: 0.0, initialVelocity: initialVelocity),
                completionCriteria: .logicallyComplete
            ) {
                isOpen = false
                progress = 0
            } completion: {
                if !isOpen && !isDragging && progress <= 0.001 {
                    isPresented = false
                }
            }
        }
    }

    private func close() {
        animateDrawer(open: false)
    }
}

private struct DrawerPanGestureInstaller: UIViewControllerRepresentable {
    let drawerWidth: CGFloat
    let isOpen: Bool
    let currentProgress: CGFloat
    let onBegin: () -> Void
    let onDelta: (CGFloat) -> Void
    let onEnd: (CGFloat, CGFloat) -> Void

    func makeUIViewController(context: Context) -> DrawerPanGestureController {
        let controller = DrawerPanGestureController()
        apply(to: controller)
        return controller
    }

    func updateUIViewController(_ uiViewController: DrawerPanGestureController, context: Context) {
        apply(to: uiViewController)
        uiViewController.installIfNeeded()
    }

    static func dismantleUIViewController(_ uiViewController: DrawerPanGestureController, coordinator: ()) {
        uiViewController.uninstall()
    }

    private func apply(to controller: DrawerPanGestureController) {
        controller.drawerWidth = drawerWidth
        controller.isOpen = isOpen
        controller.currentProgress = currentProgress
        controller.onBegin = onBegin
        controller.onDelta = onDelta
        controller.onEnd = onEnd
    }
}

private final class DrawerPanGestureController: UIViewController, UIGestureRecognizerDelegate {
    var drawerWidth: CGFloat = 312
    var isOpen: Bool = false
    var currentProgress: CGFloat = 0
    var onBegin: () -> Void = {}
    var onDelta: (CGFloat) -> Void = { _ in }
    var onEnd: (CGFloat, CGFloat) -> Void = { _, _ in }

    private weak var installedView: UIView?
    private var touchStartX: CGFloat = 0
    private weak var touchView: UIView?
    private var didBeginPan = false

    private lazy var panGesture: UIPanGestureRecognizer = {
        let recognizer = UIPanGestureRecognizer(target: self, action: #selector(handlePan(_:)))
        recognizer.delegate = self
        recognizer.maximumNumberOfTouches = 1
        recognizer.cancelsTouchesInView = true
        recognizer.delaysTouchesBegan = false
        recognizer.delaysTouchesEnded = false
        return recognizer
    }()

    override func loadView() {
        let container = UIView()
        container.backgroundColor = .clear
        container.isUserInteractionEnabled = false
        view = container
    }

    override func didMove(toParent parent: UIViewController?) {
        super.didMove(toParent: parent)
        installIfNeeded()
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        installIfNeeded()
    }

    deinit {
        uninstall()
    }

    func installIfNeeded() {
        guard let targetView = resolveScreenContainerView() else { return }
        if installedView === targetView { return }
        uninstall()
        targetView.addGestureRecognizer(panGesture)
        installedView = targetView
    }

    func uninstall() {
        installedView?.removeGestureRecognizer(panGesture)
        installedView = nil
    }

    private func resolveScreenContainerView() -> UIView? {
        if let nav = navigationController {
            var cur: UIViewController? = self
            while let vc = cur {
                if vc.parent === nav {
                    return vc.view
                }
                cur = vc.parent
            }
        }
        return parent?.view ?? view.superview
    }

    @objc private func handlePan(_ recognizer: UIPanGestureRecognizer) {
        guard let host = installedView else { return }
        switch recognizer.state {
        case .began:
            didBeginPan = true
            recognizer.setTranslation(.zero, in: host)
            onBegin()
        case .changed:
            guard didBeginPan else { return }
            let deltaX = recognizer.translation(in: host).x
            recognizer.setTranslation(.zero, in: host)
            onDelta(deltaX)
        case .ended, .cancelled:
            guard didBeginPan else { return }
            didBeginPan = false
            let deltaX = recognizer.translation(in: host).x
            let velocityX = recognizer.velocity(in: host).x
            onEnd(deltaX, velocityX)
        default:
            break
        }
    }

    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldReceive touch: UITouch) -> Bool {
        guard gestureRecognizer === panGesture, let host = installedView else { return true }
        touchStartX = touch.location(in: host).x
        touchView = touch.view
        let drawerActive = isOpen || currentProgress > 0.01
        if !drawerActive && touchStartX < 44 {
            return false
        }
        if isInsideInteractiveControl(touch.view, drawerActive: drawerActive) {
            return false
        }
        return true
    }

    func gestureRecognizerShouldBegin(_ gestureRecognizer: UIGestureRecognizer) -> Bool {
        guard gestureRecognizer === panGesture, let host = installedView else { return false }
        let vel = panGesture.velocity(in: host)
        let trans = panGesture.translation(in: host)
        let dx = abs(vel.x) > 1 ? vel.x : trans.x
        let dy = abs(vel.y) > 1 ? vel.y : trans.y
        let drawerActive = isOpen || currentProgress > 0.01

        if drawerActive {
            guard abs(dx) > abs(dy) * 1.1 else { return false }
            if isOpen && currentProgress >= 0.99 {
                return dx > 0
            }
            return true
        } else {
            guard dx < 0 else { return false }
            let isFromRightEdge = touchStartX >= host.bounds.width - 44
            let horizontalRatio: CGFloat = isFromRightEdge ? 1.15 : 1.5
            guard abs(dx) > abs(dy) * horizontalRatio else { return false }
            if !isFromRightEdge && hasHorizontalScrollRoomToRight(from: touchView) {
                return false
            }
            if !isFromRightEdge && isScrollViewDecelerating(from: touchView) {
                return false
            }
            return true
        }
    }

    func gestureRecognizer(
        _ gestureRecognizer: UIGestureRecognizer,
        shouldBeRequiredToFailBy otherGestureRecognizer: UIGestureRecognizer
    ) -> Bool {
        guard gestureRecognizer === panGesture else { return false }
        let drawerActive = isOpen || currentProgress > 0.01

        if let scrollView = otherGestureRecognizer.view as? UIScrollView,
           otherGestureRecognizer === scrollView.panGestureRecognizer {
            if drawerActive {
                return !scrollView.isDecelerating
            }
            let hostWidth = installedView?.bounds.width ?? 0
            if touchStartX >= hostWidth - 44 {
                return true
            }
            let isHorizontallyScrollable = scrollView.contentSize.width > scrollView.bounds.width + 2
            return !isHorizontallyScrollable && !scrollView.isDecelerating
        }

        if drawerActive, let nav = navigationController {
            if otherGestureRecognizer === nav.interactivePopGestureRecognizer {
                return true
            }
            if #available(iOS 26.0, *),
               otherGestureRecognizer === nav.interactiveContentPopGestureRecognizer {
                return true
            }
        }

        return false
    }

    private func isInsideInteractiveControl(_ view: UIView?, drawerActive: Bool) -> Bool {
        var cur = view
        while let v = cur {
            if v is UISwitch || v is UISlider {
                return true
            }
            if !drawerActive, (v is UITextField || v is UITextView) {
                return true
            }
            cur = v.superview
        }
        return false
    }

    private func hasHorizontalScrollRoomToRight(from view: UIView?) -> Bool {
        var cur = view
        while let v = cur {
            if let sv = v as? UIScrollView, sv.isScrollEnabled {
                let maxOffsetX = sv.contentSize.width - sv.bounds.width + sv.adjustedContentInset.right
                if maxOffsetX > 2 && sv.contentOffset.x < maxOffsetX - 2 {
                    return true
                }
            }
            cur = v.superview
        }
        return false
    }

    private func isScrollViewDecelerating(from view: UIView?) -> Bool {
        var cur = view
        while let v = cur {
            if let sv = v as? UIScrollView, sv.isDecelerating {
                return true
            }
            cur = v.superview
        }
        return false
    }
}
