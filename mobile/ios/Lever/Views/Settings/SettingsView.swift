import SwiftUI
import UIKit

enum SettingsDestination: Hashable {
    case usage
    case notifications
    case chatDisplay
    case agentCollaboration
    case archivedAgents
}

struct SettingsView: View {
    @Bindable var store: LeverStore
    var works: WorksStore? = nil
    var isActive = true
    var onOpenSettings: (SettingsDestination) -> Void = { _ in }
    var onStartOnboarding: () -> Void = {}
    @Environment(\.scenePhase) private var scenePhase

    @State private var confirmUnpair = false
    @State private var pairAnother = false
    @State private var reconnectTarget: DeviceInfo?
    @State private var unpairTarget: String?
    @State private var showMobileGuide = false

    private var isPushOn: Bool {
        store.pushSettings.enabled || store.coreStatus.pushEnabled == true
    }

    private var hasNotificationPermissionIssue: Bool {
        store.systemNotificationStatus == .denied ||
            (store.liveActivityMode != .off && !store.systemLiveActivitiesEnabled)
    }

    private var hasNotificationSyncError: Bool {
        (store.pushErrorMessage?.isEmpty == false) ||
            (store.liveActivityMode != .off && store.liveActivityDiagnostics.lastError?.isEmpty == false)
    }

    private var notificationSummaryText: String {
        if hasNotificationPermissionIssue {
            return "需开启权限"
        }
        if hasNotificationSyncError {
            return "同步异常"
        }
        let liveShort: String? = {
            switch store.liveActivityMode {
            case .always: return "常驻"
            case .attention: return "待处理"
            case .off: return nil
            }
        }()
        if let liveShort {
            return isPushOn ? "\(liveShort) · 推送已开" : "灵动岛\(liveShort)"
        }
        return isPushOn ? "仅推送通知" : "已关闭"
    }

    private var notificationSummaryColor: Color {
        if hasNotificationPermissionIssue {
            return LeverTheme.approvalAmber
        }
        if hasNotificationSyncError {
            return LeverTheme.unreadRed
        }
        return LeverTheme.inkSecondary
    }

    private var primaryAgentConfigDeviceId: String? {
        store.adminManageableDevices.first?.id ?? store.hostDevices.first?.id
    }

    private var isPrimaryPermissionYolo: Bool {
        guard let devId = primaryAgentConfigDeviceId else { return false }
        return store.effectiveGlobalPermissionMode(for: devId) == "yolo"
    }

    private var agentCollaborationSummaryText: String {
        guard let devId = primaryAgentConfigDeviceId else {
            return "未连接设备"
        }
        let modeLabel = store.effectiveGlobalPermissionMode(for: devId) == "yolo" ? "YOLO" : "Auto"
        let vis = store.delegationSettingsByDevice[devId]?.effectiveVisibility ?? "silent"
        let visLabel = vis == "always" ? "始终可见" : (vis == "running" ? "运行时可见" : "默认静默")
        return "\(modeLabel) · \(visLabel)"
    }

