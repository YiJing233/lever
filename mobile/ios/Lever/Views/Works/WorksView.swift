import SwiftUI

private enum WorksSection: String, CaseIterable, Identifiable {
    case inbox = "收件箱", board = "看板", notes = "笔记"
    var id: String { rawValue }
}

struct SelectedTaskView: Hashable, Identifiable {
    let deviceId: String
    let viewId: String
    var id: String { "\(deviceId)|\(viewId)" }
}

private struct EditingTaskView: Identifiable {
    let deviceId: String
    let view: TaskView?
    var id: String { view?.id ?? "new:\(deviceId)" }
}

/// Works across every paired device: inbox decisions, saved board views, notes, queues and sources.
struct WorksView: View {
    @Bindable var works: WorksStore
    let onOpenNote: (NoteRoute) -> Void

    @State private var section: WorksSection = .inbox
    @State private var deviceFilter: String?
    @State private var search = ""
    @State private var selected: BoardTask?
    @State private var editingItem: EditingWorkItem?
    @State private var editingView: EditingTaskView?
    @State private var showingManage = false
    @State private var showDone = false

    // Board view / grouping / sorting / quick filters
    @State private var activeView: SelectedTaskView?
    @State private var boardGroup = "status"
    @State private var boardSort = ""
    @State private var dueFilter = ""

    private var devices: [DeviceInfo] { works.devices }
    private var scopedDevices: [String] { deviceFilter.map { [$0] } ?? devices.map(\.id) }
    private var writableDevices: [DeviceInfo] { devices.filter { works.canEditWorks($0.id) } }
    private var primaryWritableDevice: String? {
        if let deviceFilter, works.canEditWorks(deviceFilter) { return deviceFilter }
        return writableDevices.first?.id
    }

    private var savedViews: [(device: String, view: TaskView)] {
        scopedDevices.flatMap { dev in (works.works[dev]?.views ?? []).map { (dev, $0) } }
    }

    private var resolvedTaskView: (device: String, view: TaskView)? {
        guard let activeView,
              let view = works.works[activeView.deviceId]?.views.first(where: { $0.id == activeView.viewId }) else { return nil }
        return (activeView.deviceId, view)
    }

    private var effectiveGroup: String { resolvedTaskView?.view.group ?? boardGroup }
    private var effectiveSort: String { resolvedTaskView?.view.sort ?? boardSort }

    private var searchedTasks: [BoardTask] {
        let term = search.trimmingCharacters(in: .whitespaces).lowercased()
        return scopedDevices.flatMap(works.boardTasks).filter {
            term.isEmpty
                || $0.title.lowercased().contains(term)
                || $0.project.lowercased().contains(term)
                || $0.body.lowercased().contains(term)
        }
    }

    private var boardFilteredTasks: [BoardTask] {
        let list: [BoardTask]
        if let resolved = resolvedTaskView {
            list = searchedTasks.filter { $0.deviceId == resolved.device && matches($0, filters: resolved.view.filters) }
        } else {
            list = searchedTasks.filter { task in
                if !showDone && (task.status == .done || task.status == .closed) { return false }
                if !dueFilter.isEmpty && !matchesDue(task, due: [dueFilter]) { return false }
                return true
            }
        }
        return sortTasks(list, by: effectiveSort)
    }

