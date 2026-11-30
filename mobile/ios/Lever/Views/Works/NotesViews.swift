import Nuke
import PhotosUI
import SwiftUI
import UIKit
import WebKit

/// Notes of the selected devices, supporting project filtering, task progress telemetry,
/// 120Hz swipe actions, and archive/trash lifecycle.
struct NotesListView: View {
    @Bindable var works: WorksStore
    let devices: [String]
    var search: String = ""
    var topContentPadding: CGFloat = 0
    var onScrollYChange: ((CGFloat) -> Void)? = nil
    var externalSwipeCoordinator: SwipeRowCoordinator? = nil
    let open: (NoteRoute) -> Void
    var onCreateNote: (() -> Void)? = nil

    @State private var stateFilter = "active"
    @State private var projectFilter: String? = nil
    @State private var localSwipeCoordinator = SwipeRowCoordinator()

    private var swipeCoordinator: SwipeRowCoordinator {
        externalSwipeCoordinator ?? localSwipeCoordinator
    }

    private var term: String { search.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() }

    private var archivedCount: Int {
        devices.reduce(0) { $0 + (works.works[$1]?.notes.filter { $0.state == "archived" }.count ?? 0) }
    }

    private var deletedCount: Int {
        devices.reduce(0) { $0 + (works.works[$1]?.notes.filter { $0.state == "deleted" }.count ?? 0) }
    }

    private var hasNonActive: Bool {
        archivedCount > 0 || deletedCount > 0 || stateFilter != "active"
    }

    private var notesErrors: [(deviceName: String?, message: String)] {
        devices.compactMap { dev in
            guard let err = works.works[dev]?.notesError?.trimmingCharacters(in: .whitespacesAndNewlines),
                  !err.isEmpty else { return nil }
            let name = devices.count > 1 ? works.device(dev)?.name : nil
            return (name, err)
        }
    }

    private var stateScopedNotes: [(device: String, note: TaskNoteSummary)] {
        devices.flatMap { device in
            (works.works[device]?.notes ?? [])
                .filter { $0.state == stateFilter }
                .map { (device, $0) }
        }
        .filter { works.matchesNoteSearch($0.device, $0.note, term: term) }
    }

    private var availableProjects: [String] {
        var seen = Set<String>()
        for entry in stateScopedNotes {
            let key = WorksStore.key(entry.device, entry.note.id)
            if let raw = (works.drafts[key]?.project ?? entry.note.project)?.trimmingCharacters(in: .whitespacesAndNewlines),
               !raw.isEmpty {
                seen.insert(raw)
            }
        }
        return seen.sorted { $0.localizedStandardCompare($1) == .orderedAscending }
    }

    private var activeProjectFilter: String? {
        guard let projectFilter, availableProjects.contains(projectFilter) else { return nil }
        return projectFilter
    }

    private var notes: [(device: String, note: TaskNoteSummary)] {
        guard let proj = activeProjectFilter else { return stateScopedNotes }
        return stateScopedNotes.filter { entry in
            let key = WorksStore.key(entry.device, entry.note.id)
            let resolved = (works.drafts[key]?.project ?? entry.note.project)?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            return resolved == proj
        }
    }

