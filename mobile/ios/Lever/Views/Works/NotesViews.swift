import PhotosUI
import SwiftUI
import UIKit
import WebKit

/// Notes of the selected devices, supporting offline full-text search, project badges, and archive/trash lifecycle.
struct NotesListView: View {
    @Bindable var works: WorksStore
    let devices: [String]
    let search: String
    let open: (NoteRoute) -> Void
    var onCreateNote: (() -> Void)? = nil

    @State private var stateFilter = "active"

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

    private var notes: [(device: String, note: TaskNoteSummary)] {
        devices.flatMap { device in
            (works.works[device]?.notes ?? [])
                .filter { $0.state == stateFilter }
                .map { (device, $0) }
        }
        .filter { works.matchesNoteSearch($0.device, $0.note, term: term) }
    }

    var body: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 12) {
                if hasNonActive {
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 7) {
                            noteFilterPill("活跃", tag: "active", count: nil)
                            if archivedCount > 0 || stateFilter == "archived" {
                                noteFilterPill("已归档", tag: "archived", count: archivedCount)
                            }
                            if deletedCount > 0 || stateFilter == "deleted" {
                                noteFilterPill("最近删除", tag: "deleted", count: deletedCount)
                            }
                        }
                        .padding(.horizontal, 16)
                    }
                }

                if notes.isEmpty {
                    emptyNotesView
                        .padding(.top, 44)
                        .padding(.horizontal, 20)
                } else {
                    VStack(spacing: 0) {
                        ForEach(Array(notes.enumerated()), id: \.element.note.id) { idx, entry in
                            noteRow(entry)
                            if idx < notes.count - 1 {
                                Rectangle()
                                    .fill(LeverTheme.hairline)
                                    .frame(height: 0.5)
                                    .padding(.leading, 48)
                            }
                        }
                    }
                    .background(
                        RoundedRectangle(cornerRadius: 14, style: .continuous)
                            .fill(LeverTheme.surface)
                            .overlay(
                                RoundedRectangle(cornerRadius: 14, style: .continuous)
                                    .strokeBorder(LeverTheme.hairline, lineWidth: 0.5)
                            )
                    )
                    .padding(.horizontal, 16)
                }
            }
            .padding(.top, 4)
            .padding(.bottom, 28)
        }
        .scrollDismissesKeyboard(.interactively)
        .refreshable { await works.refresh() }
    }

    private func noteFilterPill(_ label: String, tag: String, count: Int?) -> some View {
        let active = stateFilter == tag
        return Button {
            Haptics.light()
            withAnimation(.spring(response: 0.25, dampingFraction: 0.86)) {
                stateFilter = tag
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

    private func noteRow(_ entry: (device: String, note: TaskNoteSummary)) -> some View {
        let key = WorksStore.key(entry.device, entry.note.id)
        let shownTitle = works.drafts[key]?.title ?? entry.note.title
        let shownProject = works.drafts[key]?.project ?? entry.note.project
        let snippet = works.noteBodySnippet(entry.device, entry.note.id, matching: term)
        let previewLine: String? = {
            if let snippet, snippet != shownTitle { return snippet }
            let raw = (works.drafts[key]?.content ?? works.notes[key]?.content)?.plainText ?? ""
            let first = raw.split(whereSeparator: \.isNewline)
                .map { $0.trimmingCharacters(in: .whitespaces) }
                .first { !$0.isEmpty && $0 != shownTitle }
            return first
        }()
        let canManage = entry.note.markdown != true && works.canEditNotes(entry.device)

        return Button {
            Haptics.light()
            open(NoteRoute(deviceId: entry.device, noteId: entry.note.id))
        } label: {
            HStack(alignment: .center, spacing: 12) {
                ZStack {
                    RoundedRectangle(cornerRadius: 8, style: .continuous)
                        .fill(LeverTheme.surfaceInset)
                        .frame(width: 32, height: 32)
                    Image(systemName: entry.note.markdown == true ? "doc.plaintext" : "doc.text")
                        .font(.system(size: 14, weight: .medium))
                        .foregroundStyle(LeverTheme.inkSecondary)
                }

                VStack(alignment: .leading, spacing: 3.5) {
                    HStack(spacing: 6) {
                        Text(shownTitle.isEmpty ? "未命名笔记" : shownTitle)
                            .font(.system(size: 15, weight: .medium))
                            .foregroundStyle(LeverTheme.inkPrimary)
                            .lineLimit(1)

                        if works.drafts[key] != nil {
                            WorkbenchStatusPill(text: "待同步", showDot: true, tone: .attention)
                        } else if entry.note.conflict != nil {
                            WorkbenchStatusPill(text: "冲突", tone: .danger)
                        }
                    }

                    if let previewLine, !previewLine.isEmpty {
                        Text(previewLine)
                            .font(.system(size: 12.5))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .lineLimit(1)
                    }

                    if (shownProject?.isEmpty == false) || (devices.count > 1 && works.device(entry.device) != nil) || entry.note.markdown == true {
                        HStack(spacing: 6) {
                            if entry.note.markdown == true {
                                Text("Markdown")
                            }
                            if let project = shownProject, !project.isEmpty {
                                Text("#\(project)")
                            }
                            if devices.count > 1, let devName = works.device(entry.device)?.name {
                                Text(devName)
                            }
                        }
                        .font(.system(size: 11.5))
                        .foregroundStyle(LeverTheme.inkTertiary)
                        .lineLimit(1)
                    }
                }

                Spacer(minLength: 4)

                Image(systemName: "chevron.right")
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(LeverTheme.inkTertiary)
            }
            .padding(.horizontal, 13)
            .padding(.vertical, 11)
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

            Text(stateFilter == "active" ? (term.isEmpty ? "还没有工作笔记" : "没有匹配的笔记") : "此列表为空")
                .font(.system(size: 15.5, weight: .semibold))
                .foregroundStyle(LeverTheme.inkPrimary)

            if stateFilter == "active" && term.isEmpty {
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

/// Edits a note with the desktop editor, Liquid Glass top header, and floating Liquid Glass formatting bar.
struct NoteEditorView: View {
    @Bindable var works: WorksStore
    let deviceId: String
    let noteId: String
    @Environment(\.dismiss) private var dismiss
    @State private var note: TaskNote?
    @State private var title = ""
    @State private var project = ""
    @State private var markdown = ""
    @State private var editor = NoteWebController()
    @State private var mentioning = false
    @State private var showingHandover = false
    @State private var photo: PhotosPickerItem?
    @State private var assets: [String] = []
    @Environment(\.colorScheme) private var scheme

    private var key: String { WorksStore.key(deviceId, noteId) }
    private var draft: NoteDraft? { works.drafts[key] }
    private var currentState: String {
        works.works[deviceId]?.notes.first(where: { $0.id == noteId })?.state ?? note?.state ?? "active"
    }
    private var editable: Bool { works.canEditNotes(deviceId) && currentState != "deleted" }

    private var syncSubtitle: String? {
        if draft?.conflict == true { return "冲突" }
        if !works.isOnline(deviceId) { return "离线编辑" }
        if works.changes.contains(where: { $0.noteId == noteId }) { return "正在同步" }
        return nil
    }

    var body: some View {
        VStack(spacing: 0) {
            if draft?.conflict == true { conflictBanner }
            if currentState == "deleted" { deletedBanner }
            if let note {
                VStack(alignment: .leading, spacing: 5) {
                    TextField("未命名笔记", text: $title)
                        .font(.system(size: 22, weight: .bold))
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .disabled(!editable || note.isMarkdown)
                        .onChange(of: title) { _, _ in save() }

                    if !note.isMarkdown {
                        HStack(spacing: 4) {
                            Text("#")
                                .font(.system(size: 13, weight: .semibold))
                                .foregroundStyle(LeverTheme.inkTertiary)
                            TextField("添加项目标签（可选）", text: $project)
                                .font(.system(size: 13))
                                .foregroundStyle(LeverTheme.inkSecondary)
                                .disabled(!editable)
                                .onChange(of: project) { _, _ in save() }
                        }
                    }
                }
                .padding(.horizontal, 16)
                .padding(.top, 8)
                .padding(.bottom, 6)

                if note.isMarkdown {
                    TextEditor(text: $markdown)
                        .font(.system(size: 14, design: .monospaced))
                        .scrollContentBackground(.hidden)
                        .padding(.horizontal, 12)
                        .disabled(!editable)
                        .onChange(of: markdown) { _, source in
                            editor.content = TaskNote.markdownContent(source)
                            save()
                        }
                } else {
                    NoteWebView(controller: editor, deviceId: deviceId, works: works)
                        .onAppear { editor.onChange = { _ in save() } }
                }
            } else {
                ProgressView()
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .background(LeverTheme.surface.ignoresSafeArea())
        .floatingTopBar {
            LiquidGlassNavHeader(
                title: title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "工作笔记" : title,
                subtitle: syncSubtitle,
                onBack: { dismiss() }
            ) {
                if works.canEditNotes(deviceId), let note, !note.isMarkdown {
                    HStack(spacing: 8) {
                        LiquidGlassIconButton(
                            systemImage: "person.badge.clock",
                            accessibilityLabel: "任务交接设置",
                            size: 38
                        ) {
                            showingHandover = true
                        }

                        noteOverflowMenu
                    }
                }
            }
        }
        .floatingBottomBar {
            if editable && note?.isMarkdown == false {
                liquidFormatBar
            }
        }
        .background(InteractivePopEnabler())
        .toolbar(.hidden, for: .navigationBar)
        .sheet(isPresented: $mentioning) {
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
        .sheet(isPresented: $showingHandover) {
            NoteHandoverSheet(works: works, deviceId: deviceId, noteId: noteId)
        }
        .onChange(of: photo) { _, item in
            guard let item else { return }
            Task { await insert(item) }
            photo = nil
        }
        .task(id: key) { await load() }
    }

    private var noteOverflowMenu: some View {
        let icon = Image(systemName: "ellipsis")
            .font(.system(size: 15, weight: .semibold))
            .foregroundStyle(LeverTheme.inkPrimary)
            .frame(width: 38, height: 38)
            .contentShape(Circle())

        return Menu {
            Button {
                showingHandover = true
            } label: {
                Label("任务交接设置", systemImage: "person.badge.clock")
            }
            Divider()
            if currentState == "active" {
                Button {
                    works.setNoteState(deviceId, noteId, state: "archived")
                    dismiss()
                } label: { Label("归档笔记", systemImage: "archivebox") }
                Button(role: .destructive) {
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

    private func load() async {
        let saved = await works.note(deviceId, noteId)
        apply(saved)
        if draft == nil, let fresh = await works.reloadNote(deviceId, noteId), fresh.version != saved?.version {
            apply(fresh)
        }
    }

    private func apply(_ saved: TaskNote?) {
        guard var shown = saved ?? draft?.base else { return }
        if let draft {
            shown.title = draft.title
            shown.project = draft.project ?? shown.project
            shown.content = draft.content
        }
        note = shown
        title = shown.title
        project = shown.project ?? ""
        markdown = shown.markdownSource
        editor.load(id: noteId, content: shown.content, agents: works.agents(on: deviceId), editable: editable, dark: scheme == .dark)
    }

    private func save() {
        guard editable, let note, let content = editor.content else { return }
        let base = draft?.base ?? works.notes[key] ?? note
        works.editNote(deviceId, base: base, title: title, project: project, content: content, assets: assets)
    }

    private func insert(_ item: PhotosPickerItem) async {
        guard let data = try? await item.loadTransferable(type: Data.self),
              let image = UIImage(data: data), let jpeg = image.jpegData(compressionQuality: 0.85),
              let hash = try? WorksStore.storeAsset(jpeg) else { return }
        assets.append(hash)
        editor.run(["name": "asset", "asset": ["path": ".assets/\(hash)", "name": "image.jpg", "image": true]])
    }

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

    @ViewBuilder
    private var liquidFormatBar: some View {
        let strip = ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 3) {
                formatButton("checklist", label: "待办", active: editor.block == "task") { editor.run(["name": "block", "block": "task"]) }
                formatButton("textformat.size", label: "标题", active: editor.block == "2") { editor.run(["name": "block", "block": 2]) }
                formatButton("list.bullet", label: "无序列表", active: editor.block == "bulletList") { editor.run(["name": "block", "block": "bulletList"]) }
                formatButton("list.number", label: "有序列表", active: editor.block == "orderedList") { editor.run(["name": "block", "block": "orderedList"]) }

                Divider().frame(height: 18).padding(.horizontal, 2)

                formatButton("bold", label: "粗体", active: editor.marks.contains("bold")) { editor.run(["name": "mark", "mark": "bold"]) }
                formatButton("italic", label: "斜体", active: editor.marks.contains("italic")) { editor.run(["name": "mark", "mark": "italic"]) }
                formatButton("strikethrough", label: "删除线", active: editor.marks.contains("strike")) { editor.run(["name": "mark", "mark": "strike"]) }
                formatButton("chevron.left.forwardslash.chevron.right", label: "代码", active: editor.marks.contains("code")) { editor.run(["name": "mark", "mark": "code"]) }
                formatButton("text.quote", label: "引用", active: editor.block == "blockquote") { editor.run(["name": "block", "block": "blockquote"]) }

                Divider().frame(height: 18).padding(.horizontal, 2)

                formatButton("at", label: "提及 Agent", active: false) { mentioning = true }

                PhotosPicker(selection: $photo, matching: .images) {
                    Image(systemName: "photo")
                        .font(.system(size: 14.5, weight: .medium))
                        .frame(width: 36, height: 34)
                }
                .accessibilityLabel("插入图片")

                formatButton("arrow.uturn.backward", label: "撤销", active: false) { editor.run(["name": "undo"]) }
                    .disabled(!editor.canUndo)
                    .opacity(editor.canUndo ? 1 : 0.35)

                formatButton("arrow.uturn.forward", label: "重做", active: false) { editor.run(["name": "redo"]) }
                    .disabled(!editor.canRedo)
                    .opacity(editor.canRedo ? 1 : 0.35)

                formatButton("keyboard.chevron.compact.down", label: "收起键盘", active: false) { editor.run(["name": "blur"]) }
            }
            .foregroundStyle(LeverTheme.inkPrimary)
            .padding(.horizontal, 8)
            .padding(.vertical, 5)
        }

        if #available(iOS 26.0, *) {
            strip
                .glassEffect(.regular, in: Capsule())
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
        } else {
            strip
                .background(.ultraThinMaterial, in: Capsule())
                .overlay(Capsule().strokeBorder(LeverTheme.hairlineStrong, lineWidth: 0.5))
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
        }
    }

    private func formatButton(_ symbol: String, label: String, active: Bool, action: @escaping () -> Void) -> some View {
        Button {
            Haptics.light()
            action()
        } label: {
            Image(systemName: symbol)
                .font(.system(size: 14.5, weight: active ? .semibold : .medium))
                .foregroundStyle(active ? LeverTheme.canvas : LeverTheme.inkPrimary)
                .frame(width: 36, height: 34)
                .background(active ? LeverTheme.inkPrimary : .clear, in: Capsule())
                .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
    }
}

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
                                Text("已确定接手 Agent 时，点击待办交接按钮即直接派发执行，无需重复确认。")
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

// MARK: - Web editor

/// Bridges the bundled note editor and the app.
@Observable
@MainActor
final class NoteWebController {
    @ObservationIgnored weak var webView: WKWebView?
    @ObservationIgnored var onChange: ((JSONValue) -> Void)?
    @ObservationIgnored private var pending: String?
    @ObservationIgnored private var loaded = false
    var content: JSONValue?
    var marks: [String] = []
    var block = "paragraph"
    var canUndo = false
    var canRedo = false

    func load(id: String, content: JSONValue, agents: [(id: String, name: String)], editable: Bool, dark: Bool) {
        self.content = content
        let payload: JSONValue = .object([
            "id": .string(id), "content": content, "editable": .bool(editable), "dark": .bool(dark),
            "agents": .array(agents.map { .object(["id": .string($0.id), "name": .string($0.name)]) }),
        ])
        call("load", payload)
    }

    func run(_ command: [String: Any]) {
        guard let data = try? JSONSerialization.data(withJSONObject: command), let json = String(data: data, encoding: .utf8) else { return }
        evaluate("window.leverNote.command(\(json))")
    }

    private func call(_ function: String, _ value: JSONValue) {
        guard let data = try? JSONEncoder().encode(value), let json = String(data: data, encoding: .utf8) else { return }
        let script = "window.leverNote.\(function)(\(json))"
        if loaded { evaluate(script) } else { pending = script }
    }

    private func evaluate(_ script: String) {
        webView?.evaluateJavaScript(script, completionHandler: nil)
    }

    func receive(_ body: Any) {
        guard let message = body as? [String: Any], let type = message["type"] as? String else { return }
        switch type {
        case "loaded":
            loaded = true
            if let pending { evaluate(pending); self.pending = nil }
        case "change":
            guard let raw = message["content"], let data = try? JSONSerialization.data(withJSONObject: raw),
                  let value = try? JSONDecoder().decode(JSONValue.self, from: data) else { return }
            content = value
            onChange?(value)
        case "state":
            marks = message["marks"] as? [String] ?? []
            block = message["block"] as? String ?? "paragraph"
            canUndo = message["canUndo"] as? Bool ?? false
            canRedo = message["canRedo"] as? Bool ?? false
        default:
            break
        }
    }
}

struct NoteWebView: UIViewRepresentable {
    let controller: NoteWebController
    let deviceId: String
    let works: WorksStore

    func makeCoordinator() -> Coordinator { Coordinator(controller: controller) }

    func makeUIView(context: Context) -> WKWebView {
        let config = WKWebViewConfiguration()
        config.setURLSchemeHandler(NoteSchemeHandler(deviceId: deviceId), forURLScheme: "lever-note")
        config.websiteDataStore = .nonPersistent()
        config.userContentController.add(context.coordinator, name: "leverNote")
        let web = WKWebView(frame: .zero, configuration: config)
        web.isOpaque = false
        web.backgroundColor = .clear
        web.navigationDelegate = context.coordinator
        controller.webView = web
        web.load(URLRequest(url: URL(string: "lever-note://editor/mobile-note.html")!))
        return web
    }

    func updateUIView(_ web: WKWebView, context: Context) {}

    static func dismantleUIView(_ web: WKWebView, coordinator: Coordinator) {
        web.configuration.userContentController.removeScriptMessageHandler(forName: "leverNote")
    }

    final class Coordinator: NSObject, WKScriptMessageHandler, WKNavigationDelegate {
        let controller: NoteWebController
        init(controller: NoteWebController) { self.controller = controller }

        func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
            let body = message.body
            MainActor.assumeIsolated { controller.receive(body) }
        }

        func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction, decisionHandler: @escaping @MainActor (WKNavigationActionPolicy) -> Void) {
            guard let url = action.request.url else { return decisionHandler(.cancel) }
            if url.scheme == "lever-note" { return decisionHandler(.allow) }
            // Links written in the note open outside the editor.
            if action.navigationType == .linkActivated, ["http", "https", "mailto"].contains(url.scheme ?? "") {
                UIApplication.shared.open(url)
            }
            decisionHandler(.cancel)
        }
    }
}

/// Serves the bundled editor and note attachments. Attachments come from the
/// phone first, so images added offline show before they reach the computer.
final class NoteSchemeHandler: NSObject, WKURLSchemeHandler {
    let deviceId: String
    private let lock = NSLock()
    private var stopped = Set<ObjectIdentifier>()

    init(deviceId: String) { self.deviceId = deviceId }

    func webView(_ webView: WKWebView, start task: any WKURLSchemeTask) {
        guard let url = task.request.url else { return task.didFailWithError(URLError(.badURL)) }
        let path = url.path
        if let hash = path.split(separator: "/").last.map(String.init), path.hasPrefix("/api/tasks/note-assets/") {
            let id = ObjectIdentifier(task)
            let device = deviceId
            Task {
                let local = WorksStore.assetDirectory.appendingPathComponent(hash)
                var result: (Data, String)?
                if let data = try? Data(contentsOf: local) {
                    result = (data, "image/jpeg")
                } else if let fetched = try? await LeverBridge.shared.fetchBinaryWithContentType("/api/nodes/\(device)/tasks/note-assets/\(hash)") {
                    result = (fetched.data, fetched.contentType)
                }
                await MainActor.run {
                    guard !self.consume(id) else { return }
                    guard let (data, type) = result else { return task.didFailWithError(URLError(.fileDoesNotExist)) }
                    self.respond(task, url: url, data: data, type: type)
                }
            }
            return
        }
        let root = Bundle.main.resourceURL!.appendingPathComponent("NoteEditor")
        let file = root.appendingPathComponent(String(path.drop { $0 == "/" }))
        guard file.standardizedFileURL.path.hasPrefix(root.standardizedFileURL.path), let data = try? Data(contentsOf: file) else {
            return task.didFailWithError(URLError(.fileDoesNotExist))
        }
        let types = ["html": "text/html", "js": "text/javascript", "css": "text/css", "svg": "image/svg+xml", "woff2": "font/woff2", "wasm": "application/wasm", "json": "application/json"]
        respond(task, url: url, data: data, type: types[file.pathExtension] ?? "application/octet-stream")
    }

    func webView(_ webView: WKWebView, stop task: any WKURLSchemeTask) {
        lock.withLock { _ = stopped.insert(ObjectIdentifier(task)) }
    }

    private func consume(_ id: ObjectIdentifier) -> Bool { lock.withLock { stopped.remove(id) != nil } }

    private func respond(_ task: any WKURLSchemeTask, url: URL, data: Data, type: String) {
        let headers = ["Content-Type": type, "Content-Length": "\(data.count)", "Access-Control-Allow-Origin": "*"]
        task.didReceive(HTTPURLResponse(url: url, statusCode: 200, httpVersion: "HTTP/1.1", headerFields: headers)!)
        task.didReceive(data)
        task.didFinish()
    }
}