    var body: some View {
        VStack(spacing: 0) {
            header
            content
        }
        .background(LeverTheme.canvas)
        .sheet(item: $selected) { task in
            TaskDetailView(works: works, task: task) { noteId in
                let deviceId = task.deviceId
                selected = nil
                onOpenNote(NoteRoute(deviceId: deviceId, noteId: noteId))
            }
        }
        .sheet(item: $editingItem) { editing in
            WorkItemEditor(works: works, editing: editing)
        }
        .sheet(item: $editingView) { editing in
            TaskViewEditorSheet(works: works, deviceId: editing.deviceId, existing: editing.view, initialGroup: effectiveGroup, initialSort: effectiveSort) { saved in
                if let saved {
                    activeView = SelectedTaskView(deviceId: editing.deviceId, viewId: saved.id)
                } else {
                    activeView = nil
                }
            }
        }
        .sheet(isPresented: $showingManage) {
            WorksManageSheet(works: works, initialDevice: deviceFilter)
        }
        .overlay(alignment: .bottom) { noticeBanner }
        .onChange(of: works.store.pendingWorksTaskRoute, initial: true) { _, pending in
            guard let pending else { return }
            if let match = works.boardTasks(pending.deviceId).first(where: { $0.taskId == pending.taskId }) {
                selected = match
                works.store.pendingWorksTaskRoute = nil
            }
        }
        .onChange(of: works.tasks.count) { _, _ in
            guard let pending = works.store.pendingWorksTaskRoute else { return }
            if let match = works.boardTasks(pending.deviceId).first(where: { $0.taskId == pending.taskId }) {
                selected = match
                works.store.pendingWorksTaskRoute = nil
            }
        }
    }

    // MARK: Header