    var body: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0) {
                if !notesErrors.isEmpty {
                    VStack(alignment: .leading, spacing: 8) {
                        ForEach(Array(notesErrors.enumerated()), id: \.offset) { _, item in
                            HStack(alignment: .top, spacing: 8) {
                                Image(systemName: "exclamationmark.triangle.fill")
                                    .font(.system(size: 13))
                                    .foregroundStyle(LeverTheme.approvalAmber)
                                    .padding(.top, 1)
                                Text(item.deviceName.map { "\($0)：\(item.message)" } ?? item.message)
                                    .font(.system(size: 12.5))
                                    .foregroundStyle(LeverTheme.inkSecondary)
                            }
                            .padding(.horizontal, 12)
                            .padding(.vertical, 10)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(LeverTheme.approvalAmberSoft, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                        }
                    }
                    .padding(.horizontal, 16)
                    .padding(.top, 6)
                    .padding(.bottom, 6)
                }

                if hasNonActive || !availableProjects.isEmpty {
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 7) {
                            if hasNonActive {
                                noteStatePill("活跃", tag: "active", count: nil)
                                if archivedCount > 0 || stateFilter == "archived" {
                                    noteStatePill("已归档", tag: "archived", count: archivedCount)
                                }
                                if deletedCount > 0 || stateFilter == "deleted" {
                                    noteStatePill("最近删除", tag: "deleted", count: deletedCount)
                                }
                            }

                            if hasNonActive && !availableProjects.isEmpty {
                                Rectangle()
                                    .fill(LeverTheme.hairlineStrong)
                                    .frame(width: 1, height: 16)
                                    .padding(.horizontal, 2)
                            }

                            if !availableProjects.isEmpty {
                                if !hasNonActive {
                                    projectPill(label: "全部", value: nil)
                                }
                                ForEach(availableProjects, id: \.self) { proj in
                                    projectPill(label: "#\(proj)", value: proj)
                                }
                            }
                        }
                        .padding(.horizontal, 16)
                    }
                    .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
                    .padding(.top, 4)
                    .padding(.bottom, 10)
                }

                if notes.isEmpty {
                    emptyNotesView
                        .padding(.top, 48)
                        .padding(.horizontal, 20)
                } else {
                    let lastNoteKey = notes.last.map { WorksStore.key($0.device, $0.note.id) }

                    Rectangle()
                        .fill(LeverTheme.hairline)
                        .frame(height: 0.5)
                        .padding(.top, (hasNonActive || !availableProjects.isEmpty) ? 0 : 4)

                    ForEach(notes, id: \.note.id) { entry in
                        let rowKey = WorksStore.key(entry.device, entry.note.id)
                        SwipeableAgentRow(
                            rowId: rowKey,
                            coordinator: swipeCoordinator,
                            style: .standard,
                            leadingActions: [],
                            trailingActions: trailingSwipeActions(for: entry)
                        ) {
                            noteRow(entry)
                        }

                        if rowKey != lastNoteKey {
                            Rectangle()
                                .fill(LeverTheme.hairline)
                                .frame(height: 0.5)
                                .padding(.leading, 58)
                                .background(LeverTheme.surface)
                        }
                    }

                    Rectangle()
                        .fill(LeverTheme.hairline)
                        .frame(height: 0.5)
                }
            }
            .padding(.top, topContentPadding)
            .padding(.bottom, 28)
        }
        .scrollDismissesKeyboard(.interactively)
        .onScrollGeometryChange(for: CGFloat.self) { geo in
            let scrollY = geo.contentOffset.y + geo.contentInsets.top
            if scrollY < 0 {
                return max(-120, scrollY)
            }
            guard geo.contentSize.height > geo.containerSize.height + 12 else { return 0 }
            return min(max(topContentPadding, 40) + 12, scrollY)
        } action: { _, clampedY in
            onScrollYChange?(clampedY)
        }
        .onScrollPhaseChange { _, newPhase in
            if newPhase == .interacting {
                swipeCoordinator.closeOpenRow()
            }
        }
        .refreshable {
            swipeCoordinator.closeOpenRow()
            await works.refresh(forceReconnect: true)
        }
    }

    private func trailingSwipeActions(for entry: (device: String, note: TaskNoteSummary)) -> [SwipeActionItem] {
        let canManage = entry.note.markdown != true && works.canEditNotes(entry.device)
        guard canManage else { return [] }
        if entry.note.state == "active" {
            return [
                SwipeActionItem(
                    id: "archive",
                    title: "归档",
                    systemImage: "archivebox.fill",
                    background: LeverTheme.inkPrimary,
                    foreground: LeverTheme.surface,
                    action: {
                        withAnimation(.spring(response: 0.28, dampingFraction: 0.88)) {
                            works.setNoteState(entry.device, entry.note.id, state: "archived")
                        }
                    }
                ),
                SwipeActionItem(
                    id: "trash",
                    title: "删除",
                    systemImage: "trash.fill",
                    background: LeverTheme.unreadRed,
                    foreground: .white,
                    labelColor: LeverTheme.unreadRed,
                    action: {
                        withAnimation(.spring(response: 0.28, dampingFraction: 0.88)) {
                            works.setNoteState(entry.device, entry.note.id, state: "deleted")
                        }
                    }
                ),
            ]
        } else {
            return [
                SwipeActionItem(
                    id: "restore",
                    title: "恢复",
                    fullSwipeTitle: "松手恢复",
                    systemImage: "arrow.uturn.backward",
                    background: LeverTheme.inkPrimary,
                    foreground: LeverTheme.surface,
                    fullSwipeBehavior: .returnHome,
                    action: {
                        withAnimation(.spring(response: 0.28, dampingFraction: 0.88)) {
                            works.setNoteState(entry.device, entry.note.id, state: "active")
                        }
                    }
                ),
            ]
        }
    }

    private func noteStatePill(_ label: String, tag: String, count: Int?) -> some View {
        let active = stateFilter == tag
        return Button {
            Haptics.light()
            swipeCoordinator.closeOpenRow()
            withAnimation(.spring(response: 0.25, dampingFraction: 0.86)) {
                stateFilter = tag
                projectFilter = nil
            }
        } label: {
            HStack(spacing: 4.5) {
                Text(label)
                    .font(.system(size: 12.5, weight: active ? .semibold : .medium))
                if let count, count > 0 {
                    Text("\(count)")
                        .font(.system(size: 11, weight: .semibold).monospacedDigit())
                        .opacity(active ? 0.85 : 0.65)
                }
            }
            .foregroundStyle(active ? LeverTheme.canvas : LeverTheme.inkPrimary)
            .padding(.horizontal, 12)
            .frame(height: 30)
            .background(
                Capsule()
                    .fill(active ? LeverTheme.inkPrimary : LeverTheme.surface)
                    .overlay(Capsule().strokeBorder(active ? Color.clear : LeverTheme.hairline, lineWidth: 0.5))
            )
        }
        .buttonStyle(.plain)
    }

    private func projectPill(label: String, value: String?) -> some View {
        let active = activeProjectFilter == value
        return Button {
            Haptics.light()
            swipeCoordinator.closeOpenRow()
            withAnimation(.spring(response: 0.25, dampingFraction: 0.86)) {
                projectFilter = (active && value != nil) ? nil : value
            }
        } label: {
            Text(label)
                .font(.system(size: 12.5, weight: active ? .semibold : .medium))
                .foregroundStyle(active ? LeverTheme.canvas : LeverTheme.inkSecondary)
                .padding(.horizontal, 11)
                .frame(height: 30)
                .background(
                    Capsule()
                        .fill(active ? LeverTheme.inkPrimary : LeverTheme.surface)
                        .overlay(Capsule().strokeBorder(active ? Color.clear : LeverTheme.hairline, lineWidth: 0.5))
                )
        }
        .buttonStyle(.plain)
    }

    private func noteRow(_ entry: (device: String, note: TaskNoteSummary)) -> some View {
        let key = WorksStore.key(entry.device, entry.note.id)
        let rawTitle = works.drafts[key]?.title ?? entry.note.title
        let trimmedTitle = rawTitle.trimmingCharacters(in: .whitespacesAndNewlines)
        let shownTitle = trimmedTitle.isEmpty ? "未命名笔记" : trimmedTitle
        let shownProject = (works.drafts[key]?.project ?? entry.note.project)?.trimmingCharacters(in: .whitespacesAndNewlines)
        let snippet = works.noteBodySnippet(entry.device, entry.note.id, matching: term)
        let previewLine = (snippet != nil && snippet != shownTitle)
            ? snippet
            : works.noteFirstPreviewLine(entry.device, entry.note.id, excludingTitle: shownTitle)
        let stats = works.noteTaskStats(entry.device, noteId: entry.note.id)
        let canManage = entry.note.markdown != true && works.canEditNotes(entry.device)
        let folderName: String? = {
            guard let dir = entry.note.directory?.trimmingCharacters(in: .whitespacesAndNewlines), !dir.isEmpty else {
                return nil
            }
            return dir
        }()

        return Button {
            Haptics.light()
            swipeCoordinator.closeOpenRow()
            open(NoteRoute(deviceId: entry.device, noteId: entry.note.id))
        } label: {
            HStack(alignment: .center, spacing: 12) {
                ZStack {
                    RoundedRectangle(cornerRadius: 9, style: .continuous)
                        .fill(LeverTheme.surfaceInset)
                        .frame(width: 34, height: 34)
                    Image(systemName: entry.note.markdown == true ? "doc.plaintext" : "doc.text")
                        .font(.system(size: 14.5, weight: .medium))
                        .foregroundStyle(
                            stats.running > 0
                                ? LeverTheme.runningEmerald
                                : (stats.attention > 0 || stats.review > 0 ? LeverTheme.approvalAmber : LeverTheme.inkSecondary)
                        )
                }

                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 6) {
                        Text(shownTitle)
                            .font(.system(size: 15.5, weight: .medium))
                            .foregroundStyle(LeverTheme.inkPrimary)
                            .lineLimit(1)

                        if entry.note.conflict != nil || works.drafts[key]?.conflict == true {
                            WorkbenchStatusPill(text: "冲突", tone: .danger)
                        } else if stats.attention > 0 {
                            WorkbenchStatusPill(text: "需处理", showDot: true, tone: .danger)
                        } else if stats.review > 0 {
                            WorkbenchStatusPill(text: "待验收", showDot: true, tone: .attention)
                        } else if stats.running > 0 {
                            WorkbenchStatusPill(text: "\(stats.running) 运行中", showDot: true, tone: .running)
                        } else if works.drafts[key] != nil {
                            WorkbenchStatusPill(text: "待同步", showDot: true, tone: .neutral)
                        }

                        Spacer(minLength: 4)
                    }

                    if let previewLine, !previewLine.isEmpty {
                        Text(previewLine)
                            .font(.system(size: 13))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .lineLimit(1)
                    }

                    let hasFooter = stats.total > 0
                        || entry.note.markdown == true
                        || (shownProject?.isEmpty == false)
                        || folderName != nil
                        || (devices.count > 1 && works.device(entry.device) != nil)

                    if hasFooter {
                        HStack(spacing: 7) {
                            if stats.total > 0 {
                                HStack(spacing: 3) {
                                    Image(systemName: stats.done == stats.total ? "checkmark.circle.fill" : "checklist")
                                        .font(.system(size: 10.5, weight: .semibold))
                                    Text("\(stats.done)/\(stats.total)")
                                        .monospacedDigit()
                                }
                                .foregroundStyle(
                                    stats.done == stats.total
                                        ? LeverTheme.runningEmerald
                                        : LeverTheme.inkSecondary
                                )
                            }

                            if entry.note.markdown == true {
                                Text("Markdown")
                            }

                            if let project = shownProject, !project.isEmpty {
                                Text("#\(project)")
                            }

                            if let folderName {
                                HStack(spacing: 2.5) {
                                    Image(systemName: "folder")
                                        .font(.system(size: 9.5))
                                    Text(folderName)
                                }
                            }

                            if devices.count > 1, let devName = works.device(entry.device)?.name {
                                Text(devName)
                            }
                        }
                        .font(.system(size: 11.5, weight: .medium))
                        .foregroundStyle(LeverTheme.inkTertiary)
                        .lineLimit(1)
                    }
                }

                Image(systemName: "chevron.right")
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkTertiary)
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 12)
            .background(LeverTheme.surface)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .contextMenu {
            if canManage {
                if entry.note.state == "active" {
                    Button {
                        works.setNoteState(entry.device, entry.note.id, state: "archived")
                    } label: {
                        Label("归档笔记", systemImage: "archivebox")
                    }
                    Button(role: .destructive) {
                        works.setNoteState(entry.device, entry.note.id, state: "deleted")
                    } label: {
                        Label("移入最近删除", systemImage: "trash")
                    }
                } else {
                    Button {
                        works.setNoteState(entry.device, entry.note.id, state: "active")
                    } label: {
                        Label("恢复为活跃笔记", systemImage: "arrow.uturn.backward")
                    }
                }
            }
        }
    }

    private var emptyNotesView: some View {
        VStack(spacing: 12) {
            Image(systemName: "doc.text")
                .font(.system(size: 32, weight: .light))
                .foregroundStyle(LeverTheme.inkTertiary)

            Text(
                activeProjectFilter != nil
                    ? "该项目下暂无笔记"
                    : (stateFilter == "active" ? (term.isEmpty ? "还没有工作笔记" : "没有匹配的笔记") : "此列表为空")
            )
            .font(.system(size: 15.5, weight: .semibold))
            .foregroundStyle(LeverTheme.inkPrimary)

            if activeProjectFilter != nil {
                LiquidGlassCapsuleButton(title: "查看全部笔记", systemImage: "xmark", size: .sm) {
                    projectFilter = nil
                }
                .padding(.top, 2)
            } else if stateFilter == "active" && term.isEmpty {
                Text("在笔记中记录需求、拆解待办并直接 @Agent 交接执行；离线修改会在恢复连接后自动同步。")
                    .font(.system(size: 13))
                    .foregroundStyle(LeverTheme.inkSecondary)
                    .multilineTextAlignment(.center)
                    .padding(.horizontal, 12)

                if let onCreateNote {
                    LiquidGlassProminentButton(title: "新建工作笔记", systemImage: "square.and.pencil", size: .sm, action: onCreateNote)
                        .padding(.top, 4)
                }
            }
        }
        .frame(maxWidth: .infinity)
    }
}

// MARK: - Note Editor View (Unified Scrollable Header + Inline Checkboxes/Handover + .md Preview)

private struct NoteLineDispatchContext: Identifiable {
    let task: BoardTask
    let prompt: String
    let images: [JSONValue]
    var id: String { task.id }
}

private struct SharedAttachmentFile: Identifiable {
    let id = UUID()
    let url: URL
}

private struct ActivityShareSheet: UIViewControllerRepresentable {
    let items: [Any]
    func makeUIViewController(context: Context) -> UIActivityViewController {
        UIActivityViewController(activityItems: items, applicationActivities: nil)
    }
    func updateUIViewController(_ uiViewController: UIActivityViewController, context: Context) {}
}