    var body: some View {
        List {
            // Connected Computers & Channel Actions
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

                Button {
                    Haptics.light()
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
                    Haptics.light()
                    pairAnother = true
                } label: {
                    Label("配对另一台设备", systemImage: "qrcode.viewfinder")
                        .foregroundStyle(LeverTheme.inkPrimary)
                }
            }

            // Compact Paired-Device Usage & Subscription Limits Overview
            Section("用量") {
                SettingsUsagePreviewRow(store: store) {
                    onOpenSettings(.usage)
                }
            }

            // Grouped Settings Subpages (3 focused groups)
            Section("偏好与策略") {
                Button {
                    showMobileGuide = true
                } label: {
                    Label("新手引导", systemImage: "sparkles")
                        .foregroundStyle(LeverTheme.inkPrimary)
                }
                SettingsNavigationRow(
                    icon: "bell.badge",
                    title: "通知与灵动岛",
                    summary: notificationSummaryText,
                    summaryColor: notificationSummaryColor,
                    warningDotColor: hasNotificationPermissionIssue
                        ? LeverTheme.approvalAmber
                        : (hasNotificationSyncError ? LeverTheme.unreadRed : nil)
                ) {
                    onOpenSettings(.notifications)
                }

                SettingsNavigationRow(
                    icon: "bubble.left.and.bubble.right",
                    title: "聊天与话题",
                    summary: store.agentSortPreference.label
                ) {
                    onOpenSettings(.chatDisplay)
                }

                SettingsNavigationRow(
                    icon: "cpu",
                    title: "Agent 与协作",
                    summary: agentCollaborationSummaryText,
                    summaryColor: isPrimaryPermissionYolo ? LeverTheme.unreadRed : LeverTheme.inkSecondary,
                    disabled: store.hostDevices.isEmpty
                ) {
                    onOpenSettings(.agentCollaboration)
                }
            }

            // Appearance directly on Level 1 for 1-tap switching
            Section("外观") {
                Picker("外观模式", selection: $store.themePreference) {
                    ForEach(AppThemePreference.allCases) { pref in
                        Text(pref.label).tag(pref)
                    }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .onChange(of: store.themePreference) { _, _ in
                    Haptics.light()
                }
            }

            // Disconnect / Unpair
            Section {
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
        .task(id: isActive) {
            guard isActive else { return }
            await refreshDiagnostics()
            while !Task.isCancelled {
                do {
                    try await Task.sleep(for: .seconds(120))
                } catch {
                    break
                }
                guard !Task.isCancelled else { break }
                if scenePhase == .active {
                    await store.loadAllUsageOverviews(force: true)
                }
            }
        }
        .onReceive(NotificationCenter.default.publisher(for: UIApplication.willEnterForegroundNotification)) { _ in
            if isActive { Task { await refreshDiagnostics() } }
        }
        .onChange(of: store.hostDevices.map { "\($0.id):\($0.online)" }) { _, _ in
            if isActive { Task { await store.loadAllUsageOverviews(force: true) } }
        }
        .sheet(isPresented: $pairAnother) {
            PairingView(store: store)
        }
        .sheet(isPresented: $showMobileGuide) {
            MobileGettingStartedView(store: store, onStart: onStartOnboarding)
        }
        .sheet(item: $reconnectTarget) { device in
            DirectReconnectSheet(store: store, device: device)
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

    @MainActor
    private func refreshDiagnostics() async {
        async let usageTask: Void = store.loadAllUsageOverviews(force: true)
        await store.refreshNotificationDiagnostics()
        await store.refreshDirectPeerEndpoints()
        if !store.isDirectMode {
            await store.refreshPushSettings()
        }
        await usageTask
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

struct SettingsNavigationRow: View {
    let icon: String
    let title: String
    var summary: String? = nil
    var summaryColor: Color = LeverTheme.inkSecondary
    var warningDotColor: Color? = nil
    var disabled: Bool = false
    let action: () -> Void

    var body: some View {
        Button {
            Haptics.light()
            action()
        } label: {
            HStack(spacing: 11) {
                Image(systemName: icon)
                    .font(.system(size: 13.5, weight: .medium))
                    .foregroundStyle(disabled ? LeverTheme.inkTertiary : LeverTheme.inkPrimary)
                    .frame(width: 28, height: 28)
                    .background(
                        RoundedRectangle(cornerRadius: 7, style: .continuous)
                            .fill(LeverTheme.surfaceInset)
                    )

                Text(title)
                    .font(.system(size: 15, weight: .medium))
                    .foregroundStyle(disabled ? LeverTheme.inkTertiary : LeverTheme.inkPrimary)

                Spacer(minLength: 8)

                if let warningDotColor {
                    Circle()
                        .fill(warningDotColor)
                        .frame(width: 7, height: 7)
                }

                if let summary, !summary.isEmpty {
                    Text(summary)
                        .font(.system(size: 13.5))
                        .foregroundStyle(disabled ? LeverTheme.inkTertiary : summaryColor)
                        .lineLimit(1)
                }

                Image(systemName: "chevron.right")
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkTertiary)
            }
            .padding(.vertical, 1)
            .contentShape(Rectangle())
        }
        .disabled(disabled)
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
                        TextField("输入电脑 IP（如 192.0.2.10）", text: $addressText)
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
