import SwiftUI
import UIKit

struct SettingsView: View {
    @Bindable var store: LeverStore
    var works: WorksStore? = nil
    @State private var confirmUnpair = false
    @State private var pairAnother = false
    @State private var showReorderSheet = false
    @State private var showArchivedAgentsSheet = false
    @State private var showPermissionSettingsSheet = false
    @State private var showDelegationSettingsSheet = false
    @State private var reconnectTarget: DeviceInfo?
    @State private var unpairTarget: String?

    private var isPushOn: Bool {
        store.pushSettings.enabled || store.coreStatus.pushEnabled == true
    }

    private var hasPushChannel: Bool {
        store.pushSettings.available || store.pushTargets.anyAvailable
    }

    private var pushChannelLabel: String {
        if store.pushTargets.hub && !store.pushTargets.directHostIds.isEmpty {
            return "Lever Hub + 直连主机"
        }
        if store.pushTargets.hub {
            return "Lever Hub"
        }
        if !store.pushTargets.directHostIds.isEmpty {
            return "局域网直连主机"
        }
        return store.isDirectMode ? "直连主机" : "Lever Hub"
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

                if hasPushChannel && store.liveActivityMode != .off {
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

                    HStack {
                        Text("推送通道状态")
                            .font(.system(size: 14.5))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Spacer()
                        HStack(spacing: 6) {
                            Circle()
                                .fill(liveActivityStatusDotColor)
                                .frame(width: 7, height: 7)
                            Text(liveActivityStatusText)
                                .font(.system(size: 13))
                                .foregroundStyle(LeverTheme.inkSecondary)
                        }
                    }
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
                        Text(hasPushChannel || isPushOn
                             ? "通过 \(pushChannelLabel) 发送端到端加密 APNs 推送"
                             : (store.isDirectMode
                                ? "当前直连主机未配置 APNs / Push Relay（数据目录放 push.json 即可启用）"
                                : "当前 Hub 尚未配置 APNs 推送服务"))
                            .font(.system(size: 12))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                }
                .tint(LeverTheme.switchTint)
                .disabled(!hasPushChannel && !isPushOn)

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

                if isPushOn && hasPushChannel {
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
                            let isDirect = store.isDirectPeer(host.id)
                            let rowContent = HStack(spacing: 10) {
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
                                        .lineLimit(1)
                                }

                                Spacer()

                                if isDirect && !host.online {
                                    Text("重连")
                                        .font(.system(size: 12.5, weight: .semibold))
                                        .foregroundStyle(LeverTheme.inkPrimary)
                                        .padding(.horizontal, 10)
                                        .padding(.vertical, 4)
                                        .background(LeverTheme.surfacePill)
                                        .clipShape(Capsule())
                                } else {
                                    HStack(spacing: 5) {
                                        Circle()
                                            .fill(host.online ? LeverTheme.runningEmerald : LeverTheme.inkTertiary)
                                            .frame(width: 7, height: 7)
                                        Text(host.online ? "在线" : "离线")
                                            .font(.system(size: 12.5))
                                            .foregroundStyle(host.online ? LeverTheme.runningEmerald : LeverTheme.inkTertiary)
                                    }
                                }

                                if isDirect {
                                    Image(systemName: "chevron.right")
                                        .font(.system(size: 12, weight: .semibold))
                                        .foregroundStyle(LeverTheme.inkTertiary)
                                }
                            }
                            .padding(.vertical, 2)
                            .contentShape(Rectangle())

                            Group {
                                if isDirect {
                                    Button {
                                        Haptics.light()
                                        reconnectTarget = host
                                    } label: {
                                        rowContent
                                    }
                                    .buttonStyle(.plain)
                                } else {
                                    rowContent
                                }
                            }
                            .swipeActions {
                                if isDirect {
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

                // Agent Management, Global Permission & Delegation Defaults
                Section("Agent 与权限协作") {
                    Button {
                        Haptics.light()
                        showPermissionSettingsSheet = true
                    } label: {
                        HStack {
                            Text("默认权限模式")
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Spacer()
                            let firstDev = store.adminManageableDevices.first?.id ?? store.hostDevices.first?.id
                            let mode = firstDev.map { store.effectiveGlobalPermissionMode(for: $0) } ?? "auto"
                            Text(mode == "yolo" ? "YOLO" : "Auto")
                                .font(.system(size: 13.5))
                                .foregroundStyle(mode == "yolo" ? LeverTheme.unreadRed : LeverTheme.inkSecondary)
                            Image(systemName: "chevron.right")
                                .font(.system(size: 12, weight: .semibold))
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                    }
                    .disabled(store.hostDevices.isEmpty)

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
                await store.refreshDirectPeerEndpoints()
                if !store.isDirectMode {
                    await store.refreshPushSettings()
                }
            }
            .sheet(isPresented: $pairAnother) {
                PairingView(store: store)
            }
            .sheet(item: $reconnectTarget) { device in
                DirectReconnectSheet(store: store, device: device)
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
            .sheet(isPresented: $showPermissionSettingsSheet) {
                PermissionSettingsSheetView(store: store)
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

    private var liveActivityStatusDotColor: Color {
        if !store.systemLiveActivitiesEnabled { return LeverTheme.approvalAmberDot }
        if store.liveActivityDiagnostics.lastError != nil { return LeverTheme.unreadRed }
        if store.liveActivityDiagnostics.startTokenSynced || store.liveActivityDiagnostics.activeTokenSyncedCount > 0 {
            return LeverTheme.runningEmerald
        }
        return LeverTheme.approvalAmberDot
    }

    private var liveActivityStatusText: String {
        if !store.systemLiveActivitiesEnabled { return "系统权限未开启" }
        let diag = store.liveActivityDiagnostics
        if let err = diag.lastError, !err.isEmpty {
            return "同步异常"
        }
        if diag.activeCount > 0 {
            return diag.activeTokenSyncedCount > 0 ? "已连接（\(pushChannelLabel)）" : "令牌同步中…"
        }
        if diag.startTokenSynced {
            return "已就绪（\(pushChannelLabel)）"
        }
        return "等待系统分配令牌"
    }

    private var liveActivityFooterText: String {
        if store.liveActivityMode == .off {
            return store.liveActivityMode.descriptionText
        }
        if !hasPushChannel {
            if store.isDirectMode {
                return "\(store.liveActivityMode.descriptionText)。当前直连主机未配置 APNs / Push Relay，锁屏后台无法实时更新，因此不会创建离线灵动岛；在电脑端数据目录配置 push.json 或连接 Hub 即可启用。"
            }
            return "\(store.liveActivityMode.descriptionText)。当前 Hub 尚未配置 APNs 推送服务，灵动岛暂不可用。"
        }
        if let err = store.liveActivityDiagnostics.lastError, !err.isEmpty {
            return "\(store.liveActivityMode.descriptionText)。最近同步提示：\(err)"
        }
        return "\(store.liveActivityMode.descriptionText)。已通过 \(pushChannelLabel) 独立接入 APNs 实时更新与任务完成两阶段提醒（无需开启下方弹窗通知也可工作）。"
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
        if let lanAddr = store.directPeerEndpoints[host.id]?.lanAddr, !lanAddr.isEmpty {
            return "\(host.platform) · \(presence) · \(lanAddr)"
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

private struct PermissionSettingsSheetView: View {
    @Environment(\.dismiss) private var dismiss
    let store: LeverStore

    @State private var selectedDeviceId: String = ""
    @State private var defaultMode: String = "auto"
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
                            Text("新对话与跟随全局的 Agent 默认权限")
                                .font(.system(size: 12.5, weight: .medium))
                                .foregroundStyle(LeverTheme.inkSecondary)
                            MonochromeSegmentedControl(
                                options: [
                                    ("auto", "Auto · 智能自动"),
                                    ("yolo", "YOLO · 完全访问"),
                                ],
                                selection: $defaultMode
                            )
                            .disabled(!canEdit)
                        }

                        Divider().overlay(LeverTheme.hairline)

                        VStack(alignment: .leading, spacing: 6) {
                            HStack(spacing: 6) {
                                Image(systemName: defaultMode == "yolo" ? "exclamationmark.shield" : "checkmark.shield")
                                    .font(.system(size: 13.5, weight: .medium))
                                    .foregroundStyle(defaultMode == "yolo" ? LeverTheme.unreadRed : LeverTheme.runningEmerald)
                                Text(defaultMode == "yolo" ? "完全访问模式（免审批）" : "智能自动模式（推荐）")
                                    .font(.system(size: 14, weight: .medium))
                                    .foregroundStyle(LeverTheme.inkPrimary)
                            }
                            Text(defaultMode == "yolo"
                                 ? "所有跟随全局的 Agent 将默认使用运行时的最高权限模式，跳过工具与命令确认。"
                                 : "工作区内常规编辑与操作自动通过，高风险或沙箱外操作先自动审查或请求确认。")
                                .font(.system(size: 12.5))
                                .foregroundStyle(LeverTheme.inkSecondary)
                                .fixedSize(horizontal: false, vertical: true)
                            Text(defaultMode == "yolo"
                                 ? "运行时映射：Codex 完全访问 · Claude 完全访问 · Pi 完全访问 · Antigravity 极速"
                                 : "运行时映射：Codex 代我审批 · Claude 自动 · Pi 自动接受编辑 · Antigravity 自动")
                                .font(.system(size: 12))
                                .foregroundStyle(LeverTheme.inkTertiary)
                                .fixedSize(horizontal: false, vertical: true)
                                .padding(.top, 2)
                        }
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

                    Text("仅影响「执行权限」设为「默认 / 跟随全局」的 Agent，已单独指定权限的 Agent 与现有会话不受影响。")
                        .font(.system(size: 12))
                        .foregroundStyle(LeverTheme.inkTertiary)
                        .padding(.horizontal, 4)

                    if let errorMessage, !errorMessage.isEmpty {
                        Text(errorMessage)
                            .font(.system(size: 13))
                            .foregroundStyle(LeverTheme.unreadRed)
                            .padding(.horizontal, 4)
                    }
                }
                .padding(.horizontal, 18)
                .padding(.top, 12)
                .padding(.bottom, 32)
            }
            .background(LeverTheme.canvas.ignoresSafeArea())
            .navigationTitle("默认权限模式")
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
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
    }

    @MainActor
    private func loadSettings(for devId: String) async {
        errorMessage = nil
        defaultMode = store.effectiveGlobalPermissionMode(for: devId)
        guard store.hasNativeOwner(devId) else { return }
        isLoading = true
        defer { isLoading = false }
        if let fetched = try? await store.fetchPermissionSettings(deviceId: devId) {
            defaultMode = fetched.effectiveDefaultMode
        }
    }

    @MainActor
    private func save() async {
        guard canEdit else { return }
        isSaving = true
        errorMessage = nil
        defer { isSaving = false }
        do {
            _ = try await store.savePermissionSettings(deviceId: selectedDeviceId, defaultMode: defaultMode)
            Haptics.medium()
            store.showBanner("默认权限模式已更新为 \(defaultMode == "yolo" ? "YOLO" : "Auto")")
            dismiss()
        } catch let LeverCoreError.http(code, _) where code == 404 {
            errorMessage = "请升级桌面端 Lever 以支持移动端修改全局默认权限"
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}

private struct DelegationSettingsSheetView: View {
    @Environment(\.dismiss) private var dismiss
    let store: LeverStore

    @State private var selectedDeviceId: String = ""
    @State private var defaultPolicy: String = "none"
    @State private var waitMode: String = "async"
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
                            Text("委派等待方式")
                                .font(.system(size: 12.5, weight: .medium))
                                .foregroundStyle(LeverTheme.inkSecondary)
                            MonochromeSegmentedControl(
                                options: [("async", "后台异步"), ("auto", "按需等待")],
                                selection: $waitMode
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
        waitMode = spec.effectiveWaitMode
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
            chatMode: chatMode,
            waitMode: waitMode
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

struct DirectReconnectSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Bindable var store: LeverStore
    let device: DeviceInfo

    @State private var addressText = ""
    @State private var isConnecting = false
    @State private var activeSavedAddress: String?
    @State private var errorMessage: String?
    @State private var showScanner = false
    @State private var confirmUnpair = false

    private var liveDevice: DeviceInfo {
        store.hostDevices.first { $0.id == device.id } ?? device
    }

    private var savedAddresses: [String] {
        store.directPeerEndpoints[device.id]?.savedAddresses ?? []
    }

    var body: some View {
        NavigationStack {
            List {
                Section {
                    HStack(spacing: 12) {
                        Image(systemName: liveDevice.platform == "darwin" ? "laptopcomputer" : "desktopcomputer")
                            .font(.system(size: 20))
                            .foregroundStyle(LeverTheme.inkPrimary)
                            .frame(width: 36, height: 36)
                            .background(LeverTheme.surfaceInset)
                            .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))

                        VStack(alignment: .leading, spacing: 3) {
                            Text(liveDevice.name)
                                .font(.system(size: 16, weight: .semibold))
                                .foregroundStyle(LeverTheme.inkPrimary)
                            HStack(spacing: 5) {
                                Circle()
                                    .fill(liveDevice.online ? LeverTheme.runningEmerald : LeverTheme.inkTertiary)
                                    .frame(width: 7, height: 7)
                                Text(liveDevice.online ? "当前在线" : "局域网未连接")
                                    .font(.system(size: 12.5))
                                    .foregroundStyle(liveDevice.online ? LeverTheme.runningEmerald : LeverTheme.inkSecondary)
                            }
                        }
                        Spacer()
                    }
                    .padding(.vertical, 2)
                } footer: {
                    Text("设备身份与配对凭证保持不变，换网后只需更新当前局域网地址即可恢复直连，无需重新配对。")
                }

                Section {
                    Button {
                        Haptics.light()
                        errorMessage = nil
                        showScanner = true
                    } label: {
                        HStack(spacing: 10) {
                            Image(systemName: "qrcode.viewfinder")
                                .font(.system(size: 16, weight: .semibold))
                            Text("扫描电脑端地址码")
                                .font(.system(size: 15, weight: .semibold))
                        }
                        .frame(maxWidth: .infinity)
                        .frame(height: 44)
                        .background(LeverTheme.inkPrimary)
                        .foregroundStyle(LeverTheme.surface)
                        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                    }
                    .buttonStyle(.plain)
                    .disabled(isConnecting)
                    .listRowInsets(EdgeInsets(top: 10, leading: 16, bottom: 10, trailing: 16))
                } footer: {
                    Text("在电脑端「设置 → 远程与设备」点击本机旁的「地址码」即可扫码。")
                }

                Section {
                    HStack(spacing: 8) {
                        TextField("输入电脑 IP（如 100.64.0.10）", text: $addressText)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .keyboardType(.URL)
                            .font(.system(size: 14, design: .monospaced))
                            .foregroundStyle(LeverTheme.inkPrimary)
                            .submitLabel(.go)
                            .onSubmit {
                                let trimmed = addressText.trimmingCharacters(in: .whitespacesAndNewlines)
                                if !trimmed.isEmpty {
                                    Task { await connect(using: trimmed) }
                                }
                            }

                        if addressText.isEmpty {
                            Button("粘贴") {
                                if let pasted = UIPasteboard.general.string {
                                    addressText = pasted.trimmingCharacters(in: .whitespacesAndNewlines)
                                    Haptics.light()
                                }
                            }
                            .font(.system(size: 13, weight: .medium))
                            .foregroundStyle(LeverTheme.inkSecondary)
                        } else {
                            Button {
                                addressText = ""
                            } label: {
                                Image(systemName: "xmark.circle.fill")
                                    .foregroundStyle(LeverTheme.inkTertiary)
                            }
                            .buttonStyle(.plain)
                        }
                    }

                    Button {
                        let trimmed = addressText.trimmingCharacters(in: .whitespacesAndNewlines)
                        Task { await connect(using: trimmed) }
                    } label: {
                        HStack(spacing: 8) {
                            Spacer()
                            if isConnecting && activeSavedAddress == nil {
                                ProgressView().controlSize(.small)
                            }
                            Text(isConnecting && activeSavedAddress == nil ? "正在校验并连接…" : "连接并更新地址")
                                .font(.system(size: 15, weight: .semibold))
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Spacer()
                        }
                    }
                    .disabled(isConnecting || addressText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)

                    if let err = errorMessage, !err.isEmpty {
                        Text(err)
                            .font(.system(size: 13))
                            .foregroundStyle(LeverTheme.unreadRed)
                    }
                } header: {
                    Text("手动输入局域网地址")
                } footer: {
                    Text("默认使用固定端口 4779，直接输入电脑 IP 即可；也可输入完整 IP:端口。连接前会校验设备 Ed25519 公钥，不会误连其他设备。")
                }

                if !savedAddresses.isEmpty {
                    Section {
                        ForEach(Array(savedAddresses.enumerated()), id: \.element) { index, addr in
                            Button {
                                Task { await connect(using: addr, savedAddress: addr) }
                            } label: {
                                HStack(spacing: 10) {
                                    Text(addr)
                                        .font(.system(size: 13.5, design: .monospaced))
                                        .foregroundStyle(LeverTheme.inkPrimary)
                                        .lineLimit(1)

                                    if index == 0 {
                                        Text("最近使用")
                                            .font(.system(size: 11, weight: .medium))
                                            .foregroundStyle(LeverTheme.inkSecondary)
                                            .padding(.horizontal, 6)
                                            .padding(.vertical, 2)
                                            .background(LeverTheme.surfaceInset)
                                            .clipShape(Capsule())
                                    }

                                    Spacer()

                                    if isConnecting && activeSavedAddress == addr {
                                        ProgressView().controlSize(.small)
                                    } else {
                                        Text("尝试")
                                            .font(.system(size: 12.5, weight: .medium))
                                            .foregroundStyle(LeverTheme.inkSecondary)
                                    }
                                }
                            }
                            .disabled(isConnecting)
                        }
                    } header: {
                        Text("已记住的局域网地址")
                    } footer: {
                        Text("回到常用局域网时会自动并发尝试这些地址，也可以点按任意一条立即重连。")
                    }
                }

                Section {
                    Button(role: .destructive) {
                        confirmUnpair = true
                    } label: {
                        Text("解除此设备直连")
                    }
                    .disabled(isConnecting)
                }
            }
            .listStyle(.insetGrouped)
            .scrollContentBackground(.hidden)
            .background(LeverTheme.canvas)
            .navigationTitle(liveDevice.online ? "连接地址" : "重新连接设备")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                        .foregroundStyle(LeverTheme.inkSecondary)
                }
            }
            .task {
                await store.refreshDirectPeerEndpoints()
            }
            .sheet(isPresented: $showScanner) {
                QRScannerSheet(
                    title: "扫描地址码",
                    hint: "对准电脑端「设置 → 远程与设备 → 地址码」",
                    unavailableHint: "请返回上一页直接输入电脑端显示的局域网 IP"
                ) { scanned in
                    showScanner = false
                    Task { await connect(using: scanned) }
                }
            }
            .alert("解除设备配对？", isPresented: $confirmUnpair) {
                Button("取消", role: .cancel) {}
                Button("解除配对", role: .destructive) {
                    Task {
                        await store.unpair(peer: device.id)
                        dismiss()
                    }
                }
            } message: {
                Text("将解除与「\(liveDevice.name)」的局域网直连配对。")
            }
        }
    }

    @MainActor
    private func connect(using input: String, savedAddress: String? = nil) async {
        let trimmed = input.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        isConnecting = true
        activeSavedAddress = savedAddress
        errorMessage = nil
        defer {
            isConnecting = false
            activeSavedAddress = nil
        }
        do {
            let result = try await store.reconnectDirectPeer(hostId: device.id, address: trimmed)
            store.showBanner("已重新连接「\(result.device.name)」(\(result.lanAddr))")
            dismiss()
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}