struct NoteEditorView: View {
    @Bindable var works: WorksStore
    let deviceId: String
    let noteId: String
    var onOpenNote: ((NoteRoute) -> Void)? = nil

    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var scheme

    @State private var note: TaskNote?
    @State private var title = ""
    @State private var project = ""
    @State private var markdown = ""
    @State private var mdEditingSource = false
    @FocusState private var mdSourceFocused: Bool

    @State private var editor = NoteWebController()
    @State private var mentioning = false
    @State private var showingHandover = false
    @State private var photo: PhotosPickerItem?
    @State private var assets: [String] = []
    @State private var selectedLineTask: BoardTask?
    @State private var dispatchingLine: NoteLineDispatchContext?
    @State private var presentedWebURL: PresentedWebURL?
    @State private var sharedAttachment: SharedAttachmentFile?
    @State private var previewImageItem: MarkdownImagePreviewItem?
    @State private var imageZoomed = false

    private var key: String { WorksStore.key(deviceId, noteId) }
    private var draft: NoteDraft? { works.drafts[key] }
    private var currentState: String {
        works.works[deviceId]?.notes.first(where: { $0.id == noteId })?.state ?? note?.state ?? "active"
    }
    private var editable: Bool { works.canEditNotes(deviceId) && currentState != "deleted" }

    private var navTitleText: String {
        let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "未命名笔记" : trimmed
    }

    private var syncSubtitle: String? {
        if draft?.conflict == true { return "冲突" }
        if !works.isOnline(deviceId) { return "离线编辑" }
        if let note, note.isMarkdown, !note.path.isEmpty {
            return note.path
        }
        return nil
    }

    private var noteExecutions: [TaskExecution] {
        (works.works[deviceId]?.executions ?? []).filter { ex in
            if ex.noteId == noteId { return true }
            return (works.works[deviceId]?.noteTasks ?? []).contains { $0.noteId == noteId && $0.id == ex.taskId }
        }
    }

    private var noteWorkflows: [TaskWorkflow] {
        works.works[deviceId]?.workflows ?? []
    }

    var body: some View {
        ZStack {
            LeverTheme.surface.ignoresSafeArea()

            if let note {
                if note.isMarkdown {
                    markdownNoteBody(note: note)
                } else {
                    NoteWebView(
                        controller: editor,
                        deviceId: deviceId,
                        works: works,
                        isDark: scheme == .dark,
                        onOpenWebURL: { url in
                            if let web = PresentedWebURL(url: url) {
                                Haptics.light()
                                presentedWebURL = web
                            } else {
                                UIApplication.shared.open(url)
                            }
                        },
                        onOpenNote: { linkedId in
                            guard linkedId != noteId else { return }
                            Haptics.light()
                            onOpenNote?(NoteRoute(deviceId: deviceId, noteId: linkedId))
                        },
                        onOpenAttachment: { assetURL in
                            Task { await openNoteAttachment(assetURL) }
                        }
                    )
                    .ignoresSafeArea(.container, edges: .bottom)
                }
            } else {
                ProgressView()
                    .tint(LeverTheme.inkSecondary)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .floatingTopBar {
            if !editor.modalOpen {
                VStack(spacing: 0) {
                    LiquidGlassNavHeader(
                        title: navTitleText,
                        subtitle: syncSubtitle,
                        showsTitle: (note?.isMarkdown == true) || editor.titleScrolled,
                        onBack: {
                            flushPendingEdits()
                            dismiss()
                        }
                    ) {
                        navTrailingControls
                    }
                    .animation(.spring(response: 0.26, dampingFraction: 0.88), value: editor.titleScrolled)

                    if draft?.conflict == true { conflictBanner }
                    if currentState == "deleted" { deletedBanner }
                }
            }
        }
        .floatingBottomBar {
            if !editor.modalOpen {
                bottomEditingToolbar
            }
        }
        .background(InteractivePopEnabler())
        .toolbar(.hidden, for: .navigationBar)
        .sheet(isPresented: $mentioning) {
            agentMentionPickerSheet
        }
        .sheet(isPresented: $showingHandover) {
            NoteHandoverSheet(works: works, deviceId: deviceId, noteId: noteId)
        }
        .sheet(item: $selectedLineTask) { task in
            TaskDetailView(works: works, task: task) { targetNoteId in
                selectedLineTask = nil
                if targetNoteId != noteId {
                    onOpenNote?(NoteRoute(deviceId: deviceId, noteId: targetNoteId))
                }
            }
        }
        .sheet(item: $dispatchingLine) { ctx in
            DispatchSheet(
                works: works,
                task: ctx.task,
                promptOverride: ctx.prompt,
                images: ctx.images
            )
        }
        .sheet(item: $sharedAttachment) { file in
            ActivityShareSheet(items: [file.url])
                .presentationDetents([.medium, .large])
        }
        .fullScreenCover(item: $previewImageItem) { item in
            MarkdownImageZoomSheet(item: item, zoomed: $imageZoomed)
        }
        .inAppWebSheet(url: $presentedWebURL)
        .onChange(of: photo) { _, item in
            guard let item else { return }
            Task { await insert(item) }
            photo = nil
        }
        .onChange(of: scheme) { _, nextScheme in
            editor.sync(
                editable: editable,
                dark: nextScheme == .dark,
                agents: richAgentPayload(),
                executions: noteExecutions,
                workflows: noteWorkflows,
                handover: works.handovers[key]
            )
        }
        .onChange(of: editable) { _, isEditable in
            editor.sync(
                editable: isEditable,
                dark: scheme == .dark,
                agents: richAgentPayload(),
                executions: noteExecutions,
                workflows: noteWorkflows,
                handover: works.handovers[key]
            )
        }
        .onChange(of: noteExecutions) { _, nextExecs in
            editor.sync(
                editable: editable,
                dark: scheme == .dark,
                agents: richAgentPayload(),
                executions: nextExecs,
                workflows: noteWorkflows,
                handover: works.handovers[key]
            )
        }
        .onChange(of: noteWorkflows) { _, nextFlows in
            editor.sync(
                editable: editable,
                dark: scheme == .dark,
                agents: richAgentPayload(),
                executions: noteExecutions,
                workflows: nextFlows,
                handover: works.handovers[key]
            )
        }
        .onChange(of: works.handovers[key]) { _, nextHandover in
            editor.sync(
                editable: editable,
                dark: scheme == .dark,
                agents: richAgentPayload(),
                executions: noteExecutions,
                workflows: noteWorkflows,
                handover: nextHandover
            )
        }
        .onChange(of: works.notes[key]?.version) { _, newVersion in
            guard draft == nil, let fresh = works.notes[key], newVersion != nil, fresh.version != note?.version else {
                return
            }
            apply(fresh)
        }
        .onAppear {
            wireEditorCallbacks()
        }
        .onDisappear {
            flushPendingEdits()
        }
        .task(id: key) {
            wireEditorCallbacks()
            await load()
        }
    }

    // MARK: - Navigation Trailing Controls

    @ViewBuilder
    private var navTrailingControls: some View {
        if let note, note.isMarkdown {
            HStack(spacing: 8) {
                if editable {
                    LiquidGlassCapsuleButton(
                        title: mdEditingSource ? "预览" : "编辑",
                        systemImage: mdEditingSource ? "eye" : "pencil",
                        size: .sm
                    ) {
                        if mdEditingSource {
                            mdSourceFocused = false
                            dismissKeyboard()
                        }
                        withAnimation(.spring(response: 0.25, dampingFraction: 0.88)) {
                            mdEditingSource.toggle()
                        }
                    }
                }

                markdownOverflowMenu
            }
        } else if works.canEditNotes(deviceId), note != nil {
            HStack(spacing: 8) {
                LiquidGlassIconButton(
                    systemImage: "person.badge.clock",
                    accessibilityLabel: "任务交接设置",
                    size: 38
                ) {
                    dismissNoteKeyboard()
                    showingHandover = true
                }

                noteOverflowMenu
            }
        }
    }

    // MARK: - Markdown Source Note Body (Preview + Editable Source Mode)

    @ViewBuilder
    private func markdownNoteBody(note: TaskNote) -> some View {
        if mdEditingSource && editable {
            TextEditor(text: $markdown)
                .focused($mdSourceFocused)
                .font(.system(size: 14.5, design: .monospaced))
                .foregroundStyle(LeverTheme.inkPrimary)
                .scrollContentBackground(.hidden)
                .scrollDismissesKeyboard(.interactively)
                .padding(.horizontal, 14)
                .padding(.top, 6)
                .onChange(of: markdown) { _, source in
                    let nextContent = TaskNote.markdownContent(source)
                    editor.content = nextContent
                    save(contentOverride: nextContent)
                }
        } else if let device = works.device(deviceId) {
            WorkspaceMarkdownPreview(
                device: device,
                agentId: "",
                root: WorkspaceRoot(id: "", path: ""),
                filePath: note.path,
                markdown: markdown,
                onToast: { msg in works.store.showBanner(msg) }
            )
        } else {
            ScrollView {
                Text(markdown)
                    .font(.system(size: 14.5, design: .monospaced))
                    .foregroundStyle(LeverTheme.inkPrimary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(16)
            }
        }
    }

    // MARK: - Keyboard-Docked Bottom Toolbar (Hidden During Pure Reading)

    @ViewBuilder
    private var bottomEditingToolbar: some View {
        if editable, let note {
            if note.isMarkdown {
                if mdEditingSource && mdSourceFocused {
                    markdownFormatBar
                        .transition(.move(edge: .bottom).combined(with: .opacity))
                }
            } else {
                switch editor.focusTarget {
                case .editor:
                    liquidFormatBar
                        .transition(.move(edge: .bottom).combined(with: .opacity))
                case .meta:
                    HStack {
                        Spacer(minLength: 0)
                        LiquidGlassIconButton(
                            systemImage: "keyboard.chevron.compact.down",
                            accessibilityLabel: "收起键盘",
                            size: 38,
                            iconSize: 15
                        ) {
                            dismissNoteKeyboard()
                        }
                    }
                    .padding(.horizontal, 12)
                    .padding(.vertical, 6)
                    .transition(.move(edge: .bottom).combined(with: .opacity))
                case .none:
                    EmptyView()
                }
            }
        }
    }

    @ViewBuilder
    private var liquidFormatBar: some View {
        let stripContent = ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 2) {
                formatButton("checklist", label: "待办", active: editor.block == "task") {
                    editor.run(["name": "block", "block": "task"])
                }
                formatButton("list.bullet", label: "无序列表", active: editor.block == "bulletList") {
                    editor.run(["name": "block", "block": "bulletList"])
                }
                formatButton("list.number", label: "有序列表", active: editor.block == "orderedList") {
                    editor.run(["name": "block", "block": "orderedList"])
                }

                Divider().frame(height: 18).padding(.horizontal, 3)

                headingButton(level: 1, title: "H1")
                headingButton(level: 2, title: "H2")
                headingButton(level: 3, title: "H3")

                Divider().frame(height: 18).padding(.horizontal, 3)

                formatButton("bold", label: "粗体", active: editor.marks.contains("bold")) {
                    editor.run(["name": "mark", "mark": "bold"])
                }
                formatButton("italic", label: "斜体", active: editor.marks.contains("italic")) {
                    editor.run(["name": "mark", "mark": "italic"])
                }
                formatButton("strikethrough", label: "删除线", active: editor.marks.contains("strike")) {
                    editor.run(["name": "mark", "mark": "strike"])
                }
                formatButton("chevron.left.forwardslash.chevron.right", label: "行内代码", active: editor.marks.contains("code")) {
                    editor.run(["name": "mark", "mark": "code"])
                }
                formatButton("curlybraces.square", label: "代码块", active: editor.block == "codeBlock") {
                    editor.run(["name": "block", "block": "codeBlock"])
                }
                formatButton("text.quote", label: "引用", active: editor.block == "blockquote") {
                    editor.run(["name": "block", "block": "blockquote"])
                }
                formatButton("lightbulb", label: "高亮提示块", active: editor.block == "callout") {
                    editor.run(["name": "block", "block": "callout"])
                }
                formatButton("minus", label: "分割线", active: false) {
                    editor.run(["name": "block", "block": "horizontalRule"])
                }

                Divider().frame(height: 18).padding(.horizontal, 3)

                formatButton("at", label: "提及 Agent", active: false) {
                    mentioning = true
                }

                PhotosPicker(selection: $photo, matching: .images) {
                    Image(systemName: "photo")
                        .font(.system(size: 14.5, weight: .medium))
                        .frame(width: 35, height: 34)
                }
                .accessibilityLabel("插入图片")

                formatButton("scribble.variable", label: "插入画板", active: editor.block == "noteWhiteboard") {
                    editor.run(["name": "block", "block": "noteWhiteboard"])
                }

                formatButton("arrow.uturn.backward", label: "撤销", active: false) {
                    editor.run(["name": "undo"])
                }
                .disabled(!editor.canUndo)
                .opacity(editor.canUndo ? 1 : 0.35)

                formatButton("arrow.uturn.forward", label: "重做", active: false) {
                    editor.run(["name": "redo"])
                }
                .disabled(!editor.canRedo)
                .opacity(editor.canRedo ? 1 : 0.35)
            }
            .foregroundStyle(LeverTheme.inkPrimary)
            .padding(.horizontal, 8)
            .padding(.vertical, 4)
        }

        LiquidGlassGroup(spacing: 8) {
            HStack(spacing: 8) {
                if #available(iOS 26.0, *) {
                    stripContent
                        .glassEffect(.regular, in: Capsule())
                } else {
                    stripContent
                        .background(.ultraThinMaterial, in: Capsule())
                        .overlay(Capsule().strokeBorder(LeverTheme.hairlineStrong, lineWidth: 0.5))
                }

                LiquidGlassIconButton(
                    systemImage: "keyboard.chevron.compact.down",
                    accessibilityLabel: "收起键盘",
                    size: 42,
                    iconSize: 15
                ) {
                    dismissNoteKeyboard()
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 6)
        }
    }

    @ViewBuilder
    private var markdownFormatBar: some View {
        let strip = ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 4) {
                mdSnippetButton("#", insert: "\n# ")
                mdSnippetButton("##", insert: "\n## ")
                mdSnippetButton("-", insert: "\n- ")
                mdSnippetButton("1.", insert: "\n1. ")
                mdSnippetButton("- [ ]", insert: "\n- [ ] ")
                mdSnippetButton("粗体", insert: "****")
                mdSnippetButton("`代码`", insert: "``")
                mdSnippetButton("```", insert: "\n```\n\n```\n")
                mdSnippetButton(">", insert: "\n> ")
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 5)
        }

