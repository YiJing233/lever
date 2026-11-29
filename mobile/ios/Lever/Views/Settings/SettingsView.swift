import SwiftUI
import UIKit

struct SettingsView: View {
    @Bindable var store: LeverStore
    var works: WorksStore? = nil
    @State private var confirmUnpair = false
    @State private var pairAnother = false
    @State private var showReorderSheet = false
    @State private var showArchivedAgentsSheet = false
    @State private var showDelegationSettingsSheet = false
    @State private var unpairTarget: String?

    private var isPushOn: Bool {
        store.pushSettings.enabled || store.coreStatus.pushEnabled == true
    }

    var body: some View {
        List {
            // Dynamic Island & Lock Screen Live Activity
            Section {
                VStack(alignment: .leading, spacing: 8) {
                    Text("显示模式")
                        .font(.system(size: 15, weight: .medium))
                        .foregroundStyle(LeverTheme.inkPrimary)
                    Picker("灵动岛显示模式", selection: $store.liveActivityMode) {
                        ForEach(LiveActivityMode.allCases) { mode in
                            Text(mode.label).tag(mode)
                        }
                    }
                    .pickerStyle(.segmented)
                }
                .padding(.vertical, 2)

                if !store.isDirectMode && store.liveActivityMode != .off {
                    Toggle(isOn: $store.liveActivitySilence) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("桌面活跃时暂停灵动岛推送")
                                .font(.system(size: 15, weight: .medium))
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Text("默认关闭，确保电脑未锁屏时手机灵动岛仍能同步状态")
                                .font(.system(size: 12))
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                    }
                    .tint(LeverTheme.switchTint)
                }

                if store.liveActivityMode != .off && !store.systemLiveActivitiesEnabled {
                    HStack(spacing: 10) {
                        Image(systemName: "exclamationmark.triangle.fill")
                            .font(.system(size: 14))
                            .foregroundStyle(LeverTheme.approvalAmberDot)
                        Text("系统「实时活动」权限未开启，灵动岛无法显示")
                            .font(.system(size: 12.5))
                            .foregroundStyle(LeverTheme.inkSecondary)
                        Spacer()
                        Button("去开启") {
                            openSystemSettings()
                        }
                        .font(.system(size: 12.5, weight: .semibold))
                        .buttonStyle(.borderless)
                    }
                }
            } header: {
                Text("灵动岛与锁屏状态")
            } footer: {
                Text(liveActivityFooterText)
            }

            // Notification Policy (Event Granularity + Privacy + Desktop-Active Silence)
            Section {
                if !store.isDirectMode {
                    Toggle(isOn: Binding(
                        get: { isPushOn },
                        set: { enabled in
                            Task { await store.setPushEnabled(enabled) }
                        }
                    )) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("锁屏与后台通知")
                                .font(.system(size: 15, weight: .medium))
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Text(store.pushSettings.available || isPushOn ? "通过 Lever Hub 发送端到端加密 APNs 推送" : "当前 Hub 尚未配置 APNs 推送服务")
                                .font(.system(size: 12))
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                    }
                    .tint(LeverTheme.switchTint)
                    .disabled(!store.pushSettings.available && !isPushOn)
                } else {
                    HStack {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("锁屏与后台通知")
                                .font(.system(size: 15, weight: .medium))
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Text("后台系统推送需要连接 Lever Hub")
                                .font(.system(size: 12))
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                        Spacer()
                        Text("仅 Hub")
                            .font(.system(size: 12.5))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                }

                if let pushError = store.pushErrorMessage, !pushError.isEmpty {
                    HStack(alignment: .top, spacing: 8) {
                        Image(systemName: "exclamationmark.circle.fill")
                            .font(.system(size: 14))
                            .foregroundStyle(LeverTheme.unreadRed)
                            .padding(.top, 1)
                        Text(pushError)
                            .font(.system(size: 12.5))
                            .foregroundStyle(LeverTheme.inkSecondary)
                        Spacer(minLength: 6)
                        if store.systemNotificationStatus == .denied {
                            Button("系统设置") {
                                openSystemSettings()
                            }
                            .font(.system(size: 12.5, weight: .semibold))
                            .buttonStyle(.borderless)
                        }
                    }
                } else if store.systemNotificationStatus == .denied {
                    HStack(spacing: 8) {
                        Image(systemName: "bell.slash.fill")
                            .font(.system(size: 14))
                            .foregroundStyle(LeverTheme.approvalAmberDot)
                        Text("iOS 系统已禁用 Lever 通知权限")
                            .font(.system(size: 12.5))
                            .foregroundStyle(LeverTheme.inkSecondary)
                        Spacer()
                        Button("去开启") {
                            openSystemSettings()
                        }
                        .font(.system(size: 12.5, weight: .semibold))
                        .buttonStyle(.borderless)
                    }
                }

                if !store.isDirectMode && isPushOn {
                    Toggle(isOn: $store.notifyRequests) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("待审批与提问")
                                .font(.system(size: 15, weight: .medium))
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Text("Agent 等待你确认命令、权限或回答问题时立即提醒")
                                .font(.system(size: 12))
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                    }
                    .tint(LeverTheme.switchTint)

                    Toggle(isOn: $store.notifyResults) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("任务运行完成")
                                .font(.system(size: 15, weight: .medium))
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Text("对话或话题任务执行完成并产出回复时提醒")
                                .font(.system(size: 12))
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                    }
                    .tint(LeverTheme.switchTint)

                    Toggle(isOn: $store.notifyFailures) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("执行失败与中断")
                                .font(.system(size: 15, weight: .medium))
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Text("运行异常失败或意外中断时提醒")
                                .font(.system(size: 12))
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                    }
                    .tint(LeverTheme.switchTint)

