import SwiftUI

enum NodeAction {
    case changes, workspace, attachment, terminal

    func unavailable(on device: DeviceInfo?) -> String? {
        guard let device, !device.revoked else { return "设备未配对" }
        guard device.online else { return "设备离线" }
        guard let node = device.node, node.supportsChat else { return "请升级电脑端 Lever" }
        let feature = switch self {
        case .changes: "git_v1"
        case .workspace, .attachment: "fs_v1"
        case .terminal: "terminal_v1"
        }
        guard node.features.contains(feature) else { return "请升级电脑端 Lever 以使用此功能" }
        switch self {
        case .terminal:
            guard node.accessLevel == "admin" else { return "需要电脑端授予管理员权限" }
            guard node.readOnlyFs != true else { return "设备当前为只读" }
            guard !device.draining && node.draining != true else { return "设备正在停止接受新任务" }
        case .workspace, .attachment:
            guard ["workspace", "admin"].contains(node.accessLevel) else { return "需要电脑端授予工作区权限" }
        case .changes:
            guard ["chat", "workspace", "admin"].contains(node.accessLevel) else { return "需要电脑端授予对话权限" }
        }
        return nil
    }
}

struct WorkspaceActions: View {
    let device: DeviceInfo?
    let agent: String
    var agentName: String? = nil
    var agentRoots: [WorkspaceRoot] = []
    var primaryRootId: String? = nil
    let chat, session: String?

    @State private var showWorkspace = false
    @State private var terminal = false
    @State private var error: String?

    var body: some View {
        HStack(spacing: 3) {
            Button {
                Haptics.light()
                if check(.workspace) { showWorkspace = true }
            } label: {
                Image(systemName: "folder")
                    .font(.system(size: 16, weight: .medium))
                    .frame(width: 36, height: 40)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("打开工作区")

            Button {
                Haptics.light()
                if check(.terminal) { terminal = true }
            } label: {
                Image(systemName: "terminal")
                    .font(.system(size: 16, weight: .medium))
                    .frame(width: 36, height: 40)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("远程终端")
        }
        .foregroundStyle(LeverTheme.inkPrimary)
        .sheet(isPresented: $showWorkspace) {
            if let device {
                WorkspaceSheetView(
                    device: device,
                    agentId: agent,
                    agentName: agentName,
                    initialRoots: agentRoots,
                    initialPrimaryRootId: primaryRootId
                )
            }
        }
        .fullScreenCover(isPresented: $terminal) {
            if let device { TerminalSheetView(device: device.id, agent: agent, session: session) }
        }
        .alert("设备操作", isPresented: Binding(get: { error != nil }, set: { if !$0 { error = nil } })) {
            Button("好") {}
        } message: { Text(error ?? "") }
    }

    private func check(_ action: NodeAction) -> Bool {
        error = action.unavailable(on: device)
        return error == nil
    }
}
