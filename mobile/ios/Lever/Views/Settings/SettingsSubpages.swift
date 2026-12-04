import SwiftUI
import UIKit

// MARK: - 1. 通知与灵动岛

struct NotificationSettingsView: View {
    @Environment(\.dismiss) private var dismiss
    @Bindable var store: LeverStore
    var works: WorksStore? = nil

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

            // Push Notification Policy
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
            } header: {
                Text("推送通知")
            } footer: {
                Text("查看对话时会自动屏蔽同会话的前台横幅；未读角标与电脑端已读游标保持同步。")
            }

            // Local Task Deadline Reminders
            Section("本地提醒") {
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
            }
        }
        .listStyle(.insetGrouped)
        .scrollContentBackground(.hidden)
        .background(LeverTheme.canvas.ignoresSafeArea())
        .floatingTopBar {
            LiquidGlassNavHeader(title: "通知与灵动岛", onBack: { dismiss() }) {
                EmptyView()
            }
        }
        .background(InteractivePopEnabler())
        .toolbar(.hidden, for: .navigationBar)
        .task {
            await refreshDiagnostics()
        }
        .onReceive(NotificationCenter.default.publisher(for: UIApplication.willEnterForegroundNotification)) { _ in
            Task { await refreshDiagnostics() }
        }
    }

    @MainActor
    private func refreshDiagnostics() async {
        await store.refreshNotificationDiagnostics()
        if !store.isDirectMode {
            await store.refreshPushSettings()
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

    private func openSystemSettings() {
        if let url = URL(string: UIApplication.openSettingsURLString) {
            UIApplication.shared.open(url)
        }
    }
}

// MARK: - 2. 聊天与话题

struct ChatDisplaySettingsView: View {
    @Environment(\.dismiss) private var dismiss
    @Bindable var store: LeverStore
    @State private var showReorderSheet = false

    var body: some View {
        List {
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
                Text("聊天列表")
            } footer: {
                Text(store.agentSortPreference.descriptionText)
            }

            // Topic Sub-list & Home Display
            Section {
                VStack(alignment: .leading, spacing: 8) {
                    Text("话题子列表排序")
                        .font(.system(size: 15, weight: .medium))
                        .foregroundStyle(LeverTheme.inkPrimary)
                    Picker("话题子列表排序", selection: $store.topicSortPreference) {
                        ForEach(TopicSortPreference.allCases) { option in
                            Text(option.label).tag(option)
                        }
                    }
                    .pickerStyle(.segmented)
                    .labelsHidden()
                }
                .padding(.vertical, 2)

                Toggle("首页默认展开话题", isOn: $store.homeTopicsExpanded)
                    .tint(LeverTheme.switchTint)
            } header: {
                Text("话题与显示")
            } footer: {
                Text("\(store.topicSortPreference.descriptionText) 发送默认以话题模式为主，与桌面端保持一致。")
            }
        }
        .listStyle(.insetGrouped)
        .scrollContentBackground(.hidden)
        .background(LeverTheme.canvas.ignoresSafeArea())
        .floatingTopBar {
            LiquidGlassNavHeader(title: "聊天与话题", onBack: { dismiss() }) {
                EmptyView()
            }
        }
        .background(InteractivePopEnabler())
        .toolbar(.hidden, for: .navigationBar)
        .sheet(isPresented: $showReorderSheet) {
            AgentReorderSheetView(store: store)
        }
    }
}

// MARK: - 3. Agent 与协作

struct AgentCollaborationSettingsView: View {
    @Environment(\.dismiss) private var dismiss
    let store: LeverStore
    let onOpenArchivedAgents: () -> Void

    @State private var selectedDeviceId: String = ""
    @State private var defaultMode: String = "auto"
    @State private var defaultPolicy: String = "none"
    @State private var waitMode: String = "async"
    @State private var visibility: String = "silent"
    @State private var chatMode: String = "single"
    @State private var maxDepth: Int = 1
    @State private var maxConcurrent: Int = 5
    @State private var confirmedDelegation = DelegationSettingsSpec()

    @State private var isLoading = false
    @State private var isSavingPermission = false
    @State private var isSavingDelegation = false
    @State private var permissionError: String?
    @State private var delegationError: String?
    @State private var permissionSaveSeq = 0
    @State private var delegationSaveSeq = 0
    @State private var loadSeq = 0
    @State private var pendingDelegationDebounce: Task<Void, Never>?
    @State private var pendingDelegationPayload: (deviceId: String, spec: DelegationSettingsSpec)?

    private var canEdit: Bool {
        !selectedDeviceId.isEmpty && store.canManageAgents(on: selectedDeviceId)
    }