        LiquidGlassGroup(spacing: 8) {
            HStack(spacing: 8) {
                if #available(iOS 26.0, *) {
                    strip.glassEffect(.regular, in: Capsule())
                } else {
                    strip
                        .background(.ultraThinMaterial, in: Capsule())
                        .overlay(Capsule().strokeBorder(LeverTheme.hairlineStrong, lineWidth: 0.5))
                }

                LiquidGlassIconButton(
                    systemImage: "keyboard.chevron.compact.down",
                    accessibilityLabel: "收起键盘",
                    size: 42,
                    iconSize: 15
                ) {
                    mdSourceFocused = false
                    dismissKeyboard()
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 6)
        }
    }

    private func mdSnippetButton(_ label: String, insert: String) -> some View {
        Button {
            Haptics.light()
            markdown.append(insert)
        } label: {
            Text(label)
                .font(.system(size: 13, weight: .semibold, design: .monospaced))
                .foregroundStyle(LeverTheme.inkPrimary)
                .padding(.horizontal, 9)
                .frame(height: 32)
                .contentShape(Capsule())
        }
        .buttonStyle(.plain)
    }

    private func headingButton(level: Int, title: String) -> some View {
        let active = editor.block == "\(level)"
        return Button {
            Haptics.light()
            editor.run(["name": "block", "block": level])
        } label: {
            Text(title)
                .font(.system(size: 12.5, weight: .bold))
                .foregroundStyle(active ? LeverTheme.canvas : LeverTheme.inkPrimary)
                .frame(width: 34, height: 34)
                .background(active ? LeverTheme.inkPrimary : .clear, in: Capsule())
                .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(level) 级标题")
    }

    private func formatButton(_ symbol: String, label: String, active: Bool, action: @escaping () -> Void) -> some View {
        Button {
            Haptics.light()
            action()
        } label: {
            Image(systemName: symbol)
                .font(.system(size: 14.5, weight: active ? .semibold : .medium))
                .foregroundStyle(active ? LeverTheme.canvas : LeverTheme.inkPrimary)
                .frame(width: 35, height: 34)
                .background(active ? LeverTheme.inkPrimary : .clear, in: Capsule())
                .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
    }

    // MARK: - Overflow Menus & Agent Picker Sheet

    private var noteOverflowMenu: some View {
        let icon = Image(systemName: "ellipsis")
            .font(.system(size: 15, weight: .semibold))
            .foregroundStyle(LeverTheme.inkPrimary)
            .frame(width: 38, height: 38)
            .contentShape(Circle())

        return Menu {
            Button {
                dismissNoteKeyboard()
                showingHandover = true
            } label: {
                Label("任务交接设置", systemImage: "person.badge.clock")
            }
            Divider()
            if currentState == "active" {
                Button {
                    flushPendingEdits()
                    works.setNoteState(deviceId, noteId, state: "archived")
                    dismiss()
                } label: { Label("归档笔记", systemImage: "archivebox") }
                Button(role: .destructive) {
                    flushPendingEdits()
                    works.setNoteState(deviceId, noteId, state: "deleted")
                    dismiss()
                } label: { Label("移入最近删除", systemImage: "trash") }
            } else {
                Button {
                    works.setNoteState(deviceId, noteId, state: "active")
                } label: { Label("恢复为活跃笔记", systemImage: "arrow.uturn.backward") }
            }
        } label: {
            if #available(iOS 26.0, *) {
                icon.glassEffect(.regular.interactive(), in: Circle())
            } else {
                icon
                    .background(LeverTheme.surfaceInset, in: Circle())
                    .overlay(Circle().strokeBorder(LeverTheme.hairline, lineWidth: 0.5))
            }
        }
        .accessibilityLabel("更多笔记操作")
    }

    private var markdownOverflowMenu: some View {
        let icon = Image(systemName: "ellipsis")
            .font(.system(size: 15, weight: .semibold))
            .foregroundStyle(LeverTheme.inkPrimary)
            .frame(width: 38, height: 38)
            .contentShape(Circle())

        return Menu {
            Button {
                UIPasteboard.general.string = markdown
                Haptics.light()
                works.store.showBanner("已复制 Markdown 内容")
            } label: {
                Label("复制全文", systemImage: "doc.on.doc")
            }
        } label: {
            if #available(iOS 26.0, *) {
                icon.glassEffect(.regular.interactive(), in: Circle())
            } else {
                icon
                    .background(LeverTheme.surfaceInset, in: Circle())
                    .overlay(Circle().strokeBorder(LeverTheme.hairline, lineWidth: 0.5))
            }
        }
        .accessibilityLabel("更多操作")
    }

    private var agentMentionPickerSheet: some View {
        NavigationStack {
            ScrollView {
                VStack(spacing: 0) {
                    let list = works.store.mergedIndex(for: deviceId).filter { $0.kind == "agent" }
                    ForEach(Array(list.enumerated()), id: \.element.id) { idx, rec in
                        Button {
                            Haptics.light()
                            let aName = rec.title ?? "Agent"
                            editor.run(["name": "agent", "agent": ["id": rec.id, "name": aName]])
                            mentioning = false
                        } label: {
                            HStack(spacing: 12) {
                                AgentAvatarView(
                                    name: rec.title ?? "AG",
                                    avatar: rec.avatar,
                                    avatarSpec: rec.avatarSpec,
                                    deviceId: deviceId,
                                    store: works.store,
                                    seed: rec.id,
                                    size: 32
                                )
                                Text(rec.title ?? "Agent")
                                    .font(.system(size: 15, weight: .medium))
                                    .foregroundStyle(LeverTheme.inkPrimary)
                                Spacer()
                            }
                            .padding(.horizontal, 16)
                            .padding(.vertical, 11)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)

                        if idx < list.count - 1 {
                            Divider().overlay(LeverTheme.hairline).padding(.leading, 60)
                        }
                    }
                }
                .background(LeverTheme.surface, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                .padding(16)
            }
            .background(LeverTheme.canvas.ignoresSafeArea())
            .navigationTitle("提及 Agent")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { mentioning = false }
                }
            }
        }
        .presentationDetents([.medium])
        .presentationDragIndicator(.visible)
    }

    // MARK: - Data Loading, Sync & Inline Task Actions

    private func wireEditorCallbacks() {
        editor.onChange = { content in
            save(contentOverride: content)
        }
        editor.onMetaChange = { nextTitle, nextProject in
            title = nextTitle
            project = nextProject
            save()
        }
        editor.onCopyText = { text in
            UIPasteboard.general.string = text
            Haptics.light()
            works.store.showBanner("已复制代码")
        }
        editor.onOpenNote = { linkedId in
            guard linkedId != noteId else { return }
            Haptics.light()
            onOpenNote?(NoteRoute(deviceId: deviceId, noteId: linkedId))
        }
        editor.onTaskAction = { action in
            handleInlineTaskAction(action)
        }
        editor.onStoreAsset = { requestId, name, mimeType, data in
            do {
                let hash = try WorksStore.storeAsset(data)
                if !assets.contains(hash) {
                    assets.append(hash)
                }
                let sniffed = WorkspaceAssetCache.sniffDataMIME(data, rawMIME: mimeType, forPath: name)
                let isImage = sniffed.hasPrefix("image/")
                editor.resolveAsset(
                    requestId: requestId,
                    asset: [
                        "path": ".assets/\(hash)",
                        "name": name,
                        "image": isImage,
                    ],
                    error: nil
                )
            } catch {
                works.store.showBanner("附件保存失败：\(error.localizedDescription)")
                editor.resolveAsset(requestId: requestId, asset: nil, error: error.localizedDescription)
            }
        }
        editor.onOpenAttachment = { hash, preferredName in
            Task { await openNoteAssetAttachment(hash: hash, preferredName: preferredName) }
        }
        editor.onPreviewImage = { hash, src, alt in
            Task { await openNoteImagePreview(hash: hash, src: src, alt: alt) }
        }
    }

    private func load() async {
        async let handoverLoad: NoteHandover = works.loadNoteHandover(deviceId, noteId)
        let saved = await works.note(deviceId, noteId)
        apply(saved)
        _ = await handoverLoad
        if draft == nil, let fresh = await works.reloadNote(deviceId, noteId), fresh.version != saved?.version {
            apply(fresh)
        }
    }

    private func richAgentPayload() -> [JSONValue] {
        works.store.mergedIndex(for: deviceId)
            .filter { $0.kind == "agent" }
            .map { rec in
                var obj: [String: JSONValue] = [
                    "id": .string(rec.id),
                    "name": .string(rec.title ?? "Agent"),
                ]
                if let spec = rec.avatarSpec,
                   let encoded = try? JSONEncoder().encode(spec),
                   let json = try? JSONDecoder().decode(JSONValue.self, from: encoded) {
                    obj["avatar"] = json
                }
                return .object(obj)
            }
    }

    private func apply(_ saved: TaskNote?) {
        guard var shown = saved ?? draft?.base else { return }
        if let draft {
            shown.title = draft.title
            shown.project = draft.project ?? shown.project
            shown.content = draft.content
            for h in draft.assets where !assets.contains(h) {
                assets.append(h)
            }
        }
        note = shown
        let isFreshBlank = (shown.title == "未命名笔记")
            && shown.content.plainText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            && (shown.project?.isEmpty ?? true)
        title = isFreshBlank ? "" : shown.title
        project = shown.project ?? ""
        markdown = shown.markdownSource
        editor.load(
            id: noteId,
            title: title,
            project: project,
            content: shown.content,
            agents: richAgentPayload(),
            executions: noteExecutions,
            workflows: noteWorkflows,
            handover: works.handovers[key],
            editable: editable,
            dark: scheme == .dark
        )
    }

    private func save(contentOverride: JSONValue? = nil) {
        guard editable, let note, let content = contentOverride ?? editor.content else { return }
        let base = draft?.base ?? works.notes[key] ?? note
        let safeTitle = title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "未命名笔记" : title
        works.editNote(deviceId, base: base, title: safeTitle, project: project, content: content, assets: assets)
    }

    private func flushPendingEdits() {
        editor.flush()
        works.flushNoteDraftImmediately(deviceId, noteId)
    }

    private func dismissNoteKeyboard() {
        editor.run(["name": "blur"])
        mdSourceFocused = false
        dismissKeyboard()
    }

    private func handleInlineTaskAction(_ action: NoteWebTaskAction) {
        Haptics.light()
        dismissNoteKeyboard()

        let existing = works.boardTasks(deviceId).first { $0.taskId == action.taskId }
        let fallbackTask = BoardTask(
            deviceId: deviceId,
            taskId: action.taskId,
            record: "note",
            title: action.title.isEmpty ? "笔记待办" : action.title,
            status: action.done ? .done : .todo,
            noteId: noteId,
            noteTitle: navTitleText,
            agentId: action.agentId,
            project: project,
            kind: "note"
        )
        let resolvedTask = existing ?? fallbackTask

        if action.mode == "detail" {
            selectedLineTask = resolvedTask
            return
        }

        guard works.isOnline(deviceId) else {
            works.store.showBanner("设备当前离线，恢复连接后可派发 Agent 执行")
            return
        }

        if let oneClickId = action.oneClickAgentId, !oneClickId.isEmpty {
            let aName = works.agentName(deviceId, oneClickId) ?? "Agent"
            Task {
                do {
                    try await works.dispatch(
                        resolvedTask,
                        agentId: oneClickId,
                        note: "",
                        queued: false,
                        promptOverride: action.prompt,
                        images: action.images
                    )
                    Haptics.success()
                    works.store.showBanner("已交给 \(aName) 执行")
                } catch {
                    works.store.showBanner("交接失败：\(error.localizedDescription)")
                }
            }
            return
        }

        dispatchingLine = NoteLineDispatchContext(
            task: resolvedTask,
            prompt: action.prompt,
            images: action.images
        )
    }

    private func insert(_ item: PhotosPickerItem) async {
        guard let data = try? await item.loadTransferable(type: Data.self),
              let image = UIImage(data: data), let jpeg = image.jpegData(compressionQuality: 0.85),
              let hash = try? WorksStore.storeAsset(jpeg) else { return }
        assets.append(hash)
        editor.run(["name": "asset", "asset": ["path": ".assets/\(hash)", "name": "image.jpg", "image": true]])
    }

    private func openNoteAttachment(_ url: URL) async {
        guard let hash = url.path.split(separator: "/").last.map(String.init), !hash.isEmpty else { return }
        let comps = URLComponents(url: url, resolvingAgainstBaseURL: false)
        let preferredName = comps?.queryItems?.first(where: { $0.name == "name" })?.value ?? hash
        await openNoteAssetAttachment(hash: hash, preferredName: preferredName)
    }

    private func loadNoteAssetData(hash: String) async -> Data? {
        let local = WorksStore.assetDirectory.appendingPathComponent(hash)
        if let localData = try? Data(contentsOf: local), !localData.isEmpty {
            return localData
        }
        if let fetched = try? await LeverBridge.shared.fetchBinaryWithContentType("/api/nodes/\(deviceId)/tasks/note-assets/\(hash)"),
           !fetched.data.isEmpty {
            WorkspaceAssetCache.persistNoteAssetToDisk(hash: hash, data: fetched.data)
            return fetched.data
        }
        return nil
    }

    private func openNoteAssetAttachment(hash: String, preferredName: String) async {
        guard let data = await loadNoteAssetData(hash: hash) else {
            works.store.showBanner("附件暂不可用")
            return
        }
        let safeName = (preferredName.isEmpty ? hash : preferredName).replacingOccurrences(of: "/", with: "_")
        let tmpDir = FileManager.default.temporaryDirectory.appendingPathComponent("NoteShare", isDirectory: true)
        try? FileManager.default.createDirectory(at: tmpDir, withIntermediateDirectories: true)
        let dst = tmpDir.appendingPathComponent(safeName)
        try? data.write(to: dst, options: .atomic)
        sharedAttachment = SharedAttachmentFile(url: dst)
    }

    private func openNoteImagePreview(hash: String?, src: String, alt: String) async {
        var loadedData: Data?
        var fileName = alt.trimmingCharacters(in: .whitespacesAndNewlines)

        if let hash, !hash.isEmpty {
            loadedData = await loadNoteAssetData(hash: hash)
        } else if src.hasPrefix("data:image/"), let comma = src.firstIndex(of: ",") {
            let meta = src[..<comma].lowercased()
            let payload = String(src[src.index(after: comma)...])
            if meta.contains(";base64") {
                loadedData = Data(base64Encoded: payload, options: .ignoreUnknownCharacters)
            }
        } else if let url = URL(string: src),
                  let scheme = url.scheme?.lowercased(),
                  scheme == "https" || scheme == "http" {
            if fileName.isEmpty {
                fileName = url.lastPathComponent
            }
            var req = URLRequest(url: url)
            req.timeoutInterval = 12
            if let (data, resp) = try? await URLSession.shared.data(for: req),
               let http = resp as? HTTPURLResponse,
               (200..<300).contains(http.statusCode),
               data.count <= 20 * 1024 * 1024 {
                loadedData = data
            }
        }

        guard let data = loadedData,
              let item = await MarkdownImagePreviewItem.make(title: fileName, data: data) else {
            return
        }
        Haptics.light()
        imageZoomed = false
        previewImageItem = item
    }

    // MARK: - Top Status Banners

    private var deletedBanner: some View {
        HStack(spacing: 10) {
            Image(systemName: "trash")
                .font(.system(size: 13.5))
                .foregroundStyle(LeverTheme.inkSecondary)
            Text("此笔记位于最近删除，恢复后可继续编辑")
                .font(.system(size: 13))
                .foregroundStyle(LeverTheme.inkSecondary)
            Spacer()
            if works.canEditNotes(deviceId) {
                LiquidGlassProminentButton(title: "恢复", size: .xs) {
                    works.setNoteState(deviceId, noteId, state: "active")
                    if let note { apply(note) }
                }
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 9)
        .background(LeverTheme.surfaceInset)
    }

    private var conflictBanner: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .foregroundStyle(LeverTheme.approvalAmber)
                Text("这篇笔记在电脑端也有重叠修改")
                    .font(.system(size: 13.5, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkPrimary)
            }

            LiquidGlassGroup(spacing: 8) {
                HStack(spacing: 8) {
                    LiquidGlassProminentButton(title: "另存恢复副本", size: .xs) {
                        Task { await works.keepNoteCopy(deviceId, noteId); await load() }
                    }
                    LiquidGlassCapsuleButton(title: "覆盖为手机版", size: .xs) {
                        Task { await works.overwriteNote(deviceId, noteId) }
                    }
                    LiquidGlassCapsuleButton(title: "放弃修改", size: .xs, role: .destructive) {
                        works.discardDraft(deviceId, noteId)
                        Task { await load() }
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 16)
        .padding(.vertical, 11)
        .background(LeverTheme.approvalAmberSoft)
    }
}

// MARK: - Note Handover Settings Sheet

private struct NoteHandoverSheet: View {
    @Bindable var works: WorksStore
    let deviceId: String
    let noteId: String
    @Environment(\.dismiss) private var dismiss

    @State private var agentId = ""
    @State private var chatId = ""
    @State private var oneClick = false

    private var agentRecords: [ArchiveRecord] {
        works.store.mergedIndex(for: deviceId).filter { $0.kind == "agent" }
    }
    private var chats: [(id: String, title: String)] {
        agentId.isEmpty ? [] : works.chats(deviceId, agentId)
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    VStack(alignment: .leading, spacing: 8) {
                        WorkbenchSectionHeader(title: "默认交接 Agent", subtitle: "优先使用行内提及的 @Agent")

                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: 8) {
                                handoverAgentChip(id: "", name: "每次询问", rec: nil)
                                ForEach(agentRecords) { rec in
                                    handoverAgentChip(id: rec.id, name: rec.title ?? "Agent", rec: rec)
                                }
                            }
                        }
                    }

                    if !agentId.isEmpty && !chats.isEmpty {
                        WorkbenchCard {
                            HStack {
                                Text("投递会话")
                                    .font(.system(size: 14, weight: .medium))
                                    .foregroundStyle(LeverTheme.inkPrimary)
                                Spacer()
                                Picker("投递会话", selection: $chatId) {
                                    Text("默认任务对话").tag("")
                                    ForEach(chats, id: \.id) { Text($0.title).tag($0.id) }
                                }
                                .labelsHidden()
                            }
                        }
                    }

                    WorkbenchCard {
                        Toggle(isOn: $oneClick) {
                            VStack(alignment: .leading, spacing: 3) {
                                Text("一键交接")
                                    .font(.system(size: 14.5, weight: .medium))
                                    .foregroundStyle(LeverTheme.inkPrimary)
                                Text("已确定接手 Agent 时，点击待办行右侧「交接」按钮即直接派发执行，无需重复确认。")
                                    .font(.system(size: 12))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                            }
                        }
                        .tint(LeverTheme.switchTint)
                    }
                }
                .padding(.horizontal, 16)
                .padding(.top, 12)
                .padding(.bottom, 28)
            }
            .background(LeverTheme.canvas.ignoresSafeArea())
            .floatingBottomBar {
                LiquidGlassProminentButton(title: "保存交接设置", systemImage: "checkmark", size: .md, fullWidth: true) {
                    let next = NoteHandover(
                        agentId: agentId.isEmpty ? nil : agentId,
                        chatId: chatId.isEmpty ? nil : chatId,
                        oneClick: oneClick ? true : nil
                    )
                    works.saveNoteHandover(deviceId, noteId, next)
                    works.store.showBanner("已保存笔记交接设置")
                    dismiss()
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 10)
            }
            .navigationTitle("笔记任务交接")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                        .foregroundStyle(LeverTheme.inkSecondary)
                }
            }
            .task {
                let loaded = await works.loadNoteHandover(deviceId, noteId)
                agentId = loaded.agentId ?? ""
                chatId = loaded.chatId ?? ""
                oneClick = loaded.oneClick ?? false
            }
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
    }

    private func handoverAgentChip(id: String, name: String, rec: ArchiveRecord?) -> some View {
        let active = agentId == id
        return Button {
            Haptics.light()
            agentId = id
            chatId = ""
        } label: {
            HStack(spacing: 7) {
                if let rec {
                    AgentAvatarView(
                        name: name,
                        avatar: rec.avatar,
                        avatarSpec: rec.avatarSpec,
                        deviceId: deviceId,
                        store: works.store,
                        seed: rec.id,
                        size: 22
                    )
                } else {
                    Image(systemName: "questionmark.circle")
                        .font(.system(size: 13))
                }
                Text(name)
                    .font(.system(size: 13, weight: active ? .semibold : .medium))
            }
            .foregroundStyle(active ? LeverTheme.canvas : LeverTheme.inkPrimary)
            .padding(.horizontal, 12)
            .frame(height: 34)
            .background(
                Capsule()
                    .fill(active ? LeverTheme.inkPrimary : LeverTheme.surface)
                    .overlay(Capsule().strokeBorder(active ? Color.clear : LeverTheme.hairline, lineWidth: 0.5))
            )
        }
        .buttonStyle(.plain)
    }
}

