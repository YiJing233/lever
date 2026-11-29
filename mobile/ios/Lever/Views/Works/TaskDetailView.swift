import SwiftUI

/// One task with the actions its record and the device grant allow.
struct TaskDetailView: View {
    @Bindable var works: WorksStore
    let task: BoardTask
    let openNote: (String) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var dispatching = false
    @State private var editing: EditingWorkItem?
    @State private var due: Date
    @State private var hasDue: Bool

    init(works: WorksStore, task: BoardTask, openNote: @escaping (String) -> Void) {
        self.works = works
        self.task = task
        self.openNote = openNote
        let date = task.dueAt.flatMap { $0 > 0 ? Date(timeIntervalSince1970: Double($0) / 1000) : nil }
        _due = State(initialValue: date ?? Calendar.current.date(byAdding: .day, value: 1, to: .now)!)
        _hasDue = State(initialValue: date != nil)
    }

    private var editable: Bool { works.canEditWorks(task.deviceId) }
    private var current: BoardTask { works.boardTasks(task.deviceId).first { $0.taskId == task.taskId } ?? task }
    private var workItem: WorkItem? { works.works[task.deviceId]?.workItems.first { $0.id == task.taskId } }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Text(current.title).font(.system(size: 17, weight: .semibold))
                    LabeledContent("状态", value: current.status.label)
                    if let agent = works.agentName(task.deviceId, current.agentId) { LabeledContent("Agent", value: agent) }
                    if let pos = current.queue?.position { LabeledContent("队列位置", value: "#\(pos)") }
                    if let qErr = current.queue?.error, !qErr.isEmpty {
                        Text(qErr).font(.system(size: 13)).foregroundStyle(LeverTheme.approvalAmber)
                    }
                    if !current.project.isEmpty { LabeledContent("项目", value: current.project) }
                    if let device = works.device(task.deviceId), works.devices.count > 1 { LabeledContent("设备", value: device.name) }
                    if !current.body.isEmpty { Text(current.body).font(.system(size: 14)).foregroundStyle(LeverTheme.inkSecondary) }
                    if let url = current.url.flatMap(URL.init(string:)) { Link("打开原始任务", destination: url) }
                }
                if editable && task.record != "automation" {
                    Section("截止时间") {
                        Toggle("设置截止时间", isOn: $hasDue)
                            .onChange(of: hasDue) { _, on in works.setDeadline(current, on ? due : nil) }
                        if hasDue {
                            DatePicker("截止", selection: $due)
                                .onChange(of: due) { _, date in works.setDeadline(current, date) }
                        }
                    }
                }
                if editable { actions }
            }
            .navigationTitle("任务")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("完成") { dismiss() } }
            }
            .sheet(isPresented: $dispatching) { DispatchSheet(works: works, task: current) }
            .sheet(item: $editing) { WorkItemEditor(works: works, editing: $0) }
        }
    }

    @ViewBuilder
    private var actions: some View {
        let task = current
        Section {
            if let execution = task.execution {
                Button("打开对话") {
                    works.store.pendingNavigationRoute = ChatRoute(
                        deviceId: task.deviceId, agentId: execution.agentId, chatId: execution.chatId,
                        isPrivate: false, initialTopicId: execution.topic == true ? execution.sessionId : nil
                    )
                    dismiss()
                }
            }
            if let noteId = task.noteId { Button("在笔记中查看") { openNote(noteId) } }
            if let item = workItem, task.execution == nil { Button("编辑") { editing = EditingWorkItem(deviceId: task.deviceId, item: item) } }
            if task.record != "automation", [.todo, .unconfirmed].contains(task.status), task.queue == nil {
                Button("交给 Agent / 排入队列") { dispatching = true }
                    .disabled(!works.isOnline(task.deviceId))
            }
            if task.queue != nil {
                Button("移出任务队列") { works.workflow(task, "withdraw") }
            }
        }
        Section {
            switch task.status {
            case .unconfirmed:
                Button("确认") { works.workflow(task, "accept") }
            case .review:
                Button("验收完成") { works.setDone(task, true) }
                Button("退回待办") { works.workflow(task, "todo") }
            case .done:
                Button("重新打开") { works.setDone(task, false) }
            case .closed:
                Button("重新打开") { works.workflow(task, "reopen") }
            default:
                Button("标为完成") { works.setDone(task, true) }
            }
            if task.status != .closed && task.status != .done { Button("关闭") { works.workflow(task, "close") } }
            if task.record == "workItem" || task.record == "external" {
                Button("从工作中删除", role: .destructive) { works.workflow(task, "delete"); dismiss() }
            }
        }
    }
}