    private var currentDelegationSpec: DelegationSettingsSpec {
        DelegationSettingsSpec(
            defaultPolicy: defaultPolicy,
            maxDepth: maxDepth,
            maxConcurrent: maxConcurrent,
            visibility: visibility,
            chatMode: chatMode,
            waitMode: waitMode
        )
    }

    private var defaultModeBinding: Binding<String> {
        Binding(
            get: { defaultMode },
            set: { next in
                guard next != defaultMode, canEdit else { return }
                Haptics.light()
                let previous = defaultMode
                defaultMode = next
                savePermissionMode(next, rollbackTo: previous)
            }
        )
    }

    private func delegationFieldBinding<Value: Equatable>(
        get: @escaping () -> Value,
        set: @escaping (Value) -> Void,
        debounced: Bool = false
    ) -> Binding<Value> {
        Binding(
            get: get,
            set: { next in
                guard next != get(), canEdit else { return }
                Haptics.light()
                set(next)
                scheduleDelegationSave(debounced: debounced)
            }
        )
    }

    var body: some View {
        Group {
            if store.hostDevices.isEmpty {
                VStack(spacing: 8) {
                    Image(systemName: "cpu")
                        .font(.system(size: 26))
                        .foregroundStyle(LeverTheme.inkTertiary)
                    Text("暂无已连接设备")
                        .font(.system(size: 14))
                        .foregroundStyle(LeverTheme.inkSecondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                List {
                    if store.hostDevices.count > 1 {
                        Section {
                            ScrollView(.horizontal, showsIndicators: false) {
                                HStack(spacing: 8) {
                                    ForEach(store.hostDevices) { host in
                                        let active = host.id == selectedDeviceId
                                        Button {
                                            guard host.id != selectedDeviceId else { return }
                                            Haptics.light()
                                            flushPendingDelegationSave()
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
                                .padding(.vertical, 2)
                            }
                            .listRowInsets(EdgeInsets(top: 4, leading: 0, bottom: 4, trailing: 0))
                            .listRowBackground(Color.clear)
                        }
                    }

                    if let reason = store.agentManageReadOnlyReason(for: selectedDeviceId) {
                        Section {
                            HStack(spacing: 8) {
                                Image(systemName: "lock.fill")
                                    .font(.system(size: 12))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                                Text(reason)
                                    .font(.system(size: 12.5))
                                    .foregroundStyle(LeverTheme.inkSecondary)
                            }
                            .padding(.vertical, 2)
                        }
                    }

                    // Global Default Permission Mode
                    Section {
                        VStack(alignment: .leading, spacing: 8) {
                            Text("新对话与跟随全局的 Agent 默认权限")
                                .font(.system(size: 13, weight: .medium))
                                .foregroundStyle(LeverTheme.inkSecondary)
                            Picker("默认权限模式", selection: defaultModeBinding) {
                                Text("Auto · 智能自动").tag("auto")
                                Text("YOLO · 完全访问").tag("yolo")
                            }
                            .pickerStyle(.segmented)
                            .labelsHidden()
                            .disabled(!canEdit || isLoading)
                        }
                        .padding(.vertical, 2)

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
                        .padding(.vertical, 2)

                        if let permissionError, !permissionError.isEmpty {
                            Text(permissionError)
                                .font(.system(size: 13))
                                .foregroundStyle(LeverTheme.unreadRed)
                        }
                    } header: {
                        Text("默认权限模式")
                    } footer: {
                        Text("仅影响「执行权限」设为「默认 / 跟随全局」的 Agent，已单独指定权限的 Agent 与现有会话不受影响。")
                    }
                    .opacity(isLoading ? 0.65 : 1)

                    // Global Delegation Collaboration Policy
                    Section {
                        VStack(alignment: .leading, spacing: 8) {
                            Text("默认委派范围")
                                .font(.system(size: 13, weight: .medium))
                                .foregroundStyle(LeverTheme.inkSecondary)
                            Picker(
                                "默认委派范围",
                                selection: delegationFieldBinding(
                                    get: { defaultPolicy },
                                    set: { defaultPolicy = $0 }
                                )
                            ) {
                                Text("默认关闭").tag("none")
                                Text("允许全部协作").tag("all")
                            }
                            .pickerStyle(.segmented)
                            .labelsHidden()
                            .disabled(!canEdit || isLoading)
                        }
                        .padding(.vertical, 2)

                        VStack(alignment: .leading, spacing: 8) {
                            Text("委派等待方式")
                                .font(.system(size: 13, weight: .medium))
                                .foregroundStyle(LeverTheme.inkSecondary)
                            Picker(
                                "委派等待方式",
                                selection: delegationFieldBinding(
                                    get: { waitMode },
                                    set: { waitMode = $0 }
                                )
                            ) {
                                Text("后台异步").tag("async")
                                Text("按需等待").tag("auto")
                            }
                            .pickerStyle(.segmented)
                            .labelsHidden()
                            .disabled(!canEdit || isLoading)
                        }
                        .padding(.vertical, 2)

                        VStack(alignment: .leading, spacing: 8) {
                            Text("后台委派可见性")
                                .font(.system(size: 13, weight: .medium))
                                .foregroundStyle(LeverTheme.inkSecondary)
                            Picker(
                                "后台委派可见性",
                                selection: delegationFieldBinding(
                                    get: { visibility },
                                    set: { visibility = $0 }
                                )
                            ) {
                                Text("默认静默").tag("silent")
                                Text("运行时显示").tag("running")
                                Text("始终显示").tag("always")
                            }
                            .pickerStyle(.segmented)
                            .labelsHidden()
                            .disabled(!canEdit || isLoading)
                        }
                        .padding(.vertical, 2)

                        VStack(alignment: .leading, spacing: 8) {
                            Text("接收委派会话归组")
                                .font(.system(size: 13, weight: .medium))
                                .foregroundStyle(LeverTheme.inkSecondary)
                            Picker(
                                "接收委派会话归组",
                                selection: delegationFieldBinding(
                                    get: { chatMode },
                                    set: { chatMode = $0 }
                                )
                            ) {
                                Text("合并对话").tag("single")
                                Text("按发起方").tag("bySender")
                                Text("每次新对话").tag("newChat")
                            }
                            .pickerStyle(.segmented)
                            .labelsHidden()
                            .disabled(!canEdit || isLoading)
                        }
                        .padding(.vertical, 2)

                        HStack {
                            Text("默认最大委派深度")
                                .font(.system(size: 14.5))
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Spacer()
                            Picker(
                                "默认最大委派深度",
                                selection: delegationFieldBinding(
                                    get: { maxDepth },
                                    set: { maxDepth = $0 }
                                )
                            ) {
                                Text("1").tag(1)
                                Text("2").tag(2)
                                Text("3").tag(3)
                            }
                            .pickerStyle(.segmented)
                            .labelsHidden()
                            .frame(width: 132)
                            .disabled(!canEdit || isLoading)
                        }

                        Stepper(
                            value: delegationFieldBinding(
                                get: { maxConcurrent },
                                set: { maxConcurrent = $0 },
                                debounced: true
                            ),
                            in: 1...20
                        ) {
                            HStack {
                                Text("并发协作上限")
                                    .font(.system(size: 14.5))
                                    .foregroundStyle(LeverTheme.inkPrimary)
                                Spacer()
                                Text("\(maxConcurrent)")
                                    .font(.system(size: 14, weight: .medium, design: .monospaced))
                                    .foregroundStyle(LeverTheme.inkSecondary)
                            }
                        }
                        .disabled(!canEdit || isLoading)

                        if let delegationError, !delegationError.isEmpty {
                            Text(delegationError)
                                .font(.system(size: 13))
                                .foregroundStyle(LeverTheme.unreadRed)
                        }
                    } header: {
                        Text("委派协作策略")
                    } footer: {
                        Text("修改后将自动保存并同步到当前所选设备。")
                    }
                    .opacity(isLoading ? 0.65 : 1)

                    // Archived Agents
                    Section("Agent 管理") {
                        SettingsNavigationRow(
                            icon: "archivebox",
                            title: "已归档 Agent",
                            summary: store.adminManageableDevices.isEmpty ? "需管理权限" : nil,
                            disabled: store.adminManageableDevices.isEmpty
                        ) {
                            onOpenArchivedAgents()
                        }
                    }
                }
                .listStyle(.insetGrouped)
                .scrollContentBackground(.hidden)
            }
        }
        .background(LeverTheme.canvas.ignoresSafeArea())
        .floatingTopBar {
            LiquidGlassNavHeader(
                title: "Agent 与协作",
                subtitle: store.hostDevices.count == 1 ? store.hostDevices.first?.name : nil,
                onBack: { dismiss() }
            ) {
                if isSavingPermission || isSavingDelegation {
                    ProgressView()
                        .controlSize(.small)
                        .padding(.trailing, 4)
                }
            }
        }
        .background(InteractivePopEnabler())
        .toolbar(.hidden, for: .navigationBar)
        .task {
            if selectedDeviceId.isEmpty,
               let first = store.adminManageableDevices.first?.id ?? store.hostDevices.first?.id {
                selectedDeviceId = first
                await loadSettings(for: first)
            }
        }
        .onChange(of: store.hostDevices.map(\.id)) { _, ids in
            guard !ids.contains(selectedDeviceId) else { return }
            flushPendingDelegationSave()
            if let next = store.adminManageableDevices.first?.id ?? store.hostDevices.first?.id {
                selectedDeviceId = next
                Task { await loadSettings(for: next) }
            } else {
                selectedDeviceId = ""
            }
        }
        .onDisappear {
            flushPendingDelegationSave()
        }
    }

    @MainActor
    private func loadSettings(for devId: String) async {
        loadSeq += 1
        let seq = loadSeq
        permissionError = nil
        delegationError = nil

        defaultMode = store.effectiveGlobalPermissionMode(for: devId)
        if let cached = store.delegationSettingsByDevice[devId] {
            applyDelegationSpec(cached)
        } else {
            applyDelegationSpec(DelegationSettingsSpec())
        }

        guard store.hasNativeOwner(devId) else {
            isLoading = false
            return
        }
        isLoading = true
        defer {
            if seq == loadSeq {
                isLoading = false
            }
        }

        async let fetchedPermission = try? store.fetchPermissionSettings(deviceId: devId)
        async let fetchedDelegation = try? store.fetchDelegationSettings(deviceId: devId)
        let (perm, deleg) = await (fetchedPermission, fetchedDelegation)

        guard seq == loadSeq, selectedDeviceId == devId else { return }
        if let perm {
            defaultMode = perm.effectiveDefaultMode
        }
        if let deleg {
            applyDelegationSpec(deleg)
        }
    }

    private func applyDelegationSpec(_ spec: DelegationSettingsSpec) {
        defaultPolicy = spec.defaultPolicy == "all" ? "all" : "none"
        waitMode = spec.effectiveWaitMode
        visibility = spec.effectiveVisibility
        chatMode = spec.effectiveChatMode
        maxDepth = spec.effectiveMaxDepth
        maxConcurrent = spec.effectiveMaxConcurrent
        confirmedDelegation = currentDelegationSpec
    }

    @MainActor
    private func savePermissionMode(_ mode: String, rollbackTo previous: String) {
        let targetDeviceId = selectedDeviceId
        permissionSaveSeq += 1
        let seq = permissionSaveSeq
        permissionError = nil
        isSavingPermission = true

        Task {
            do {
                let saved = try await store.savePermissionSettings(deviceId: targetDeviceId, defaultMode: mode)
                guard seq == permissionSaveSeq else { return }
                isSavingPermission = false
                if selectedDeviceId == targetDeviceId {
                    defaultMode = saved.effectiveDefaultMode
                }
            } catch let LeverCoreError.http(code, _) where code == 404 {
                guard seq == permissionSaveSeq else { return }
                isSavingPermission = false
                if selectedDeviceId == targetDeviceId {
                    defaultMode = previous
                    permissionError = "请升级桌面端 Lever 以支持移动端修改全局默认权限"
                }
            } catch {
                guard seq == permissionSaveSeq else { return }
                isSavingPermission = false
                if selectedDeviceId == targetDeviceId {
                    defaultMode = previous
                    permissionError = error.localizedDescription
                }
            }
        }
    }

    @MainActor
    private func scheduleDelegationSave(debounced: Bool) {
        let targetDeviceId = selectedDeviceId
        let spec = currentDelegationSpec
        pendingDelegationDebounce?.cancel()
        pendingDelegationDebounce = nil

        if debounced {
            pendingDelegationPayload = (targetDeviceId, spec)
            pendingDelegationDebounce = Task {
                try? await Task.sleep(for: .milliseconds(280))
                guard !Task.isCancelled else { return }
                pendingDelegationPayload = nil
                pendingDelegationDebounce = nil
                persistDelegation(deviceId: targetDeviceId, spec: spec)
            }
        } else {
            pendingDelegationPayload = nil
            persistDelegation(deviceId: targetDeviceId, spec: spec)
        }
    }

    @MainActor
    private func flushPendingDelegationSave() {
        pendingDelegationDebounce?.cancel()
        pendingDelegationDebounce = nil
        guard let pending = pendingDelegationPayload else { return }
        pendingDelegationPayload = nil
        persistDelegation(deviceId: pending.deviceId, spec: pending.spec)
    }

    @MainActor
    private func persistDelegation(deviceId: String, spec: DelegationSettingsSpec) {
        delegationSaveSeq += 1
        let seq = delegationSaveSeq
        delegationError = nil
        isSavingDelegation = true
        let fallback = confirmedDelegation

        Task {
            do {
                let saved = try await store.saveDelegationSettings(deviceId: deviceId, settings: spec)
                guard seq == delegationSaveSeq else { return }
                isSavingDelegation = false
                if selectedDeviceId == deviceId {
                    applyDelegationSpec(saved)
                }
            } catch {
                guard seq == delegationSaveSeq else { return }
                isSavingDelegation = false
                if selectedDeviceId == deviceId {
                    applyDelegationSpec(fallback)
                    delegationError = error.localizedDescription
                }
            }
        }
    }
}
