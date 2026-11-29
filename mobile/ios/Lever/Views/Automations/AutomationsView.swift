import SwiftUI
import UIKit

private enum AutomationSection: String, CaseIterable, Identifiable {
    case inbox = "运行", plans = "计划"
    var id: String { rawValue }
}

struct PlanRoute: Hashable {
    let deviceId: String
    let planId: String
}

struct RunRoute: Hashable {
    let deviceId: String
    let runId: String
}

private struct NewPlan: Identifiable {
    let deviceId: String
    var id: String { deviceId }
}

/// Automation runs and plans of every paired device.
struct AutomationsView: View {
    @Bindable var works: WorksStore
    let onOpenPlan: (PlanRoute) -> Void
    let onOpenRun: (RunRoute) -> Void

    @State private var section: AutomationSection = .inbox
    @State private var deviceFilter: String?
    @State private var search = ""
    @State private var creating: NewPlan?

    private var devices: [DeviceInfo] { works.devices }
    private var adminOnlineDevices: [DeviceInfo] { devices.filter { works.isAdmin($0.id) && works.isOnline($0.id) } }
    private func inScope(_ device: String) -> Bool { deviceFilter == nil || deviceFilter == device }

    var body: some View {
        VStack(spacing: 0) {
            header
            List {
                switch section {
                case .inbox: runList
                case .plans: planList
                }
            }
            .listStyle(.insetGrouped)
            .scrollContentBackground(.hidden)
            .refreshable { await works.refresh() }
            .modifier(SoftBottomScrollEdgeModifier())
        }
        .background(LeverTheme.canvas)
        .sheet(item: $creating) { item in
            AutomationEditor(works: works, deviceId: item.deviceId, plan: nil) { created in
                onOpenPlan(created)
            }
        }
    }

    private var header: some View {
        VStack(spacing: 8) {
            HStack(alignment: .center, spacing: 10) {
                Text("自动化")
                    .font(.system(size: 27, weight: .bold))
                    .foregroundStyle(LeverTheme.inkPrimary)

                Spacer()

                createButton
            }
            .padding(.horizontal, 16)
            .padding(.top, 8)

            if devices.count > 1 {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        filterChip("全部", nil)
                        ForEach(devices) { filterChip($0.name, $0.id, dimmed: !works.isOnline($0.id)) }
                    }
                    .padding(.horizontal, 16)
                }
            }

