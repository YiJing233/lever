import SwiftUI

struct RemoteDirectoryPickerView: View {
    @Environment(\.dismiss) private var dismiss
    let store: LeverStore
    let deviceId: String

    @Binding var selectedProjectId: String?
    @Binding var selectedProjectName: String?
    @Binding var selectedRoots: [PeerRootInput]
    @Binding var primaryRootId: String

    @State private var mode: String = "browse" // "project" | "browse"
    @State private var projects: [AdminProjectChoice] = []
    @State private var browseRoots: [AdminBrowseRoot] = []
    @State private var isLoading = true
    @State private var loadError: String?

    @State private var activeBrowseRoot: AdminBrowseRoot?
    @State private var pathSegments: [String] = []
    @State private var entries: [AdminFileEntry] = []
    @State private var isLoadingDir = false
    @State private var showingFolderBrowser = false

    private var currentRelativePath: String {
        pathSegments.joined(separator: "/")
    }

    var body: some View {
        NavigationStack {
            Group {
                if isLoading {
                    VStack(spacing: 10) {
                        ProgressView()
                        Text(L("正在读取远程目录…", "Loading remote directories…"))
                            .font(.system(size: 13))
                            .foregroundStyle(LeverTheme.inkSecondary)
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                } else {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 18) {
                            if !projects.isEmpty && !browseRoots.isEmpty {
                                modeBar
                            }

                            if let loadError, !loadError.isEmpty {
                                Text(loadError)
                                    .font(.system(size: 13))
                                    .foregroundStyle(LeverTheme.unreadRed)
                            }

                            if mode == "project" && !projects.isEmpty {
                                projectsSection
                            } else {
                                customRootsSection
                            }
                        }
                        .padding(.horizontal, 18)
                        .padding(.top, 12)
                        .padding(.bottom, 32)
                    }
                }
            }
            .background(LeverTheme.canvas.ignoresSafeArea())
            .navigationTitle(L("工作目录", "Working Directory"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button(L("完成", "Done")) {
                        dismiss()
                    }
                    .font(.system(size: 15, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkPrimary)
                }
            }
            .task {
                await loadMetadata()
            }
            .sheet(isPresented: $showingFolderBrowser) {
                folderBrowserSheet
            }
        }
        .presentationDetents([.fraction(0.76), .large])
        .presentationDragIndicator(.visible)
    }

    private var modeBar: some View {
        HStack(spacing: 4) {
            ForEach([("browse", L("指定目录", "Folder")), ("project", L("共享项目", "Shared Project"))], id: \.0) { item in
                let active = mode == item.0
                Button {
                    Haptics.light()
                    mode = item.0
                } label: {
                    Text(item.1)
                        .font(.system(size: 13, weight: active ? .semibold : .medium))
                        .foregroundStyle(active ? LeverTheme.inkPrimary : LeverTheme.inkSecondary)
                        .frame(maxWidth: .infinity)
                        .frame(height: 32)
                        .background(
                            RoundedRectangle(cornerRadius: 8, style: .continuous)
                                .fill(active ? LeverTheme.segmentedThumb : Color.clear)
                        )
                }
                .buttonStyle(.plain)
            }
        }
        .padding(3)
        .background(
            RoundedRectangle(cornerRadius: 10, style: .continuous)
                .fill(LeverTheme.surfaceInset)
        )
    }

    private var projectsSection: some View {
        VStack(spacing: 8) {
            ForEach(projects) { proj in
                let isSelected = selectedProjectId == proj.id
                Button {
                    Haptics.light()
                    selectedProjectId = proj.id
                    selectedProjectName = proj.name
                    if let roots = proj.roots, !roots.isEmpty {
                        selectedRoots = roots.map { r in
                            PeerRootInput(id: r.id, path: r.path, displayLabel: r.displayName)
                        }
                        primaryRootId = proj.primaryRootId ?? roots[0].id
                    }
                } label: {
                    HStack(spacing: 12) {
                        Image(systemName: "folder.badge.gearshape")
                            .font(.system(size: 16, weight: .medium))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .frame(width: 24)
                        VStack(alignment: .leading, spacing: 3) {
                            Text(proj.name)
                                .font(.system(size: 15, weight: .medium))
                                .foregroundStyle(LeverTheme.inkPrimary)
                            if let roots = proj.roots, !roots.isEmpty {
                                Text(roots.map(\.displayName).joined(separator: " · "))
                                    .font(.system(size: 12))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                                    .lineLimit(1)
                            }
                        }
                        Spacer()
                        if isSelected {
                            Image(systemName: "checkmark")
                                .font(.system(size: 14, weight: .semibold))
                                .foregroundStyle(LeverTheme.inkPrimary)
                        }
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 12)
                    .background(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .fill(LeverTheme.surface)
                            .overlay(
                                RoundedRectangle(cornerRadius: 12, style: .continuous)
                                    .strokeBorder(isSelected ? LeverTheme.inkPrimary.opacity(0.45) : LeverTheme.hairline, lineWidth: isSelected ? 1 : 0.5)
                            )
                    )
                }
                .buttonStyle(.plain)
            }
        }
    }