/// Dispatches a task immediately or enqueues it onto an Agent's task queue. Needs the device online.
struct DispatchSheet: View {
    @Bindable var works: WorksStore
    let task: BoardTask
    @Environment(\.dismiss) private var dismiss
    @State private var queued = false
    @State private var agentId: String?
    @State private var workingCopyId = ""
    @State private var selection = AutomationSelection()
    @State private var note = ""
    @State private var sending = false
    @State private var error: String?

    private var copies: [DirectoryGroup] {
        guard let agentId else { return [] }
        return works.workingCopies(task.deviceId, agentId)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Picker("方式", selection: $queued) {
                        Text("立即开始").tag(false)
                        Text("排入队列").tag(true)
                    }
                    .pickerStyle(.segmented)

                    Picker("Agent", selection: $agentId) {
                        ForEach(works.agents(on: task.deviceId), id: \.id) { Text($0.name).tag(Optional($0.id)) }
                    }
                    .onChange(of: agentId) { _, _ in
                        workingCopyId = ""
                        selection = AutomationSelection()
                    }

                    if !copies.isEmpty {
                        Picker("工作目录", selection: $workingCopyId) {
                            Text("默认目录").tag("")
                            ForEach(copies) { Text($0.name).tag($0.id) }
                        }
                    }
                }

                if let agentId {
                    Section("运行时覆盖（可选）") {
                        RuntimeSelectionControls(works: works, deviceId: task.deviceId, agentId: agentId, selection: $selection)
                    }
                }

                Section("补充说明") { TextField("可选", text: $note, axis: .vertical).lineLimit(3...8) }
                if let error { Text(error).foregroundStyle(LeverTheme.unreadRed) }
            }
            .navigationTitle(queued ? "排入任务队列" : "交给 Agent")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button(queued ? "入队" : "开始") {
                        guard let agentId else { return }
                        sending = true
                        Task {
                            do {
                                try await works.dispatch(
                                    task,
                                    agentId: agentId,
                                    note: note,
                                    workingCopyId: workingCopyId.isEmpty ? nil : workingCopyId,
                                    selection: selection.cleaned,
                                    queued: queued
                                )
                                dismiss()
                            } catch {
                                self.error = error.localizedDescription
                            }
                            sending = false
                        }
                    }
                    .disabled(agentId == nil || sending)
                }
            }
            .onAppear { agentId = agentId ?? task.agentId ?? works.agents(on: task.deviceId).first?.id }
        }
    }
}

/// Shared runtime override controls for task dispatch and automation targets.
struct RuntimeSelectionControls: View {
    let works: WorksStore
    let deviceId: String
    let agentId: String
    @Binding var selection: AutomationSelection

    private var agent: ArchiveRecord? { works.agentRecord(deviceId, agentId) }
    private var models: [ModelOption] { works.models(deviceId, agentId) }
    private var activeModel: ModelOption? {
        let targetId = selection.model ?? agent?.model
        return models.first { $0.id == targetId }
    }
    private var efforts: [String] { activeModel?.efforts ?? [] }
    private var speeds: [String] { activeModel?.availableSpeeds ?? [] }

