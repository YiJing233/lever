import Observation
import SwiftUI

enum AutomationFrequency: String, CaseIterable, Identifiable {
    case daily = "每天"
    case weekdays = "工作日"
    case weekly = "指定星期"
    case monthly = "每月"
    case interval = "固定间隔"
    case once = "仅一次"

    var id: String { rawValue }
}

enum AutomationConfigSectionID: String, Hashable {
    case prompt
    case targets
    case trigger
    case output
}

/// Shared draft model for creating or inline-editing an `Automation`, preserving 1:1 wire compatibility with Desktop.
@Observable
@MainActor
final class AutomationFormModel {
    var targetDevice: String = ""
    var name: String = ""
    var prompt: String = ""
    var targets: [AutomationTarget] = []

    var triggerKind: String = "schedule" // "schedule" | "event"
    var frequency: AutomationFrequency = .daily
    var date: Date = .now
    var time: Date = Calendar.current.date(bySettingHour: 9, minute: 0, second: 0, of: .now) ?? .now
    var timezone: String = TimeZone.current.identifier
    var weekdays: Set<Int> = [1, 3, 5]
    var dayOfMonth: Int = 1
    var intervalMinutes: Int = 60

    var sourceKey: String = "webhook"
    var sourceFields: [String: String] = [:]
    var batchSize: Int = 1

    var destinationMode: String = "topic" // "topic" | "chat" | "newChat"
    var deliveryMode: String = "deliver" // "deliver" | "audit" | "propose" | "curate"
    var notifyPolicy: String = "always" // "always" | "actionable" | "silent"
    var workItem: Bool = true

    private var initialSourceKey: String = "webhook"
    private var initialSourceConfig: [String: String] = [:]
    private var savedSecretIds: Set<String> = []

    private static let dayFormat: DateFormatter = {
        let f = DateFormatter()
        f.dateFormat = "yyyy-MM-dd"
        f.locale = Locale(identifier: "en_US_POSIX")
        return f
    }()

    private static let timeFormat: DateFormatter = {
        let f = DateFormatter()
        f.dateFormat = "HH:mm"
        f.locale = Locale(identifier: "en_US_POSIX")
        return f
    }()

    func load(deviceId: String, plan: Automation?, works: WorksStore) {
        targetDevice = deviceId
        guard let plan else {
            if let first = works.agents(on: deviceId).first {
                targets = [AutomationTarget(id: UUID().uuidString.lowercased(), agentId: first.id, enabled: true)]
            } else {
                targets = []
            }
            workItem = false
            return
        }

        name = plan.name
        prompt = plan.prompt
        targets = plan.effectiveTargets.map { t in
            var copy = t
            if copy.id == "primary" || copy.id.isEmpty {
                copy.id = UUID().uuidString.lowercased()
            }
            return copy
        }

        triggerKind = plan.trigger.kind
        let s = plan.trigger.schedule
        if let tz = s?.timezone, !tz.isEmpty { timezone = tz }
        if let minutes = s?.intervalMinutes, minutes > 0 {
            frequency = .interval
            intervalMinutes = minutes
        } else if let day = s?.date, !day.isEmpty {
            frequency = .once
            date = Self.dayFormat.date(from: day) ?? .now
        } else if let dom = s?.dayOfMonth, dom > 0 {
            frequency = .monthly
            dayOfMonth = dom
        } else if let days = s?.weekdays, !days.isEmpty {
            weekdays = Set(days)
            frequency = Set(days) == [1, 2, 3, 4, 5] ? .weekdays : .weekly
        } else {
            frequency = .daily
        }
        if let t = s?.time, let parsed = Self.timeFormat.date(from: t) {
            time = parsed
        }

        if let src = plan.trigger.source {
            let key = "\(src.pluginId)/\(src.contributionId)"
            sourceKey = key
            initialSourceKey = key
            initialSourceConfig = src.config ?? [:]
            sourceFields = src.config ?? [:]
        } else {
            sourceKey = "webhook"
            initialSourceKey = "webhook"
            initialSourceConfig = [:]
            sourceFields = [:]
        }
        savedSecretIds = Set(plan.sourceSecrets ?? [])
        batchSize = max(1, plan.trigger.batchSize ?? 1)

        destinationMode = plan.destination.mode
        deliveryMode = works.deliveryMode(of: plan)
        notifyPolicy = works.notifyPolicy(of: plan)
        workItem = plan.workItem ?? true
    }

    func hasSavedSecret(for fieldId: String) -> Bool {
        sourceKey == initialSourceKey && savedSecretIds.contains(fieldId) && (sourceFields[fieldId] ?? "").isEmpty
    }