// MARK: - Web Editor Bridge & Controller

enum NoteFocusTarget: String, Equatable {
    case none
    case meta
    case editor
}

struct NoteWebTaskAction {
    let mode: String // "detail" | "handover"
    let taskId: String
    let title: String
    let prompt: String
    let images: [JSONValue]
    let done: Bool
    let agentId: String?
    let oneClickAgentId: String?
}

/// Bridges the bundled TipTap note editor and the native iOS app.
@Observable
@MainActor
final class NoteWebController {
    @ObservationIgnored weak var webView: WKWebView?
    @ObservationIgnored var onChange: ((JSONValue) -> Void)?
    @ObservationIgnored var onMetaChange: ((String, String) -> Void)?
    @ObservationIgnored var onTaskAction: ((NoteWebTaskAction) -> Void)?
    @ObservationIgnored var onOpenNote: ((String) -> Void)?
    @ObservationIgnored var onCopyText: ((String) -> Void)?
    @ObservationIgnored var onStoreAsset: ((String, String, String, Data) -> Void)?
    @ObservationIgnored var onOpenAttachment: ((String, String) -> Void)?
    @ObservationIgnored var onPreviewImage: ((String?, String, String) -> Void)?

    @ObservationIgnored private var pendingLoadScript: String?
    @ObservationIgnored private var pendingSyncScript: String?
    @ObservationIgnored private var loaded = false