            HStack(spacing: 8) {
                Image(systemName: "magnifyingglass")
                    .font(.system(size: 13.5))
                    .foregroundStyle(LeverTheme.inkTertiary)
                TextField(section == .inbox ? "搜索运行记录或摘要" : "搜索自动化计划", text: $search)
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
                ForEach(AutomationSection.allCases) { Text($0.rawValue).tag($0) }
            }
            .pickerStyle(.segmented)
            .padding(.horizontal, 16)
        }
        .padding(.bottom, 8)
        .background(LeverTheme.surface)
        .overlay(alignment: .bottom) {
            Rectangle().fill(LeverTheme.hairline).frame(height: 0.5)
        }
    }

    @ViewBuilder
    private var createButton: some View {
        if let dev = deviceFilter {
            if works.isAdmin(dev) {
                Button { creating = NewPlan(deviceId: dev) } label: { plusIcon }
                    .buttonStyle(.plain)
                    .disabled(!works.isOnline(dev))
                    .opacity(works.isOnline(dev) ? 1 : 0.4)
            }
        } else if adminOnlineDevices.count == 1, let dev = adminOnlineDevices.first {
            Button { creating = NewPlan(deviceId: dev.id) } label: { plusIcon }
                .buttonStyle(.plain)
        } else if adminOnlineDevices.count > 1 {
            Menu {
                ForEach(adminOnlineDevices) { dev in
                    Button(dev.name) { creating = NewPlan(deviceId: dev.id) }
                }
            } label: { plusIcon }
        }
    }

    private var plusIcon: some View {
        Image(systemName: "plus")
            .font(.system(size: 15, weight: .semibold))
            .foregroundStyle(LeverTheme.inkPrimary)
            .frame(width: 32, height: 32)
            .background(LeverTheme.surfacePill, in: Circle())
    }

    @ViewBuilder
    private var runList: some View {
        let term = search.trimmingCharacters(in: .whitespaces).lowercased()
        let runs = works.runs.filter {
            inScope($0.device) && (term.isEmpty || $0.run.name.lowercased().contains(term) || ($0.run.summary ?? $0.run.error ?? "").lowercased().contains(term))
        }
        if runs.isEmpty { Text("暂无运行记录").foregroundStyle(LeverTheme.inkTertiary).listRowBackground(Color.clear) }
        ForEach(runs, id: \.run.id) { entry in
            Button {
                onOpenRun(RunRoute(deviceId: entry.device, runId: entry.run.id))
            } label: {
                RunRow(run: entry.run, device: devices.count > 1 && deviceFilter == nil ? works.device(entry.device)?.name : nil)
            }
        }
    }

    @ViewBuilder
    private var planList: some View {
        let term = search.trimmingCharacters(in: .whitespaces).lowercased()
        let plans = works.plans.filter {
            inScope($0.device) && (term.isEmpty || $0.plan.name.lowercased().contains(term) || $0.plan.prompt.lowercased().contains(term))
        }
        if plans.isEmpty { Text("还没有自动化计划").foregroundStyle(LeverTheme.inkTertiary).listRowBackground(Color.clear) }
        ForEach(plans, id: \.plan.id) { entry in
            Button {
                onOpenPlan(PlanRoute(deviceId: entry.device, planId: entry.plan.id))
            } label: {
                HStack {
                    VStack(alignment: .leading, spacing: 3) {
                        HStack(spacing: 6) {
                            Text(entry.plan.name).foregroundStyle(entry.plan.enabled ? LeverTheme.inkPrimary : LeverTheme.inkTertiary)
                            if entry.plan.error != nil || entry.plan.sourceError != nil {
                                Image(systemName: "exclamationmark.triangle.fill")
                                    .foregroundStyle(LeverTheme.approvalAmber)
                                    .font(.system(size: 12))
                            }
                        }
                        HStack(spacing: 6) {
                            Text(scheduleSummary(entry.plan.trigger) + (entry.plan.enabled ? "" : " · 已暂停"))
                            if devices.count > 1 && deviceFilter == nil, let devName = works.device(entry.device)?.name {
                                Text(devName)
                            }
                        }
                        .font(.system(size: 12))
                        .foregroundStyle(LeverTheme.inkTertiary)
                    }
                    Spacer()
                    Image(systemName: "chevron.right")
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundStyle(LeverTheme.inkTertiary)
                }
            }
        }
    }

    private func filterChip(_ title: String, _ id: String?, dimmed: Bool = false) -> some View {
        Button { deviceFilter = id } label: {
            Text(title)
                .font(.system(size: 13, weight: .medium))
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
                .foregroundStyle(deviceFilter == id ? LeverTheme.canvas : dimmed ? LeverTheme.inkTertiary : LeverTheme.inkPrimary)
                .background(deviceFilter == id ? LeverTheme.inkPrimary : LeverTheme.surfacePill, in: Capsule())
        }
        .buttonStyle(.plain)
    }
}

private struct RunRow: View {
    let run: AutomationRun
    let device: String?
    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack {
                Text(run.name).foregroundStyle(LeverTheme.inkPrimary).lineLimit(1)
                Spacer()
                Text(runStatus(run.status)).font(.system(size: 12)).foregroundStyle(runColor(run.status))
            }
            if let summary = run.summary ?? run.error, !summary.isEmpty {
                Text(summary).font(.system(size: 13)).foregroundStyle(LeverTheme.inkSecondary).lineLimit(2)
            }
            HStack(spacing: 6) {
                Text(run.createdAt.prefix(16).replacingOccurrences(of: "T", with: " "))
                if let device { Text(device) }
            }
            .font(.system(size: 12))
            .foregroundStyle(LeverTheme.inkTertiary)
        }
    }
}

private func runStatus(_ status: String) -> String {
    switch status {
    case "completed": "完成"
    case "failed": "失败"
    case "running", "starting": "运行中"
    case "queued": "排队"
    case "waiting_user": "待处理"
    case "cancelled", "interrupted": "已停止"
    default: status
    }
}

private func runColor(_ status: String) -> Color {
    switch status {
    case "running", "starting", "queued": LeverTheme.runningEmerald
    case "failed", "waiting_user": LeverTheme.approvalAmber
    default: LeverTheme.inkTertiary
    }
}

private let weekdayNames = ["日", "一", "二", "三", "四", "五", "六"]