                    VStack(alignment: .leading, spacing: 8) {
                        Text("锁屏通知内容")
                            .font(.system(size: 15, weight: .medium))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Picker("锁屏通知内容", selection: $store.pushDisplayMode) {
                            ForEach(PushDisplayMode.allCases) { mode in
                                Text(mode.label).tag(mode)
                            }
                        }
                        .pickerStyle(.segmented)
                        Text(store.pushDisplayMode == .detailed
                             ? "本机解密后展示 Agent 名与话题标题（APNs 全程加密传输）"
                             : "锁屏仅展示泛化提示，不显示 Agent 名与话题标题")
                            .font(.system(size: 12))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                    .padding(.vertical, 2)

                    Toggle(isOn: Binding(
                        get: { store.silenceWhenDesktopActive },
                        set: { enabled in
                            Haptics.light()
                            Task { await store.setSilenceWhenDesktopActive(enabled) }
                        }
                    )) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("桌面端活跃时静默通知")
                                .font(.system(size: 15, weight: .medium))
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Text("电脑端 Lever 打开且未锁屏时跳过弹窗响铃；锁屏或离开后自动恢复")
                                .font(.system(size: 12))
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                    }
                    .tint(LeverTheme.switchTint)

                    HStack {
                        Text("当前桌面状态")
                            .font(.system(size: 14.5))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Spacer()
                        HStack(spacing: 6) {
                            Circle()
                                .fill(desktopPresenceDotColor)
                                .frame(width: 7, height: 7)
                            Text(desktopPresenceText)
                                .font(.system(size: 13))
                                .foregroundStyle(LeverTheme.inkSecondary)
                        }
                    }