    var content: JSONValue?
    var marks: [String] = []
    var block = "paragraph"
    var canUndo = false
    var canRedo = false
    var focusTarget: NoteFocusTarget = .none
    var titleScrolled = false
    var modalOpen = false

    func load(
        id: String,
        title: String,
        project: String,
        content: JSONValue,
        agents: [JSONValue],
        executions: [TaskExecution],
        workflows: [TaskWorkflow],
        handover: NoteHandover?,
        editable: Bool,
        dark: Bool
    ) {
        self.content = content
        var dict: [String: JSONValue] = [
            "id": .string(id),
            "title": .string(title),
            "project": .string(project),
            "content": content,
            "agents": .array(agents),
            "editable": .bool(editable),
            "dark": .bool(dark),
            "executions": encodeJSONValue(executions) ?? .array([]),
            "workflows": encodeJSONValue(workflows) ?? .array([]),
        ]
        if let handover, let hJSON = encodeJSONValue(handover) {
            dict["handover"] = hJSON
        }
        guard let script = buildCall("load", .object(dict)) else { return }
        if loaded {
            evaluate(script)
        } else {
            pendingLoadScript = script
        }
    }

    func sync(
        editable: Bool,
        dark: Bool,
        agents: [JSONValue],
        executions: [TaskExecution],
        workflows: [TaskWorkflow],
        handover: NoteHandover?
    ) {
        var dict: [String: JSONValue] = [
            "editable": .bool(editable),
            "dark": .bool(dark),
            "agents": .array(agents),
            "executions": encodeJSONValue(executions) ?? .array([]),
            "workflows": encodeJSONValue(workflows) ?? .array([]),
        ]
        if let handover, let hJSON = encodeJSONValue(handover) {
            dict["handover"] = hJSON
        }
        guard let script = buildCall("sync", .object(dict)) else { return }
        if loaded {
            evaluate(script)
        } else {
            pendingSyncScript = script
        }
    }