private func scheduleSummary(_ trigger: AutomationTrigger) -> String {
    guard trigger.kind == "schedule", let s = trigger.schedule else {
        if let src = trigger.source { return "事件 · \(src.contributionId)" }
        return "Webhook 事件"
    }
    if let minutes = s.intervalMinutes { return minutes % 60 == 0 ? "每 \(minutes / 60) 小时" : "每 \(minutes) 分钟" }
    let time = s.time ?? ""
    let tzSuffix = (s.timezone != nil && s.timezone != TimeZone.current.identifier) ? " (\(s.timezone!))" : ""
    if let date = s.date { return "\(date) \(time)\(tzSuffix)" }
    if let day = s.dayOfMonth { return "每月 \(day) 日 \(time)\(tzSuffix)" }
    if let days = s.weekdays, !days.isEmpty { return "每周" + days.map { weekdayNames[$0] }.joined(separator: "、") + " \(time)\(tzSuffix)" }
    return "每天 \(time)\(tzSuffix)"
}

// MARK: - Plan Detail

struct PlanDetailView: View {
    @Bindable var works: WorksStore
    let deviceId: String
    let planId: String
    let onOpenRun: (RunRoute) -> Void

    @State private var editing = false
    @State private var error: String?
    @Environment(\.dismiss) private var dismiss

    private var plan: Automation? { works.automations[deviceId]?.automations.first { $0.id == planId } }
    private var runs: [AutomationRun] { (works.automations[deviceId]?.runs ?? []).filter { $0.automationId == planId } }
    private var admin: Bool { works.isAdmin(deviceId) && works.isOnline(deviceId) }

    var body: some View {
        List {
            if let plan {
                Section {
                    Toggle("启用", isOn: Binding(get: { plan.enabled }, set: { on in act { try await works.setPlanEnabled(deviceId, plan, on) } }))
                        .disabled(!admin)
                    LabeledContent("触发", value: scheduleSummary(plan.trigger))
                    if let next = plan.nextAt, plan.enabled {
                        LabeledContent("下次运行") { Text(Date(timeIntervalSince1970: Double(next)), style: .relative) }
                    }
                    if plan.pendingEvents > 0 {
                        LabeledContent("待消费事件", value: "\(plan.pendingEvents)")
                    }
                    if let message = plan.error ?? plan.sourceError {
                        Text(message).foregroundStyle(LeverTheme.approvalAmber).font(.system(size: 13))
                    }
                    Text(plan.prompt).font(.system(size: 14)).foregroundStyle(LeverTheme.inkSecondary)
                }

                if plan.trigger.kind == "event", plan.trigger.source == nil,
                   let eventUrl = plan.eventUrl, !eventUrl.isEmpty,
                   let eventToken = plan.eventToken, !eventToken.isEmpty {
                    Section("Webhook 接入") {
                        Text("POST \(eventUrl)")
                            .font(.system(size: 12.5, design: .monospaced))
                            .foregroundStyle(LeverTheme.inkPrimary)
                            .textSelection(.enabled)
                        HStack(spacing: 12) {
                            Button("复制 URL") { copyText(eventUrl, toast: "已复制 Webhook URL") }
                            Button("复制 Token") { copyText(eventToken, toast: "已复制 Bearer Token") }
                            Button("复制 curl") {
                                let cmd = "curl -X POST \"\(eventUrl)\" -H \"Authorization: Bearer \(eventToken)\" -H \"Content-Type: application/json\" -d '{\"type\":\"example\"}'"
                                copyText(cmd, toast: "已复制 curl 命令")
                            }
                        }
                        .font(.system(size: 13, weight: .medium))
                        .buttonStyle(.borderless)
                    }
                }

                let targets = plan.effectiveTargets
                if !targets.isEmpty {
                    Section("执行目标") {
                        ForEach(targets) { target in
                            HStack {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(works.agentName(deviceId, target.agentId) ?? target.agentId)
                                        .font(.system(size: 14.5, weight: .medium))
                                        .foregroundStyle(target.enabled == false ? LeverTheme.inkTertiary : LeverTheme.inkPrimary)
                                    let meta = targetSummary(target)
                                    if !meta.isEmpty {
                                        Text(meta).font(.system(size: 12)).foregroundStyle(LeverTheme.inkTertiary)
                                    }
                                }
                                Spacer()
                                if admin && targets.count > 1 && target.enabled != false {
                                    Button("试跑") {
                                        act { try await works.runNow(deviceId, plan, target: target.id) }
                                    }
                                    .font(.system(size: 12.5, weight: .medium))
                                    .buttonStyle(.borderless)
                                }
                            }
                        }
                    }
                }

                if admin {
                    Section {
                        Button("立即运行") { act { try await works.runNow(deviceId, plan) } }
                        Button("编辑") { editing = true }
                        Button("归档", role: .destructive) { act { try await works.archivePlan(deviceId, plan); dismiss() } }
                    }
                } else if !works.isAdmin(deviceId) {
                    Section { Text("修改自动化需要在电脑的「远程与设备」中开放管理员权限").font(.system(size: 13)).foregroundStyle(LeverTheme.inkTertiary) }
                }

                if let error { Text(error).foregroundStyle(LeverTheme.unreadRed) }

                Section("最近运行") {
                    if runs.isEmpty {
                        Text("暂无运行记录").foregroundStyle(LeverTheme.inkTertiary)
                    }
                    ForEach(runs) { run in
                        Button {
                            onOpenRun(RunRoute(deviceId: deviceId, runId: run.id))
                        } label: {
                            RunRow(run: run, device: nil)
                        }
                    }
                }
            }
        }
        .navigationTitle(plan?.name ?? "")
        .navigationBarTitleDisplayMode(.inline)
        .sheet(isPresented: $editing) { if let plan { AutomationEditor(works: works, deviceId: deviceId, plan: plan) } }
    }

    private func targetSummary(_ target: AutomationTarget) -> String {
        var parts: [String] = []
        if target.enabled == false { parts.append("已停用") }
        if let wc = target.workingCopyId, !wc.isEmpty {
            let name = works.workingCopies(deviceId, target.agentId).first(where: { $0.id == wc })?.name ?? wc
            parts.append("目录: \(name)")
        }
        if let model = target.selection?.model, !model.isEmpty {
            let mName = works.models(deviceId, target.agentId).first(where: { $0.id == model })?.displayName ?? model
            parts.append(mName)
        }
        if let effort = target.selection?.effort, !effort.isEmpty { parts.append(effort) }
        if let perm = target.selection?.permission, !perm.isEmpty { parts.append(perm) }
        if let prompt = target.prompt, !prompt.isEmpty { parts.append("附带独立指令") }
        return parts.joined(separator: " · ")
    }

    private func copyText(_ value: String, toast: String) {
        UIPasteboard.general.string = value
        works.store.showBanner(toast)
    }

    private func act(_ work: @escaping () async throws -> Void) {
        Task {
            do { try await work(); error = nil } catch { self.error = error.localizedDescription }
        }
    }
}