                    Button {
                        Haptics.light()
                        Task { await store.sendTestPush() }
                    } label: {
                        HStack {
                            Label("发送测试通知", systemImage: "bell.badge")
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Spacer()
                            if store.isTestingPush {
                                ProgressView().scaleEffect(0.78)
                            }
                        }
                    }
                    .disabled(store.isTestingPush)
                }

                Toggle(isOn: Binding(
                    get: { store.deadlineRemindersEnabled },
                    set: { enabled in
                        store.deadlineRemindersEnabled = enabled
                        Task {
                            if enabled {
                                let granted = await store.requestLocalNotificationAuthorization()
                                if !granted {
                                    store.deadlineRemindersEnabled = false
                                    return
                                }
                            }
                            await works?.scheduleReminders()
                        }
                    }
                )) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text("任务截止本地提醒")
                            .font(.system(size: 15, weight: .medium))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Text("按工作看板截止时间在本机离线准时提醒，支持长按推迟")
                            .font(.system(size: 12))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                }
                .tint(LeverTheme.switchTint)
            } header: {
                Text("通知策略")
            } footer: {
                Text("查看对话时会自动屏蔽同会话的前台横幅；未读角标与电脑端已读游标保持同步。")
            }

                // Connected Computers
                Section("连接设备 (\(store.hostDevices.count))") {
                    if store.hostDevices.isEmpty {
                        Text("暂无在线执行机")
                            .foregroundStyle(LeverTheme.inkTertiary)
                    } else {
                        ForEach(store.hostDevices) { host in
                            HStack(spacing: 10) {
                                Image(systemName: host.platform == "darwin" ? "laptopcomputer" : "desktopcomputer")
                                    .font(.system(size: 17))
                                    .foregroundStyle(LeverTheme.inkPrimary)
                                    .frame(width: 26)

                                VStack(alignment: .leading, spacing: 2) {
                                    Text(host.name)
                                        .font(.system(size: 15, weight: .medium))
                                        .foregroundStyle(LeverTheme.inkPrimary)
                                    Text(hostSubtitle(host))
                                        .font(.system(size: 12))
                                        .foregroundStyle(LeverTheme.inkTertiary)
                                }

                                Spacer()

                                HStack(spacing: 5) {
                                    Circle()
                                        .fill(host.online ? LeverTheme.runningEmerald : LeverTheme.inkTertiary)
                                        .frame(width: 7, height: 7)
                                    Text(host.online ? "在线" : "离线")
                                        .font(.system(size: 12.5))
                                        .foregroundStyle(host.online ? LeverTheme.runningEmerald : LeverTheme.inkTertiary)
                                }

                                if store.coreStatus.directPeerIds?.contains(host.id) == true {
                                    Button("解除", role: .destructive) {
                                        unpairTarget = host.id
                                        confirmUnpair = true
                                    }
                                    .font(.system(size: 12.5, weight: .medium))
                                    .buttonStyle(.borderless)
                                }
                            }
                            .padding(.vertical, 2)
                            .swipeActions {
                                if store.coreStatus.directPeerIds?.contains(host.id) == true {
                                    Button("解除直连", role: .destructive) {
                                        unpairTarget = host.id
                                        confirmUnpair = true
                                    }
                                }
                            }
                        }
                    }

                    HStack {
                        Text("连接通道")
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Spacer()
                        Text(store.isDirectMode ? "局域网直连" : "Lever Hub + LAN")
                            .font(.system(size: 14))
                            .foregroundStyle(LeverTheme.inkSecondary)
                    }

                    if let origin = store.coreStatus.origin, !origin.isEmpty {
                        HStack {
                            Text("Hub 地址")
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Spacer()
                            Text(origin)
                                .font(.system(size: 13, design: .monospaced))
                                .foregroundStyle(LeverTheme.inkSecondary)
                                .lineLimit(1)
                        }
                    }

                    HStack {
                        Text("状态同步")
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Spacer()
                        Text(syncTimeText)
                            .font(.system(size: 13.5))
                            .foregroundStyle(LeverTheme.runningEmerald)
                    }
                }

                // Agent Management & Global Delegation Defaults
                Section("Agent 与委派协作") {
                    Button {
                        Haptics.light()
                        showDelegationSettingsSheet = true
                    } label: {
                        HStack {
                            Text("委派协作策略")
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Spacer()
                            let firstDev = store.hostDevices.first?.id
                            let vis = firstDev.flatMap { store.delegationSettingsByDevice[$0]?.effectiveVisibility } ?? "silent"
                            let visLabel = vis == "always" ? "始终可见" : (vis == "running" ? "运行时可见" : "默认静默")
                            Text(visLabel)
                                .font(.system(size: 13.5))
                                .foregroundStyle(LeverTheme.inkSecondary)
                            Image(systemName: "chevron.right")
                                .font(.system(size: 12, weight: .semibold))
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                    }
                    .disabled(store.hostDevices.isEmpty)

                    Button {
                        Haptics.light()
                        showArchivedAgentsSheet = true
                    } label: {
                        HStack {
                            Text("已归档 Agent")
                                .foregroundStyle(store.adminManageableDevices.isEmpty ? LeverTheme.inkTertiary : LeverTheme.inkPrimary)
                            Spacer()
                            if store.adminManageableDevices.isEmpty {
                                Text("需管理权限")
                                    .font(.system(size: 13))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                            }
                            Image(systemName: "chevron.right")
                                .font(.system(size: 12, weight: .semibold))
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                    }
                    .disabled(store.adminManageableDevices.isEmpty)
                }

                // Chat List Sorting
                Section {
                    Picker(selection: $store.agentSortPreference) {
                        ForEach(AgentSortPreference.allCases) { option in
                            Text(option.label).tag(option)
                        }
                    } label: {
                        Text("Agent 排序")
                            .foregroundStyle(LeverTheme.inkPrimary)
                    }

                    if store.agentSortPreference != .manual {
                        Toggle(isOn: $store.prioritizePendingApprovals) {
                            VStack(alignment: .leading, spacing: 2) {
                                Text("待审批优先")
                                    .font(.system(size: 15, weight: .medium))
                                    .foregroundStyle(LeverTheme.inkPrimary)
                                Text("有待审批或待确认操作时自动排在顶部")
                                    .font(.system(size: 12))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                            }
                        }
                        .tint(LeverTheme.switchTint)
                    }

                    Button {
                        Haptics.light()
                        showReorderSheet = true
                    } label: {
                        HStack {
                            Text("调整手动顺序")
                                .foregroundStyle(store.cachedFeedRows.count >= 2 ? LeverTheme.inkPrimary : LeverTheme.inkTertiary)
                            Spacer()
                            Text(store.cachedFeedRows.isEmpty ? "暂无对话" : "\(store.cachedFeedRows.count) 个 Agent")
                                .font(.system(size: 13.5))
                                .foregroundStyle(LeverTheme.inkTertiary)
                            Image(systemName: "chevron.right")
                                .font(.system(size: 12, weight: .semibold))
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                    }
                    .disabled(store.cachedFeedRows.count < 2)

                } header: {
                    Text("聊天排序")
                } footer: {
                    Text(store.agentSortPreference.descriptionText)
                }

                // Topic Sub-list Sorting
                Section {
                    Picker("话题子列表排序", selection: $store.topicSortPreference) {
                        ForEach(TopicSortPreference.allCases) { option in
                            Text(option.label).tag(option)
                        }
                    }
                    .pickerStyle(.segmented)
                    .labelsHidden()
                } header: {
                    Text("话题子列表排序")
                } footer: {
                    Text(store.topicSortPreference.descriptionText)
                }

                // Appearance & Defaults
                Section("外观与偏好") {
                    Picker(selection: $store.themePreference) {
                        ForEach(AppThemePreference.allCases) { pref in
                            Text(pref.label).tag(pref)
                        }
                    } label: {
                        Text("外观模式")
                            .foregroundStyle(LeverTheme.inkPrimary)
                    }

                    HStack {
                        Text("发送默认模式")
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Spacer()
                        Text("话题（对齐桌面）")
                            .font(.system(size: 14))
                            .foregroundStyle(LeverTheme.inkSecondary)
                    }

                    Toggle("首页默认展开话题", isOn: $store.homeTopicsExpanded)
                        .tint(LeverTheme.switchTint)
                }

                Section {
                    Button {
                        Task { await store.refreshAll(silent: false, forceReconnect: true) }
                    } label: {
                        HStack {
                            Label("立即同步对话、已读与清理状态", systemImage: "arrow.clockwise")
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Spacer()
                            if store.isSyncing {
                                ProgressView().scaleEffect(0.78)
                            }
                        }
                    }

                    Button {
                        pairAnother = true
                    } label: {
                        Label("配对另一台设备", systemImage: "qrcode.viewfinder")
                    }

                    Button(role: .destructive) {
                        unpairTarget = nil
                        confirmUnpair = true
                    } label: {
                        Label(store.isDirectMode ? "解除当前设备配对" : "退出当前 Hub 连接", systemImage: "link.badge.plus")
                    }
                }
            }
            .listStyle(.insetGrouped)
            .scrollContentBackground(.hidden)
            .background(LeverTheme.canvas)
            .safeAreaInset(edge: .top, spacing: 0) {
                HStack(alignment: .center) {
                    Text("设置")
                        .font(.system(size: 27, weight: .bold))
                        .foregroundStyle(LeverTheme.inkPrimary)
                    Spacer()
                }
                .padding(.horizontal, 16)
                .padding(.top, 8)
                .padding(.bottom, 10)
                .background(LeverTheme.surface)
                .overlay(alignment: .bottom) {
                    Rectangle().fill(LeverTheme.hairline).frame(height: 0.5)
                }
            }
            .modifier(SoftBottomScrollEdgeModifier())
            .task {
                await store.refreshNotificationDiagnostics()
                if !store.isDirectMode {
                    await store.refreshPushSettings()
                }
            }
            .sheet(isPresented: $pairAnother) {
                PairingView(store: store)
            }
            .sheet(isPresented: $showReorderSheet) {
                AgentReorderSheetView(store: store)
            }
            .sheet(isPresented: $showArchivedAgentsSheet) {
                NavigationStack {
                    ArchivedAgentsView(store: store)
                        .toolbar {
                            ToolbarItem(placement: .topBarTrailing) {
                                Button("完成") { showArchivedAgentsSheet = false }
                                    .font(.system(size: 15, weight: .semibold))
                                    .foregroundStyle(LeverTheme.inkPrimary)
                            }
                        }
                }
            }
            .sheet(isPresented: $showDelegationSettingsSheet) {
                DelegationSettingsSheetView(store: store)
            }
            .alert(unpairTarget != nil || store.isDirectMode ? "解除设备配对？" : "退出当前 Hub 连接？", isPresented: $confirmUnpair) {
                Button("取消", role: .cancel) { unpairTarget = nil }
                Button(unpairTarget != nil || store.isDirectMode ? "解除配对" : "退出连接", role: .destructive) {
                    let id = unpairTarget
                    unpairTarget = nil
                    Task { await store.unpair(peer: id) }
                }
            } message: {
                Text(unpairTarget != nil ? "将解除与该直连电脑的配对。" : store.isDirectMode ? "将解除当前电脑直连配对。" : "将退出当前 Hub 空间连接；其他独立直连的电脑仍保留。")
            }
    }

    private var liveActivityFooterText: String {
        if store.liveActivityMode == .off {
            return store.liveActivityMode.descriptionText
        }
        if store.isDirectMode {
            return "\(store.liveActivityMode.descriptionText)。当前为局域网直连，锁屏后台实时更新与远程唤起需连接 Lever Hub。"
        }
        if !isPushOn {
            return "\(store.liveActivityMode.descriptionText)。开启下方「锁屏与后台通知」后可支持锁屏自动唤起与后台实时更新。"
        }
        return "\(store.liveActivityMode.descriptionText)。已支持锁屏自动唤起与高优先级后台更新。"
    }

    private func openSystemSettings() {
        if let url = URL(string: UIApplication.openSettingsURLString) {
            UIApplication.shared.open(url)
        }
    }

    private var desktopPresenceDotColor: Color {
        if store.anyDesktopActive { return LeverTheme.runningEmerald }
        if store.hostDevices.contains(where: \.online) { return LeverTheme.approvalAmberDot }
        return LeverTheme.inkTertiary
    }

    private var desktopPresenceText: String {
        if store.anyDesktopActive {
            return store.silenceWhenDesktopActive ? "桌面活跃中（已静默）" : "桌面活跃中"
        }
        if store.hostDevices.contains(where: \.online) {
            return "锁屏或后台（推送就绪）"
        }
        return "离线"
    }

    private func hostSubtitle(_ host: DeviceInfo) -> String {
        let presence: String
        if !host.online {
            presence = "离线"
        } else if host.isDesktopActive {
            presence = "桌面打开活跃"
        } else {
            presence = "后台或已锁屏"
        }
        return "\(host.platform) · \(presence)"
    }

    private var syncTimeText: String {
        guard let ts = store.lastSyncAt else { return "等待同步" }
        let f = DateFormatter()
        f.dateFormat = "HH:mm:ss"
        return "已同步 \(f.string(from: ts))"
    }
}

