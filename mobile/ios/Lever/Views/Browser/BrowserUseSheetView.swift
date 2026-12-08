import SwiftUI
import UIKit

/// Native iOS Shared Host Browser live view & human-takeover sheet.
/// Streams live JPEG frames over LeverCore's authenticated loopback WebSocket proxy
/// and supports tap-to-click, drag-to-scroll, viewport preset toggle, and IME text input.
struct BrowserUseSheetView: View {
    let device: DeviceInfo

    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase
    @State private var client = RemoteBrowserClient()
    @State private var urlDraft: String = ""
    @State private var isEditingURL: Bool = false
    @State private var inputText: String = ""
    @State private var showKeyboardBar: Bool = false
    @State private var reconnectToken: Int = 0

    // Touch gesture state for tap vs drag-scroll disambiguation.
    @State private var dragLastPoint: CGPoint?
    @State private var didScrollInGesture: Bool = false
    @State private var lastTapTime: Date = .distantPast
    @State private var lastTapViewport: CGPoint = .zero

    private struct StreamKey: Hashable {
        let tabId: String
        let running: Bool
        let enabled: Bool
        let background: Bool
        let attempt: Int
    }

    private var streamKey: StreamKey {
        StreamKey(
            tabId: client.activeTabId,
            running: client.status?.running == true,
            enabled: client.status?.enabled == true,
            background: scenePhase == .background,
            attempt: reconnectToken
        )
    }

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                if let unavailable = NodeAction.browser.unavailable(on: device) {
                    statusEmptyView(
                        icon: "globe.badge.chevron.backward",
                        title: "当前不可用",
                        detail: unavailable,
                        actionLabel: nil,
                        action: nil
                    )
                } else if client.isLoadingStatus && client.status == nil {
                    VStack(spacing: 10) {
                        ProgressView().tint(LeverTheme.inkSecondary)
                        Text("正在连接共享浏览器…")
                            .font(.system(size: 13))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                } else if let err = client.statusError, client.status == nil {
                    statusEmptyView(
                        icon: "exclamationmark.circle",
                        title: "无法获取状态",
                        detail: err,
                        actionLabel: "重试",
                        action: { Task { await client.refreshStatus(device: device.id) } }
                    )
                } else if let status = client.status, !status.available {
                    statusEmptyView(
                        icon: "globe",
                        title: "宿主未检测到 Chrome",
                        detail: "请先在「\(device.name)」安装 Google Chrome 或 Chromium 后再启用共享浏览器。",
                        actionLabel: "重新检测",
                        action: { Task { await client.refreshStatus(device: device.id) } }
                    )
                } else if let status = client.status, !status.enabled {
                    statusEmptyView(
                        icon: "globe",
                        title: "内置共享浏览器未开启",
                        detail: "请先在「\(device.name)」的「设置 → 浏览器与桌面」中开启内置共享浏览器。",
                        actionLabel: "重新检测",
                        action: { Task { await client.refreshStatus(device: device.id) } }
                    )
                } else if let status = client.status, !status.running {
                    statusEmptyView(
                        icon: "play.circle",
                        title: "共享浏览器待命中",
                        detail: "现在启动即可提前登录网站，或等待 Agent 首次调用时自动拉起。",
                        actionLabel: client.isBusy ? "正在启动…" : "启动浏览器",
                        action: { Task { await client.startBrowser(device: device.id) } }
                    )
                } else {
                    liveBrowserBody
                }
            }
            .background(LeverTheme.canvas)
            .navigationTitle("共享浏览器 · \(device.name)")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                        .foregroundStyle(LeverTheme.inkPrimary)
                }
                ToolbarItem(placement: .primaryAction) {
                    if client.status?.running == true {
                        Button {
                            Haptics.light()
                            let nextHuman = !client.isHumanControlled
                            if !nextHuman {
                                showKeyboardBar = false
                            }
                            Task { await client.setOwner(device: device.id, human: nextHuman) }
                        } label: {
                            HStack(spacing: 4) {
                                Image(systemName: client.isHumanControlled ? "cpu" : "hand.tap")
                                    .font(.system(size: 12, weight: .semibold))
                                Text(client.isHumanControlled ? "交还 Agent" : "接管操作")
                                    .font(.system(size: 12.5, weight: .semibold))
                            }
                            .padding(.horizontal, 10)
                            .padding(.vertical, 5)
                            .foregroundStyle(client.isHumanControlled ? LeverTheme.canvas : LeverTheme.inkPrimary)
                            .background(
                                client.isHumanControlled ? LeverTheme.inkPrimary : LeverTheme.surfaceInset,
                                in: Capsule()
                            )
                        }
                        .disabled(client.isBusy)
                    } else {
                        Button {
                            Task { await client.refreshStatus(device: device.id) }
                        } label: {
                            Image(systemName: "arrow.clockwise")
                                .font(.system(size: 14, weight: .medium))
                                .foregroundStyle(LeverTheme.inkPrimary)
                        }
                        .disabled(client.isLoadingStatus || client.isBusy)
                    }
                }
            }
        }
        .task {
            await client.refreshStatus(device: device.id)
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(4))
                guard !Task.isCancelled, scenePhase != .background else { continue }
                await client.refreshStatus(device: device.id, silent: true)
            }
        }
        .task(id: streamKey) {
            guard !streamKey.background, streamKey.enabled, streamKey.running, !streamKey.tabId.isEmpty else {
                return
            }
            await client.connectStream(device: device.id, tabId: streamKey.tabId)
        }
        .onChange(of: client.currentURL) { _, next in
            if !isEditingURL {
                urlDraft = next
            }
        }
    }

    @ViewBuilder
    private var liveBrowserBody: some View {
        VStack(spacing: 0) {
            // Navigation + URL + Viewport Bar
            HStack(spacing: 6) {
                toolbarIcon("chevron.left", disabled: !client.isConnected || !client.isHumanControlled) {
                    client.sendBack()
                }
                toolbarIcon("chevron.right", disabled: !client.isConnected || !client.isHumanControlled) {
                    client.sendForward()
                }
                toolbarIcon("arrow.clockwise", disabled: false) {
                    if client.isConnected {
                        client.sendReload()
                    } else {
                        reconnectToken += 1
                    }
                }

                TextField(
                    client.isHumanControlled ? "输入网址并回车" : "只读旁观（点右上角接管）",
                    text: $urlDraft,
                    onEditingChanged: { editing in
                        isEditingURL = editing
                        if !editing {
                            urlDraft = client.currentURL
                        }
                    },
                    onCommit: {
                        isEditingURL = false
                        if client.isHumanControlled {
                            client.sendNavigate(urlDraft)
                        }
                    }
                )
                .font(.system(size: 12.5, design: .monospaced))
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .keyboardType(.URL)
                .submitLabel(.go)
                .disabled(!client.isHumanControlled)
                .padding(.horizontal, 8)
                .padding(.vertical, 6)
                .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 8, style: .continuous))

                toolbarIcon(
                    client.isMobileViewport ? "iphone" : "desktopcomputer",
                    active: client.isMobileViewport,
                    disabled: !client.isConnected || !client.isHumanControlled
                ) {
                    Haptics.light()
                    client.sendResize(mobile: !client.isMobileViewport)
                }

                if client.isHumanControlled {
                    toolbarIcon(
                        "keyboard",
                        active: showKeyboardBar,
                        disabled: !client.isConnected
                    ) {
                        Haptics.light()
                        showKeyboardBar.toggle()
                    }
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 7)
            .background(LeverTheme.surface)

            Divider().overlay(LeverTheme.hairline)

            // Tab Strip
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    ForEach(client.tabs) { tab in
                        let active = tab.id == client.activeTabId
                        HStack(spacing: 5) {
                            if tab.owner == "human" {
                                Circle()
                                    .fill(Color.orange)
                                    .frame(width: 6, height: 6)
                            }
                            Text(tabDisplayTitle(tab))
                                .font(.system(size: 12, weight: active ? .semibold : .regular))
                                .foregroundStyle(active ? LeverTheme.inkPrimary : LeverTheme.inkSecondary)
                                .lineLimit(1)
                                .frame(maxWidth: 150)

                            Button {
                                Haptics.light()
                                Task { await client.closeTab(device: device.id, id: tab.id) }
                            } label: {
                                Image(systemName: "xmark")
                                    .font(.system(size: 9.5, weight: .semibold))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                            }
                            .buttonStyle(.plain)
                        }
                        .padding(.horizontal, 9)
                        .padding(.vertical, 5)
                        .background(
                            active ? LeverTheme.canvas : Color.clear,
                            in: RoundedRectangle(cornerRadius: 7, style: .continuous)
                        )
                        .overlay(
                            RoundedRectangle(cornerRadius: 7, style: .continuous)
                                .strokeBorder(active ? LeverTheme.hairline : Color.clear, lineWidth: 0.5)
                        )
                        .contentShape(Rectangle())
                        .onTapGesture {
                            Haptics.light()
                            client.selectedTabId = tab.id
                            urlDraft = tab.url
                        }
                    }

                    Button {
                        Haptics.light()
                        Task { await client.createTab(device: device.id) }
                    } label: {
                        Image(systemName: "plus")
                            .font(.system(size: 12, weight: .medium))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .frame(width: 26, height: 26)
                    }
                    .buttonStyle(.plain)
                    .disabled(client.isBusy)
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 5)
            }
            .background(LeverTheme.surfaceInset)

            // Status Banner
            HStack(spacing: 8) {
                HStack(spacing: 5) {
                    Circle()
                        .fill(client.isHumanControlled ? Color.orange : Color.green)
                        .frame(width: 6, height: 6)
                    Text(client.isHumanControlled ? "人工接管中" : "Agent 控制中")
                        .font(.system(size: 11, weight: .medium))
                        .foregroundStyle(LeverTheme.inkPrimary)
                }
                Text(
                    client.streamError
                        ?? (client.isHumanControlled
                            ? "点击操作页面，拖动滚动；点键盘图标输入文字或验证码。"
                            : "当前为只读旁观；如需登录或过验证码，请点右上角「接管操作」。")
                )
                .font(.system(size: 11))
                .foregroundStyle(client.streamError != nil ? Color.red : LeverTheme.inkSecondary)
                .lineLimit(1)
                Spacer(minLength: 4)
                if client.streamError != nil {
                    Button {
                        client.streamError = nil
                    } label: {
                        Image(systemName: "xmark")
                            .font(.system(size: 10, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 5)
            .background(LeverTheme.surface)

            Divider().overlay(LeverTheme.hairline)

            // Live Interactive Stage
            GeometryReader { geo in
                let vpW = CGFloat(max(1, client.viewportWidth))
                let vpH = CGFloat(max(1, client.viewportHeight))
                let fitScale = min(
                    max(1, geo.size.width - 12) / vpW,
                    max(1, geo.size.height - 12) / vpH
                )
                let renderW = vpW * fitScale
                let renderH = vpH * fitScale

                ZStack {
                    Color.black.opacity(0.92)

                    if let frame = client.currentFrame {
                        Image(uiImage: frame)
                            .resizable()
                            .interpolation(.high)
                            .frame(width: renderW, height: renderH)
                            .clipShape(RoundedRectangle(cornerRadius: 6, style: .continuous))
                            .gesture(
                                DragGesture(minimumDistance: 0, coordinateSpace: .local)
                                    .onChanged { value in
                                        guard client.isHumanControlled, client.isConnected else { return }
                                        let dist = hypot(value.translation.width, value.translation.height)
                                        if dist >= 10 {
                                            didScrollInGesture = true
                                        }
                                        if didScrollInGesture {
                                            let prev = dragLastPoint ?? value.startLocation
                                            let dx = (prev.x - value.location.x) / fitScale * 1.4
                                            let dy = (prev.y - value.location.y) / fitScale * 1.4
                                            if abs(dx) >= 1 || abs(dy) >= 1 {
                                                let vx = Int((value.location.x / fitScale).clamped(to: 0...vpW))
                                                let vy = Int((value.location.y / fitScale).clamped(to: 0...vpH))
                                                client.sendWheel(x: vx, y: vy, deltaX: Int(dx), deltaY: Int(dy))
                                            }
                                        }
                                        dragLastPoint = value.location
                                    }
                                    .onEnded { value in
                                        defer {
                                            dragLastPoint = nil
                                            didScrollInGesture = false
                                        }
                                        guard client.isHumanControlled, client.isConnected else { return }
                                        if didScrollInGesture {
                                            return
                                        }
                                        let vx = Int((value.location.x / fitScale).clamped(to: 0...vpW))
                                        let vy = Int((value.location.y / fitScale).clamped(to: 0...vpH))
                                        let now = Date()
                                        let isDouble = now.timeIntervalSince(lastTapTime) < 0.32
                                            && hypot(CGFloat(vx) - lastTapViewport.x, CGFloat(vy) - lastTapViewport.y) < 28
                                        lastTapTime = now
                                        lastTapViewport = CGPoint(x: vx, y: vy)
                                        Haptics.light()
                                        client.sendTap(x: vx, y: vy, clickCount: isDouble ? 2 : 1)
                                    }
                            )
                    } else {
                        VStack(spacing: 8) {
                            ProgressView().tint(.white.opacity(0.75))
                            Text(client.isConnecting ? "正在加载实时画面…" : "等待画面帧…")
                                .font(.system(size: 12.5))
                                .foregroundStyle(.white.opacity(0.75))
                        }
                    }

                    if !client.isConnected && !client.isConnecting {
                        Button {
                            reconnectToken += 1
                        } label: {
                            Label("重新连接画面", systemImage: "arrow.clockwise")
                                .font(.system(size: 13, weight: .medium))
                                .foregroundStyle(LeverTheme.inkPrimary)
                                .padding(.horizontal, 14)
                                .padding(.vertical, 8)
                                .background(LeverTheme.surface, in: Capsule())
                        }
                        .buttonStyle(.plain)
                    }
                }
                .frame(width: geo.size.width, height: geo.size.height)
            }

            // Bottom Keyboard / Special Keys Bar (Human Takeover)
            if client.isHumanControlled && showKeyboardBar {
                Divider().overlay(LeverTheme.hairline)
                VStack(spacing: 6) {
                    HStack(spacing: 8) {
                        TextField("输入文字、密码或验证码并发送…", text: $inputText)
                            .font(.system(size: 13.5))
                            .submitLabel(.send)
                            .onSubmit { sendInputDraft() }
                            .padding(.horizontal, 10)
                            .padding(.vertical, 7)
                            .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 9, style: .continuous))

                        Button("发送") {
                            sendInputDraft()
                        }
                        .font(.system(size: 13, weight: .semibold))
                        .foregroundStyle(LeverTheme.canvas)
                        .padding(.horizontal, 12)
                        .padding(.vertical, 7)
                        .background(LeverTheme.inkPrimary, in: RoundedRectangle(cornerRadius: 9, style: .continuous))
                        .disabled(inputText.isEmpty || !client.isConnected)
                    }

                    HStack(spacing: 6) {
                        quickKeyButton("Enter") { client.sendKey("Enter", code: "Enter", keyCode: 13, text: "\r") }
                        quickKeyButton("⌫ 退格") { client.sendKey("Backspace", code: "Backspace", keyCode: 8) }
                        quickKeyButton("Tab") { client.sendKey("Tab", code: "Tab", keyCode: 9) }
                        quickKeyButton("Esc") { client.sendKey("Escape", code: "Escape", keyCode: 27) }
                        quickKeyButton("粘贴") {
                            if let str = UIPasteboard.general.string, !str.isEmpty {
                                client.sendText(str)
                            }
                        }
                    }
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 8)
                .background(LeverTheme.surface)
            }
        }
    }

    private func sendInputDraft() {
        guard !inputText.isEmpty, client.isConnected else { return }
        client.sendText(inputText)
        inputText = ""
    }

    private func tabDisplayTitle(_ tab: BrowserUseTab) -> String {
        let trimmed = tab.title.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { return trimmed }
        if !tab.url.isEmpty, tab.url != "about:blank", let host = URL(string: tab.url)?.host, !host.isEmpty {
            return host
        }
        return "新标签页"
    }

    @ViewBuilder
    private func toolbarIcon(_ systemName: String, active: Bool = false, disabled: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: systemName)
                .font(.system(size: 13.5, weight: .medium))
                .foregroundStyle(disabled ? LeverTheme.inkTertiary : LeverTheme.inkPrimary)
                .frame(width: 30, height: 30)
                .background(
                    active ? LeverTheme.surfaceInset : Color.clear,
                    in: RoundedRectangle(cornerRadius: 7, style: .continuous)
                )
        }
        .buttonStyle(.plain)
        .disabled(disabled)
    }

    @ViewBuilder
    private func quickKeyButton(_ title: String, action: @escaping () -> Void) -> some View {
        Button {
            Haptics.light()
            action()
        } label: {
            Text(title)
                .font(.system(size: 12, weight: .medium))
                .foregroundStyle(LeverTheme.inkPrimary)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 6)
                .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 7, style: .continuous))
        }
        .buttonStyle(.plain)
        .disabled(!client.isConnected)
    }

    @ViewBuilder
    private func statusEmptyView(
        icon: String,
        title: String,
        detail: String,
        actionLabel: String?,
        action: (() -> Void)?
    ) -> some View {
        VStack(spacing: 14) {
            Image(systemName: icon)
                .font(.system(size: 30, weight: .light))
                .foregroundStyle(LeverTheme.inkSecondary)
            Text(title)
                .font(.system(size: 16, weight: .semibold))
                .foregroundStyle(LeverTheme.inkPrimary)
            Text(detail)
                .font(.system(size: 13.5))
                .foregroundStyle(LeverTheme.inkSecondary)
                .multilineTextAlignment(.center)
                .padding(.horizontal, 16)
            if let actionLabel, let action {
                Button(action: action) {
                    Text(actionLabel)
                        .font(.system(size: 14, weight: .medium))
                        .foregroundStyle(LeverTheme.canvas)
                        .padding(.horizontal, 22)
                        .padding(.vertical, 10)
                        .background(LeverTheme.inkPrimary, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                }
                .buttonStyle(.plain)
                .disabled(client.isBusy)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .padding(20)
    }
}

private extension Comparable {
    func clamped(to range: ClosedRange<Self>) -> Self {
        min(max(self, range.lowerBound), range.upperBound)
    }
}