// MARK: - Run Detail

struct RunDetailView: View {
    @Bindable var works: WorksStore
    let deviceId: String
    let runId: String
    @Environment(\.dismiss) private var dismiss

    private var run: AutomationRun? { works.automations[deviceId]?.runs.first { $0.id == runId } }

    var body: some View {
        List {
            if let run {
                Section {
                    LabeledContent("状态", value: runStatus(run.status))
                    LabeledContent("开始", value: run.createdAt.prefix(16).replacingOccurrences(of: "T", with: " "))
                    if let agent = works.agentName(deviceId, run.agentId ?? run.execution?.agentId) { LabeledContent("Agent", value: agent) }
                    if let changes = run.changeSummary {
                        LabeledContent("变更", value: "\(changes.files) 个文件 +\(changes.additions) -\(changes.deletions)")
                    }
                }
                if let text = run.summary ?? run.error, !text.isEmpty {
                    Section("摘要") { Text((try? AttributedString(markdown: text, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))) ?? AttributedString(text)) }
                }
                if let items = run.reportItems, !items.isEmpty {
                    Section("发现") {
                        ForEach(items, id: \.self) { item in
                            HStack {
                                Text(item).font(.system(size: 14))
                                Spacer()
                                if works.canEditWorks(deviceId) {
                                    Button("转为待办") {
                                        works.saveWorkItem(deviceId, id: nil, title: String(item.prefix(80)), body: item, project: "", priority: "", assignee: nil)
                                        works.store.showBanner("已添加至待办")
                                    }
                                    .font(.system(size: 13))
                                    .buttonStyle(.borderless)
                                }
                            }
                        }
                    }
                }
                if let prs = run.pullRequests, !prs.isEmpty {
                    Section("Pull Request") {
                        ForEach(prs, id: \.self) { Text("\($0.repository) #\($0.number) \($0.label ?? "")") }
                    }
                }
                Section {
                    if let execution = run.execution {
                        Button("打开对话") {
                            works.store.pendingNavigationRoute = ChatRoute(
                                deviceId: deviceId, agentId: execution.agentId, chatId: execution.chatId,
                                isPrivate: false, initialTopicId: execution.topic == true ? execution.sessionId : nil
                            )
                        }
                    }
                    if works.canEditWorks(deviceId), run.execution?.done != true {
                        Button("标为已处理") { works.markRunDone(deviceId, run); dismiss() }
                    }
                }
            }
        }
        .navigationTitle(run?.name ?? "")
        .navigationBarTitleDisplayMode(.inline)
    }
}