    func canSave(eventTypes: [AutomationEventType]) -> Bool {
        guard !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              !prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              !targets.filter({ $0.enabled != false && !$0.agentId.isEmpty }).isEmpty else {
            return false
        }
        if triggerKind == "event" && sourceKey != "webhook" {
            guard let source = eventTypes.first(where: { "\($0.pluginId)/\($0.contribution.id)" == sourceKey }) else {
                return false
            }
            for field in source.contribution.fields where field.required == true {
                let raw = (sourceFields[field.id] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let def = (field.default ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                if raw.isEmpty && def.isEmpty && !hasSavedSecret(for: field.id) {
                    return false
                }
            }
        }
        return true
    }

    var schedulePreview: String {
        if triggerKind == "event" {
            return batchSize > 1 ? "每累计 \(batchSize) 条事件运行一轮" : "收到事件立即运行"
        }
        if frequency == .interval {
            return intervalMinutes % 60 == 0 ? "每 \(intervalMinutes / 60) 小时运行" : "每 \(intervalMinutes) 分钟运行"
        }
        let timeStr = Self.timeFormat.string(from: time)
        let tzSuffix = timezone != TimeZone.current.identifier ? " (\(timezone))" : ""
        switch frequency {
        case .daily:
            return "每天 \(timeStr)\(tzSuffix)"
        case .weekdays:
            return "周一至周五 \(timeStr)\(tzSuffix)"
        case .weekly:
            let names = ["日", "一", "二", "三", "四", "五", "六"]
            let ordered = [1, 2, 3, 4, 5, 6, 0].filter { weekdays.contains($0) }.map { names[$0] }
            return "每周\(ordered.joined(separator: "、")) \(timeStr)\(tzSuffix)"
        case .monthly:
            return "每月 \(dayOfMonth) 日 \(timeStr)\(tzSuffix)"
        case .once:
            return "\(Self.dayFormat.string(from: date)) \(timeStr)\(tzSuffix)"
        case .interval:
            return ""
        }
    }

    func buildInput(eventTypes: [AutomationEventType]) -> AutomationInput {
        let trigger: AutomationTrigger
        if triggerKind == "schedule" {
            var s = AutomationSchedule()
            if frequency == .interval {
                s.intervalMinutes = intervalMinutes
            } else {
                s.time = Self.timeFormat.string(from: time)
                s.timezone = timezone
                switch frequency {
                case .once:
                    s.date = Self.dayFormat.string(from: date)
                case .weekdays:
                    s.weekdays = [1, 2, 3, 4, 5]
                case .weekly:
                    s.weekdays = [1, 2, 3, 4, 5, 6, 0].filter { weekdays.contains($0) }
                case .monthly:
                    s.dayOfMonth = dayOfMonth
                case .daily, .interval:
                    break
                }
            }
            trigger = AutomationTrigger(kind: "schedule", schedule: s)
        } else {
            let matchedSource = eventTypes.first { "\($0.pluginId)/\($0.contribution.id)" == sourceKey }
            var mergedFields = sourceFields
            if let matchedSource, sourceKey == initialSourceKey {
                for f in matchedSource.contribution.fields where f.kind == "secret" {
                    if (mergedFields[f.id] ?? "").isEmpty, let old = initialSourceConfig[f.id] {
                        mergedFields[f.id] = old
                    }
                }
            }
            trigger = AutomationTrigger(
                kind: "event",
                schedule: nil,
                batchSize: max(1, min(50, batchSize)),
                source: matchedSource.map {
                    AutomationEventSource(pluginId: $0.pluginId, contributionId: $0.contribution.id, config: mergedFields)
                }
            )
        }

        let isNewChat = destinationMode == "newChat"
        let cleanedTargets: [AutomationTarget] = targets.map { t in
            var copy = t
            copy.selection = t.selection?.cleaned
            if isNewChat || targets.count > 1 { copy.chatId = nil }
            if let p = copy.prompt?.trimmingCharacters(in: .whitespacesAndNewlines), !p.isEmpty {
                copy.prompt = p
            } else {
                copy.prompt = nil
            }
            return copy
        }

        var destination = AutomationDestination(mode: destinationMode)
        var topSelection: AutomationSelection? = nil
        var finalTargets: [AutomationTarget]? = nil

        if cleanedTargets.count == 1, cleanedTargets[0].prompt == nil, cleanedTargets[0].enabled != false {
            let primary = cleanedTargets[0]
            destination.agentId = primary.agentId
            destination.workingCopyId = primary.workingCopyId
            destination.chatId = isNewChat ? nil : primary.chatId
            topSelection = primary.selection
        } else {
            finalTargets = cleanedTargets
            destination.agentId = cleanedTargets.first(where: { $0.enabled != false })?.agentId ?? cleanedTargets.first?.agentId
        }

        return AutomationInput(
            name: String(name.trimmingCharacters(in: .whitespacesAndNewlines).prefix(80)),
            prompt: prompt.trimmingCharacters(in: .whitespacesAndNewlines),
            trigger: trigger,
            destination: destination,
            selection: topSelection,
            targets: finalTargets,
            notifyPolicy: notifyPolicy,
            deliveryMode: deliveryMode,
            workItem: workItem,
            quiet: notifyPolicy == "silent"
        )
    }
}

// MARK: - Modal Sheet Wrapper for Creating / Editing an Automation

struct AutomationEditor: View {
    @Bindable var works: WorksStore
    let deviceId: String
    let plan: Automation?
    var onCreated: ((PlanRoute) -> Void)? = nil
    @Environment(\.dismiss) private var dismiss

    @State private var form = AutomationFormModel()
    @State private var saving = false
    @State private var error: String?

    private var adminDevices: [DeviceInfo] {
        works.devices.filter { works.isAdmin($0.id) && works.isOnline($0.id) }
    }
    private var eventTypes: [AutomationEventType] {
        works.automations[form.targetDevice]?.eventTypes ?? []
    }
    private var isValid: Bool {
        form.canSave(eventTypes: eventTypes) && !saving
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    if plan == nil && adminDevices.count > 1 {
                        DeviceFilterStrip(
                            hosts: adminDevices,
                            selectedDeviceId: Binding(
                                get: { form.targetDevice },
                                set: { nextDev in
                                    guard let nextDev, nextDev != form.targetDevice else { return }
                                    form.targetDevice = nextDev
                                    if let first = works.agents(on: nextDev).first {
                                        form.targets = [AutomationTarget(id: UUID().uuidString.lowercased(), agentId: first.id, enabled: true)]
                                    } else {
                                        form.targets = []
                                    }
                                }
                            )
                        )
                    }

                    AutomationConfigSectionsView(works: works, form: form)

                    if let error {
                        Text(error)
                            .font(.system(size: 13))
                            .foregroundStyle(LeverTheme.unreadRed)
                            .padding(.horizontal, 4)
                    }
                }
                .padding(.horizontal, 16)
                .padding(.top, 12)
                .padding(.bottom, 36)
            }
            .scrollDismissesKeyboard(.interactively)
            .background(LeverTheme.canvas.ignoresSafeArea())
            .floatingBottomBar {
                LiquidGlassGroup(spacing: 10) {
                    LiquidGlassProminentButton(
                        title: plan == nil ? "创建自动化计划" : "保存规则修改",
                        systemImage: "checkmark",
                        size: .md,
                        isLoading: saving,
                        fullWidth: true
                    ) {
                        submit()
                    }
                    .disabled(!isValid)
                    .opacity(isValid ? 1 : 0.45)
                    .padding(.horizontal, 16)
                    .padding(.top, 8)
                    .padding(.bottom, 10)
                }
            }
            .navigationTitle(plan == nil ? "新建自动化" : "编辑自动化")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                        .foregroundStyle(LeverTheme.inkSecondary)
                }
            }
            .onAppear {
                form.load(deviceId: deviceId, plan: plan, works: works)
            }
        }
        .presentationDetents([.large])
        .presentationDragIndicator(.visible)
    }

    private func submit() {
        let input = form.buildInput(eventTypes: eventTypes)
        saving = true
        error = nil
        Task {
            do {
                let saved = try await works.savePlan(form.targetDevice, id: plan?.id, input)
                works.store.showBanner(plan == nil ? "已创建自动化计划" : "已保存自动化配置")
                dismiss()
                if plan == nil {
                    onCreated?(PlanRoute(deviceId: form.targetDevice, planId: saved.id))
                }
            } catch {
                self.error = error.localizedDescription
            }
            saving = false
        }
    }
}

