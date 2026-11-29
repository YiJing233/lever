import PhotosUI
import SwiftUI
import UIKit
import WebKit

/// Notes of the selected devices, supporting offline full-text search and archive/trash lifecycle.
struct NotesListView: View {
    @Bindable var works: WorksStore
    let devices: [String]
    let search: String
    let open: (NoteRoute) -> Void

    @State private var stateFilter = "active"

    private var term: String { search.trimmingCharacters(in: .whitespaces).lowercased() }

    private var hasNonActive: Bool {
        devices.contains { dev in
            (works.works[dev]?.notes ?? []).contains { $0.state == "archived" || $0.state == "deleted" }
        }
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
        List {
            if hasNonActive || stateFilter != "active" {
                Section {
                    Picker("状态", selection: $stateFilter) {
                        Text("活跃").tag("active")
                        Text("已归档").tag("archived")
                        Text("回收站").tag("deleted")
                    }
                    .pickerStyle(.segmented)
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets(top: 4, leading: 0, bottom: 4, trailing: 0))
                }
            }

            if notes.isEmpty {
                Text(stateFilter == "active" ? "没有笔记" : "列表为空")
                    .foregroundStyle(LeverTheme.inkTertiary)
                    .listRowBackground(Color.clear)
            }

            ForEach(notes, id: \.note.id) { entry in
                let key = WorksStore.key(entry.device, entry.note.id)
                let shownTitle = works.drafts[key]?.title ?? entry.note.title
                let shownProject = works.drafts[key]?.project ?? entry.note.project
                let snippet = works.noteBodySnippet(entry.device, entry.note.id, matching: term)

                Button { open(NoteRoute(deviceId: entry.device, noteId: entry.note.id)) } label: {
                    HStack(alignment: .top, spacing: 10) {
                        Image(systemName: entry.note.markdown == true ? "doc.plaintext" : "doc.text")
                            .foregroundStyle(LeverTheme.inkTertiary)
                            .padding(.top, 2)
                        VStack(alignment: .leading, spacing: 3) {
                            Text(shownTitle.isEmpty ? "未命名笔记" : shownTitle)
                                .foregroundStyle(LeverTheme.inkPrimary)
                                .lineLimit(1)
                            if let snippet, snippet != shownTitle {
                                Text(snippet)
                                    .font(.system(size: 12.5))
                                    .foregroundStyle(LeverTheme.inkSecondary)
                                    .lineLimit(1)
                            }
                            HStack(spacing: 6) {
                                if let project = shownProject, !project.isEmpty { Text("#" + project) }
                                if devices.count > 1, let name = works.device(entry.device)?.name { Text(name) }
                                if entry.note.conflict != nil {
                                    Text("文件冲突").foregroundStyle(LeverTheme.approvalAmber)
                                }
                            }
                            .font(.system(size: 12))
                            .foregroundStyle(LeverTheme.inkTertiary)
                        }
                        Spacer()
                        if works.drafts[key] != nil {
                            Circle().fill(LeverTheme.approvalAmber).frame(width: 7, height: 7).padding(.top, 6)
                        }
                    }
                }
                .swipeActions(edge: .trailing) {
                    if entry.note.markdown != true && works.canEditNotes(entry.device) {
                        if entry.note.state == "active" {
                            Button(role: .destructive) {
                                works.setNoteState(entry.device, entry.note.id, state: "deleted")
                            } label: { Label("删除", systemImage: "trash") }
                            Button {
                                works.setNoteState(entry.device, entry.note.id, state: "archived")
                            } label: { Label("归档", systemImage: "archivebox") }
                            .tint(LeverTheme.inkSecondary)
                        } else {
                            Button {
                                works.setNoteState(entry.device, entry.note.id, state: "active")
                            } label: { Label("恢复", systemImage: "arrow.uturn.backward") }
                            .tint(LeverTheme.runningEmerald)
                        }
                    }
                }
            }
        }
        .listStyle(.insetGrouped)
        .scrollContentBackground(.hidden)
        .refreshable { await works.refresh() }
        .modifier(SoftBottomScrollEdgeModifier())
    }
}