    private var header: some View {
        VStack(spacing: 8) {
            HStack(alignment: .center, spacing: 10) {
                Text("工作")
                    .font(.system(size: 27, weight: .bold))
                    .foregroundStyle(LeverTheme.inkPrimary)

                if !works.changes.isEmpty {
                    HStack(spacing: 4) {
                        Image(systemName: "arrow.triangle.2.circlepath")
                        Text("\(works.changes.count) 待同步")
                    }
                    .font(.system(size: 11.5, weight: .medium))
                    .foregroundStyle(LeverTheme.inkSecondary)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 3.5)
                    .background(LeverTheme.surfacePill, in: Capsule())
                }

                Spacer()

                Button { showingManage = true } label: {
                    Image(systemName: "slider.horizontal.3")
                        .font(.system(size: 15, weight: .medium))
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .frame(width: 32, height: 32)
                        .background(LeverTheme.surfacePill, in: Circle())
                }
                .buttonStyle(.plain)

                if primaryWritableDevice != nil {
                    Menu {
                        createMenuItems
                    } label: {
                        Image(systemName: "plus")
                            .font(.system(size: 15, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkPrimary)
                            .frame(width: 32, height: 32)
                            .background(LeverTheme.surfacePill, in: Circle())
                    }
                }
            }
            .padding(.horizontal, 16)
            .padding(.top, 8)

            if devices.count > 1 { deviceBar }

            HStack(spacing: 8) {
                Image(systemName: "magnifyingglass")
                    .font(.system(size: 13.5))
                    .foregroundStyle(LeverTheme.inkTertiary)
                TextField(section == .notes ? "搜索笔记标题或正文" : "搜索任务", text: $search)
                    .font(.system(size: 14.5))
                    .textInputAutocapitalization(.never)
                if !search.isEmpty {
                    Button { search = "" } label: {
                        Image(systemName: "xmark.circle.fill")
                            .font(.system(size: 14))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 11)
            .padding(.vertical, 7)
            .background(LeverTheme.surfacePill, in: RoundedRectangle(cornerRadius: 10))
            .padding(.horizontal, 16)

            Picker("", selection: $section) {
                ForEach(WorksSection.allCases) { Text($0.rawValue).tag($0) }
            }
            .pickerStyle(.segmented)
            .padding(.horizontal, 16)

            if section == .board {
                boardControlsBar
            }
        }
        .padding(.bottom, 8)
        .background(LeverTheme.surface)
        .overlay(alignment: .bottom) {
            Rectangle().fill(LeverTheme.hairline).frame(height: 0.5)
        }
    }

    @ViewBuilder
    private var createMenuItems: some View {
        let targets = deviceFilter.flatMap(works.device).map { [$0] } ?? writableDevices
        if targets.count <= 1, let dev = targets.first?.id {
            Button { editingItem = EditingWorkItem(deviceId: dev, item: nil) } label: {
                Label("新建待办", systemImage: "checklist")
            }
            if works.canEditNotes(dev) {
                Button {
                    let note = works.createNote(dev, title: "未命名笔记")
                    onOpenNote(NoteRoute(deviceId: dev, noteId: note.id))
                } label: {
                    Label("新建笔记", systemImage: "square.and.pencil")
                }
            }
        } else {
            Menu("新建待办") {
                ForEach(targets) { dev in
                    Button(dev.name) { editingItem = EditingWorkItem(deviceId: dev.id, item: nil) }
                }
            }
            let noteTargets = targets.filter { works.canEditNotes($0.id) }
            if !noteTargets.isEmpty {
                Menu("新建笔记") {
                    ForEach(noteTargets) { dev in
                        Button(dev.name) {
                            let note = works.createNote(dev.id, title: "未命名笔记")
                            onOpenNote(NoteRoute(deviceId: dev.id, noteId: note.id))
                        }
                    }
                }
            }
        }
    }

    private var boardControlsBar: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 6) {
                chip("全部", selected: activeView == nil) { activeView = nil }
                ForEach(savedViews, id: \.view.id) { entry in
                    let label = devices.count > 1 && deviceFilter == nil
                        ? "\(entry.view.name) · \(works.device(entry.device)?.name ?? "")"
                        : entry.view.name
                    let sel = SelectedTaskView(deviceId: entry.device, viewId: entry.view.id)
                    chip(label, selected: activeView == sel) { activeView = sel }
                }

                Divider().frame(height: 16).padding(.horizontal, 2)

                if let resolved = resolvedTaskView, works.canEditWorks(resolved.device) {
                    Button {
                        editingView = EditingTaskView(deviceId: resolved.device, view: resolved.view)
                    } label: {
                        Label("编辑视图", systemImage: "slider.horizontal.below.rectangle")
                            .font(.system(size: 12.5, weight: .medium))
                            .padding(.horizontal, 10)
                            .padding(.vertical, 5.5)
                            .foregroundStyle(LeverTheme.inkPrimary)
                            .background(LeverTheme.surfacePill, in: Capsule())
                    }
                    .buttonStyle(.plain)
                } else {
                    Menu {
                        Picker("分组", selection: $boardGroup) {
                            Text("按状态").tag("status")
                            Text("按项目").tag("project")
                            Text("按 Agent").tag("agent")
                        }
                        Picker("排序", selection: $boardSort) {
                            Text("默认排序").tag("")
                            Text("按截止时间").tag("deadline")
                            Text("按优先级").tag("priority")
                        }
                        Picker("截止筛选", selection: $dueFilter) {
                            Text("全部时间").tag("")
                            Text("已逾期").tag("overdue")
                            Text("今天截止").tag("today")
                            Text("7 天内").tag("week")
                            Text("设有截止").tag("hasDue")
                        }
                        Toggle("显示已完成", isOn: $showDone)
                        if let dev = primaryWritableDevice {
                            Divider()
                            Button {
                                editingView = EditingTaskView(deviceId: dev, view: nil)
                            } label: {
                                Label("保存为视图", systemImage: "plus.square.on.square")
                            }
                        }
                    } label: {
                        HStack(spacing: 4) {
                            Text(groupMenuTitle)
                            Image(systemName: "chevron.down").font(.system(size: 10, weight: .semibold))
                        }
                        .font(.system(size: 12.5, weight: .medium))
                        .padding(.horizontal, 10)
                        .padding(.vertical, 5.5)
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .background(LeverTheme.surfacePill, in: Capsule())
                    }
                }
            }
            .padding(.horizontal, 16)
        }
    }

    private var groupMenuTitle: String {
        var parts = [boardGroup == "project" ? "按项目" : boardGroup == "agent" ? "按 Agent" : "按状态"]
        if boardSort == "deadline" { parts.append("截止") }
        else if boardSort == "priority" { parts.append("优先级") }
        if !dueFilter.isEmpty { parts.append("已筛选") }
        return parts.joined(separator: " · ")
    }

    // MARK: Content

    @ViewBuilder
    private var content: some View {
        switch section {
        case .inbox:
            let inbox = searchedTasks.filter(\.needsAttention)
            taskList(inbox, empty: "没有需要处理的任务", groupMode: nil)
        case .board:
            taskList(boardFilteredTasks, empty: "看板为空", groupMode: effectiveGroup)
        case .notes:
            NotesListView(works: works, devices: scopedDevices, search: search, open: onOpenNote)
        }
    }

    private func taskList(_ list: [BoardTask], empty: String, groupMode: String?) -> some View {
        List {
            if list.isEmpty {
                Text(empty).foregroundStyle(LeverTheme.inkTertiary).listRowBackground(Color.clear)
            } else if let groupMode {
                ForEach(groupedSections(list, by: groupMode), id: \.title) { sec in
                    Section(sec.title) {
                        ForEach(sec.items) { row($0) }
                    }
                }
            } else {
                ForEach(list.sorted { inboxRank($0) < inboxRank($1) }) { row($0) }
            }
        }
        .listStyle(.insetGrouped)
        .scrollContentBackground(.hidden)
        .refreshable { await works.refresh() }
        .modifier(SoftBottomScrollEdgeModifier())
    }

    private let statusOrder: [BoardTask.Status] = [.unconfirmed, .attention, .review, .running, .queued, .todo, .done, .closed]

    private func groupedSections(_ list: [BoardTask], by mode: String) -> [(title: String, items: [BoardTask])] {
        switch mode {
        case "project":
            let buckets = Dictionary(grouping: list) { $0.project.isEmpty ? "未分类项目" : $0.project }
            return buckets.keys.sorted { a, b in
                if a == "未分类项目" { return false }
                if b == "未分类项目" { return true }
                return a.localizedStandardCompare(b) == .orderedAscending
            }.map { ($0, buckets[$0] ?? []) }
        case "agent":
            let buckets = Dictionary(grouping: list) { task in
                works.agentName(task.deviceId, task.agentId) ?? "未指派"
            }
            return buckets.keys.sorted { a, b in
                if a == "未指派" { return false }
                if b == "未指派" { return true }
                return a.localizedStandardCompare(b) == .orderedAscending
            }.map { ($0, buckets[$0] ?? []) }
        default:
            return statusOrder.compactMap { status in
                let items = list.filter { $0.status == status }
                return items.isEmpty ? nil : (status.label, items)
            }
        }
    }

    private func matches(_ task: BoardTask, filters: TaskViewFilters) -> Bool {
        if let statuses = filters.status, !statuses.isEmpty {
            if !statuses.contains(task.status.rawValue) { return false }
        } else if task.status == .done || task.status == .closed {
            return false
        }
        if let projects = filters.project, !projects.isEmpty, !projects.contains(task.project) { return false }
        if let agents = filters.agent, !agents.isEmpty {
            let id = task.agentId ?? ""
            if !agents.contains(id) { return false }
        }
        if let notes = filters.note, !notes.isEmpty {
            guard let nid = task.noteId, notes.contains(nid) else { return false }
        }
        if let sources = filters.source, !sources.isEmpty, !sources.contains(task.source) { return false }
        if let kinds = filters.kind, !kinds.isEmpty {
            if !kinds.contains(task.record) && !kinds.contains(task.kind) { return false }
        }
        if let due = filters.due, !due.isEmpty, !matchesDue(task, due: due) { return false }
        return true
    }

    private func matchesDue(_ task: BoardTask, due: [String]) -> Bool {
        let nowMs = Int64(Date().timeIntervalSince1970 * 1000)
        let cal = Calendar.current
        let endOfTodayMs = Int64((cal.date(byAdding: .day, value: 1, to: cal.startOfDay(for: .now)) ?? .now).timeIntervalSince1970 * 1000)
        let weekMs = nowMs + 7 * 86_400_000
        let ts = task.dueAt ?? 0
        let hasAny = ts > 0 || (task.dueDate?.isEmpty == false)
        return due.contains { token in
            switch token {
            case "overdue": return ts > 0 && ts < nowMs
            case "today": return ts > 0 && ts < endOfTodayMs
            case "week": return ts > 0 && ts <= weekMs
            case "hasDue": return hasAny
            case "noDue", "none": return !hasAny
            default: return true
            }
        }
    }

    private func sortTasks(_ list: [BoardTask], by sort: String) -> [BoardTask] {
        switch sort {
        case "deadline":
            return list.sorted { a, b in
                let da = a.dueAt ?? Int64.max
                let db = b.dueAt ?? Int64.max
                if da != db { return da < db }
                return a.title < b.title
            }
        case "priority":
            func rank(_ p: String) -> Int {
                switch p {
                case "urgent": 0
                case "high": 1
                case "medium": 2
                case "low": 3
                default: 4
                }
            }
            return list.sorted { a, b in
                let ra = rank(a.priority), rb = rank(b.priority)
                if ra != rb { return ra < rb }
                return (a.dueAt ?? Int64.max) < (b.dueAt ?? Int64.max)
            }
        default:
            return list
        }
    }

    private func inboxRank(_ task: BoardTask) -> Int {
        switch task.status {
        case .attention: 0
        case .review: 1
        default: 2
        }
    }

    private func row(_ task: BoardTask) -> some View {
        Button { selected = task } label: {
            HStack(alignment: .top, spacing: 10) {
                TaskStatusDot(status: task.status)
                VStack(alignment: .leading, spacing: 3) {
                    Text(task.title)
                        .font(.system(size: 15))
                        .foregroundStyle(task.status == .done || task.status == .closed ? LeverTheme.inkTertiary : LeverTheme.inkPrimary)
                        .strikethrough(task.status == .done)
                        .lineLimit(2)
                    HStack(spacing: 6) {
                        if !task.priority.isEmpty, let pLabel = priorityBadge(task.priority) {
                            Text(pLabel).fontWeight(.medium)
                        }
                        if let agent = works.agentName(task.deviceId, task.agentId) { Text("@" + agent) }
                        if let pos = task.queue?.position { Text("队列 #\(pos)") }
                        if !task.project.isEmpty { Text(task.project) }
                        if let due = task.dueAt, due > 0 {
                            Text(Date(timeIntervalSince1970: Double(due) / 1000), style: .date)
                        } else if let dueDate = task.dueDate, !dueDate.isEmpty {
                            Text(dueDate)
                        }
                        if devices.count > 1, deviceFilter == nil, let name = works.device(task.deviceId)?.name { Text(name) }
                    }
                    .font(.system(size: 12))
                    .foregroundStyle(LeverTheme.inkTertiary)
                    .lineLimit(1)
                }
                Spacer(minLength: 0)
            }
        }
        .swipeActions(edge: .leading) {
            if task.status != .done, works.canEditWorks(task.deviceId) {
                Button { works.setDone(task, true) } label: { Label("完成", systemImage: "checkmark") }
                    .tint(LeverTheme.runningEmerald)
            }
        }
    }

    private func priorityBadge(_ p: String) -> String? {
        switch p {
        case "urgent": "紧急"
        case "high": "高优"
        case "medium": "中"
        case "low": "低"
        default: nil
        }
    }

    private var deviceBar: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                chip("全部", selected: deviceFilter == nil) { deviceFilter = nil }
                ForEach(devices) { device in
                    chip(device.name, selected: deviceFilter == device.id, dimmed: !works.isOnline(device.id)) {
                        deviceFilter = device.id
                        if let activeView, activeView.deviceId != device.id { self.activeView = nil }
                    }
                }
            }
            .padding(.horizontal, 16)
        }
    }

    private func chip(_ title: String, selected: Bool, dimmed: Bool = false, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(title)
                .font(.system(size: 13, weight: .medium))
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
                .foregroundStyle(selected ? LeverTheme.canvas : dimmed ? LeverTheme.inkTertiary : LeverTheme.inkPrimary)
                .background(selected ? LeverTheme.inkPrimary : LeverTheme.surfacePill, in: Capsule())
        }
        .buttonStyle(.plain)
    }

    @ViewBuilder
    private var noticeBanner: some View {
        if let notice = works.notice {
            LeverFloatingToast(message: notice)
                .padding(.bottom, 12)
                .task {
                    try? await Task.sleep(for: .seconds(4))
                    works.notice = nil
                }
        }
    }
}