// MARK: - Automation Editor

/// Creates or edits an automation with full schedule/timezone, webhook/event, multi-target runtime & working copy configuration.
struct AutomationEditor: View {
    @Bindable var works: WorksStore
    let deviceId: String
    let plan: Automation?
    var onCreated: ((PlanRoute) -> Void)? = nil
    @Environment(\.dismiss) private var dismiss

    enum Frequency: String, CaseIterable, Identifiable {
        case once = "一次", daily = "每天", weekdays = "工作日", weekly = "每周", monthly = "每月", interval = "间隔"
        var id: String { rawValue }
    }

    @State private var targetDevice = ""
    @State private var input = AutomationInput(name: "", prompt: "", trigger: AutomationTrigger(kind: "schedule"), destination: AutomationDestination(mode: "topic"))
    @State private var targets: [AutomationTarget] = []
    @State private var editingTargetIndex: Int?
    @State private var frequency: Frequency = .daily
    @State private var date = Date()
    @State private var time = Calendar.current.date(bySettingHour: 9, minute: 0, second: 0, of: .now)!
    @State private var timezone = TimeZone.current.identifier
    @State private var weekdays: Set<Int> = [1]
    @State private var dayOfMonth = 1
    @State private var intervalMinutes = 60
    @State private var sourceKey = "webhook"
    @State private var sourceFields: [String: String] = [:]
    @State private var saving = false
    @State private var error: String?

    private var adminDevices: [DeviceInfo] { works.devices.filter { works.isAdmin($0.id) && works.isOnline($0.id) } }
    private var eventTypes: [AutomationEventType] { works.automations[targetDevice]?.eventTypes ?? [] }
    private var source: AutomationEventType? { eventTypes.first { $0.pluginId + "/" + $0.contribution.id == sourceKey } }

    private static let commonTimezones: [String] = {
        var list = [TimeZone.current.identifier, "Asia/Shanghai", "Asia/Tokyo", "Asia/Singapore", "UTC", "Europe/London", "America/Los_Angeles", "America/New_York"]
        var seen = Set<String>()
        return list.filter { seen.insert($0).inserted }
    }()