    func run(_ command: [String: Any]) {
        guard let data = try? JSONSerialization.data(withJSONObject: command),
              let json = String(data: data, encoding: .utf8) else { return }
        evaluate("window.leverNote.command(\(json))")
    }

    func flush() {
        guard loaded else { return }
        evaluate("window.leverNote.flush()")
    }

    func resolveAsset(requestId: String, asset: [String: Any]?, error: String?) {
        guard let reqData = try? JSONSerialization.data(withJSONObject: [requestId]),
              let reqArr = String(data: reqData, encoding: .utf8) else { return }
        let reqLiteral = String(reqArr.dropFirst().dropLast())
        let assetLiteral: String
        if let asset,
           let data = try? JSONSerialization.data(withJSONObject: asset),
           let json = String(data: data, encoding: .utf8) {
            assetLiteral = json
        } else {
            assetLiteral = "undefined"
        }
        let errLiteral: String
        if let error,
           let data = try? JSONSerialization.data(withJSONObject: [error]),
           let arr = String(data: data, encoding: .utf8) {
            errLiteral = String(arr.dropFirst().dropLast())
        } else {
            errLiteral = "undefined"
        }
        evaluate("window.leverNote.resolveAsset(\(reqLiteral), \(assetLiteral), \(errLiteral))")
    }

    private func encodeJSONValue<T: Encodable>(_ value: T) -> JSONValue? {
        guard let data = try? JSONEncoder().encode(value) else { return nil }
        return try? JSONDecoder().decode(JSONValue.self, from: data)
    }

    private func buildCall(_ function: String, _ value: JSONValue) -> String? {
        guard let data = try? JSONEncoder().encode(value),
              let json = String(data: data, encoding: .utf8) else { return nil }
        return "window.leverNote.\(function)(\(json))"
    }

    private func evaluate(_ script: String) {
        webView?.evaluateJavaScript(script, completionHandler: nil)
    }

    func receive(_ body: Any) {
        guard let message = body as? [String: Any], let type = message["type"] as? String else { return }
        switch type {
        case "loaded":
            loaded = true
            if let pendingLoadScript {
                evaluate(pendingLoadScript)
                self.pendingLoadScript = nil
            }
            if let pendingSyncScript {
                evaluate(pendingSyncScript)
                self.pendingSyncScript = nil
            }
        case "change":
            guard let raw = message["content"],
                  let data = try? JSONSerialization.data(withJSONObject: raw),
                  let value = try? JSONDecoder().decode(JSONValue.self, from: data) else { return }
            content = value
            onChange?(value)
        case "metaChange":
            let nextTitle = message["title"] as? String ?? ""
            let nextProject = message["project"] as? String ?? ""
            onMetaChange?(nextTitle, nextProject)
        case "state":
            marks = message["marks"] as? [String] ?? []
            block = message["block"] as? String ?? "paragraph"
            canUndo = message["canUndo"] as? Bool ?? false
            canRedo = message["canRedo"] as? Bool ?? false
        case "focus":
            let raw = message["target"] as? String ?? "none"
            let next = NoteFocusTarget(rawValue: raw) ?? .none
            if focusTarget != next {
                withAnimation(.spring(response: 0.25, dampingFraction: 0.88)) {
                    focusTarget = next
                }
            }
        case "titleScrolled":
            let scrolled = message["scrolled"] as? Bool ?? false
            if titleScrolled != scrolled {
                titleScrolled = scrolled
            }
        case "taskAction":
            guard let mode = message["mode"] as? String,
                  let taskId = message["taskId"] as? String else { return }
            let title = message["title"] as? String ?? ""
            let prompt = message["prompt"] as? String ?? title
            let done = message["done"] as? Bool ?? false
            let agentId = message["agentId"] as? String
            let oneClickAgentId = message["oneClickAgentId"] as? String
            var decodedImages: [JSONValue] = []
            if let rawImages = message["images"],
               let imgData = try? JSONSerialization.data(withJSONObject: rawImages),
               let arr = try? JSONDecoder().decode([JSONValue].self, from: imgData) {
                decodedImages = arr
            }
            onTaskAction?(NoteWebTaskAction(
                mode: mode,
                taskId: taskId,
                title: title,
                prompt: prompt,
                images: decodedImages,
                done: done,
                agentId: agentId,
                oneClickAgentId: oneClickAgentId
            ))
        case "openNote":
            if let id = message["noteId"] as? String, !id.isEmpty {
                onOpenNote?(id)
            }
        case "copy":
            if let text = message["text"] as? String {
                onCopyText?(text)
            }
        case "storeAsset":
            guard let requestId = message["requestId"] as? String,
                  let b64 = message["data"] as? String else { return }
            let name = message["name"] as? String ?? "asset"
            let mimeType = message["mimeType"] as? String ?? ""
            guard let data = Data(base64Encoded: b64, options: .ignoreUnknownCharacters) else {
                resolveAsset(requestId: requestId, asset: nil, error: "无效的附件编码")
                return
            }
            onStoreAsset?(requestId, name, mimeType, data)
        case "openAttachment":
            guard let hash = message["hash"] as? String, !hash.isEmpty else { return }
            let name = message["name"] as? String ?? hash
            onOpenAttachment?(hash, name)
        case "previewImage":
            let hash = message["hash"] as? String
            let src = message["src"] as? String ?? ""
            let alt = message["alt"] as? String ?? ""
            onPreviewImage?(hash, src, alt)
        case "modal":
            let open = message["open"] as? Bool ?? false
            if modalOpen != open {
                modalOpen = open
            }
            webView?.scrollView.isScrollEnabled = !open
        default:
            break
        }
    }
}

private final class WeakNoteMessageProxy: NSObject, WKScriptMessageHandler {
    weak var target: (any WKScriptMessageHandler)?
    init(_ target: any WKScriptMessageHandler) {
        self.target = target
    }
    func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
        target?.userContentController(userContentController, didReceive: message)
    }
}

struct NoteWebView: UIViewRepresentable {
    let controller: NoteWebController
    let deviceId: String
    let works: WorksStore
    let isDark: Bool
    var onOpenWebURL: ((URL) -> Void)? = nil
    var onOpenNote: ((String) -> Void)? = nil
    var onOpenAttachment: ((URL) -> Void)? = nil

    func makeCoordinator() -> Coordinator {
        Coordinator(
            controller: controller,
            onOpenWebURL: onOpenWebURL,
            onOpenNote: onOpenNote,
            onOpenAttachment: onOpenAttachment
        )
    }