/// Edits a note with the desktop editor. Edits are saved to the phone first
/// and reach the computer directly, through the Hub, or once it is online.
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

    var body: some View {
        VStack(spacing: 0) {
            if draft?.conflict == true { conflictBanner }
            if currentState == "deleted" { deletedBanner }
            if let note {
                VStack(alignment: .leading, spacing: 4) {
                    TextField("标题", text: $title)
                        .font(.system(size: 22, weight: .bold))
                        .disabled(!editable || note.isMarkdown)
                        .onChange(of: title) { _, _ in save() }

                    if !note.isMarkdown {
                        HStack(spacing: 4) {
                            Text("#").foregroundStyle(LeverTheme.inkTertiary)
                            TextField("项目标签（可选）", text: $project)
                                .disabled(!editable)
                                .onChange(of: project) { _, _ in save() }
                        }
                        .font(.system(size: 13))
                        .foregroundStyle(LeverTheme.inkSecondary)
                    }
                }
                .padding(.horizontal, 16)
                .padding(.top, 10)
                .padding(.bottom, 6)

                if note.isMarkdown {
                    TextEditor(text: $markdown)
                        .font(.system(size: 14, design: .monospaced))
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
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .background(LeverTheme.surface)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .principal) {
                if !works.isOnline(deviceId) || works.changes.contains(where: { $0.noteId == noteId }) {
                    Text(works.isOnline(deviceId) ? "正在同步" : "离线编辑")
                        .font(.system(size: 12))
                        .foregroundStyle(LeverTheme.inkTertiary)
                }
            }
            if works.canEditNotes(deviceId), let note, !note.isMarkdown {
                ToolbarItem(placement: .topBarTrailing) {
                    Menu {
                        Button { showingHandover = true } label: {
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
                            } label: { Label("移入回收站", systemImage: "trash") }
                        } else {
                            Button {
                                works.setNoteState(deviceId, noteId, state: "active")
                            } label: { Label("恢复为活跃笔记", systemImage: "arrow.uturn.backward") }
                        }
                    } label: {
                        Image(systemName: "ellipsis.circle")
                    }
                }
            }
        }
        .safeAreaInset(edge: .bottom) { if editable && note?.isMarkdown == false { formatBar } }
        .sheet(isPresented: $mentioning) {
            NavigationStack {
                List(works.agents(on: deviceId), id: \.id) { agent in
                    Button(agent.name) {
                        editor.run(["name": "agent", "agent": ["id": agent.id, "name": agent.name]])
                        mentioning = false
                    }
                }
                .navigationTitle("提及 Agent")
                .navigationBarTitleDisplayMode(.inline)
            }
            .presentationDetents([.medium])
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
        HStack {
            Text("此笔记位于回收站，恢复后可编辑")
                .font(.system(size: 13))
                .foregroundStyle(LeverTheme.inkSecondary)
            Spacer()
            if works.canEditNotes(deviceId) {
                Button("恢复") {
                    works.setNoteState(deviceId, noteId, state: "active")
                    if let note { apply(note) }
                }
                .font(.system(size: 13, weight: .medium))
                .buttonStyle(.bordered)
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
        .background(LeverTheme.surfacePill)
    }

    private var conflictBanner: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("这篇笔记在电脑上也改了同一处内容").font(.system(size: 13, weight: .semibold))
            HStack {
                Button("另存一份") { Task { await works.keepNoteCopy(deviceId, noteId); await load() } }
                Button("用手机版本") { Task { await works.overwriteNote(deviceId, noteId) } }
                Button("放弃修改", role: .destructive) { works.discardDraft(deviceId, noteId); Task { await load() } }
            }
            .font(.system(size: 13))
            .buttonStyle(.bordered)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(12)
        .background(LeverTheme.approvalAmberSoft)
    }

    private var formatBar: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 4) {
                bar("checklist", active: editor.block == "task") { editor.run(["name": "block", "block": "task"]) }
                bar("textformat.size", active: editor.block == "2") { editor.run(["name": "block", "block": 2]) }
                bar("list.bullet", active: editor.block == "bulletList") { editor.run(["name": "block", "block": "bulletList"]) }
                bar("list.number", active: editor.block == "orderedList") { editor.run(["name": "block", "block": "orderedList"]) }
                bar("bold", active: editor.marks.contains("bold")) { editor.run(["name": "mark", "mark": "bold"]) }
                bar("italic", active: editor.marks.contains("italic")) { editor.run(["name": "mark", "mark": "italic"]) }
                bar("strikethrough", active: editor.marks.contains("strike")) { editor.run(["name": "mark", "mark": "strike"]) }
                bar("chevron.left.forwardslash.chevron.right", active: editor.marks.contains("code")) { editor.run(["name": "mark", "mark": "code"]) }
                bar("text.quote", active: editor.block == "blockquote") { editor.run(["name": "block", "block": "blockquote"]) }
                bar("at", active: false) { mentioning = true }
                PhotosPicker(selection: $photo, matching: .images) {
                    Image(systemName: "photo").frame(width: 38, height: 36)
                }
                bar("arrow.uturn.backward", active: false) { editor.run(["name": "undo"]) }.disabled(!editor.canUndo)
                bar("arrow.uturn.forward", active: false) { editor.run(["name": "redo"]) }.disabled(!editor.canRedo)
                bar("keyboard.chevron.compact.down", active: false) { editor.run(["name": "blur"]) }
            }
            .foregroundStyle(LeverTheme.inkPrimary)
            .padding(.horizontal, 8)
            .padding(.vertical, 4)
        }
        .background(.bar)
    }

    private func bar(_ symbol: String, active: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: symbol)
                .frame(width: 38, height: 36)
                .background(active ? LeverTheme.surfacePill : .clear, in: RoundedRectangle(cornerRadius: 8))
        }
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

    private var chats: [(id: String, title: String)] {
        agentId.isEmpty ? [] : works.chats(deviceId, agentId)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Picker("默认交接 Agent", selection: $agentId) {
                        Text("每次选择").tag("")
                        ForEach(works.agents(on: deviceId), id: \.id) { Text($0.name).tag($0.id) }
                    }
                    .onChange(of: agentId) { _, _ in chatId = "" }

                    if !agentId.isEmpty && !chats.isEmpty {
                        Picker("投递对话", selection: $chatId) {
                            Text("默认任务对话").tag("")
                            ForEach(chats, id: \.id) { Text($0.title).tag($0.id) }
                        }
                    }

                    Toggle("一键直接派发", isOn: $oneClick)
                }
            }
            .navigationTitle("笔记任务交接")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("保存") {
                        let next = NoteHandover(
                            agentId: agentId.isEmpty ? nil : agentId,
                            chatId: chatId.isEmpty ? nil : chatId,
                            oneClick: oneClick ? true : nil
                        )
                        works.saveNoteHandover(deviceId, noteId, next)
                        dismiss()
                    }
                }
            }
            .task {
                let loaded = await works.loadNoteHandover(deviceId, noteId)
                agentId = loaded.agentId ?? ""
                chatId = loaded.chatId ?? ""
                oneClick = loaded.oneClick ?? false
            }
        }
        .presentationDetents([.medium])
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