    var body: some View {
        NavigationStack {
            Form {
                if plan == nil && adminDevices.count > 1 {
                    Picker("目标设备", selection: $targetDevice) {
                        ForEach(adminDevices) { Text($0.name).tag($0.id) }
                    }
                    .onChange(of: targetDevice) { _, nextDev in
                        if let first = works.agents(on: nextDev).first {
                            targets = [AutomationTarget(id: UUID().uuidString.lowercased(), agentId: first.id, enabled: true)]
                        } else {
                            targets = []
                        }
                    }
                }

                Section {
                    TextField("名称", text: $input.name)
                    TextField("执行指令", text: $input.prompt, axis: .vertical).lineLimit(4...12)
                }

                targetsSection

                Section("触发") {
                    Picker("方式", selection: $input.trigger.kind) {
                        Text("定时").tag("schedule")
                        Text("事件").tag("event")
                    }
                    .pickerStyle(.segmented)
                    if input.trigger.kind == "schedule" { scheduleFields } else { eventFields }
                }

                Section("交付与通知") {
                    Picker("发到", selection: $input.destination.mode) {
                        Text("新话题").tag("topic")
                        Text("同一对话").tag("chat")
                        Text("每次新建对话").tag("newChat")
                    }
                    Picker("交付模式", selection: Binding(get: { input.deliveryMode ?? "deliver" }, set: { input.deliveryMode = $0 })) {
                        Text("交付").tag("deliver")
                        Text("审查").tag("audit")
                        Text("提议").tag("propose")
                        Text("整理").tag("curate")
                    }
                    Picker("通知策略", selection: Binding(get: { input.notifyPolicy ?? "always" }, set: { input.notifyPolicy = $0; input.quiet = $0 == "silent" })) {
                        Text("总是").tag("always")
                        Text("需要处理时").tag("actionable")
                        Text("静默").tag("silent")
                    }
                    Toggle("生成待办事项", isOn: Binding(get: { input.workItem ?? true }, set: { input.workItem = $0 }))
                }

                if let error { Text(error).foregroundStyle(LeverTheme.unreadRed) }
            }
            .navigationTitle(plan == nil ? "新建自动化" : "编辑自动化")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("保存") { save() }
                        .disabled(saving || input.name.trimmingCharacters(in: .whitespaces).isEmpty || input.prompt.trimmingCharacters(in: .whitespaces).isEmpty || targets.filter { $0.enabled != false }.isEmpty)
                }
            }
            .sheet(isPresented: Binding(
                get: { editingTargetIndex != nil },
                set: { if !$0 { editingTargetIndex = nil } }
            )) {
                if let idx = editingTargetIndex, targets.indices.contains(idx) {
                    AutomationTargetEditorSheet(
                        works: works,
                        deviceId: targetDevice,
                        destinationMode: input.destination.mode,
                        target: $targets[idx]
                    )
                }
            }
            .onAppear(perform: load)
        }
    }

    @ViewBuilder
    private var targetsSection: some View {
        if targets.count == 1 {
            Section("Agent 与运行时") {
                let agentId = targets[0].agentId
                Picker("Agent", selection: Binding(
                    get: { targets[0].agentId },
                    set: { nextAgent in
                        targets[0].agentId = nextAgent
                        targets[0].workingCopyId = nil
                        targets[0].chatId = nil
                        targets[0].selection = nil
                    }
                )) {
                    ForEach(works.agents(on: targetDevice), id: \.id) { Text($0.name).tag($0.id) }
                }

                let copies = works.workingCopies(targetDevice, agentId)
                if !copies.isEmpty {
                    Picker("工作目录", selection: Binding(
                        get: { targets[0].workingCopyId ?? "" },
                        set: { targets[0].workingCopyId = $0.isEmpty ? nil : $0 }
                    )) {
                        Text("默认目录").tag("")
                        ForEach(copies) { Text($0.name).tag($0.id) }
                    }
                }

                let chats = works.chats(targetDevice, agentId)
                if input.destination.mode != "newChat" && !chats.isEmpty {
                    Picker("投递对话", selection: Binding(
                        get: { targets[0].chatId ?? "" },
                        set: { targets[0].chatId = $0.isEmpty ? nil : $0 }
                    )) {
                        Text("自动创建专属对话").tag("")
                        ForEach(chats, id: \.id) { Text($0.title).tag($0.id) }
                    }
                }

                RuntimeSelectionControls(
                    works: works,
                    deviceId: targetDevice,
                    agentId: agentId,
                    selection: Binding(
                        get: { targets[0].selection ?? AutomationSelection() },
                        set: { targets[0].selection = $0.cleaned }
                    )
                )

                Button {
                    if let first = works.agents(on: targetDevice).first {
                        targets.append(AutomationTarget(id: UUID().uuidString.lowercased(), agentId: first.id, enabled: true))
                    }
                } label: {
                    Label("添加更多执行目标", systemImage: "plus.circle")
                }
            }
        } else {
            Section("执行目标（多目标并行）") {
                ForEach(Array(targets.enumerated()), id: \.element.id) { idx, target in
                    Button {
                        editingTargetIndex = idx
                    } label: {
                        HStack {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(works.agentName(targetDevice, target.agentId) ?? target.agentId)
                                    .foregroundStyle(target.enabled == false ? LeverTheme.inkTertiary : LeverTheme.inkPrimary)
                                Text(targetRowSubtitle(target))
                                    .font(.system(size: 12))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                            }
                            Spacer()
                            Image(systemName: "chevron.right")
                                .font(.system(size: 12))
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                    }
                }
                .onDelete { offsets in
                    targets.remove(atOffsets: offsets)
                }

                Button {
                    if let first = works.agents(on: targetDevice).first {
                        let added = AutomationTarget(id: UUID().uuidString.lowercased(), agentId: first.id, enabled: true)
                        targets.append(added)
                        editingTargetIndex = targets.count - 1
                    }
                } label: {
                    Label("添加执行目标", systemImage: "plus.circle")
                }
            }
        }
    }

    private func targetRowSubtitle(_ t: AutomationTarget) -> String {
        var items: [String] = []
        if t.enabled == false { items.append("已停用") }
        if let wc = t.workingCopyId, !wc.isEmpty {
            items.append(works.workingCopies(targetDevice, t.agentId).first(where: { $0.id == wc })?.name ?? wc)
        } else {
            items.append("默认目录")
        }
        if let model = t.selection?.model, !model.isEmpty {
            items.append(works.models(targetDevice, t.agentId).first(where: { $0.id == model })?.displayName ?? model)
        }
        if let prompt = t.prompt, !prompt.isEmpty { items.append("含补充指令") }
        return items.joined(separator: " · ")
    }

    @ViewBuilder
    private var scheduleFields: some View {
        Picker("频率", selection: $frequency) {
            ForEach(Frequency.allCases) { Text($0.rawValue).tag($0) }
        }
        switch frequency {
        case .once: DatePicker("日期", selection: $date, displayedComponents: .date)
        case .weekly:
            HStack {
                ForEach([1, 2, 3, 4, 5, 6, 0], id: \.self) { day in
                    Button(weekdayNames[day]) {
                        if weekdays.contains(day) {
                            if weekdays.count > 1 { weekdays.remove(day) }
                        } else {
                            weekdays.insert(day)
                        }
                    }
                    .buttonStyle(.bordered)
                    .tint(weekdays.contains(day) ? LeverTheme.inkPrimary : LeverTheme.inkTertiary)
                }
            }
        case .monthly: Stepper("每月 \(dayOfMonth) 日", value: $dayOfMonth, in: 1...31)
        case .interval:
            Stepper(
                intervalMinutes % 60 == 0 ? "每 \(intervalMinutes / 60) 小时" : "每 \(intervalMinutes) 分钟",
                value: $intervalMinutes,
                in: 5...(24 * 60),
                step: intervalMinutes < 60 ? 5 : 60
            )
        default: EmptyView()
        }
        if frequency != .interval {
            DatePicker("时间", selection: $time, displayedComponents: .hourAndMinute)
            let zones = Self.commonTimezones.contains(timezone) ? Self.commonTimezones : ([timezone] + Self.commonTimezones)
            Picker("时区", selection: $timezone) {
                ForEach(zones, id: \.self) { Text($0).tag($0) }
            }
        }
    }

    @ViewBuilder
    private var eventFields: some View {
        Picker("事件来源", selection: $sourceKey) {
            Text("Webhook").tag("webhook")
            ForEach(eventTypes, id: \.contribution.id) { Text($0.label).tag($0.pluginId + "/" + $0.contribution.id) }
        }
        if let source {
            ForEach(source.contribution.fields, id: \.id) { field in
                if field.kind == "secret" {
                    SecureField(field.label, text: binding(field))
                } else {
                    TextField(field.label, text: binding(field), prompt: field.placeholder.map { Text($0) })
                }
            }
        } else if plan == nil {
            Text("保存后将生成专属 Webhook 地址与 Bearer Token")
                .font(.system(size: 12.5))
                .foregroundStyle(LeverTheme.inkTertiary)
        }
        Stepper(
            "每批 \(input.trigger.batchSize ?? 1) 个事件",
            value: Binding(get: { input.trigger.batchSize ?? 1 }, set: { input.trigger.batchSize = $0 }),
            in: 1...50
        )
    }

    private func binding(_ field: EventSourceField) -> Binding<String> {
        Binding(get: { sourceFields[field.id] ?? field.default ?? "" }, set: { sourceFields[field.id] = $0 })
    }

    private func load() {
        targetDevice = deviceId
        guard let plan else {
            if let first = works.agents(on: deviceId).first {
                targets = [AutomationTarget(id: UUID().uuidString.lowercased(), agentId: first.id, enabled: true)]
            }
            return
        }
        input = plan.input
        targets = plan.effectiveTargets.map { t in
            var copy = t
            if copy.id == "primary" { copy.id = UUID().uuidString.lowercased() }
            return copy
        }
        let s = plan.trigger.schedule
        if let tz = s?.timezone, !tz.isEmpty { timezone = tz }
        if let minutes = s?.intervalMinutes { frequency = .interval; intervalMinutes = minutes }
        else if let day = s?.date { frequency = .once; date = Self.dayFormat.date(from: day) ?? .now }
        else if let day = s?.dayOfMonth { frequency = .monthly; dayOfMonth = day }
        else if let days = s?.weekdays, !days.isEmpty {
            weekdays = Set(days)
            frequency = Set(days) == [1, 2, 3, 4, 5] ? .weekdays : .weekly
        }
        if let t = s?.time, let parsed = Self.timeFormat.date(from: t) { time = parsed }
        if let source = plan.trigger.source {
            sourceKey = source.pluginId + "/" + source.contributionId
            sourceFields = source.config ?? [:]
        }
    }

    private static let dayFormat: DateFormatter = { let f = DateFormatter(); f.dateFormat = "yyyy-MM-dd"; f.locale = Locale(identifier: "en_US_POSIX"); return f }()
    private static let timeFormat: DateFormatter = { let f = DateFormatter(); f.dateFormat = "HH:mm"; f.locale = Locale(identifier: "en_US_POSIX"); return f }()

    private func save() {
        var next = input
        if next.trigger.kind == "schedule" {
            var s = AutomationSchedule()
            if frequency == .interval {
                s.intervalMinutes = intervalMinutes
            } else {
                s.time = Self.timeFormat.string(from: time)
                s.timezone = timezone
                switch frequency {
                case .once: s.date = Self.dayFormat.string(from: date)
                case .weekdays: s.weekdays = [1, 2, 3, 4, 5]
                case .weekly: s.weekdays = weekdays.sorted()
                case .monthly: s.dayOfMonth = dayOfMonth
                default: break
                }
            }
            next.trigger = AutomationTrigger(kind: "schedule", schedule: s)
        } else {
            next.trigger.schedule = nil
            next.trigger.source = source.map { AutomationEventSource(pluginId: $0.pluginId, contributionId: $0.contribution.id, config: sourceFields) }
        }

        let isNewChat = next.destination.mode == "newChat"
        let cleanedTargets: [AutomationTarget] = targets.map { t in
            var copy = t
            copy.selection = t.selection?.cleaned
            if isNewChat { copy.chatId = nil }
            if let prompt = copy.prompt?.trimmingCharacters(in: .whitespacesAndNewlines), !prompt.isEmpty {
                copy.prompt = prompt
            } else {
                copy.prompt = nil
            }
            return copy
        }

        if cleanedTargets.count == 1, cleanedTargets[0].prompt == nil, cleanedTargets[0].enabled != false {
            let primary = cleanedTargets[0]
            next.destination.agentId = primary.agentId
            next.destination.workingCopyId = primary.workingCopyId
            next.destination.chatId = isNewChat ? nil : primary.chatId
            next.selection = primary.selection
            next.targets = nil
        } else {
            next.targets = cleanedTargets
            next.destination.agentId = cleanedTargets.first(where: { $0.enabled != false })?.agentId ?? cleanedTargets.first?.agentId
            next.destination.workingCopyId = nil
            next.destination.chatId = nil
            next.selection = nil
        }

        saving = true
        Task {
            do {
                let saved = try await works.savePlan(targetDevice, id: plan?.id, next)
                dismiss()
                if plan == nil {
                    onCreated?(PlanRoute(deviceId: targetDevice, planId: saved.id))
                }
            } catch {
                self.error = error.localizedDescription
            }
            saving = false
        }
    }
}

