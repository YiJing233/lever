import SwiftUI

struct RunChangesSheetView: View {
    struct Review: Decodable { let changes: [Group] }
    struct Group: Decodable {
        struct Root: Decodable { let id: String }
        let root: Root
        let files: [File]?
    }
    struct File: Decodable, Hashable { let path, status: String; let additions, deletions: Int; let binary: Bool? }
    let device: DeviceInfo?
    let agent: String
    let run: ArchiveRecord
    @State private var groups: [Group]?
    @State private var error: String?
    @State private var retry = 0
    @State private var showWorkspace = false
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            List {
                if let error {
                    Text(error)
                        .foregroundStyle(LeverTheme.inkSecondary)
                    Button("重试") { retry += 1 }
                } else if let groups {
                    if groups.allSatisfy({ ($0.files ?? []).isEmpty }) {
                        Text("本轮没有可查看的文件变更")
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                    ForEach(groups, id: \.root.id) { group in
                        Section {
                            ForEach(group.files ?? [], id: \.path) { file in
                                NavigationLink {
                                    WorkingFileDiff(device: device, agent: agent, root: group.root.id, file: file)
                                } label: {
                                    HStack(spacing: 10) {
                                        VStack(alignment: .leading, spacing: 3) {
                                            Text(file.path)
                                                .font(.system(size: 13.5, design: .monospaced))
                                                .foregroundStyle(LeverTheme.inkPrimary)
                                                .lineLimit(3)
                                            HStack(spacing: 8) {
                                                Text(file.status)
                                                    .foregroundStyle(LeverTheme.inkTertiary)
                                                if file.binary == true {
                                                    Text("二进制")
                                                        .foregroundStyle(LeverTheme.inkTertiary)
                                                } else {
                                                    if file.additions > 0 {
                                                        Text("+\(file.additions)")
                                                            .foregroundStyle(LeverTheme.runningEmerald)
                                                    }
                                                    if file.deletions > 0 {
                                                        Text("−\(file.deletions)")
                                                            .foregroundStyle(LeverTheme.unreadRed)
                                                    }
                                                }
                                            }
                                            .font(.system(size: 12, design: .monospaced).monospacedDigit())
                                        }
                                    }
                                }
                                .listRowBackground(LeverTheme.surface)
                            }
                        } header: {
                            if groups.count > 1 { Text(group.root.id) }
                        }
                    }
                } else {
                    HStack(spacing: 10) {
                        ProgressView()
                        Text("正在读取本轮变更")
                            .foregroundStyle(LeverTheme.inkSecondary)
                    }
                }
            }
            .scrollContentBackground(.hidden)
            .background(LeverTheme.canvas)
            .navigationTitle("本轮文件变更")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                        .foregroundStyle(LeverTheme.inkPrimary)
                }
                if NodeAction.workspace.unavailable(on: device) == nil, device != nil {
                    ToolbarItem(placement: .primaryAction) {
                        Button("工作区") {
                            Haptics.light()
                            showWorkspace = true
                        }
                        .foregroundStyle(LeverTheme.inkPrimary)
                    }
                }
            }
            .task(id: retry) {
                error = NodeAction.changes.unavailable(on: device)
                guard error == nil, let device else { return }
                do {
                    let review: Review = try await LeverBridge.shared.request("GET", path: peerGitPath(device.id, agent, "changes", ["run": run.id]))
                    groups = review.changes
                } catch { self.error = error.localizedDescription }
            }
        }
        .tint(LeverTheme.inkPrimary)
        .sheet(isPresented: $showWorkspace) {
            if let device {
                WorkspaceSheetView(
                    device: device,
                    agentId: agent,
                    initialTab: .changes
                )
            }
        }
    }
}

private func peerGitPath(_ device: String, _ agent: String, _ resource: String, _ parameters: [String: String]) -> String {
    var path = URLComponents()
    path.path = "/api/nodes/\(device)/agents/\(agent)/\(resource)"
    path.queryItems = parameters.map { URLQueryItem(name: $0.key, value: $0.value) }
    return path.string ?? ""
}

private struct WorkingFileDiff: View {
    struct Response: Decodable { let patch: String }
    let device: DeviceInfo?
    let agent, root: String
    let file: RunChangesSheetView.File
    @State private var patch: String?
    @State private var message: String?
    @State private var retry = 0

    var body: some View {
        Group {
            if let message {
                VStack(spacing: 12) {
                    Text(message)
                        .font(.system(size: 13.5))
                        .foregroundStyle(LeverTheme.inkSecondary)
                        .multilineTextAlignment(.center)
                        .padding(.horizontal, 24)
                    if NodeAction.workspace.unavailable(on: device) == nil && file.binary != true {
                        Button("重试") { retry += 1 }
                            .font(.system(size: 13.5, weight: .semibold))
                            .foregroundStyle(LeverTheme.surface)
                            .padding(.horizontal, 18)
                            .frame(height: 34)
                            .background(LeverTheme.inkPrimary, in: Capsule())
                            .buttonStyle(.plain)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(LeverTheme.canvas)
            } else if let patch {
                UnifiedDiffView(patch: patch, emptyMessage: "此文件当前没有工作区差异")
            } else {
                ProgressView("正在读取差异…")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(LeverTheme.canvas)
            }
        }
        .navigationTitle((file.path as NSString).lastPathComponent)
        .navigationBarTitleDisplayMode(.inline)
        .task(id: retry) {
            message = NodeAction.workspace.unavailable(on: device)
            guard message == nil, let device else { return }
            if file.binary == true { message = "二进制文件没有文本差异"; return }
            do {
                let result: Response = try await LeverBridge.shared.request("GET", path: peerGitPath(device.id, agent, "diff", ["root": root, "mode": "working", "path": file.path]))
                patch = result.patch
            } catch { message = error.localizedDescription }
        }
    }
}