// MARK: - Saved View Editor

private struct TaskViewEditorSheet: View {
    @Bindable var works: WorksStore
    let deviceId: String
    let existing: TaskView?
    let initialGroup: String
    let initialSort: String
    let onSaved: (TaskView?) -> Void
    @Environment(\.dismiss) private var dismiss

    @State private var name = ""
    @State private var group = "status"
    @State private var sort = ""
    @State private var statuses: Set<String> = []
    @State private var kinds: Set<String> = []
    @State private var due = ""

    private let statusChoices: [(String, String)] = [
        ("unconfirmed", "待确认"), ("attention", "需处理"), ("review", "待验收"),
        ("running", "进行中"), ("queued", "排队中"), ("todo", "待办"), ("done", "已完成"),
    ]
    private let kindChoices: [(String, String)] = [
        ("workItem", "待办"), ("note", "笔记任务"), ("external", "外部任务"), ("automation", "自动化"),
    ]

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("视图名称", text: $name)
                    Picker("分组方式", selection: $group) {
                        Text("按状态").tag("status")
                        Text("按项目").tag("project")
                        Text("按 Agent").tag("agent")
                    }
                    Picker("排序方式", selection: $sort) {
                        Text("默认").tag("")
                        Text("截止时间").tag("deadline")
                        Text("优先级").tag("priority")
                    }
                    Picker("截止范围", selection: $due) {
                        Text("不限").tag("")
                        Text("已逾期").tag("overdue")
                        Text("今天截止").tag("today")
                        Text("7 天内").tag("week")
                        Text("设有截止").tag("hasDue")
                    }
                }
                Section("任务类型（不选为全部）") {
                    ForEach(kindChoices, id: \.0) { item in
                        toggleRow(item.1, isOn: kinds.contains(item.0)) {
                            if kinds.contains(item.0) { kinds.remove(item.0) } else { kinds.insert(item.0) }
                        }
                    }
                }
                Section("状态筛选（不选默认隐藏已完成）") {
                    ForEach(statusChoices, id: \.0) { item in
                        toggleRow(item.1, isOn: statuses.contains(item.0)) {
                            if statuses.contains(item.0) { statuses.remove(item.0) } else { statuses.insert(item.0) }
                        }
                    }
                }
                if let existing {
                    Section {
                        Button("删除视图", role: .destructive) {
                            works.deleteView(deviceId, existing)
                            onSaved(nil)
                            dismiss()
                        }
                    }
                }
            }
            .navigationTitle(existing == nil ? "新建看板视图" : "编辑看板视图")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("保存") {
                        var filters = existing?.filters ?? TaskViewFilters()
                        filters.status = statuses.isEmpty ? nil : statuses.sorted()
                        filters.kind = kinds.isEmpty ? nil : kinds.sorted()
                        filters.due = due.isEmpty ? nil : [due]
                        let view = TaskView(
                            id: existing?.id ?? UUID().uuidString.lowercased(),
                            name: String(name.trimmingCharacters(in: .whitespacesAndNewlines).prefix(100)),
                            group: group,
                            sort: sort.isEmpty ? nil : sort,
                            filters: filters,
                            quickFilter: existing?.quickFilter,
                            revision: existing?.revision ?? 0
                        )
                        works.saveView(deviceId, view)
                        onSaved(view)
                        dismiss()
                    }
                    .disabled(name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
            .onAppear {
                if let existing {
                    name = existing.name
                    group = existing.group
                    sort = existing.sort ?? ""
                    statuses = Set(existing.filters.status ?? [])
                    kinds = Set(existing.filters.kind ?? [])
                    due = existing.filters.due?.first ?? ""
                } else {
                    group = initialGroup
                    sort = initialSort
                }
            }
        }
    }

    private func toggleRow(_ label: String, isOn: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack {
                Text(label).foregroundStyle(LeverTheme.inkPrimary)
                Spacer()
                if isOn { Image(systemName: "checkmark").foregroundStyle(LeverTheme.inkPrimary) }
            }
        }
    }
}