    var body: some View {
        if !models.isEmpty {
            Picker("模型", selection: Binding(
                get: { selection.model ?? "" },
                set: { val in
                    selection.model = val.isEmpty ? nil : val
                    selection.provider = val.isEmpty ? nil : agent?.provider
                    selection.effort = nil
                    selection.speed = nil
                    selection.fast = nil
                }
            )) {
                Text("跟随 Agent 默认").tag("")
                ForEach(models) { m in
                    Text(m.displayName).tag(m.id)
                }
            }
        }
        if !efforts.isEmpty {
            Picker("思考强度", selection: Binding(
                get: { selection.effort ?? "" },
                set: { selection.effort = $0.isEmpty ? nil : $0 }
            )) {
                Text("默认").tag("")
                ForEach(efforts, id: \.self) { e in
                    Text(effortLabel(e)).tag(e)
                }
            }
        }
        if !speeds.isEmpty {
            Picker("速度", selection: Binding(
                get: { selection.speed ?? "" },
                set: { val in
                    selection.speed = val.isEmpty ? nil : val
                    selection.fast = val.isEmpty ? nil : true
                }
            )) {
                Text("标准").tag("")
                ForEach(speeds, id: \.self) { s in
                    Text(s == "ultrafast" ? "极速" : "快速").tag(s)
                }
            }
        }
        Picker("权限", selection: Binding(
            get: { selection.permission ?? "" },
            set: { selection.permission = $0.isEmpty ? nil : $0 }
        )) {
            Text("跟随 Agent 默认").tag("")
            Text("自动（安全范围内）").tag("auto")
            Text("需要询问").tag("ask")
            Text("完全访问").tag("full_access")
            Text("只读").tag("read_only")
        }
    }

    private func effortLabel(_ e: String) -> String {
        switch e.lowercased() {
        case "minimal": "极低"
        case "low": "低"
        case "medium": "中"
        case "high": "高"
        case "xhigh", "max": "极高"
        default: e
        }
    }
}

extension AutomationSelection {
    var cleaned: AutomationSelection? {
        let hasAny = (model?.isEmpty == false) || (effort?.isEmpty == false) || (permission?.isEmpty == false) || (speed?.isEmpty == false) || fast == true
        return hasAny ? self : nil
    }
}

struct WorkItemEditor: View {
    @Bindable var works: WorksStore
    let editing: EditingWorkItem
    @Environment(\.dismiss) private var dismiss
    @State private var targetDevice = ""
    @State private var title = ""
    @State private var detail = ""
    @State private var project = ""
    @State private var priority = ""
    @State private var assignee: String?

    private let priorities = [("", "无"), ("urgent", "紧急"), ("high", "高"), ("medium", "中"), ("low", "低")]
    private var writableDevices: [DeviceInfo] { works.devices.filter { works.canEditWorks($0.id) } }

    var body: some View {
        NavigationStack {
            Form {
                if editing.item == nil && writableDevices.count > 1 {
                    Picker("目标设备", selection: $targetDevice) {
                        ForEach(writableDevices) { Text($0.name).tag($0.id) }
                    }
                    .onChange(of: targetDevice) { _, _ in assignee = nil }
                }
                TextField("标题", text: $title)
                TextField("描述", text: $detail, axis: .vertical).lineLimit(3...10)
                TextField("项目", text: $project)
                Picker("优先级", selection: $priority) {
                    ForEach(priorities, id: \.0) { Text($0.1).tag($0.0) }
                }
                .pickerStyle(.segmented)
                Picker("指派给", selection: $assignee) {
                    Text("不指派").tag(String?.none)
                    ForEach(works.agents(on: targetDevice), id: \.id) { Text($0.name).tag(Optional($0.id)) }
                }
            }
            .navigationTitle(editing.item == nil ? "新建待办" : "编辑待办")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("保存") {
                        works.saveWorkItem(
                            targetDevice,
                            id: editing.item?.id,
                            title: title.trimmingCharacters(in: .whitespacesAndNewlines),
                            body: detail,
                            project: project.trimmingCharacters(in: .whitespacesAndNewlines),
                            priority: priority,
                            assignee: assignee
                        )
                        dismiss()
                    }
                    .disabled(title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || title.count > 80)
                }
            }
            .onAppear {
                targetDevice = editing.deviceId
                guard let item = editing.item else { return }
                title = item.title; detail = item.body ?? ""; project = item.project ?? ""
                priority = item.priority ?? ""; assignee = item.assigneeAgentId
            }
        }
    }
}