    private var customRootsSection: some View {
        VStack(alignment: .leading, spacing: 12) {
            if !selectedRoots.isEmpty {
                VStack(spacing: 0) {
                    ForEach(Array(selectedRoots.enumerated()), id: \.element.id) { idx, root in
                        let isPrimary = root.id == primaryRootId || (selectedRoots.count == 1 && idx == 0)
                        HStack(spacing: 10) {
                            Button {
                                Haptics.light()
                                selectedProjectId = nil
                                selectedProjectName = nil
                                primaryRootId = root.id
                            } label: {
                                Image(systemName: isPrimary ? "checkmark.circle.fill" : "circle")
                                    .font(.system(size: 16))
                                    .foregroundStyle(isPrimary ? LeverTheme.inkPrimary : LeverTheme.inkTertiary)
                            }
                            .buttonStyle(.plain)

                            VStack(alignment: .leading, spacing: 2) {
                                HStack(spacing: 6) {
                                    Text(root.displayLabel.isEmpty ? (root.directory ?? root.path ?? root.id) : root.displayLabel)
                                        .font(.system(size: 14, weight: .medium))
                                        .foregroundStyle(LeverTheme.inkPrimary)
                                        .lineLimit(1)
                                    if isPrimary && selectedRoots.count > 1 {
                                        Text(L("主目录", "Primary"))
                                            .font(.system(size: 10, weight: .semibold))
                                            .foregroundStyle(LeverTheme.inkSecondary)
                                            .padding(.horizontal, 6)
                                            .padding(.vertical, 2)
                                            .background(Capsule().fill(LeverTheme.surfaceInset))
                                    }
                                }
                                if let full = root.path, !full.isEmpty {
                                    Text(full)
                                        .font(.system(size: 11, design: .monospaced))
                                        .foregroundStyle(LeverTheme.inkTertiary)
                                        .lineLimit(1)
                                        .truncationMode(.middle)
                                }
                            }

                            Spacer()

                            if selectedRoots.count > 1 || !browseRoots.isEmpty {
                                Button {
                                    Haptics.light()
                                    selectedProjectId = nil
                                    selectedProjectName = nil
                                    selectedRoots.removeAll { $0.id == root.id }
                                    if primaryRootId == root.id, let first = selectedRoots.first {
                                        primaryRootId = first.id
                                    }
                                } label: {
                                    Image(systemName: "minus.circle.fill")
                                        .font(.system(size: 16))
                                        .foregroundStyle(LeverTheme.inkTertiary)
                                }
                                .buttonStyle(.plain)
                            }
                        }
                        .padding(.horizontal, 14)
                        .padding(.vertical, 11)

                        if idx < selectedRoots.count - 1 {
                            Divider()
                                .overlay(LeverTheme.hairline)
                                .padding(.leading, 40)
                        }
                    }
                }
                .background(
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .fill(LeverTheme.surface)
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                        )
                )
            }

            if !browseRoots.isEmpty {
                Button {
                    Haptics.light()
                    activeBrowseRoot = browseRoots.count == 1 ? browseRoots[0] : nil
                    pathSegments = []
                    entries = []
                    showingFolderBrowser = true
                    if let first = activeBrowseRoot {
                        Task { await loadDirectory(root: first, segments: []) }
                    }
                } label: {
                    HStack(spacing: 8) {
                        Image(systemName: "plus")
                            .font(.system(size: 14, weight: .semibold))
                        Text(selectedRoots.isEmpty ? L("浏览远程工作目录", "Browse Remote Folders") : L("添加工作目录", "Add Working Directory"))
                            .font(.system(size: 14, weight: .medium))
                    }
                    .foregroundStyle(LeverTheme.inkPrimary)
                    .frame(maxWidth: .infinity)
                    .frame(height: 42)
                    .background(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .fill(LeverTheme.surface)
                            .overlay(
                                RoundedRectangle(cornerRadius: 12, style: .continuous)
                                    .strokeBorder(LeverTheme.hairlineStrong, lineWidth: 0.5)
                            )
                    )
                }
                .buttonStyle(.plain)
            } else if projects.isEmpty && selectedRoots.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    Text(L("尚未配置允许浏览的远程目录", "No browsable remote folders configured"))
                        .font(.system(size: 14, weight: .semibold))
                        .foregroundStyle(LeverTheme.inkPrimary)
                    Text(L("请在桌面端「设置 → 远程与设备」添加允许远程浏览的根目录，或先创建一个共享项目。", "Add browsable root directories in Lever Desktop under Settings → Remote & Devices, or create a shared project first."))
                        .font(.system(size: 13))
                        .foregroundStyle(LeverTheme.inkSecondary)
                }
                .padding(14)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .fill(LeverTheme.surface)
                        .overlay(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                        )
                )
            }
        }
    }

    private var folderBrowserSheet: some View {
        NavigationStack {
            VStack(spacing: 0) {
                if let root = activeBrowseRoot {
                    breadcrumbBar(root: root)
                    Divider().overlay(LeverTheme.hairline)

                    if isLoadingDir {
                        Spacer()
                        ProgressView()
                        Spacer()
                    } else {
                        let dirs = entries.filter(\.directory)
                        if dirs.isEmpty {
                            VStack(spacing: 6) {
                                Image(systemName: "folder")
                                    .font(.system(size: 24))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                                Text(L("当前目录下没有子文件夹", "No subfolders in this directory"))
                                    .font(.system(size: 13))
                                    .foregroundStyle(LeverTheme.inkSecondary)
                            }
                            .frame(maxWidth: .infinity, maxHeight: .infinity)
                        } else {
                            List {
                                ForEach(dirs) { dir in
                                    Button {
                                        Haptics.light()
                                        let next = pathSegments + [dir.name]
                                        pathSegments = next
                                        Task { await loadDirectory(root: root, segments: next) }
                                    } label: {
                                        HStack(spacing: 10) {
                                            Image(systemName: "folder.fill")
                                                .font(.system(size: 15))
                                                .foregroundStyle(LeverTheme.inkSecondary)
                                            Text(dir.name)
                                                .font(.system(size: 15))
                                                .foregroundStyle(LeverTheme.inkPrimary)
                                            Spacer()
                                            Image(systemName: "chevron.right")
                                                .font(.system(size: 12, weight: .semibold))
                                                .foregroundStyle(LeverTheme.inkTertiary)
                                        }
                                    }
                                    .listRowBackground(LeverTheme.surface)
                                }
                            }
                            .listStyle(.insetGrouped)
                            .scrollContentBackground(.hidden)
                        }
                    }

                    VStack(spacing: 0) {
                        Divider().overlay(LeverTheme.hairline)
                        Button {
                            Haptics.medium()
                            confirmCurrentFolder(root: root)
                        } label: {
                            let labelName = pathSegments.last ?? root.name
                            Text(L("选定「\(labelName)」", "Select \"\(labelName)\""))
                                .font(.system(size: 15, weight: .semibold))
                                .foregroundStyle(LeverTheme.canvas)
                                .frame(maxWidth: .infinity)
                                .frame(height: 44)
                                .background(
                                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                                        .fill(LeverTheme.inkPrimary)
                                )
                        }
                        .buttonStyle(.plain)
                        .padding(.horizontal, 18)
                        .padding(.vertical, 12)
                    }
                    .background(LeverTheme.surface)
                } else {
                    List {
                        ForEach(browseRoots) { root in
                            Button {
                                Haptics.light()
                                activeBrowseRoot = root
                                pathSegments = []
                                Task { await loadDirectory(root: root, segments: []) }
                            } label: {
                                HStack(spacing: 10) {
                                    Image(systemName: "externaldrive.fill")
                                        .font(.system(size: 15))
                                        .foregroundStyle(LeverTheme.inkSecondary)
                                    Text(root.name)
                                        .font(.system(size: 15, weight: .medium))
                                        .foregroundStyle(LeverTheme.inkPrimary)
                                    Spacer()
                                    Image(systemName: "chevron.right")
                                        .font(.system(size: 12, weight: .semibold))
                                        .foregroundStyle(LeverTheme.inkTertiary)
                                }
                            }
                            .listRowBackground(LeverTheme.surface)
                        }
                    }
                    .listStyle(.insetGrouped)
                    .scrollContentBackground(.hidden)
                }
            }
            .background(LeverTheme.canvas.ignoresSafeArea())
            .navigationTitle(L("选择目录", "Choose Folder"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    if activeBrowseRoot != nil && browseRoots.count > 1 {
                        Button(L("根目录", "Roots")) {
                            activeBrowseRoot = nil
                            pathSegments = []
                            entries = []
                        }
                        .font(.system(size: 14))
                        .foregroundStyle(LeverTheme.inkSecondary)
                    }
                }
                ToolbarItem(placement: .topBarTrailing) {
                    Button(L("取消", "Cancel")) {
                        showingFolderBrowser = false
                    }
                    .font(.system(size: 14))
                    .foregroundStyle(LeverTheme.inkSecondary)
                }
            }
        }
        .presentationDetents([.large])
    }

    private func breadcrumbBar(root: AdminBrowseRoot) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 6) {
                Button {
                    guard !pathSegments.isEmpty else { return }
                    Haptics.light()
                    pathSegments = []
                    Task { await loadDirectory(root: root, segments: []) }
                } label: {
                    Text(root.name)
                        .font(.system(size: 13, weight: pathSegments.isEmpty ? .semibold : .regular))
                        .foregroundStyle(pathSegments.isEmpty ? LeverTheme.inkPrimary : LeverTheme.inkSecondary)
                }
                .buttonStyle(.plain)

                ForEach(Array(pathSegments.enumerated()), id: \.offset) { idx, seg in
                    Image(systemName: "chevron.right")
                        .font(.system(size: 10, weight: .semibold))
                        .foregroundStyle(LeverTheme.inkTertiary)
                    Button {
                        let next = Array(pathSegments.prefix(idx + 1))
                        guard next != pathSegments else { return }
                        Haptics.light()
                        pathSegments = next
                        Task { await loadDirectory(root: root, segments: next) }
                    } label: {
                        Text(seg)
                            .font(.system(size: 13, weight: idx == pathSegments.count - 1 ? .semibold : .regular))
                            .foregroundStyle(idx == pathSegments.count - 1 ? LeverTheme.inkPrimary : LeverTheme.inkSecondary)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 10)
        }
        .background(LeverTheme.surface)
    }

    @MainActor
    private func loadMetadata() async {
        isLoading = true
        loadError = nil
        defer { isLoading = false }
        async let fetchedProjects = try? store.fetchAdminProjects(deviceId: deviceId)
        async let fetchedRoots = try? store.fetchBrowseRoots(deviceId: deviceId)
        let (pList, rList) = await (fetchedProjects, fetchedRoots)
        projects = pList ?? []
        browseRoots = rList ?? []

        if selectedProjectId?.isEmpty == false,
           let match = projects.first(where: { $0.id == selectedProjectId }) {
            selectedProjectName = match.name
            mode = "project"
        } else if browseRoots.isEmpty && !projects.isEmpty && selectedRoots.isEmpty {
            mode = "project"
        } else {
            mode = "browse"
        }
    }

    @MainActor
    private func loadDirectory(root: AdminBrowseRoot, segments: [String]) async {
        isLoadingDir = true
        loadError = nil
        defer { isLoadingDir = false }
        do {
            let rel = segments.joined(separator: "/")
            entries = try await store.browseRemoteDirectory(deviceId: deviceId, rootId: root.id, path: rel)
        } catch {
            loadError = error.localizedDescription
            entries = []
        }
    }

    private func confirmCurrentFolder(root: AdminBrowseRoot) {
        selectedProjectId = nil
        selectedProjectName = nil
        let rel = currentRelativePath
        let display = rel.isEmpty ? root.name : "\(root.name)/\(rel)"
        let resolvedPath: String? = {
            guard let base = root.path, !base.isEmpty else { return nil }
            let cleanRel = rel.trimmingCharacters(in: CharacterSet(charactersIn: "/\\"))
            if cleanRel.isEmpty { return base }
            var trimmedBase = base
            while trimmedBase.count > 1 && (trimmedBase.hasSuffix("/") || trimmedBase.hasSuffix("\\")) {
                trimmedBase.removeLast()
            }
            return trimmedBase == "/" ? "/\(cleanRel)" : "\(trimmedBase)/\(cleanRel)"
        }()
        let exists = selectedRoots.contains {
            ($0.rootId == root.id && ($0.directory ?? "") == rel) ||
            (resolvedPath != nil && $0.path == resolvedPath)
        }
        if !exists {
            let newId = selectedRoots.isEmpty ? "root" : UUID().uuidString.lowercased()
            let added = PeerRootInput(
                id: newId,
                rootId: root.id,
                directory: rel,
                path: resolvedPath,
                displayLabel: display
            )
            selectedRoots.append(added)
            if selectedRoots.count == 1 || primaryRootId.isEmpty {
                primaryRootId = newId
            }
        }
        showingFolderBrowser = false
    }
}
