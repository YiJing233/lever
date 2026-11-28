import SwiftUI

enum WorkspaceSheetTab: String, CaseIterable, Identifiable {
    case files = "文件"
    case changes = "变更"
    var id: String { rawValue }
}

private enum WorkspaceNavRoute: Hashable {
    case directory(root: WorkspaceRoot, path: String)
    case file(root: WorkspaceRoot, path: String, highlightLine: Int?)
    case diff(root: WorkspaceRoot, file: WorkspaceDiffFile)
}

/// Pure native SwiftUI Remote Workspace Explorer & Git Changes Sheet.
/// Talks directly to `/api/nodes/{device}/agents/{agent}/files|file|git-summary|diff` via LeverCore,
/// eliminating the jarring localhost SFSafariViewController popup completely.
struct WorkspaceSheetView: View {
    let device: DeviceInfo
    let agentId: String
    var agentName: String? = nil
    var initialRoots: [WorkspaceRoot] = []
    var initialPrimaryRootId: String? = nil
    var initialTab: WorkspaceSheetTab = .files

    @Environment(\.dismiss) private var dismiss
    @State private var activeTab: WorkspaceSheetTab
    @State private var roots: [WorkspaceRoot]
    @State private var selectedRootId: String?
    @State private var isLoadingRoots = false
    @State private var rootsError: String?
    @State private var navPath: [WorkspaceNavRoute] = []

    // Search state
    @State private var searchText = ""
    @State private var searchMode: FileSearchMode = .path
    @State private var searchMatches: [WorkspaceFileMatch] = []
    @State private var searchTruncated = false
    @State private var isSearching = false
    @State private var searchError: String?

    // Display options
    @State private var showGitIgnored = false

    private enum FileSearchMode: String, CaseIterable, Identifiable {
        case path = "文件名"
        case content = "内容"
        var id: String { rawValue }
        var apiValue: String { self == .path ? "path" : "content" }
    }

    private struct SearchKey: Hashable {
        let query: String
        let mode: FileSearchMode
        let rootId: String
    }

    init(
        device: DeviceInfo,
        agentId: String,
        agentName: String? = nil,
        initialRoots: [WorkspaceRoot] = [],
        initialPrimaryRootId: String? = nil,
        initialTab: WorkspaceSheetTab = .files
    ) {
        self.device = device
        self.agentId = agentId
        self.agentName = agentName
        self.initialRoots = initialRoots
        self.initialPrimaryRootId = initialPrimaryRootId
        self.initialTab = initialTab
        _activeTab = State(initialValue: initialTab)
        _roots = State(initialValue: initialRoots)
        _selectedRootId = State(initialValue: initialPrimaryRootId ?? initialRoots.first?.id)
    }

    private var supportsGit: Bool {
        device.node?.features.contains("git_v1") == true
    }

    private var isReadOnly: Bool {
        device.node?.readOnlyFs == true
    }

    private var selectedRoot: WorkspaceRoot? {
        if let id = selectedRootId, let found = roots.first(where: { $0.id == id }) {
            return found
        }
        return roots.first
    }