// MARK: - Shared 4-Section Structured Configurator (Used in Both Sheet & Inline Plan Config Tab)

struct AutomationConfigSectionsView: View {
    @Bindable var works: WorksStore
    @Bindable var form: AutomationFormModel

    @State private var showingFullPromptEditor = false
    @State private var showingTimezonePicker = false
    @State private var expandedPromptTargetIds: Set<String> = []

    private var eventTypes: [AutomationEventType] {
        works.automations[form.targetDevice]?.eventTypes ?? []
    }
    private var selectedEventSource: AutomationEventType? {
        eventTypes.first { "\($0.pluginId)/\($0.contribution.id)" == form.sourceKey }
    }
    private var agentsOnDevice: [ArchiveRecord] {
        works.store.mergedIndex(for: form.targetDevice).filter { $0.kind == "agent" }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 20) {
            basicsSection
                .id(AutomationConfigSectionID.prompt)

            targetsSection
                .id(AutomationConfigSectionID.targets)

            triggerSection
                .id(AutomationConfigSectionID.trigger)

            outputSection
                .id(AutomationConfigSectionID.output)
        }
        .sheet(isPresented: $showingFullPromptEditor) {
            FullScreenInstructionsEditorView(
                agentName: form.name.isEmpty ? "自动化指令" : form.name,
                instructions: $form.prompt
            )
        }
        .sheet(isPresented: $showingTimezonePicker) {
            SearchableTimezoneSheet(selectedTimezone: $form.timezone)
        }
    }

    // MARK: 1. Basics & Prompt

    private var basicsSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                WorkbenchSectionHeader(title: "基础与执行指令")
                Spacer()
                LiquidGlassCapsuleButton(title: "全屏编辑", systemImage: "arrow.up.left.and.arrow.down.right", size: .xs) {
                    showingFullPromptEditor = true
                }
            }

            WorkbenchCard(padding: 0) {
                VStack(spacing: 0) {
                    TextField("计划名称（如：每日早报审查、PR 自动巡检）", text: $form.name)
                        .font(.system(size: 16, weight: .semibold))
                        .foregroundStyle(LeverTheme.inkPrimary)
                        .padding(.horizontal, 14)
                        .padding(.vertical, 13)

                    Divider().overlay(LeverTheme.hairline).padding(.leading, 14)

                    TextField(
                        form.targets.count > 1 ? "通用执行指令（所有执行目标共享）…" : "希望 Agent 定期或收到事件后做什么？",
                        text: $form.prompt,
                        axis: .vertical
                    )
                    .font(.system(size: 14.5))
                    .foregroundStyle(LeverTheme.inkPrimary)
                    .lineLimit(5...12)
                    .padding(.horizontal, 14)
                    .padding(.vertical, 12)
                }
            }
        }
    }

    // MARK: 2. Unified Targets & Runtime

    private var targetsSection: some View {
        VStack(alignment: .leading, spacing: 10) {
            WorkbenchSectionHeader(
                title: form.targets.count > 1 ? "执行目标（\(form.targets.count) 个范围并行）" : "执行对象与运行时",
                subtitle: form.targets.count > 1 ? "各自独立运行，统一汇入运行流" : nil
            )

            if agentsOnDevice.isEmpty {
                WorkbenchCard {
                    Text("当前设备尚无可用 Agent，请先在「聊天」页创建一个 Agent。")
                        .font(.system(size: 13.5))
                        .foregroundStyle(LeverTheme.inkSecondary)
                }
            } else {
                ForEach($form.targets) { $target in
                    targetCard(target: $target)
                }

                LiquidGlassCapsuleButton(
                    title: form.targets.isEmpty ? "添加执行 Agent" : "添加并行 Agent / 范围",
                    systemImage: "plus",
                    size: .sm
                ) {
                    let existingAgentIds = Set(form.targets.map(\.agentId))
                    let nextAgent = agentsOnDevice.first(where: { !existingAgentIds.contains($0.id) }) ?? agentsOnDevice.first
                    if let nextAgent {
                        withAnimation(.spring(response: 0.28, dampingFraction: 0.86)) {
                            form.targets.append(
                                AutomationTarget(id: UUID().uuidString.lowercased(), agentId: nextAgent.id, enabled: true)
                            )
                        }
                    }
                }
            }
        }
    }

    private func targetCard(target: Binding<AutomationTarget>) -> some View {
        let currentTarget = target.wrappedValue
        let agentRec = works.agentRecord(form.targetDevice, currentTarget.agentId)
        let copies = works.workingCopies(form.targetDevice, currentTarget.agentId)
        let chats = works.chats(form.targetDevice, currentTarget.agentId)
        let isMulti = form.targets.count > 1
        let isEnabled = currentTarget.enabled != false
        let showExtraPrompt = isMulti && (expandedPromptTargetIds.contains(currentTarget.id) || (currentTarget.prompt?.isEmpty == false))

        return WorkbenchCard(padding: 13) {
            VStack(alignment: .leading, spacing: 12) {
                // Agent Header Row
                HStack(spacing: 10) {
                    Menu {
                        ForEach(agentsOnDevice) { candidate in
                            Button {
                                target.wrappedValue.agentId = candidate.id
                                target.wrappedValue.workingCopyId = nil
                                target.wrappedValue.chatId = nil
                                target.wrappedValue.selection = nil
                            } label: {
                                HStack {
                                    Text(candidate.title ?? "Agent")
                                    if candidate.id == currentTarget.agentId {
                                        Image(systemName: "checkmark")
                                    }
                                }
                            }
                        }
                    } label: {
                        HStack(spacing: 9) {
                            AgentAvatarView(
                                name: agentRec?.title ?? "AG",
                                avatar: agentRec?.avatar,
                                avatarSpec: agentRec?.avatarSpec,
                                deviceId: form.targetDevice,
                                store: works.store,
                                seed: currentTarget.agentId,
                                size: 34
                            )
                            VStack(alignment: .leading, spacing: 1.5) {
                                HStack(spacing: 4) {
                                    Text(agentRec?.title ?? "选择 Agent")
                                        .font(.system(size: 15, weight: .semibold))
                                        .foregroundStyle(isEnabled ? LeverTheme.inkPrimary : LeverTheme.inkTertiary)
                                    Image(systemName: "chevron.up.chevron.down")
                                        .font(.system(size: 10, weight: .semibold))
                                        .foregroundStyle(LeverTheme.inkTertiary)
                                }
                                Text(workingCopyLabel(for: currentTarget, copies: copies))
                                    .font(.system(size: 11.5))
                                    .foregroundStyle(LeverTheme.inkTertiary)
                            }
                        }
                    }
                    .buttonStyle(.plain)

                    Spacer()

                    if isMulti {
                        Toggle("", isOn: Binding(
                            get: { target.wrappedValue.enabled ?? true },
                            set: { target.wrappedValue.enabled = $0 }
                        ))
                        .labelsHidden()
                        .tint(LeverTheme.switchTint)
                        .scaleEffect(0.88)

                        Button {
                            Haptics.light()
                            withAnimation(.spring(response: 0.26, dampingFraction: 0.86)) {
                                form.targets.removeAll { $0.id == currentTarget.id }
                            }
                        } label: {
                            Image(systemName: "trash")
                                .font(.system(size: 13, weight: .medium))
                                .foregroundStyle(LeverTheme.unreadRed)
                                .frame(width: 30, height: 30)
                                .background(LeverTheme.surfaceInset, in: Circle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("移除执行目标")
                    }
                }

                if isEnabled {
                    // Working Directory Capsules
                    if !copies.isEmpty {
                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: 6) {
                                miniPill("默认目录", active: (currentTarget.workingCopyId ?? "").isEmpty) {
                                    target.wrappedValue.workingCopyId = nil
                                }
                                ForEach(copies) { copy in
                                    miniPill(copy.name, active: currentTarget.workingCopyId == copy.id) {
                                        target.wrappedValue.workingCopyId = copy.id
                                    }
                                }
                            }
                        }
                    }

                    // Existing vs Dedicated Chat (Single Target & non-newChat)
                    if !isMulti && form.destinationMode != "newChat" && !chats.isEmpty {
                        HStack {
                            Text("投递对话")
                                .font(.system(size: 12.5, weight: .medium))
                                .foregroundStyle(LeverTheme.inkSecondary)
                            Spacer()
                            Menu {
                                Button {
                                    target.wrappedValue.chatId = nil
                                } label: {
                                    HStack {
                                        Text("自动创建专属对话")
                                        if (currentTarget.chatId ?? "").isEmpty { Image(systemName: "checkmark") }
                                    }
                                }
                                Divider()
                                ForEach(chats, id: \.id) { chat in
                                    Button {
                                        target.wrappedValue.chatId = chat.id
                                    } label: {
                                        HStack {
                                            Text(chat.title)
                                            if currentTarget.chatId == chat.id { Image(systemName: "checkmark") }
                                        }
                                    }
                                }
                            } label: {
                                HStack(spacing: 4) {
                                    let currentChatTitle = chats.first(where: { $0.id == currentTarget.chatId })?.title ?? "专属对话"
                                    Text(currentChatTitle)
                                        .font(.system(size: 12.5, weight: .medium))
                                        .foregroundStyle(LeverTheme.inkPrimary)
                                        .lineLimit(1)
                                    Image(systemName: "chevron.up.chevron.down")
                                        .font(.system(size: 9.5, weight: .semibold))
                                        .foregroundStyle(LeverTheme.inkTertiary)
                                }
                                .padding(.horizontal, 10)
                                .padding(.vertical, 5)
                                .background(LeverTheme.surfaceInset, in: Capsule())
                            }
                        }
                    }

                    // Model / Effort / Speed / Permission Override
                    WorkbenchRuntimeOverrideCard(
                        works: works,
                        deviceId: form.targetDevice,
                        agentId: currentTarget.agentId,
                        warnOnAskPermission: true,
                        selection: Binding(
                            get: { target.wrappedValue.selection ?? AutomationSelection() },
                            set: { target.wrappedValue.selection = $0.cleaned }
                        )
                    )

                    if isMulti {
                        if showExtraPrompt {
                            TextField(
                                "该目标的专属补充说明（可选，留空继承主指令）",
                                text: Binding(
                                    get: { target.wrappedValue.prompt ?? "" },
                                    set: { target.wrappedValue.prompt = $0.isEmpty ? nil : $0 }
                                ),
                                axis: .vertical
                            )
                            .font(.system(size: 13.5))
                            .lineLimit(2...6)
                            .padding(10)
                            .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                        } else {
                            Button {
                                Haptics.light()
                                expandedPromptTargetIds.insert(currentTarget.id)
                            } label: {
                                Label("添加此目标专属指令", systemImage: "plus.bubble")
                                    .font(.system(size: 12, weight: .medium))
                                    .foregroundStyle(LeverTheme.inkSecondary)
                            }
                            .buttonStyle(.plain)
                        }
                    }
                }
            }
        }
    }

    private func workingCopyLabel(for target: AutomationTarget, copies: [DirectoryGroup]) -> String {
        if let wc = target.workingCopyId, !wc.isEmpty {
            return copies.first(where: { $0.id == wc })?.name ?? wc
        }
        return "默认工作目录"
    }

    private func miniPill(_ label: String, active: Bool, action: @escaping () -> Void) -> some View {
        Button {
            Haptics.light()
            action()
        } label: {
            Text(label)
                .font(.system(size: 12, weight: active ? .semibold : .medium))
                .foregroundStyle(active ? LeverTheme.canvas : LeverTheme.inkSecondary)
                .padding(.horizontal, 10)
                .frame(height: 28)
                .background(active ? LeverTheme.inkPrimary : LeverTheme.surfaceInset, in: Capsule())
        }
        .buttonStyle(.plain)
    }

    // MARK: 3. Trigger (Touch-First Schedule & Event Controls)

    private var triggerSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            WorkbenchSectionHeader(title: "触发方式", subtitle: form.schedulePreview)

            WorkbenchCard(padding: 13) {
                VStack(alignment: .leading, spacing: 14) {
                    MonochromeSegmentedControl(
                        options: [("schedule", "定时触发"), ("event", "事件 / Webhook")],
                        selection: $form.triggerKind
                    )

                    if form.triggerKind == "schedule" {
                        scheduleControls
                    } else {
                        eventControls
                    }
                }
            }
        }
    }

    private var scheduleControls: some View {
        VStack(alignment: .leading, spacing: 14) {
            // Frequency 3x2 Grid
            LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 7), count: 3), spacing: 7) {
                ForEach(AutomationFrequency.allCases) { freq in
                    let active = form.frequency == freq
                    Button {
                        Haptics.light()
                        withAnimation(.spring(response: 0.25, dampingFraction: 0.88)) {
                            form.frequency = freq
                        }
                    } label: {
                        Text(freq.rawValue)
                            .font(.system(size: 12.5, weight: active ? .semibold : .medium))
                            .foregroundStyle(active ? LeverTheme.canvas : LeverTheme.inkPrimary)
                            .frame(maxWidth: .infinity)
                            .frame(height: 32)
                            .background(active ? LeverTheme.inkPrimary : LeverTheme.surfaceInset, in: Capsule())
                    }
                    .buttonStyle(.plain)
                }
            }

            switch form.frequency {
            case .weekly:
                VStack(alignment: .leading, spacing: 7) {
                    Text("运行星期（可多选）")
                        .font(.system(size: 12, weight: .medium))
                        .foregroundStyle(LeverTheme.inkSecondary)

                    let dayLabels = [(1, "一"), (2, "二"), (3, "三"), (4, "四"), (5, "五"), (6, "六"), (0, "日")]
                    HStack(spacing: 6) {
                        ForEach(dayLabels, id: \.0) { day, short in
                            let selected = form.weekdays.contains(day)
                            Button {
                                Haptics.light()
                                if selected {
                                    if form.weekdays.count > 1 { form.weekdays.remove(day) }
                                } else {
                                    form.weekdays.insert(day)
                                }
                            } label: {
                                Text(short)
                                    .font(.system(size: 13.5, weight: selected ? .semibold : .medium))
                                    .foregroundStyle(selected ? LeverTheme.canvas : LeverTheme.inkPrimary)
                                    .frame(maxWidth: .infinity)
                                    .frame(height: 36)
                                    .background(selected ? LeverTheme.inkPrimary : LeverTheme.surfaceInset, in: Circle())
                            }
                            .buttonStyle(.plain)
                        }
                    }
                }

            case .monthly:
                VStack(alignment: .leading, spacing: 7) {
                    HStack {
                        Text("每月 \(form.dayOfMonth) 日运行")
                            .font(.system(size: 12.5, weight: .semibold).monospacedDigit())
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Spacer()
                        Text("无该日期的月份自动跳过")
                            .font(.system(size: 11.5))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }

                    LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 5), count: 7), spacing: 5) {
                        ForEach(1...31, id: \.self) { dom in
                            let active = form.dayOfMonth == dom
                            Button {
                                Haptics.light()
                                form.dayOfMonth = dom
                            } label: {
                                Text("\(dom)")
                                    .font(.system(size: 12.5, weight: active ? .semibold : .regular).monospacedDigit())
                                    .foregroundStyle(active ? LeverTheme.canvas : LeverTheme.inkPrimary)
                                    .frame(maxWidth: .infinity)
                                    .frame(height: 31)
                                    .background(active ? LeverTheme.inkPrimary : LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                            }
                            .buttonStyle(.plain)
                        }
                    }
                }

            case .interval:
                VStack(alignment: .leading, spacing: 9) {
                    Text("常用运行间隔")
                        .font(.system(size: 12, weight: .medium))
                        .foregroundStyle(LeverTheme.inkSecondary)

                    let presets: [(Int, String)] = [
                        (15, "15分"), (30, "30分"), (60, "1小时"), (120, "2小时"),
                        (240, "4小时"), (360, "6小时"), (720, "12小时"), (1440, "24小时"),
                    ]
                    LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 6), count: 4), spacing: 6) {
                        ForEach(presets, id: \.0) { mins, label in
                            let active = form.intervalMinutes == mins
                            Button {
                                Haptics.light()
                                form.intervalMinutes = mins
                            } label: {
                                Text(label)
                                    .font(.system(size: 12.5, weight: active ? .semibold : .medium))
                                    .foregroundStyle(active ? LeverTheme.canvas : LeverTheme.inkPrimary)
                                    .frame(maxWidth: .infinity)
                                    .frame(height: 31)
                                    .background(active ? LeverTheme.inkPrimary : LeverTheme.surfaceInset, in: Capsule())
                            }
                            .buttonStyle(.plain)
                        }
                    }

                    Stepper(
                        form.intervalMinutes % 60 == 0
                            ? "当前：每 \(form.intervalMinutes / 60) 小时"
                            : "当前：每 \(form.intervalMinutes) 分钟",
                        value: $form.intervalMinutes,
                        in: 5...(24 * 60),
                        step: form.intervalMinutes < 60 ? 5 : 30
                    )
                    .font(.system(size: 13, weight: .medium).monospacedDigit())
                }

            case .once:
                DatePicker("执行日期", selection: $form.date, displayedComponents: .date)
                    .font(.system(size: 14, weight: .medium))

            case .daily, .weekdays:
                EmptyView()
            }

            if form.frequency != .interval {
                Divider().overlay(LeverTheme.hairline)

                HStack {
                    DatePicker("运行时间", selection: $form.time, displayedComponents: .hourAndMinute)
                        .font(.system(size: 14, weight: .medium))
                }

                Button {
                    Haptics.light()
                    showingTimezonePicker = true
                } label: {
                    HStack {
                        Text("时区")
                            .font(.system(size: 14, weight: .medium))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Spacer()
                        Text(form.timezone)
                            .font(.system(size: 13))
                            .foregroundStyle(LeverTheme.inkSecondary)
                            .lineLimit(1)
                        Image(systemName: "chevron.right")
                            .font(.system(size: 11.5, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
        }
    }

    private var eventControls: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text("事件来源")
                    .font(.system(size: 13.5, weight: .medium))
                    .foregroundStyle(LeverTheme.inkSecondary)
                Spacer()
                Menu {
                    Button {
                        form.sourceKey = "webhook"
                    } label: {
                        HStack {
                            Text("自定义 Webhook")
                            if form.sourceKey == "webhook" { Image(systemName: "checkmark") }
                        }
                    }
                    ForEach(eventTypes, id: \.contribution.id) { item in
                        let key = "\(item.pluginId)/\(item.contribution.id)"
                        Button {
                            form.sourceKey = key
                        } label: {
                            HStack {
                                Text(item.label)
                                if form.sourceKey == key { Image(systemName: "checkmark") }
                            }
                        }
                    }
                } label: {
                    HStack(spacing: 5) {
                        Text(selectedEventSource?.label ?? "自定义 Webhook")
                            .font(.system(size: 13.5, weight: .medium))
                            .foregroundStyle(LeverTheme.inkPrimary)
                        Image(systemName: "chevron.up.chevron.down")
                            .font(.system(size: 10, weight: .semibold))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }
                    .padding(.horizontal, 11)
                    .padding(.vertical, 6)
                    .background(LeverTheme.surfaceInset, in: Capsule())
                }
            }

            if let source = selectedEventSource {
                ForEach(source.contribution.fields, id: \.id) { field in
                    VStack(alignment: .leading, spacing: 4) {
                        Text(field.label + (field.required == true ? " *" : ""))
                            .font(.system(size: 12, weight: .medium))
                            .foregroundStyle(LeverTheme.inkSecondary)

                        let fieldBinding = Binding<String>(
                            get: { form.sourceFields[field.id] ?? field.default ?? "" },
                            set: { form.sourceFields[field.id] = $0 }
                        )

                        if field.kind == "secret" {
                            SecureField(
                                form.hasSavedSecret(for: field.id) ? "已保存密钥（留空保持不变）" : (field.placeholder ?? "输入密钥"),
                                text: fieldBinding
                            )
                            .font(.system(size: 14))
                            .padding(10)
                            .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                        } else {
                            TextField(field.placeholder ?? field.label, text: fieldBinding)
                                .font(.system(size: 14))
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                                .padding(10)
                                .background(LeverTheme.surfaceInset, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                        }
                    }
                }
            } else {
                Text("保存后自动生成专属 HTTP POST 地址与 Bearer Token，外部系统推送即可触发。")
                    .font(.system(size: 12.5))
                    .foregroundStyle(LeverTheme.inkTertiary)
            }

            Divider().overlay(LeverTheme.hairline)

            VStack(alignment: .leading, spacing: 7) {
                HStack {
                    Text("每轮合并事件数")
                        .font(.system(size: 12.5, weight: .medium))
                        .foregroundStyle(LeverTheme.inkSecondary)
                    Spacer()
                    Text("\(form.batchSize) 条")
                        .font(.system(size: 12.5, weight: .semibold).monospacedDigit())
                        .foregroundStyle(LeverTheme.inkPrimary)
                }

                HStack(spacing: 6) {
                    ForEach([1, 5, 10, 20], id: \.self) { count in
                        miniPill(count == 1 ? "逐条运行 (1)" : "\(count) 条", active: form.batchSize == count) {
                            form.batchSize = count
                        }
                    }
                }
            }
        }
    }

    // MARK: 4. Output, Delivery & Notify Policy

    private var outputSection: some View {
        VStack(alignment: .leading, spacing: 10) {
            WorkbenchSectionHeader(title: "产出与通知策略")

            // Delivery Mode 2x2 Visual Cards
            let deliveryOptions: [(id: String, icon: String, title: String, desc: String)] = [
                ("deliver", "paperplane.fill", "直接交付", "执行修改或直接输出结论"),
                ("audit", "magnifyingglass", "审计汇报", "巡检状态或代码并汇总报告"),
                ("propose", "lightbulb.fill", "提议工作项", "发现问题并生成待确认事项"),
                ("curate", "tray.full.fill", "整理工作", "归纳维护已有看板与笔记"),
            ]

            LazyVGrid(columns: [GridItem(.flexible(), spacing: 8), GridItem(.flexible(), spacing: 8)], spacing: 8) {
                ForEach(deliveryOptions, id: \.id) { opt in
                    let active = form.deliveryMode == opt.id
                    Button {
                        Haptics.light()
                        form.deliveryMode = opt.id
                        if opt.id == "propose" { form.workItem = true }
                    } label: {
                        VStack(alignment: .leading, spacing: 5) {
                            HStack(spacing: 6) {
                                Image(systemName: opt.icon)
                                    .font(.system(size: 12.5, weight: .semibold))
                                    .foregroundStyle(active ? LeverTheme.inkPrimary : LeverTheme.inkSecondary)
                                Text(opt.title)
                                    .font(.system(size: 13.5, weight: .semibold))
                                    .foregroundStyle(LeverTheme.inkPrimary)
                                Spacer()
                                if active {
                                    Image(systemName: "checkmark.circle.fill")
                                        .font(.system(size: 14))
                                        .foregroundStyle(LeverTheme.inkPrimary)
                                }
                            }
                            Text(opt.desc)
                                .font(.system(size: 11.5))
                                .foregroundStyle(LeverTheme.inkSecondary)
                                .lineLimit(2)
                                .multilineTextAlignment(.leading)
                        }
                        .padding(12)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(
                            RoundedRectangle(cornerRadius: 13, style: .continuous)
                                .fill(LeverTheme.surface)
                                .overlay(
                                    RoundedRectangle(cornerRadius: 13, style: .continuous)
                                        .strokeBorder(active ? LeverTheme.inkPrimary : LeverTheme.hairline, lineWidth: active ? 1.2 : 0.5)
                                )
                        )
                    }
                    .buttonStyle(.plain)
                }
            }

            // Notify Policy Stacked Visual Rows
            let notifyOptions: [(id: String, icon: String, title: String, desc: String)] = [
                ("always", "tray.and.arrow.down.fill", "始终进收件箱", "每次运行结果都展示在产物收件箱"),
                ("actionable", "sparkles", "仅重要产物", "有产出、提案或需审批时展示；无异常保持安静"),
                ("silent", "bell.slash.fill", "静默守护 · 仅异常提醒", "成功完全不打扰、不标未读；仅失败或待确认时冒泡提醒"),
            ]

            WorkbenchCard(padding: 0) {
                VStack(spacing: 0) {
                    ForEach(Array(notifyOptions.enumerated()), id: \.element.id) { idx, opt in
                        let active = form.notifyPolicy == opt.id
                        Button {
                            Haptics.light()
                            form.notifyPolicy = opt.id
                        } label: {
                            HStack(alignment: .top, spacing: 11) {
                                Image(systemName: opt.icon)
                                    .font(.system(size: 14, weight: .medium))
                                    .foregroundStyle(active ? LeverTheme.inkPrimary : LeverTheme.inkTertiary)
                                    .frame(width: 20)
                                    .padding(.top, 2)

                                VStack(alignment: .leading, spacing: 2.5) {
                                    Text(opt.title)
                                        .font(.system(size: 14, weight: active ? .semibold : .medium))
                                        .foregroundStyle(LeverTheme.inkPrimary)
                                    Text(opt.desc)
                                        .font(.system(size: 12))
                                        .foregroundStyle(LeverTheme.inkSecondary)
                                        .fixedSize(horizontal: false, vertical: true)
                                }

                                Spacer(minLength: 6)

                                Image(systemName: active ? "checkmark.circle.fill" : "circle")
                                    .font(.system(size: 16.5))
                                    .foregroundStyle(active ? LeverTheme.inkPrimary : LeverTheme.hairlineStrong)
                                    .padding(.top, 2)
                            }
                            .padding(.horizontal, 14)
                            .padding(.vertical, 11)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)

                        if idx < notifyOptions.count - 1 {
                            Divider().overlay(LeverTheme.hairline).padding(.leading, 45)
                        }
                    }
                }
            }

            // Session Destination & Board WorkItem Switch
            WorkbenchCard(padding: 13) {
                VStack(alignment: .leading, spacing: 12) {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("会话投递方式")
                            .font(.system(size: 12.5, weight: .medium))
                            .foregroundStyle(LeverTheme.inkSecondary)

                        MonochromeSegmentedControl(
                            options: [
                                ("topic", "每轮新建话题"),
                                ("chat", "续接同一对话"),
                                ("newChat", "每次新建对话"),
                            ],
                            selection: $form.destinationMode
                        )

                        Text(destinationModeDescription)
                            .font(.system(size: 11.5))
                            .foregroundStyle(LeverTheme.inkTertiary)
                    }

                    Divider().overlay(LeverTheme.hairline)

                    Toggle(isOn: $form.workItem) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("每次运行加入工作看板")
                                .font(.system(size: 14, weight: .medium))
                                .foregroundStyle(LeverTheme.inkPrimary)
                            Text("开启后可在「工作」看板统一跟踪运行交付状态")
                                .font(.system(size: 12))
                                .foregroundStyle(LeverTheme.inkTertiary)
                        }
                    }
                    .tint(LeverTheme.switchTint)
                }
            }
        }
    }

    private var destinationModeDescription: String {
        switch form.destinationMode {
        case "chat": "每次运行在同一主对话中接续上下文，适合持续跟进同一状态。"
        case "newChat": "每次触发都创建一个全新的独立对话，完全隔离上下文。"
        default: "在专属对话下每轮开启独立话题，推荐用于大多数定时巡检与汇报。"
        }
    }
}