private struct AutomationTargetEditorSheet: View {
    let works: WorksStore
    let deviceId: String
    let destinationMode: String
    @Binding var target: AutomationTarget
    @Environment(\.dismiss) private var dismiss

    private var copies: [DirectoryGroup] { works.workingCopies(deviceId, target.agentId) }
    private var chats: [(id: String, title: String)] { works.chats(deviceId, target.agentId) }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Toggle("启用此目标", isOn: Binding(
                        get: { target.enabled ?? true },
                        set: { target.enabled = $0 }
                    ))
                    Picker("Agent", selection: $target.agentId) {
                        ForEach(works.agents(on: deviceId), id: \.id) { Text($0.name).tag($0.id) }
                    }
                    .onChange(of: target.agentId) { _, _ in
                        target.workingCopyId = nil
                        target.chatId = nil
                        target.selection = nil
                    }

                    if !copies.isEmpty {
                        Picker("工作目录", selection: Binding(
                            get: { target.workingCopyId ?? "" },
                            set: { target.workingCopyId = $0.isEmpty ? nil : $0 }
                        )) {
                            Text("默认目录").tag("")
                            ForEach(copies) { Text($0.name).tag($0.id) }
                        }
                    }

                    if destinationMode != "newChat" && !chats.isEmpty {
                        Picker("投递对话", selection: Binding(
                            get: { target.chatId ?? "" },
                            set: { target.chatId = $0.isEmpty ? nil : $0 }
                        )) {
                            Text("自动创建专属对话").tag("")
                            ForEach(chats, id: \.id) { Text($0.title).tag($0.id) }
                        }
                    }
                }

                Section("运行时覆盖") {
                    RuntimeSelectionControls(
                        works: works,
                        deviceId: deviceId,
                        agentId: target.agentId,
                        selection: Binding(
                            get: { target.selection ?? AutomationSelection() },
                            set: { target.selection = $0.cleaned }
                        )
                    )
                }

                Section("目标补充指令") {
                    TextField("仅对该目标附加的说明（可选）", text: Binding(
                        get: { target.prompt ?? "" },
                        set: { target.prompt = $0.isEmpty ? nil : $0 }
                    ), axis: .vertical)
                    .lineLimit(3...8)
                }
            }
            .navigationTitle("配置执行目标")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("完成") { dismiss() } }
            }
        }
    }
}