    private var trimmedSearch: String {
        searchText.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var body: some View {
        NavigationStack(path: $navPath) {
            VStack(spacing: 0) {
                topControlsBar

                if isLoadingRoots && roots.isEmpty {
                    VStack(spacing: 10) {
                        ProgressView().tint(LeverTheme.inkSecondary)
                        Text("正在连接工作区…")
                            .font(.system(size: 13))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(LeverTheme.canvas)
                } else if let rootsError, roots.isEmpty {
                    errorPlaceholder(rootsError) {
                        Task { await loadRoots() }
                    }
                } else if roots.isEmpty {
                    VStack(spacing: 10) {
                        Image(systemName: "folder.badge.questionmark")
                            .font(.system(size: 30, weight: .light))
                            .foregroundStyle(LeverTheme.inkTertiary)
                        Text("此 Agent 尚未配置工作区目录")
                            .font(.system(size: 14.5, weight: .medium))
                            .foregroundStyle(LeverTheme.inkSecondary)
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(LeverTheme.canvas)
                } else if activeTab == .changes && supportsGit {
                    WorkspaceGitChangesView(
                        device: device,
                        agentId: agentId,
                        roots: roots,
                        onOpenDiff: { root, file in
                            navPath.append(.diff(root: root, file: file))
                        }
                    )
                } else if let root = selectedRoot {
                    if !trimmedSearch.isEmpty {
                        searchResultsView(root: root)
                    } else {
                        WorkspaceDirectoryView(
                            device: device,
                            agentId: agentId,
                            root: root,
                            directoryPath: ".",
                            isReadOnly: isReadOnly,
                            showGitIgnored: showGitIgnored,
                            isRootLevel: true,
                            onOpenDirectory: { path in
                                navPath.append(.directory(root: root, path: path))
                            },
                            onOpenFile: { path in
                                navPath.append(.file(root: root, path: path, highlightLine: nil))
                            },
                            onJumpToBreadcrumb: { _ in }
                        )
                        .id("\(root.id):root")
                    }
                }
            }
            .background(LeverTheme.canvas)
            .navigationTitle(agentName.map { "\($0) · 工作区" } ?? "工作区")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") {
                        dismiss()
                    }
                    .foregroundStyle(LeverTheme.inkPrimary)
                }
                ToolbarItem(placement: .primaryAction) {
                    Menu {
                        if roots.count > 1 {
                            Section("切换工作区目录") {
                                ForEach(roots) { r in
                                    Button {
                                        Haptics.light()
                                        selectedRootId = r.id
                                        navPath = []
                                    } label: {
                                        if r.id == selectedRoot?.id {
                                            Label(r.displayName, systemImage: "checkmark")
                                        } else {
                                            Text(r.displayName)
                                        }
                                    }
                                }
                            }
                        }

                        Toggle(isOn: $showGitIgnored) {
                            Label("显示忽略文件", systemImage: "eye")
                        }

                        Button {
                            Task { await loadRoots() }
                        } label: {
                            Label("刷新工作区", systemImage: "arrow.clockwise")
                        }
                    } label: {
                        Image(systemName: "ellipsis.circle")
                            .font(.system(size: 15, weight: .medium))
                            .foregroundStyle(LeverTheme.inkPrimary)
                    }
                }
            }
            .navigationDestination(for: WorkspaceNavRoute.self) { route in
                switch route {
                case .directory(let root, let path):
                    WorkspaceDirectoryView(
                        device: device,
                        agentId: agentId,
                        root: root,
                        directoryPath: path,
                        isReadOnly: isReadOnly,
                        showGitIgnored: showGitIgnored,
                        isRootLevel: false,
                        onOpenDirectory: { next in
                            navPath.append(.directory(root: root, path: next))
                        },
                        onOpenFile: { filePath in
                            navPath.append(.file(root: root, path: filePath, highlightLine: nil))
                        },
                        onJumpToBreadcrumb: { targetPath in
                            jumpToBreadcrumb(root: root, targetPath: targetPath)
                        }
                    )
                    .id("\(root.id):\(path)")

                case .file(let root, let path, let line):
                    WorkspaceFileView(
                        device: device,
                        agentId: agentId,
                        root: root,
                        filePath: path,
                        highlightLine: line
                    )

                case .diff(let root, let file):
                    WorkspaceWorkingDiffView(
                        device: device,
                        agentId: agentId,
                        root: root,
                        file: file,
                        onOpenFile: {
                            navPath.append(.file(root: root, path: file.path, highlightLine: nil))
                        }
                    )
                }
            }
        }
        .tint(LeverTheme.inkPrimary)
        .task {
            if roots.isEmpty {
                await loadRoots()
            } else if selectedRootId == nil {
                selectedRootId = initialPrimaryRootId ?? roots.first?.id
            }
        }
        .task(id: SearchKey(query: trimmedSearch, mode: searchMode, rootId: selectedRoot?.id ?? "")) {
            guard activeTab == .files, !trimmedSearch.isEmpty, let root = selectedRoot else {
                searchMatches = []
                searchError = nil
                isSearching = false
                return
            }
            isSearching = true
            searchError = nil
            do {
                try await Task.sleep(for: .milliseconds(220))
                let path = WorkspaceAPI.agentPath(
                    device: device.id,
                    agent: agentId,
                    resource: "files/search",
                    query: [
                        ("root", root.id),
                        ("query", trimmedSearch),
                        ("mode", searchMode.apiValue),
                    ]
                )
                let res: WorkspaceFileSearch = try await LeverBridge.shared.request("GET", path: path)
                guard !Task.isCancelled else { return }
                searchMatches = res.matches ?? []
                searchTruncated = res.truncated == true
                isSearching = false
            } catch {
                if !Task.isCancelled {
                    searchError = error.localizedDescription
                    isSearching = false
                }
            }
        }
    }

    // MARK: - Top Controls Bar