    func makeUIView(context: Context) -> WKWebView {
        let config = WKWebViewConfiguration()
        config.setURLSchemeHandler(
            NoteSchemeHandler(deviceId: deviceId, store: works.store),
            forURLScheme: "lever-note"
        )
        config.websiteDataStore = .nonPersistent()
        config.allowsInlineMediaPlayback = true
        config.userContentController.add(WeakNoteMessageProxy(context.coordinator), name: "leverNote")

        let web = WKWebView(frame: .zero, configuration: config)
        web.isOpaque = false
        web.navigationDelegate = context.coordinator
        web.scrollView.contentInsetAdjustmentBehavior = .automatic
        web.scrollView.alwaysBounceVertical = true
        web.scrollView.keyboardDismissMode = .interactive
        applySurfaceStyle(to: web, isDark: isDark)

        context.coordinator.lastIsDark = isDark
        controller.webView = web
        web.load(URLRequest(url: URL(string: "lever-note://editor/mobile-note.html")!))
        return web
    }

    func updateUIView(_ web: WKWebView, context: Context) {
        context.coordinator.onOpenWebURL = onOpenWebURL
        context.coordinator.onOpenNote = onOpenNote
        context.coordinator.onOpenAttachment = onOpenAttachment
        if context.coordinator.lastIsDark != isDark {
            context.coordinator.lastIsDark = isDark
            applySurfaceStyle(to: web, isDark: isDark)
        }
    }

    static func dismantleUIView(_ web: WKWebView, coordinator: Coordinator) {
        web.configuration.userContentController.removeScriptMessageHandler(forName: "leverNote")
        web.navigationDelegate = nil
    }

    private func applySurfaceStyle(to web: WKWebView, isDark: Bool) {
        web.overrideUserInterfaceStyle = isDark ? .dark : .light
        let bg = isDark
            ? UIColor(red: 0.078, green: 0.078, blue: 0.090, alpha: 1) // #141417
            : UIColor.white
        web.backgroundColor = bg
        web.scrollView.backgroundColor = bg
    }

    final class Coordinator: NSObject, WKScriptMessageHandler, WKNavigationDelegate {
        let controller: NoteWebController
        var onOpenWebURL: ((URL) -> Void)?
        var onOpenNote: ((String) -> Void)?
        var onOpenAttachment: ((URL) -> Void)?
        var lastIsDark: Bool = false

        init(
            controller: NoteWebController,
            onOpenWebURL: ((URL) -> Void)?,
            onOpenNote: ((String) -> Void)?,
            onOpenAttachment: ((URL) -> Void)?
        ) {
            self.controller = controller
            self.onOpenWebURL = onOpenWebURL
            self.onOpenNote = onOpenNote
            self.onOpenAttachment = onOpenAttachment
        }

        func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
            let body = message.body
            MainActor.assumeIsolated { controller.receive(body) }
        }

        func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction, decisionHandler: @escaping @MainActor (WKNavigationActionPolicy) -> Void) {
            guard let url = action.request.url else { return decisionHandler(.cancel) }
            let scheme = url.scheme?.lowercased() ?? ""

            if scheme == "lever-note" {
                // Internal @Note link (`lever-note:<uuid>`)
                if url.host == nil || url.host?.isEmpty == true {
                    let rawId = url.path.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
                    if !rawId.isEmpty {
                        onOpenNote?(rawId)
                    }
                    return decisionHandler(.cancel)
                }
                // Clicking a file attachment link (`<a href="/api/tasks/note-assets/...">`) opens native share/QuickLook
                if url.host == "editor", url.path.hasPrefix("/api/tasks/note-assets/") {
                    onOpenAttachment?(url)
                    return decisionHandler(.cancel)
                }
                if url.host == "editor" {
                    return decisionHandler(.allow)
                }
                return decisionHandler(.cancel)
            }

            if action.navigationType == .linkActivated {
                if scheme == "http" || scheme == "https" {
                    if let onOpenWebURL {
                        onOpenWebURL(url)
                    } else {
                        UIApplication.shared.open(url)
                    }
                    return decisionHandler(.cancel)
                }
                if ["mailto", "tel"].contains(scheme) {
                    UIApplication.shared.open(url)
                    return decisionHandler(.cancel)
                }
            }
            decisionHandler(.cancel)
        }
    }
}

/// Serves the bundled editor, Agent avatars, and note attachments.
/// Attachments come from the phone first so images added offline show before reaching the computer.
final class NoteSchemeHandler: NSObject, WKURLSchemeHandler {
    let deviceId: String
    weak var store: LeverStore?
    private let lock = NSLock()
    private var stopped = Set<ObjectIdentifier>()

    private static let mimeTypes: [String: String] = [
        "html": "text/html",
        "js": "text/javascript",
        "css": "text/css",
        "svg": "image/svg+xml",
        "woff2": "font/woff2",
        "woff": "font/woff",
        "ttf": "font/ttf",
        "otf": "font/otf",
        "wasm": "application/wasm",
        "json": "application/json",
        "png": "image/png",
        "jpg": "image/jpeg",
        "jpeg": "image/jpeg",
        "gif": "image/gif",
        "webp": "image/webp",
        "ico": "image/x-icon",
    ]

    init(deviceId: String, store: LeverStore?) {
        self.deviceId = deviceId
        self.store = store
    }

    func webView(_ webView: WKWebView, start task: any WKURLSchemeTask) {
        guard let url = task.request.url else { return task.didFailWithError(URLError(.badURL)) }
        let path = url.path

        if let hash = path.split(separator: "/").last.map(String.init), path.hasPrefix("/api/tasks/note-assets/") {
            let id = ObjectIdentifier(task)
            let device = deviceId
            let preferredName = URLComponents(url: url, resolvingAgainstBaseURL: false)?
                .queryItems?.first(where: { $0.name == "name" })?.value ?? ""
            Task {
                let local = WorksStore.assetDirectory.appendingPathComponent(hash)
                var result: (Data, String)?
                if let data = try? Data(contentsOf: local), !data.isEmpty {
                    let mime = WorkspaceAssetCache.sniffDataMIME(data, forPath: preferredName)
                    result = (data, mime)
                } else if let fetched = try? await LeverBridge.shared.fetchBinaryWithContentType("/api/nodes/\(device)/tasks/note-assets/\(hash)"),
                          !fetched.data.isEmpty {
                    WorkspaceAssetCache.persistNoteAssetToDisk(hash: hash, data: fetched.data)
                    let mime = WorkspaceAssetCache.sniffDataMIME(fetched.data, rawMIME: fetched.contentType, forPath: preferredName)
                    result = (fetched.data, mime)
                }
                await MainActor.run {
                    guard !self.consume(id) else { return }
                    guard let (data, type) = result else { return task.didFailWithError(URLError(.fileDoesNotExist)) }
                    self.respond(task, url: url, data: data, type: type)
                }
            }
            return
        }

        if let hash = path.split(separator: "/").last.map(String.init), path.hasPrefix("/api/avatars/") {
            let id = ObjectIdentifier(task)
            let device = deviceId
            Task { @MainActor in
                var avatarData: Data?
                var contentType = "image/png"
                if let store = self.store,
                   let ref = LeverMedia(space: store.activeSpace?.id, device: device, kind: .avatar, id: hash) {
                    if let cached = store.media.pipeline.cache.cachedData(for: ref.originalRequest) {
                        avatarData = cached
                    } else if let fetched = try? await store.media.pipeline.data(for: ref.originalRequest) {
                        avatarData = fetched.0
                    }
                }
                if avatarData == nil,
                   let fetched = try? await LeverBridge.shared.fetchBinaryWithContentType("/api/nodes/\(device)/avatars/\(hash)") {
                    avatarData = fetched.data
                    if !fetched.contentType.isEmpty { contentType = fetched.contentType }
                }
                guard !self.consume(id) else { return }
                guard let data = avatarData else { return task.didFailWithError(URLError(.fileDoesNotExist)) }
                self.respond(task, url: url, data: data, type: contentType)
            }
            return
        }

        guard let resourceRoot = Bundle.main.resourceURL?.appendingPathComponent("NoteEditor") else {
            return task.didFailWithError(URLError(.fileDoesNotExist))
        }
        let file = resourceRoot.appendingPathComponent(String(path.drop { $0 == "/" }))
        guard file.standardizedFileURL.path.hasPrefix(resourceRoot.standardizedFileURL.path),
              let data = try? Data(contentsOf: file) else {
            return task.didFailWithError(URLError(.fileDoesNotExist))
        }
        let ext = file.pathExtension.lowercased()
        respond(task, url: url, data: data, type: Self.mimeTypes[ext] ?? "application/octet-stream")
    }

    func webView(_ webView: WKWebView, stop task: any WKURLSchemeTask) {
        lock.withLock { _ = stopped.insert(ObjectIdentifier(task)) }
    }

    private func consume(_ id: ObjectIdentifier) -> Bool { lock.withLock { stopped.remove(id) != nil } }

    private func respond(_ task: any WKURLSchemeTask, url: URL, data: Data, type: String) {
        let headers = [
            "Content-Type": type,
            "Content-Length": "\(data.count)",
            "Access-Control-Allow-Origin": "*",
            "Cache-Control": "max-age=300",
        ]
        task.didReceive(HTTPURLResponse(url: url, statusCode: 200, httpVersion: "HTTP/1.1", headerFields: headers)!)
        task.didReceive(data)
        task.didFinish()
    }
}