private struct DelegationSettingsSheetView: View {
    @Environment(\.dismiss) private var dismiss
    let store: LeverStore

    @State private var selectedDeviceId: String = ""
    @State private var defaultPolicy: String = "none"
    @State private var visibility: String = "silent"
    @State private var chatMode: String = "single"
    @State private var maxDepth: Int = 1
    @State private var maxConcurrent: Int = 5
    @State private var isLoading = false
    @State private var isSaving = false
    @State private var errorMessage: String?

    private var canEdit: Bool {
        store.canManageAgents(on: selectedDeviceId)
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    if store.hostDevices.count > 1 {
                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: 8) {
                                ForEach(store.hostDevices) { host in
                                    let active = host.id == selectedDeviceId
                                    Button {
                                        guard host.id != selectedDeviceId else { return }
                                        Haptics.light()
                                        selectedDeviceId = host.id
                                        Task { await loadSettings(for: host.id) }
                                    } label: {
                                        Text(host.name)
                                            .font(.system(size: 13, weight: active ? .semibold : .medium))
                                            .foregroundStyle(active ? LeverTheme.canvas : LeverTheme.inkPrimary)
                                            .padding(.horizontal, 12)
                                            .frame(height: 32)
                                            .background(
                                                Capsule()
                                                    .fill(active ? LeverTheme.inkPrimary : LeverTheme.surface)
                                                    .overlay(Capsule().strokeBorder(active ? Color.clear : LeverTheme.hairline, lineWidth: 0.5))
                                            )
                                    }
                                    .buttonStyle(.plain)
                                }
                            }
                        }
                    }

                    if let reason = store.agentManageReadOnlyReason(for: selectedDeviceId) {
                        HStack(spacing: 8) {
                            Image(systemName: "lock.fill")
                                .font(.system(size: 12))
                                .foregroundStyle(LeverTheme.inkTertiary)
                            Text(reason)
                                .font(.system(size: 12.5))
                                .foregroundStyle(LeverTheme.inkSecondary)
                        }
                        .padding(.horizontal, 12)
                        .padding(.vertical, 9)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(RoundedRectangle(cornerRadius: 10, style: .continuous).fill(LeverTheme.surfaceInset))
                    }

                    VStack(alignment: .leading, spacing: 14) {
                        VStack(alignment: .leading, spacing: 8) {
                            Text("默认委派范围")
                                .font(.system(size: 12.5, weight: .medium))
                                .foregroundStyle(LeverTheme.inkSecondary)
                            MonochromeSegmentedControl(
                                options: [("none", "默认关闭"), ("all", "允许全部协作")],
                                selection: $defaultPolicy
                            )
                            .disabled(!canEdit)
                        }

                        Divider().overlay(LeverTheme.hairline)

                        VStack(alignment: .leading, spacing: 8) {
                            Text("后台委派可见性")
                                .font(.system(size: 12.5, weight: .medium))
                                .foregroundStyle(LeverTheme.inkSecondary)
                            MonochromeSegmentedControl(
                                options: [
                                    ("silent", "默认静默"),
                                    ("running", "运行时显示"),
                                    ("always", "始终显示"),
                                ],
                                selection: $visibility
                            )
                            .disabled(!canEdit)
                        }

                        Divider().overlay(LeverTheme.hairline)

                        VStack(alignment: .leading, spacing: 8) {
                            Text("接收委派会话归组")
                                .font(.system(size: 12.5, weight: .medium))
                                .foregroundStyle(LeverTheme.inkSecondary)
                            MonochromeSegmentedControl(
                                options: [
                                    ("single", "合并对话"),
                                    ("bySender", "按发起方"),
                                    ("newChat", "每次新对话"),
                                ],
                                selection: $chatMode
                            )
                            .disabled(!canEdit)
                        }

                        Divider().overlay(LeverTheme.hairline)

                        HStack {
                            Text("默认最大委派深度")
                                .font(.system(size: 14))
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Spacer()
                            MonochromeSegmentedControl(
                                options: [(1, "1"), (2, "2"), (3, "3")],
                                selection: $maxDepth
                            )
                            .frame(width: 138)
                            .disabled(!canEdit)
                        }

                        Stepper(value: $maxConcurrent, in: 1...20) {
                            HStack {
                                Text("并发协作上限")
                                    .font(.system(size: 14))
                                    .foregroundStyle(LeverTheme.inkPrimary)
                                Spacer()
                                Text("\(maxConcurrent)")
                                    .font(.system(size: 14, weight: .medium, design: .monospaced))
                                    .foregroundStyle(LeverTheme.inkSecondary)
                            }
                        }
                        .disabled(!canEdit)
                    }
                    .padding(14)
                    .background(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .fill(LeverTheme.surface)
                            .overlay(
                                RoundedRectangle(cornerRadius: 12, style: .continuous)
                                    .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                            )
                    )
                    .opacity(isLoading ? 0.6 : 1)

                    if let errorMessage, !errorMessage.isEmpty {
                        Text(errorMessage)
                            .font(.system(size: 13))
                            .foregroundStyle(LeverTheme.unreadRed)
                    }
                }
                .padding(.horizontal, 18)
                .padding(.top, 12)
                .padding(.bottom, 32)
            }
            .background(LeverTheme.canvas.ignoresSafeArea())
            .navigationTitle("委派协作策略")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Button(canEdit ? "取消" : "关闭") { dismiss() }
                        .font(.system(size: 15))
                        .foregroundStyle(LeverTheme.inkSecondary)
                }
                if canEdit {
                    ToolbarItem(placement: .topBarTrailing) {
                        Button {
                            Task { await save() }
                        } label: {
                            if isSaving {
                                ProgressView().controlSize(.small)
                            } else {
                                Text("保存")
                                    .font(.system(size: 15, weight: .semibold))
                            }
                        }
                        .disabled(isSaving)
                        .foregroundStyle(LeverTheme.inkPrimary)
                    }
                }
            }
            .task {
                if let first = store.adminManageableDevices.first?.id ?? store.hostDevices.first?.id {
                    selectedDeviceId = first
                    await loadSettings(for: first)
                }
            }
        }
        .presentationDetents([.fraction(0.76), .large])
        .presentationDragIndicator(.visible)
    }

    @MainActor
    private func loadSettings(for devId: String) async {
        errorMessage = nil
        if let cached = store.delegationSettingsByDevice[devId] {
            applySpec(cached)
        }
        guard store.hasNativeOwner(devId) else { return }
        isLoading = true
        defer { isLoading = false }
        if let fetched = try? await store.fetchDelegationSettings(deviceId: devId) {
            applySpec(fetched)
        }
    }

    private func applySpec(_ spec: DelegationSettingsSpec) {
        defaultPolicy = spec.defaultPolicy == "all" ? "all" : "none"
        visibility = spec.effectiveVisibility
        chatMode = spec.effectiveChatMode
        maxDepth = spec.effectiveMaxDepth
        maxConcurrent = spec.effectiveMaxConcurrent
    }

    @MainActor
    private func save() async {
        guard canEdit else { return }
        isSaving = true
        errorMessage = nil
        defer { isSaving = false }
        let spec = DelegationSettingsSpec(
            defaultPolicy: defaultPolicy,
            maxDepth: maxDepth,
            maxConcurrent: maxConcurrent,
            visibility: visibility,
            chatMode: chatMode
        )
        do {
            _ = try await store.saveDelegationSettings(deviceId: selectedDeviceId, settings: spec)
            Haptics.medium()
            store.showBanner("已更新委派协作策略")
            dismiss()
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}