    private var topControlsBar: some View {
        VStack(spacing: 9) {
            HStack(spacing: 8) {
                if supportsGit {
                    HStack(spacing: 3) {
                        ForEach(WorkspaceSheetTab.allCases) { tab in
                            let selected = activeTab == tab
                            Button {
                                guard activeTab != tab else { return }
                                Haptics.light()
                                withAnimation(.easeInOut(duration: 0.18)) {
                                    activeTab = tab
                                }
                            } label: {
                                Text(tab.rawValue)
                                    .font(.system(size: 13, weight: selected ? .semibold : .medium))
                                    .foregroundStyle(selected ? LeverTheme.inkPrimary : LeverTheme.inkSecondary)
                                    .padding(.horizontal, 14)
                                    .frame(height: 28)
                                    .background {
                                        if selected {
                                            Capsule()
                                                .fill(LeverTheme.segmentedThumb)
                                                .overlay(
                                                    Capsule().strokeBorder(LeverTheme.hairlineStrong, lineWidth: 0.5)
                                                )
                                                .shadow(color: Color.black.opacity(0.05), radius: 2, x: 0, y: 1)
                                        }
                                    }
                            }
                            .buttonStyle(.plain)
                        }
                    }
                    .padding(3)
                    .background(LeverTheme.surfaceInset, in: Capsule())
                }

                Spacer(minLength: 4)

                if let root = selectedRoot {
                    if roots.count > 1 {
                        Menu {
                            ForEach(roots) { r in
                                Button {
                                    Haptics.light()
                                    selectedRootId = r.id
                                    navPath = []
                                } label: {
                                    if r.id == root.id {
                                        Label(r.displayName, systemImage: "checkmark")
                                    } else {
                                        Text(r.displayName)
                                    }
                                }
                            }
                        } label: {
                            HStack(spacing: 4) {
                                Image(systemName: "folder")
                                    .font(.system(size: 11.5, weight: .medium))
                                Text(root.displayName)
                                    .font(.system(size: 12.5, weight: .medium))
                                    .lineLimit(1)
                                Image(systemName: "chevron.down")
                                    .font(.system(size: 9.5, weight: .semibold))
                            }
                            .foregroundStyle(LeverTheme.inkPrimary)
                            .padding(.horizontal, 10)
                            .frame(height: 30)
                            .background(LeverTheme.surfaceInset, in: Capsule())
                        }
                    } else {
                        HStack(spacing: 4) {
                            Image(systemName: "folder")
                                .font(.system(size: 11.5, weight: .medium))
                            Text(root.displayName)
                                .font(.system(size: 12.5, weight: .medium))
                                .lineLimit(1)
                        }
                        .foregroundStyle(LeverTheme.inkSecondary)
                        .padding(.horizontal, 10)
                        .frame(height: 30)
                        .background(LeverTheme.surfaceInset, in: Capsule())
                    }
                }
            }

            if activeTab == .files && !roots.isEmpty {
                VStack(spacing: 7) {
                    HStack(spacing: 8) {
                        Image(systemName: "magnifyingglass")
                            .font(.system(size: 13.5, weight: .medium))
                            .foregroundStyle(LeverTheme.inkTertiary)
                        TextField(
                            searchMode == .path ? "搜索文件名或路径…" : "全文搜索文件内容…",
                            text: $searchText
                        )
                        .font(.system(size: 14))
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()

                        if !searchText.isEmpty {
                            Button {
                                searchText = ""
                            } label: {
                                Image(systemName: "xmark.circle.fill")
                                    .font(.system(size: 15))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                            }
                            .buttonStyle(.plain)
                        }
                    }
                    .padding(.horizontal, 11)
                    .frame(height: 35)
                    .background(LeverTheme.surfaceInset)
                    .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))

                    if !trimmedSearch.isEmpty {
                        HStack(spacing: 6) {
                            ForEach(FileSearchMode.allCases) { mode in
                                let active = searchMode == mode
                                Button {
                                    Haptics.light()
                                    searchMode = mode
                                } label: {
                                    Text(mode.rawValue)
                                        .font(.system(size: 12, weight: active ? .semibold : .medium))
                                        .foregroundStyle(active ? LeverTheme.surface : LeverTheme.inkSecondary)
                                        .padding(.horizontal, 10)
                                        .frame(height: 25)
                                        .background(active ? LeverTheme.inkPrimary : LeverTheme.surfaceInset, in: Capsule())
                                }
                                .buttonStyle(.plain)
                            }
                            Spacer()
                            if isSearching {
                                ProgressView().scaleEffect(0.68)
                            } else {
                                Text(searchTruncated ? "\(searchMatches.count)+ 项结果" : "\(searchMatches.count) 项结果")
                                    .font(.system(size: 11.5).monospacedDigit())
                                    .foregroundStyle(LeverTheme.inkTertiary)
                            }
                        }
                    }
                }
            }
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .background(LeverTheme.surface)
        .overlay(alignment: .bottom) {
            Rectangle().fill(LeverTheme.hairline).frame(height: 0.5)
        }
    }

    // MARK: - Search Results

    @ViewBuilder
    private func searchResultsView(root: WorkspaceRoot) -> some View {
        if let searchError {
            errorPlaceholder(searchError) {
                let q = searchText
                searchText = ""
                searchText = q
            }
        } else if isSearching && searchMatches.isEmpty {
            VStack(spacing: 10) {
                ProgressView().tint(LeverTheme.inkSecondary)
                Text("正在搜索工作区…")
                    .font(.system(size: 13))
                    .foregroundStyle(LeverTheme.inkTertiary)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else if searchMatches.isEmpty {
            VStack(spacing: 8) {
                Image(systemName: "magnifyingglass")
                    .font(.system(size: 26, weight: .light))
                    .foregroundStyle(LeverTheme.inkTertiary)
                Text("未找到与「\(trimmedSearch)」匹配的文件")
                    .font(.system(size: 13.5))
                    .foregroundStyle(LeverTheme.inkSecondary)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            ScrollView {
                LazyVStack(spacing: 0) {
                    ForEach(Array(searchMatches.enumerated()), id: \.element.id) { idx, match in
                        let targetRoot = roots.first(where: { $0.id == match.rootId }) ?? root
                        Button {
                            Haptics.light()
                            navPath.append(.file(
                                root: targetRoot,
                                path: match.path,
                                highlightLine: match.line > 0 ? match.line : nil
                            ))
                        } label: {
                            HStack(alignment: .top, spacing: 11) {
                                Image(systemName: WorkspaceFileKind.sfSymbol(forPath: match.path))
                                    .font(.system(size: 15))
                                    .foregroundStyle(LeverTheme.inkSecondary)
                                    .frame(width: 22, height: 22)
                                    .padding(.top, 1)

                                VStack(alignment: .leading, spacing: 3) {
                                    HStack(spacing: 6) {
                                        Text((match.path as NSString).lastPathComponent)
                                            .font(.system(size: 14.5, weight: .medium))
                                            .foregroundStyle(LeverTheme.inkPrimary)
                                            .lineLimit(1)
                                        if match.line > 0 {
                                            Text(":\(match.line)")
                                                .font(.system(size: 11.5, design: .monospaced).monospacedDigit())
                                                .foregroundStyle(LeverTheme.inkSecondary)
                                                .padding(.horizontal, 6)
                                                .padding(.vertical, 1)
                                                .background(LeverTheme.surfaceInset, in: Capsule())
                                        }
                                        Spacer()
                                    }

                                    Text(match.path)
                                        .font(.system(size: 11.5, design: .monospaced))
                                        .foregroundStyle(LeverTheme.inkTertiary)
                                        .lineLimit(1)

                                    if !match.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                                        Text(match.text.trimmingCharacters(in: .whitespaces))
                                            .font(.system(size: 12, design: .monospaced))
                                            .foregroundStyle(LeverTheme.inkSecondary)
                                            .lineLimit(2)
                                            .padding(.top, 1)
                                    }
                                }

                                Image(systemName: "chevron.right")
                                    .font(.system(size: 11, weight: .semibold))
                                    .foregroundStyle(LeverTheme.inkTertiary.opacity(0.6))
                                    .padding(.top, 4)
                            }
                            .padding(.horizontal, 16)
                            .padding(.vertical, 11)
                            .background(LeverTheme.surface)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)

                        if idx < searchMatches.count - 1 {
                            Rectangle()
                                .fill(LeverTheme.hairline)
                                .frame(height: 0.5)
                                .padding(.leading, 49)
                                .background(LeverTheme.surface)
                        }
                    }
                }
            }
            .scrollDismissesKeyboard(.interactively)
        }
    }

    // MARK: - Helpers

    private func loadRoots() async {
        isLoadingRoots = true
        rootsError = nil
        do {
            let result = try await WorkspaceAPI.fetchRoots(device: device.id, agent: agentId)
            guard !Task.isCancelled else { return }
            roots = result.roots
            if selectedRootId == nil || !result.roots.contains(where: { $0.id == selectedRootId }) {
                selectedRootId = result.primaryRootId ?? result.roots.first?.id
            }
            isLoadingRoots = false
        } catch {
            if !Task.isCancelled {
                rootsError = error.localizedDescription
                isLoadingRoots = false
            }
        }
    }

    private func jumpToBreadcrumb(root: WorkspaceRoot, targetPath: String) {
        if targetPath == "." {
            navPath = []
            return
        }
        let segments = targetPath.split(separator: "/").map(String.init)
        var built: [WorkspaceNavRoute] = []
        var prefix = ""
        for seg in segments {
            prefix = prefix.isEmpty ? seg : "\(prefix)/\(seg)"
            built.append(.directory(root: root, path: prefix))
        }
        navPath = built
    }

    private func errorPlaceholder(_ message: String, onRetry: @escaping () -> Void) -> some View {
        VStack(spacing: 12) {
            Image(systemName: "exclamationmark.triangle")
                .font(.system(size: 26, weight: .light))
                .foregroundStyle(LeverTheme.inkTertiary)
            Text(message)
                .font(.system(size: 13.5))
                .foregroundStyle(LeverTheme.inkSecondary)
                .multilineTextAlignment(.center)
                .padding(.horizontal, 24)
            Button("重试", action: onRetry)
                .font(.system(size: 13.5, weight: .semibold))
                .foregroundStyle(LeverTheme.surface)
                .padding(.horizontal, 18)
                .frame(height: 34)
                .background(LeverTheme.inkPrimary, in: Capsule())
                .buttonStyle(.plain)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

// MARK: - Native Directory Browser View (Reusable for Root & Pushed Folders)

private struct WorkspaceDirectoryView: View {
    let device: DeviceInfo
    let agentId: String
    let root: WorkspaceRoot
    let directoryPath: String
    let isReadOnly: Bool
    let showGitIgnored: Bool
    let isRootLevel: Bool
    let onOpenDirectory: (String) -> Void
    let onOpenFile: (String) -> Void
    let onJumpToBreadcrumb: (String) -> Void

    @State private var entries: [WorkspaceFileEntry] = []
    @State private var isLoading = true
    @State private var errorMessage: String?
    @State private var reloadToken = 0

    // Create / Rename / Delete state
    @State private var showCreatePrompt = false
    @State private var createDirectory = false
    @State private var newItemName = ""
    @State private var renameTarget: WorkspaceFileEntry?
    @State private var renameText = ""
    @State private var deleteTarget: WorkspaceFileEntry?
    @State private var mutationError: String?

    private var visibleEntries: [WorkspaceFileEntry] {
        let filtered = showGitIgnored ? entries : entries.filter { !$0.isIgnored }
        return filtered.sorted { lhs, rhs in
            if lhs.directory != rhs.directory { return lhs.directory }
            return lhs.name.localizedStandardCompare(rhs.name) == .orderedAscending
        }
    }

    private var currentFolderTitle: String {
        if directoryPath == "." || directoryPath.isEmpty {
            return root.displayName
        }
        return (directoryPath as NSString).lastPathComponent
    }

    private var breadcrumbItems: [(label: String, path: String)] {
        var crumbs: [(String, String)] = [(root.displayName, ".")]
        if directoryPath != "." && !directoryPath.isEmpty {
            var acc = ""
            for seg in directoryPath.split(separator: "/").map(String.init) {
                acc = acc.isEmpty ? seg : "\(acc)/\(seg)"
                crumbs.append((seg, acc))
            }
        }
        return crumbs
    }

    var body: some View {
        VStack(spacing: 0) {
            if !isRootLevel {
                breadcrumbBar
            }

            if isLoading && entries.isEmpty {
                VStack(spacing: 10) {
                    ProgressView().tint(LeverTheme.inkSecondary)
                    Text("正在读取目录…")
                        .font(.system(size: 13))
                        .foregroundStyle(LeverTheme.inkTertiary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(LeverTheme.canvas)
            } else if let errorMessage, entries.isEmpty {
                VStack(spacing: 12) {
                    Image(systemName: "exclamationmark.triangle")
                        .font(.system(size: 26, weight: .light))
                        .foregroundStyle(LeverTheme.inkTertiary)
                    Text(errorMessage)
                        .font(.system(size: 13.5))
                        .foregroundStyle(LeverTheme.inkSecondary)
                        .multilineTextAlignment(.center)
                        .padding(.horizontal, 24)
                    Button("重试") {
                        Haptics.light()
                        reloadToken &+= 1
                    }
                    .font(.system(size: 13.5, weight: .semibold))
                    .foregroundStyle(LeverTheme.surface)
                    .padding(.horizontal, 18)
                    .frame(height: 34)
                    .background(LeverTheme.inkPrimary, in: Capsule())
                    .buttonStyle(.plain)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(LeverTheme.canvas)
            } else if visibleEntries.isEmpty {
                VStack(spacing: 8) {
                    Image(systemName: "folder")
                        .font(.system(size: 28, weight: .light))
                        .foregroundStyle(LeverTheme.inkTertiary)
                    Text(entries.isEmpty ? "此目录为空" : "仅包含已忽略文件")
                        .font(.system(size: 14, weight: .medium))
                        .foregroundStyle(LeverTheme.inkSecondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(LeverTheme.canvas)
            } else {
                List {
                    ForEach(visibleEntries) { entry in
                        Button {
                            Haptics.light()
                            if entry.directory {
                                onOpenDirectory(entry.path)
                            } else {
                                onOpenFile(entry.path)
                            }
                        } label: {
                            HStack(spacing: 12) {
                                Image(systemName: WorkspaceFileKind.sfSymbol(for: entry))
                                    .font(.system(size: entry.directory ? 17 : 15.5, weight: .medium))
                                    .foregroundStyle(entry.directory ? LeverTheme.inkPrimary : LeverTheme.inkSecondary)
                                    .frame(width: 24, alignment: .center)

                                VStack(alignment: .leading, spacing: 2) {
                                    Text(entry.name)
                                        .font(.system(size: 15, weight: entry.directory ? .medium : .regular))
                                        .foregroundStyle(LeverTheme.inkPrimary)
                                        .lineLimit(1)
                                    if !entry.directory && entry.size > 0 {
                                        Text(formatByteSize(entry.size))
                                            .font(.system(size: 11.5).monospacedDigit())
                                            .foregroundStyle(LeverTheme.inkTertiary)
                                    }
                                }

                                Spacer(minLength: 4)

                                Image(systemName: "chevron.right")
                                    .font(.system(size: 11.5, weight: .semibold))
                                    .foregroundStyle(LeverTheme.inkTertiary.opacity(0.6))
                            }
                            .opacity(entry.isIgnored ? 0.52 : 1.0)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .listRowBackground(LeverTheme.surface)
                        .listRowInsets(EdgeInsets(top: 10, leading: 16, bottom: 10, trailing: 14))
                        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                            if !isReadOnly {
                                Button(role: .destructive) {
                                    deleteTarget = entry
                                } label: {
                                    Label("删除", systemImage: "trash")
                                }
                                Button {
                                    renameTarget = entry
                                    renameText = entry.name
                                } label: {
                                    Label("重命名", systemImage: "pencil")
                                }
                                .tint(LeverTheme.inkSecondary)
                            }
                        }
                        .contextMenu {
                            Button {
                                UIPasteboard.general.string = entry.path
                                Haptics.light()
                            } label: {
                                Label("复制路径", systemImage: "doc.on.doc")
                            }
                            if !isReadOnly {
                                Button {
                                    renameTarget = entry
                                    renameText = entry.name
                                } label: {
                                    Label("重命名", systemImage: "pencil")
                                }
                                Button(role: .destructive) {
                                    deleteTarget = entry
                                } label: {
                                    Label("删除", systemImage: "trash")
                                }
                            }
                        }
                    }
                }
                .listStyle(.plain)
                .scrollContentBackground(.hidden)
                .background(LeverTheme.canvas)
                .refreshable {
                    await fetchEntries(silent: true)
                }
            }
        }
        .modifier(ConditionalNavigationTitle(title: isRootLevel ? nil : currentFolderTitle))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if !isReadOnly {
                ToolbarItem(placement: .primaryAction) {
                    Menu {
                        Button {
                            createDirectory = false
                            newItemName = ""
                            showCreatePrompt = true
                        } label: {
                            Label("新建文件", systemImage: "doc.badge.plus")
                        }
                        Button {
                            createDirectory = true
                            newItemName = ""
                            showCreatePrompt = true
                        } label: {
                            Label("新建文件夹", systemImage: "folder.badge.plus")
                        }
                    } label: {
                        Image(systemName: "plus")
                            .font(.system(size: 15, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkPrimary)
                    }
                    .accessibilityLabel("新建文件或文件夹")
                }
            }
        }
        .task(id: reloadToken) {
            await fetchEntries(silent: false)
        }
        .alert(createDirectory ? "新建文件夹" : "新建文件", isPresented: $showCreatePrompt) {
            TextField(createDirectory ? "文件夹名称" : "文件名（例如 notes.md）", text: $newItemName)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            Button("取消", role: .cancel) {}
            Button("创建") {
                Task { await createItem() }
            }
        }
        .alert("重命名", isPresented: Binding(get: { renameTarget != nil }, set: { if !$0 { renameTarget = nil } })) {
            TextField("新名称", text: $renameText)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            Button("取消", role: .cancel) { renameTarget = nil }
            Button("确定") {
                if let target = renameTarget {
                    Task { await renameItem(target) }
                }
            }
        }
        .alert("删除「\(deleteTarget?.name ?? "")」？", isPresented: Binding(get: { deleteTarget != nil }, set: { if !$0 { deleteTarget = nil } })) {
            Button("取消", role: .cancel) { deleteTarget = nil }
            Button("删除", role: .destructive) {
                if let target = deleteTarget {
                    Task { await deleteItem(target) }
                }
            }
        } message: {
            Text("该操作将直接删除电脑工作区中的文件，无法撤销。")
        }
        .alert("操作失败", isPresented: Binding(get: { mutationError != nil }, set: { if !$0 { mutationError = nil } })) {
            Button("好") {}
        } message: {
            Text(mutationError ?? "")
        }
    }

    private var breadcrumbBar: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 4) {
                ForEach(Array(breadcrumbItems.enumerated()), id: \.offset) { idx, crumb in
                    let isLast = idx == breadcrumbItems.count - 1
                    Button {
                        guard !isLast else { return }
                        Haptics.light()
                        onJumpToBreadcrumb(crumb.path)
                    } label: {
                        Text(crumb.label)
                            .font(.system(size: 12.5, weight: isLast ? .semibold : .regular))
                            .foregroundStyle(isLast ? LeverTheme.inkPrimary : LeverTheme.inkSecondary)
                            .padding(.horizontal, 6)
                            .padding(.vertical, 3)
                            .background(isLast ? LeverTheme.surfaceInset : Color.clear, in: Capsule())
                    }
                    .buttonStyle(.plain)

                    if !isLast {
                        Image(systemName: "chevron.right")
                            .font(.system(size: 9.5, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                }
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 8)
        }
        .background(LeverTheme.surface)
        .overlay(alignment: .bottom) {
            Rectangle().fill(LeverTheme.hairline).frame(height: 0.5)
        }
    }

    private func fetchEntries(silent: Bool) async {
        if !silent { isLoading = true }
        errorMessage = nil
        do {
            let path = WorkspaceAPI.agentPath(
                device: device.id,
                agent: agentId,
                resource: "files",
                query: [("root", root.id), ("path", directoryPath)]
            )
            let list: [WorkspaceFileEntry] = try await LeverBridge.shared.request("GET", path: path)
            guard !Task.isCancelled else { return }
            entries = list
            isLoading = false
        } catch {
            if !Task.isCancelled {
                errorMessage = error.localizedDescription
                isLoading = false
            }
        }
    }

    private func createItem() async {
        let name = newItemName.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty, !name.contains("/") else {
            mutationError = "名称不能为空且不能包含斜杠"
            return
        }
        let targetPath = (directoryPath == "." || directoryPath.isEmpty) ? name : "\(directoryPath)/\(name)"
        do {
            let path = WorkspaceAPI.agentPath(
                device: device.id,
                agent: agentId,
                resource: "files",
                query: [("root", root.id), ("path", targetPath)]
            )
            let created: WorkspaceFileEntry = try await LeverBridge.shared.request(
                "POST",
                path: path,
                body: WorkspaceCreateRequest(rootPath: root.path, directory: createDirectory)
            )
            Haptics.success()
            await fetchEntries(silent: true)
            if !created.directory {
                onOpenFile(created.path)
            }
        } catch {
            mutationError = error.localizedDescription
        }
    }

    private func renameItem(_ entry: WorkspaceFileEntry) async {
        let nextName = renameText.trimmingCharacters(in: .whitespacesAndNewlines)
        renameTarget = nil
        guard !nextName.isEmpty, !nextName.contains("/"), nextName != entry.name else { return }
        let parent = (entry.path as NSString).deletingLastPathComponent
        let dest = (parent.isEmpty || parent == ".") ? nextName : "\(parent)/\(nextName)"
        do {
            let path = WorkspaceAPI.agentPath(
                device: device.id,
                agent: agentId,
                resource: "files/operation",
                query: [("root", root.id), ("path", entry.path)]
            )
            let _: WorkspaceFileEntry = try await LeverBridge.shared.request(
                "POST",
                path: path,
                body: WorkspaceFileOperationRequest(rootPath: root.path, operation: "rename", destination: dest)
            )
            Haptics.success()
            await fetchEntries(silent: true)
        } catch {
            mutationError = error.localizedDescription
        }
    }

    private func deleteItem(_ entry: WorkspaceFileEntry) async {
        deleteTarget = nil
        do {
            let path = WorkspaceAPI.agentPath(
                device: device.id,
                agent: agentId,
                resource: "files/operation",
                query: [("root", root.id), ("path", entry.path)]
            )
            let _: WorkspaceFileEntry = try await LeverBridge.shared.request(
                "POST",
                path: path,
                body: WorkspaceFileOperationRequest(rootPath: root.path, operation: "delete", destination: nil)
            )
            Haptics.light()
            await fetchEntries(silent: true)
        } catch {
            mutationError = error.localizedDescription
        }
    }
}

// MARK: - Native Git Working Tree Changes Tab

private struct WorkspaceGitChangesView: View {
    let device: DeviceInfo
    let agentId: String
    let roots: [WorkspaceRoot]
    let onOpenDiff: (WorkspaceRoot, WorkspaceDiffFile) -> Void

    private struct RepoChanges: Identifiable {
        let summary: WorkspaceGitSummary
        let files: [WorkspaceDiffFile]
        var id: String { summary.root.id }
    }

    @State private var repos: [RepoChanges] = []
    @State private var isLoading = true
    @State private var errorMessage: String?
    @State private var reloadToken = 0

    var body: some View {
        Group {
            if isLoading && repos.isEmpty {
                VStack(spacing: 10) {
                    ProgressView().tint(LeverTheme.inkSecondary)
                    Text("正在读取 Git 变更…")
                        .font(.system(size: 13))
                        .foregroundStyle(LeverTheme.inkTertiary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if let errorMessage, repos.isEmpty {
                VStack(spacing: 12) {
                    Text(errorMessage)
                        .font(.system(size: 13.5))
                        .foregroundStyle(LeverTheme.inkSecondary)
                        .multilineTextAlignment(.center)
                        .padding(.horizontal, 24)
                    Button("重试") { reloadToken &+= 1 }
                        .font(.system(size: 13.5, weight: .semibold))
                        .foregroundStyle(LeverTheme.surface)
                        .padding(.horizontal, 18)
                        .frame(height: 34)
                        .background(LeverTheme.inkPrimary, in: Capsule())
                        .buttonStyle(.plain)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if repos.isEmpty {
                VStack(spacing: 8) {
                    Image(systemName: "arrow.triangle.branch")
                        .font(.system(size: 28, weight: .light))
                        .foregroundStyle(LeverTheme.inkTertiary)
                    Text("当前工作区没有 Git 仓库")
                        .font(.system(size: 14, weight: .medium))
                        .foregroundStyle(LeverTheme.inkSecondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                List {
                    ForEach(repos) { repo in
                        Section {
                            if repo.files.isEmpty {
                                Text("工作区干净，没有未提交的变更")
                                    .font(.system(size: 13.5))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                                    .listRowBackground(LeverTheme.surface)
                            } else {
                                ForEach(repo.files) { file in
                                    Button {
                                        Haptics.light()
                                        onOpenDiff(repo.summary.root, file)
                                    } label: {
                                        HStack(spacing: 10) {
                                            gitStatusBadge(file.status)
                                            VStack(alignment: .leading, spacing: 2) {
                                                Text((file.path as NSString).lastPathComponent)
                                                    .font(.system(size: 14.5, weight: .medium))
                                                    .foregroundStyle(LeverTheme.inkPrimary)
                                                    .lineLimit(1)
                                                Text(file.path)
                                                    .font(.system(size: 11.5, design: .monospaced))
                                                    .foregroundStyle(LeverTheme.inkTertiary)
                                                    .lineLimit(1)
                                            }
                                            Spacer(minLength: 4)
                                            if file.binary == true {
                                                Text("二进制")
                                                    .font(.system(size: 11))
                                                    .foregroundStyle(LeverTheme.inkTertiary)
                                            } else {
                                                HStack(spacing: 5) {
                                                    if file.additions > 0 {
                                                        Text("+\(file.additions)")
                                                            .foregroundStyle(LeverTheme.runningEmerald)
                                                    }
                                                    if file.deletions > 0 {
                                                        Text("−\(file.deletions)")
                                                            .foregroundStyle(LeverTheme.unreadRed)
                                                    }
                                                }
                                                .font(.system(size: 11.5, weight: .medium, design: .monospaced).monospacedDigit())
                                            }
                                            Image(systemName: "chevron.right")
                                                .font(.system(size: 11, weight: .semibold))
                                                .foregroundStyle(LeverTheme.inkTertiary.opacity(0.6))
                                        }
                                        .contentShape(Rectangle())
                                    }
                                    .buttonStyle(.plain)
                                    .listRowBackground(LeverTheme.surface)
                                }
                            }
                        } header: {
                            HStack(spacing: 6) {
                                Image(systemName: "arrow.triangle.branch")
                                    .font(.system(size: 11))
                                Text(repo.summary.root.displayName)
                                    .font(.system(size: 12.5, weight: .semibold))
                                if let branch = repo.summary.branch, !branch.isEmpty {
                                    Text(branch)
                                        .font(.system(size: 11.5, design: .monospaced))
                                        .padding(.horizontal, 6)
                                        .padding(.vertical, 1.5)
                                        .background(LeverTheme.surfaceInset, in: Capsule())
                                }
                                Spacer()
                                if repo.summary.files > 0 {
                                    Text("\(repo.summary.files) 文件")
                                        .font(.system(size: 11.5).monospacedDigit())
                                }
                            }
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .textCase(nil)
                        }
                    }
                }
                .listStyle(.insetGrouped)
                .scrollContentBackground(.hidden)
                .background(LeverTheme.canvas)
                .refreshable {
                    await loadChanges(silent: true)
                }
            }
        }
        .background(LeverTheme.canvas)
        .task(id: reloadToken) {
            await loadChanges(silent: false)
        }
    }

    private func gitStatusBadge(_ status: String) -> some View {
        let letter: String
        let color: Color
        switch status.lowercased() {
        case "added", "a", "untracked", "?":
            letter = status.lowercased().hasPrefix("u") || status == "?" ? "?" : "A"
            color = LeverTheme.runningEmerald
        case "deleted", "d":
            letter = "D"
            color = LeverTheme.unreadRed
        case "renamed", "r":
            letter = "R"
            color = LeverTheme.approvalAmber
        default:
            letter = "M"
            color = LeverTheme.inkSecondary
        }
        return Text(letter)
            .font(.system(size: 11, weight: .bold, design: .monospaced))
            .foregroundStyle(color)
            .frame(width: 22, height: 22)
            .background(color.opacity(0.12), in: RoundedRectangle(cornerRadius: 6, style: .continuous))
    }

    private func loadChanges(silent: Bool) async {
        if !silent { isLoading = true }
        errorMessage = nil
        do {
            let summaryPath = WorkspaceAPI.agentPath(device: device.id, agent: agentId, resource: "git-summary")
            let summaries: [WorkspaceGitSummary] = try await LeverBridge.shared.request("GET", path: summaryPath)
            var loaded: [RepoChanges] = []
            for s in summaries {
                let diffPath = WorkspaceAPI.agentPath(
                    device: device.id,
                    agent: agentId,
                    resource: "diff",
                    query: [("root", s.root.id), ("mode", "working")]
                )
                let diff: WorkspaceDiffResult = try await LeverBridge.shared.request("GET", path: diffPath)
                var files = diff.files ?? []
                let known = Set(files.map(\.path))
                for u in diff.untracked ?? [] where !known.contains(u) {
                    files.append(WorkspaceDiffFile(path: u, status: "untracked", additions: 0, deletions: 0, binary: nil))
                }
                loaded.append(RepoChanges(summary: s, files: files))
            }
            guard !Task.isCancelled else { return }
            repos = loaded
            isLoading = false
        } catch {
            if !Task.isCancelled {
                errorMessage = error.localizedDescription
                isLoading = false
            }
        }
    }
}

// MARK: - Single File Working Diff View

private struct WorkspaceWorkingDiffView: View {
    let device: DeviceInfo
    let agentId: String
    let root: WorkspaceRoot
    let file: WorkspaceDiffFile
    let onOpenFile: () -> Void

    @State private var patch: String?
    @State private var errorMessage: String?
    @State private var retryToken = 0

    var body: some View {
        Group {
            if let errorMessage {
                VStack(spacing: 12) {
                    Text(errorMessage)
                        .font(.system(size: 13.5))
                        .foregroundStyle(LeverTheme.inkSecondary)
                        .multilineTextAlignment(.center)
                        .padding(.horizontal, 24)
                    if file.binary != true {
                        Button("重试") { retryToken &+= 1 }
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
                UnifiedDiffView(patch: patch, emptyMessage: "此文件当前没有工作区文本差异")
            } else {
                ProgressView("正在读取差异…")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(LeverTheme.canvas)
            }
        }
        .navigationTitle((file.path as NSString).lastPathComponent)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button {
                    Haptics.light()
                    onOpenFile()
                } label: {
                    Image(systemName: "doc.text")
                        .font(.system(size: 14, weight: .medium))
                }
                .accessibilityLabel("打开原文件")
            }
        }
        .task(id: retryToken) {
            if file.binary == true {
                errorMessage = "二进制文件没有文本差异"
                return
            }
            errorMessage = nil
            do {
                let path = WorkspaceAPI.agentPath(
                    device: device.id,
                    agent: agentId,
                    resource: "diff",
                    query: [("root", root.id), ("mode", "working"), ("path", file.path)]
                )
                let result: WorkspaceDiffResult = try await LeverBridge.shared.request("GET", path: path)
                if !Task.isCancelled { patch = result.patch }
            } catch {
                if !Task.isCancelled { errorMessage = error.localizedDescription }
            }
        }
    }
}

private struct ConditionalNavigationTitle: ViewModifier {
    let title: String?

    func body(content: Content) -> some View {
        if let title {
            content.navigationTitle(title)
        } else {
            content
        }
    }
}