// MARK: - Searchable Timezone Picker Sheet

private struct SearchableTimezoneSheet: View {
    @Binding var selectedTimezone: String
    @Environment(\.dismiss) private var dismiss
    @State private var query = ""

    private static let pinnedZones: [String] = {
        var list = [
            TimeZone.current.identifier,
            "Asia/Shanghai", "Asia/Tokyo", "Asia/Singapore", "Asia/Hong_Kong",
            "UTC", "Europe/London", "Europe/Berlin",
            "America/Los_Angeles", "America/New_York",
        ]
        var seen = Set<String>()
        return list.filter { seen.insert($0).inserted }
    }()

    private var filteredZones: [String] {
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if q.isEmpty { return Self.pinnedZones }
        return TimeZone.knownTimeZoneIdentifiers.filter { $0.lowercased().contains(q) }
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    LiquidGlassSearchField(placeholder: "搜索时区（如 Asia/Shanghai、UTC）…", text: $query)

                    WorkbenchCard(padding: 0) {
                        LazyVStack(spacing: 0) {
                            ForEach(Array(filteredZones.enumerated()), id: \.element) { idx, tz in
                                Button {
                                    Haptics.light()
                                    selectedTimezone = tz
                                    dismiss()
                                } label: {
                                    HStack {
                                        Text(tz)
                                            .font(.system(size: 14, weight: selectedTimezone == tz ? .semibold : .regular))
                                            .foregroundStyle(LeverTheme.inkPrimary)
                                        Spacer()
                                        if let abbr = TimeZone(identifier: tz)?.abbreviation() {
                                            Text(abbr)
                                                .font(.system(size: 12, design: .monospaced))
                                                .foregroundStyle(LeverTheme.inkTertiary)
                                        }
                                        if selectedTimezone == tz {
                                            Image(systemName: "checkmark")
                                                .font(.system(size: 13, weight: .semibold))
                                                .foregroundStyle(LeverTheme.inkPrimary)
                                        }
                                    }
                                    .padding(.horizontal, 14)
                                    .padding(.vertical, 11)
                                    .contentShape(Rectangle())
                                }
                                .buttonStyle(.plain)

                                if idx < filteredZones.count - 1 {
                                    Divider().overlay(LeverTheme.hairline).padding(.leading, 14)
                                }
                            }
                        }
                    }
                }
                .padding(16)
            }
            .background(LeverTheme.canvas.ignoresSafeArea())
            .navigationTitle("选择时区")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
            }
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
    }
}