// MARK: - Lightweight TaskSources & Agent Queue Settings

private struct WorksManageSheet: View {
    @Bindable var works: WorksStore
    let initialDevice: String?
    @Environment(\.dismiss) private var dismiss
    @State private var selectedDevice: String = ""
    @State private var error: String?

    private var devices: [DeviceInfo] { works.devices }
    private var adminOnline: Bool { works.isAdmin(selectedDevice) && works.isOnline(selectedDevice) }
    private var sources: [TaskSource] { works.works[selectedDevice]?.sources ?? [] }
    private var agents: [(id: String, name: String)] { works.agents(on: selectedDevice) }

    var body: some View {
        NavigationStack {
            Form {
                if devices.count > 1 {
                    Picker("设备", selection: $selectedDevice) {
                        ForEach(devices) { Text($0.name).tag($0.id) }
                    }
                }
                if !works.isAdmin(selectedDevice) {
                    Section {
                        Text("当前设备未开启管理员权限，仅供查看；如需修改队列并发或同步外部任务源，请在桌面「远程与设备」设为管理员。")
                            .font(.system(size: 13))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                }
                if let error {
                    Section { Text(error).foregroundStyle(LeverTheme.unreadRed).font(.system(size: 13)) }
                }

                Section("外部任务源") {
                    if sources.isEmpty {
                        Text("尚未连接外部任务源（可在桌面端接入 GitHub / 飞书等来源）")
                            .font(.system(size: 13))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                    ForEach(sources) { source in
                        VStack(alignment: .leading, spacing: 6) {
                            HStack {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(source.name).font(.system(size: 15, weight: .medium))
                                    if let summary = source.summary, !summary.isEmpty {
                                        Text(summary).font(.system(size: 12)).foregroundStyle(LeverTheme.inkTertiary)
                                    }
                                }
                                Spacer()
                                Toggle("", isOn: Binding(
                                    get: { source.enabled },
                                    set: { on in run { try await works.setSourceEnabled(selectedDevice, source, on) } }
                                ))
                                .labelsHidden()
                                .disabled(!adminOnline)
                            }
                            if let err = source.error, !err.isEmpty {
                                Text(err).font(.system(size: 12)).foregroundStyle(LeverTheme.approvalAmber)
                            }
                            HStack(spacing: 12) {
                                if source.syncPending {
                                    Text("正在同步…").font(.system(size: 12)).foregroundStyle(LeverTheme.runningEmerald)
                                } else if let ts = source.lastSyncedAt, ts > 0 {
                                    Text("上次同步 \(Date(timeIntervalSince1970: Double(ts) / 1000).formatted(.relative(presentation: .named)))")
                                        .font(.system(size: 12)).foregroundStyle(LeverTheme.inkTertiary)
                                }
                                Spacer()
                                if adminOnline {
                                    Button("立即同步") {
                                        run { try await works.syncSource(selectedDevice, source) }
                                    }
                                    .font(.system(size: 12.5, weight: .medium))
                                    .buttonStyle(.borderless)
                                    .disabled(source.syncPending)

                                    Button("移除", role: .destructive) {
                                        run { try await works.deleteSource(selectedDevice, source) }
                                    }
                                    .font(.system(size: 12.5))
                                    .buttonStyle(.borderless)
                                }
                            }
                        }
                        .padding(.vertical, 2)
                    }
                }

                Section("Agent 任务队列") {
                    if agents.isEmpty {
                        Text("暂无可用 Agent").font(.system(size: 13)).foregroundStyle(LeverTheme.inkTertiary)
                    }
                    ForEach(agents, id: \.id) { agent in
                        let q = works.agentQueue(selectedDevice, agent.id)
                        let concurrency = max(1, q.taskConcurrency ?? 1)
                        let interval = max(0, q.taskStartIntervalMinutes ?? 0)
                        let paused = q.taskQueuePaused ?? false
                        VStack(alignment: .leading, spacing: 8) {
                            HStack {
                                Text(agent.name).font(.system(size: 15, weight: .medium))
                                Spacer()
                                Toggle("暂停队列", isOn: Binding(
                                    get: { paused },
                                    set: { on in run { try await works.updateAgentQueue(selectedDevice, agentId: agent.id, AgentTaskQueueSettings(taskQueuePaused: on)) } }
                                ))
                                .font(.system(size: 13))
                                .disabled(!adminOnline)
                            }
                            Stepper("并发上限：\(concurrency)", value: Binding(
                                get: { concurrency },
                                set: { val in run { try await works.updateAgentQueue(selectedDevice, agentId: agent.id, AgentTaskQueueSettings(taskConcurrency: val)) } }
                            ), in: 1...8)
                            .font(.system(size: 13.5))
                            .disabled(!adminOnline)

                            Stepper(interval == 0 ? "启动间隔：无间隔" : "启动间隔：\(interval) 分钟", value: Binding(
                                get: { interval },
                                set: { val in run { try await works.updateAgentQueue(selectedDevice, agentId: agent.id, AgentTaskQueueSettings(taskStartIntervalMinutes: val)) } }
                            ), in: 0...120, step: 5)
                            .font(.system(size: 13.5))
                            .disabled(!adminOnline)
                        }
                        .padding(.vertical, 2)
                    }
                }
            }
            .navigationTitle("队列与任务源")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("完成") { dismiss() } }
            }
            .onAppear {
                selectedDevice = initialDevice ?? devices.first(where: { works.isAdmin($0.id) })?.id ?? devices.first?.id ?? ""
            }
        }
    }

    private func run(_ op: @escaping () async throws -> Void) {
        Task {
            do { try await op(); error = nil } catch { self.error = error.localizedDescription }
        }
    }
}

extension BoardTask.Status {
    var label: String {
        switch self {
        case .unconfirmed: "待确认"
        case .todo: "待办"
        case .queued: "排队中"
        case .running: "进行中"
        case .attention: "需处理"
        case .review: "待验收"
        case .done: "已完成"
        case .closed: "已关闭"
        }
    }
}

struct TaskStatusDot: View {
    let status: BoardTask.Status
    var body: some View {
        Circle()
            .strokeBorder(color, lineWidth: status == .todo || status == .unconfirmed ? 1.5 : 0)
            .background(Circle().fill(status == .todo || status == .unconfirmed ? .clear : color))
            .frame(width: 10, height: 10)
            .padding(.top, 5)
    }
    private var color: Color {
        switch status {
        case .running, .queued: LeverTheme.runningEmerald
        case .attention, .review, .unconfirmed: LeverTheme.approvalAmber
        case .done, .closed, .todo: LeverTheme.inkTertiary
        }
    }
}

struct NoteRoute: Hashable, Identifiable {
    let deviceId: String
    let noteId: String
    var id: String { "\(deviceId)|\(noteId)" }
}

struct EditingWorkItem: Identifiable {
    let deviceId: String
    let item: WorkItem?
    var id: String { item?.id ?? "new:\(deviceId)" }
}
