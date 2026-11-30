import CryptoKit
import Foundation
import Observation
import UserNotifications

/// A local note edit and the saved version it started from.
struct NoteDraft: Codable, Sendable {
    var base: TaskNote
    var title: String
    var project: String? = nil
    var content: JSONValue
    var assets: [String] = []
    var conflict = false
}

/// Shared cached formatters and ISO timestamp cache for Works & Automations (main-thread).
@MainActor
enum WorksDateFormatting {
    private static let dueFormatter: DateFormatter = {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "yyyy-MM-dd HH:mm"
        return f
    }()

    private static let hhmmFormatter: DateFormatter = {
        let f = DateFormatter()
        f.dateFormat = "HH:mm"
        return f
    }()

    private static let mdFormatter: DateFormatter = {
        let f = DateFormatter()
        f.dateFormat = "M/d"
        return f
    }()

    private static let ymdFormatter: DateFormatter = {
        let f = DateFormatter()
        f.dateFormat = "yy/M/d"
        return f
    }()

    private static let mdTimeFormatter: DateFormatter = {
        let f = DateFormatter()
        f.dateFormat = "M/d HH:mm"
        return f
    }()

    private static let ymdTimeFormatter: DateFormatter = {
        let f = DateFormatter()
        f.dateFormat = "yy/M/d HH:mm"
        return f
    }()

    private static let cnDayFormatter: DateFormatter = {
        let f = DateFormatter()
        f.locale = Locale(identifier: "zh_CN")
        f.dateFormat = "M 月 d 日"
        return f
    }()

    private static let cnYearDayFormatter: DateFormatter = {
        let f = DateFormatter()
        f.locale = Locale(identifier: "zh_CN")
        f.dateFormat = "yyyy 年 M 月 d 日"
        return f
    }()

    private static let isoFractional: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()

    private static let isoStandard = ISO8601DateFormatter()

    private static var dueCache: [String: Date] = [:]
    private static var isoCache: [String: Date] = [:]
    private static var cleanedPreviewCache: [String: String] = [:]

    static func parseDueDate(_ dueDate: String, allDayTime: String) -> Date? {
        let key = "\(dueDate)|\(allDayTime)"
        if let hit = dueCache[key] { return hit }
        let parts = allDayTime.split(separator: ":").compactMap { Int($0) }
        let hh = parts.count >= 1 ? parts[0] : 9
        let mm = parts.count >= 2 ? parts[1] : 0
        let formatted = String(format: "%@ %02d:%02d", dueDate, hh, mm)
        guard let parsed = dueFormatter.date(from: formatted) else { return nil }
        if dueCache.count > 512 { dueCache.removeAll(keepingCapacity: true) }
        dueCache[key] = parsed
        return parsed
    }

    static func parseISO(_ raw: String?) -> Date? {
        guard let raw, !raw.isEmpty else { return nil }
        if let hit = isoCache[raw] { return hit }
        let parsed = isoFractional.date(from: raw) ?? isoStandard.date(from: raw)
        if let parsed {
            if isoCache.count > 1024 { isoCache.removeAll(keepingCapacity: true) }
            isoCache[raw] = parsed
        }
        return parsed
    }

    static func formatTime(_ date: Date) -> String {
        hhmmFormatter.string(from: date)
    }

    static func formatShortDate(_ date: Date, sameYear: Bool) -> String {
        (sameYear ? mdFormatter : ymdFormatter).string(from: date)
    }

    static func formatCompactRunTime(_ iso: String, now: Date = .now) -> String {
        guard let d = parseISO(iso) else {
            return String(iso.prefix(16)).replacingOccurrences(of: "T", with: " ")
        }
        let cal = Calendar.current
        if cal.isDateInToday(d) {
            return hhmmFormatter.string(from: d)
        }
        if cal.component(.year, from: d) == cal.component(.year, from: now) {
            return mdTimeFormatter.string(from: d)
        }
        return ymdTimeFormatter.string(from: d)
    }

    static func formatDayLabel(_ iso: String, now: Date = .now) -> String {
        guard let d = parseISO(iso) else { return "更早" }
        let cal = Calendar.current
        if cal.isDateInToday(d) { return "今天" }
        if cal.isDateInYesterday(d) { return "昨天" }
        let sameYear = cal.component(.year, from: d) == cal.component(.year, from: now)
        return (sameYear ? cnDayFormatter : cnYearDayFormatter).string(from: d)
    }

    static func formatDuration(start: String?, end: String?) -> String? {
        guard let d1 = parseISO(start), let d2 = parseISO(end) else { return nil }
        let sec = Int(round(d2.timeIntervalSince(d1)))
        guard sec >= 0 else { return nil }
        if sec < 60 { return "\(sec)s" }
        let m = sec / 60
        let r = sec % 60
        return r > 0 ? "\(m)m \(r)s" : "\(m)m"
    }

    static func cleanPreview(_ text: String) -> String {
        if let hit = cleanedPreviewCache[text] { return hit }
        let cleaned = text
            .replacingOccurrences(of: "**", with: "")
            .replacingOccurrences(of: "__", with: "")
            .replacingOccurrences(of: "`", with: "")
            .split(whereSeparator: \.isNewline)
            .map { line -> String in
                var s = line.trimmingCharacters(in: .whitespaces)
                if s.hasPrefix("#") {
                    while s.first == "#" { s.removeFirst() }
                    s = s.trimmingCharacters(in: .whitespaces)
                }
                return s
            }
            .filter { !$0.isEmpty }
            .joined(separator: " ")
        if cleanedPreviewCache.count > 512 { cleanedPreviewCache.removeAll(keepingCapacity: true) }
        cleanedPreviewCache[text] = cleaned
        return cleaned
    }
}

struct NoteTaskStats: Hashable {
    var total = 0
    var done = 0
    var running = 0
    var attention = 0
    var review = 0

    var hasActiveWork: Bool { running > 0 || attention > 0 || review > 0 }
}
enum DeadlineUrgency: Hashable {
    case overdue
    case today
    case soon
    case normal
}

/// Primary reason a task surfaces in the Works Inbox, aligned with Desktop `taskBoardModel.ts`.
enum InboxReason: String, CaseIterable, Identifiable, Hashable {
    case request
    case attention
    case deadline
    case review
    case unconfirmed

    var id: String { rawValue }

    var rank: Int {
        switch self {
        case .request: 0
        case .attention: 1
        case .deadline: 2
        case .review: 3
        case .unconfirmed: 4
        }
    }

    var label: String {
        switch self {
        case .request: "需审批"
        case .attention: "执行失败"
        case .deadline: "即将截止"
        case .review: "待验收"
        case .unconfirmed: "待确认"
        }
    }

    var icon: String {
        switch self {
        case .request: "hand.raised.fill"
        case .attention: "exclamationmark.triangle.fill"
        case .deadline: "clock.badge.exclamationmark"
        case .review: "checkmark.seal.fill"
        case .unconfirmed: "sparkles"
        }
    }
}

/// Per-Agent live queue & slot telemetry, aligned with Desktop `TaskAgentDock`.
struct AgentQueueMetric: Identifiable, Hashable {
    var id: String { "\(deviceId)|\(agentId)" }
    let deviceId: String
    let agentId: String
    let name: String
    let avatar: String?
    let avatarSpec: AvatarSpec?
    var running: Int
    var concurrency: Int
    var queued: Int
    var attention: Int
    var paused: Bool
    var intervalMinutes: Int
}

/// A task as the Works board shows it, from any record kind and device.
struct BoardTask: Identifiable, Hashable {
    enum Status: String { case unconfirmed, todo, queued, running, attention, review, done, closed }
    var id: String { "\(deviceId)|\(taskId)" }
    let deviceId: String
    let taskId: String
    let record: String // note | workItem | external | automation
    var title: String
    var status: Status
    var noteId: String? = nil
    var noteTitle: String? = nil
    var agentId: String? = nil
    var project = ""
    var priority = ""
    var source = ""
    var kind = ""
    var reference = ""
    var remoteState = ""
    var createdByAgentId: String? = nil
    var body = ""
    var url: String? = nil
    var execution: TaskExecution? = nil
    var queue: TaskQueueEntry? = nil
    var dueAt: Int64? = nil
    var dueDate: String? = nil
    var remindOffsets: [Int]? = nil
    var snoozedUntil: Int64? = nil
    var automationId: String? = nil

    var needsAttention: Bool {
        status == .attention || status == .review || status == .unconfirmed || (queue?.error?.isEmpty == false)
    }

    var canHandOff: Bool {
        guard record != "automation", status == .todo || status == .unconfirmed else { return false }
        guard let st = execution?.status else { return true }
        return !["queued", "starting", "running", "cancelling", "paused"].contains(st)
    }

    @MainActor
    func resolvedDueDate(allDayTime: String = "09:00") -> Date? {
        if let dueAt, dueAt > 0 {
            return Date(timeIntervalSince1970: Double(dueAt) / 1000)
        }
        guard let dueDate, !dueDate.isEmpty else { return nil }
        return WorksDateFormatting.parseDueDate(dueDate, allDayTime: allDayTime)
    }

    @MainActor
    func deadlineUrgency(now: Date = .now, allDayTime: String = "09:00") -> DeadlineUrgency? {
        guard status != .done && status != .closed, let d = resolvedDueDate(allDayTime: allDayTime) else {
            return nil
        }
        if let snoozed = snoozedUntil, Double(snoozed) / 1000 > now.timeIntervalSince1970, d <= now {
            return .soon
        }
        if d < now { return .overdue }
        if Calendar.current.isDateInToday(d) { return .today }
        if d.timeIntervalSince(now) <= 48 * 3600 { return .soon }
        return .normal
    }

    @MainActor
    func deadlineLabel(now: Date = .now, allDayTime: String = "09:00") -> String? {
        guard let d = resolvedDueDate(allDayTime: allDayTime) else { return nil }
        let cal = Calendar.current
        let hasExactTime = (dueAt ?? 0) > 0 && (dueDate == nil || dueDate?.isEmpty == true)
        if status != .done && status != .closed && d < now {
            let mins = max(1, Int(now.timeIntervalSince(d) / 60))
            if mins < 60 { return "逾期 \(mins)分" }
            let hours = mins / 60
            if hours < 24 { return "逾期 \(hours)h" }
            return "逾期 \(max(1, hours / 24))天"
        }
        let timeSuffix = hasExactTime ? " \(WorksDateFormatting.formatTime(d))" : ""
        if cal.isDateInToday(d) { return "今天\(timeSuffix)" }
        if cal.isDateInTomorrow(d) { return "明天\(timeSuffix)" }
        let sameYear = cal.component(.year, from: d) == cal.component(.year, from: now)
        return WorksDateFormatting.formatShortDate(d, sameYear: sameYear) + (hasExactTime ? timeSuffix : "")
    }
}

/// Works and Automations of every paired device. Changes that can wait are
/// kept on the phone and sent directly, or left at the Hub while their device
/// is offline; actions that start Agent turns need the device online.
@Observable
@MainActor
final class WorksStore {
    @ObservationIgnored let store: LeverStore
    @ObservationIgnored private let db = AppDatabase.shared
    private var bridge: LeverBridge { store.bridge }
    @ObservationIgnored private var flushing = false
    @ObservationIgnored private var eventTask: Task<Void, Never>?
    @ObservationIgnored private var eventDebounceTask: Task<Void, Never>?
    @ObservationIgnored private var warmNotesTask: Task<Void, Never>?
    @ObservationIgnored private var pendingRefreshAfterInFlight = false
    @ObservationIgnored private var consecutiveRefreshFailures: [String: Int] = [:]
    @ObservationIgnored private var draftTasks: [String: Task<Void, Never>] = [:]

    // Projection caches (invalidated automatically when underlying state mutates)
    @ObservationIgnored private var worksRevision: Int = 0
    @ObservationIgnored private var automationsRevision: Int = 0
    @ObservationIgnored private var notesRevision: Int = 0
    @ObservationIgnored private var boardTasksCache: [String: (rev: Int, tasks: [BoardTask])] = [:]
    @ObservationIgnored private var noteTaskStatsCache: [String: (rev: Int, map: [String: NoteTaskStats])] = [:]
    @ObservationIgnored private var sortedRunsCache: (rev: Int, hostCount: Int, runs: [(device: String, run: AutomationRun)])?
    @ObservationIgnored private var pendingRequestCache: (dataVersion: Int, map: [String: ArchiveRecord])?
    @ObservationIgnored private var noteTextCache: [String: (rev: Int, plainText: String)] = [:]

    var works: [String: WorksSnapshot] = [:] {
        didSet { worksRevision &+= 1 }
    }
    var automations: [String: AutomationSnapshot] = [:] {
        didSet { automationsRevision &+= 1 }
    }
    var planHistory: [String: [AutomationRun]] = [:]
    var notes: [String: TaskNote] = [:] {
        didSet { notesRevision &+= 1 }
    }
    var handovers: [String: NoteHandover] = [:]
    var drafts: [String: NoteDraft] = [:] {
        didSet { notesRevision &+= 1 }
    }
    var changes: [WorkChange] = []
    var unreachable: Set<String> = []
    var notice: String?
    var refreshing = false

    init(store: LeverStore) { self.store = store }

    static func key(_ device: String, _ id: String) -> String { "\(device)|\(id)" }

    // MARK: Devices

    var devices: [DeviceInfo] { store.hostDevices.filter { $0.node?.features.contains("works_v1") == true } }

    func device(_ id: String) -> DeviceInfo? { store.hostDevices.first { $0.id == id } }

    func level(_ device: String) -> String { self.device(device)?.node?.accessLevel ?? "none" }
    func canEditWorks(_ device: String) -> Bool { ["workspace", "admin"].contains(level(device)) }
    func canEditNotes(_ device: String) -> Bool { canEditWorks(device) && self.device(device)?.node?.readOnlyFs != true }
    func isAdmin(_ device: String) -> Bool { level(device) == "admin" }
    func isOnline(_ device: String) -> Bool { self.device(device)?.online == true && !unreachable.contains(device) }

    func agents(on device: String) -> [(id: String, name: String)] {
        store.mergedIndex(for: device).filter { $0.kind == "agent" }.map { ($0.id, $0.title ?? "Agent") }
    }
    func agentRecord(_ device: String, _ id: String?) -> ArchiveRecord? {
        guard let id else { return nil }
        return store.mergedIndex(for: device).first { $0.kind == "agent" && $0.id == id }
    }
    func agentName(_ device: String, _ id: String?) -> String? {
        guard let id else { return nil }
        return agents(on: device).first { $0.id == id }?.name
    }
    func workingCopies(_ device: String, _ agentId: String) -> [DirectoryGroup] {
        agentRecord(device, agentId)?.groups ?? []
    }
    func models(_ device: String, _ agentId: String) -> [ModelOption] {
        agentRecord(device, agentId)?.models ?? []
    }
    func chats(_ device: String, _ agentId: String) -> [(id: String, title: String)] {
        store.mergedIndex(for: device)
            .filter { $0.kind == "chat" && $0.agentId == agentId && $0.privateFlag != true }
            .sorted { ($0.updatedAt ?? $0.createdAt ?? "") > ($1.updatedAt ?? $1.createdAt ?? "") }
            .map { ($0.id, ($0.title?.isEmpty == false ? $0.title! : "未命名对话")) }
    }

    // MARK: Lifecycle

    func start() async {
        changes = await db.loadKVAsync("works-outbox", as: [WorkChange].self) ?? []
        drafts = await db.loadKVAsync("note-drafts", as: [String: NoteDraft].self) ?? [:]
        for device in store.hostDevices {
            if let cached = await db.loadKVAsync("works:\(device.id)", as: WorksSnapshot.self) {
                works[device.id] = cached
                for summary in cached.notes where summary.state != "deleted" {
                    let key = Self.key(device.id, summary.id)
                    if let stored = await db.loadKVAsync("note:\(key)", as: TaskNote.self) {
                        notes[key] = stored
                    }
                }
            }
            if let cached = await db.loadKVAsync("automations:\(device.id)", as: AutomationSnapshot.self) { automations[device.id] = cached }
        }
        guard eventTask == nil else { return }
        eventTask = Task { [weak self] in
            guard let self else { return }
            for await event in self.bridge.events() where event.kind == "refresh" {
                self.scheduleCoalescedRefresh()
            }
        }
        await refresh()
    }

    private func scheduleCoalescedRefresh() {
        eventDebounceTask?.cancel()
        eventDebounceTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(220))
            guard !Task.isCancelled, let self else { return }
            await self.refresh()
        }
    }

    func refresh(forceReconnect: Bool = false) async {
        if refreshing {
            pendingRefreshAfterInFlight = true
            return
        }
        refreshing = true
        defer {
            refreshing = false
            if pendingRefreshAfterInFlight {
                pendingRefreshAfterInFlight = false
                scheduleCoalescedRefresh()
            }
        }
        if forceReconnect && (store.hostDevices.contains(where: { !$0.online }) || !unreachable.isEmpty) {
            await store.refreshAll(silent: true, forceReconnect: true)
        }
        await flush()
        for device in devices where canEditWorks(device.id) || level(device.id) == "chat" {
            do {
                let snapshot: WorksSnapshot = try await bridge.request("GET", path: "/api/nodes/\(device.id)/tasks/snapshot")
                works[device.id] = snapshot
                db.saveKV(snapshot, forKey: "works:\(device.id)")
                let plans: AutomationSnapshot = try await bridge.request("GET", path: "/api/nodes/\(device.id)/tasks/automation-snapshot")
                automations[device.id] = plans
                db.saveKV(plans, forKey: "automations:\(device.id)")
                consecutiveRefreshFailures[device.id] = 0
                if unreachable.contains(device.id) {
                    unreachable.remove(device.id)
                }
            } catch is CancellationError {
                return
            } catch {
                if case LeverCoreError.http(404, let msg) = error, msg.localizedCaseInsensitiveContains("unknown device") {
                    // MobileDirectory has not hydrated this cached device yet; wait for refreshAll().
                    continue
                }
                guard isOffline(error) else { continue }
                let count = (consecutiveRefreshFailures[device.id] ?? 0) + 1
                consecutiveRefreshFailures[device.id] = count
                // Avoid single-shot LAN timeout glitches flipping online UI buttons off and on
                // while MobileDirectory still considers the Host reachable.
                if self.device(device.id)?.online != true || count >= 2 || forceReconnect {
                    if !unreachable.contains(device.id) {
                        unreachable.insert(device.id)
                    }
                }
            }
        }
        await scheduleReminders()
        warmNotesTask?.cancel()
        warmNotesTask = Task { [weak self] in
            await self?.warmNotes()
        }
    }

    private func warmNotes() async {
        for device in devices where (canEditWorks(device.id) || level(device.id) == "chat") && isOnline(device.id) {
            for summary in (works[device.id]?.notes ?? []).filter({ $0.state == "active" && $0.conflict == nil }).prefix(40) {
                guard !Task.isCancelled, isOnline(device.id) else { break }
                let key = Self.key(device.id, summary.id)
                if drafts[key] != nil { continue }
                if let cached = notes[key], cached.version == summary.version { continue }
                let loaded = await reloadNote(device.id, summary.id)
                if loaded == nil && !isOnline(device.id) { break }
            }
        }
    }

    private static func dueTimestamp(_ dueAt: Int64?, dueDate: String?, allDayTime: String) -> Date? {
        if let dueAt, dueAt > 0 {
            return Date(timeIntervalSince1970: Double(dueAt) / 1000)
        }
        guard let dueDate, !dueDate.isEmpty else { return nil }
        return WorksDateFormatting.parseDueDate(dueDate, allDayTime: allDayTime)
    }

    /// Schedules deadline reminders on the phone so they also fire offline.
    func scheduleReminders() async {
        let center = UNUserNotificationCenter.current()
        let pending = await center.pendingNotificationRequests().map(\.identifier).filter { $0.hasPrefix("lever.deadline.") }
        center.removePendingNotificationRequests(withIdentifiers: pending)
        guard store.deadlineRemindersEnabled else { return }
        guard await center.notificationSettings().authorizationStatus == .authorized else { return }
        let now = Date()
        var count = 0
        for task in tasks where task.status != .done && task.status != .closed {
            guard count < 50, let snapshot = works[task.deviceId] else { continue }
            let deadline = snapshot.deadlines.first { $0.taskId == task.taskId }
            guard let dueDate = Self.dueTimestamp(task.dueAt, dueDate: task.dueDate ?? deadline?.dueDate, allDayTime: snapshot.reminderSettings.allDayReminderTime) else { continue }
            let rawOffsets = deadline?.remindOffsets ?? snapshot.reminderSettings.defaultRemindOffsets
            let offsets = rawOffsets.isEmpty && deadline?.remindOffsets == nil ? [0] : rawOffsets
            for offset in offsets {
                let fire = dueDate.addingTimeInterval(-Double(offset) * 60)
                guard fire > now else { continue }
                let content = UNMutableNotificationContent()
                content.title = task.title
                content.body = offset == 0 ? "已到截止时间" : "将在 \(offset) 分钟后截止"
                content.sound = .default
                content.categoryIdentifier = "LEVER_DEADLINE"
                content.threadIdentifier = "lever.deadline.\(task.deviceId)"
                content.userInfo = [
                    "leverDeadlineDevice": task.deviceId,
                    "leverDeadlineTask": task.taskId,
                    "leverDeadlineTitle": task.title,
                ]
                let trigger = UNCalendarNotificationTrigger(dateMatching: Calendar.current.dateComponents([.year, .month, .day, .hour, .minute], from: fire), repeats: false)
                try? await center.add(UNNotificationRequest(identifier: "lever.deadline.\(task.id).\(offset)", content: content, trigger: trigger))
                count += 1
            }
        }
    }

    // MARK: Board

    var tasks: [BoardTask] {
        devices.flatMap { device in boardTasks(device.id) }
    }

    func boardTasks(_ device: String) -> [BoardTask] {
        if let hit = boardTasksCache[device], hit.rev == worksRevision {
            return hit.tasks
        }
        guard let snapshot = works[device] else { return [] }
        let executions = Dictionary(snapshot.executions.map { ($0.taskId, $0) }, uniquingKeysWith: { a, _ in a })
        let workflows = Dictionary(snapshot.workflows.map { ($0.taskId, $0) }, uniquingKeysWith: { a, _ in a })
        let deadlines = Dictionary(snapshot.deadlines.map { ($0.taskId, $0) }, uniquingKeysWith: { a, _ in a })
        let projects = Dictionary(snapshot.notes.map { ($0.id, $0.project ?? "") }, uniquingKeysWith: { a, _ in a })
        let noteTitles = Dictionary(snapshot.notes.map { ($0.id, $0.title) }, uniquingKeysWith: { a, _ in a })
        func status(_ id: String, done: Bool, proposed: Bool = false) -> BoardTask.Status {
            let workflow = workflows[id], execution = executions[id]
            if workflow?.closed == true { return .closed }
            if workflow?.disposition == "todo" { return workflow?.queue != nil ? .queued : done ? .done : .todo }
            switch execution?.status ?? "" {
            case "queued", "starting", "running", "cancelling": return .running
            case "waiting_user", "unknown": return .attention
            default: break
            }
            if done { return .done }
            if let execution { return execution.status == "completed" ? .review : .attention }
            if workflow?.queue != nil { return workflow?.queue?.error != nil ? .attention : .queued }
            return proposed && workflow?.accepted != true ? .unconfirmed : .todo
        }
        func card(_ id: String, _ record: String, _ title: String, done: Bool, agent: String?, proposed: Bool = false) -> BoardTask {
            let execution = executions[id], queue = workflows[id]?.queue, dl = deadlines[id]
            return BoardTask(
                deviceId: device,
                taskId: id,
                record: record,
                title: title,
                status: status(id, done: done, proposed: proposed),
                agentId: execution?.agentId ?? queue?.agentId ?? agent,
                execution: execution,
                queue: queue,
                dueAt: dl?.dueAt,
                dueDate: dl?.dueDate,
                remindOffsets: dl?.remindOffsets,
                snoozedUntil: dl?.snoozedUntil
            )
        }
        var out: [BoardTask] = []
        for item in snapshot.workItems {
            var task = card(item.id, "workItem", item.title, done: item.done, agent: item.assigneeAgentId, proposed: item.createdByAgentId != nil)
            task.project = item.project ?? ""
            task.priority = item.priority ?? ""
            task.body = item.body ?? ""
            task.kind = "workItem"
            task.createdByAgentId = item.createdByAgentId
            out.append(task)
        }
        for note in snapshot.noteTasks {
            var task = card(note.id, "note", note.title, done: note.done == true, agent: note.agentId)
            task.noteId = note.noteId
            task.noteTitle = noteTitles[note.noteId]
            task.kind = "note"
            task.project = note.repository ?? projects[note.noteId] ?? ""
            out.append(task)
        }
        for external in snapshot.externalTasks {
            var task = card(external.id, "external", external.title, done: external.done, agent: nil)
            task.project = external.project
            task.source = external.source
            task.kind = external.kind
            task.reference = external.reference
            task.remoteState = external.state
            task.body = external.body ?? ""
            task.url = external.url
            task.dueAt = task.dueAt ?? external.dueAt
            task.dueDate = task.dueDate ?? external.dueDate
            out.append(task)
        }
        for execution in snapshot.executions where execution.automationId != nil && execution.title != nil {
            var task = card(execution.taskId, "automation", execution.title ?? "", done: execution.done, agent: execution.agentId)
            task.automationId = execution.automationId
            task.kind = "automation"
            out.append(task)
        }
        let filtered = out.filter { workflows[$0.taskId]?.disposition != "deleted" }
        boardTasksCache[device] = (worksRevision, filtered)
        return filtered
    }

    func noteTaskStats(_ device: String, noteId: String) -> NoteTaskStats {
        if let hit = noteTaskStatsCache[device], hit.rev == worksRevision {
            return hit.map[noteId] ?? NoteTaskStats()
        }
        var map: [String: NoteTaskStats] = [:]
        for task in boardTasks(device) where task.record == "note" && task.status != .closed {
            guard let nid = task.noteId else { continue }
            var stats = map[nid] ?? NoteTaskStats()
            stats.total += 1
            switch task.status {
            case .done: stats.done += 1
            case .running, .queued: stats.running += 1
            case .attention: stats.attention += 1
            case .review: stats.review += 1
            default: break
            }
            map[nid] = stats
        }
        noteTaskStatsCache[device] = (worksRevision, map)
        return map[noteId] ?? NoteTaskStats()
    }

    // MARK: Changes

    /// Applies a change that can wait for an offline device.
    func queue(_ device: String, _ method: String, _ path: String, body: JSONValue?, assets: [String] = [], noteId: String? = nil) {
        if let noteId, let index = changes.lastIndex(where: { $0.deviceId == device && $0.noteId == noteId && !$0.mailboxed }) {
            // A newer edit of the same note replaces the unsent one; it keeps its base.
            changes[index].body = body
            changes[index].assets = Array(Set(changes[index].assets + assets))
        } else {
            changes.append(WorkChange(id: UUID().uuidString.lowercased(), deviceId: device, method: method, path: path, body: body, assets: assets, noteId: noteId))
        }
        db.saveKV(changes, forKey: "works-outbox")
        Task { await flush() }
    }

    /// Sends an action that needs its device online, such as starting an Agent.
    func perform<T: Decodable>(_ device: String, _ method: String, _ path: String, body: Encodable? = nil, as type: T.Type) async throws -> T {
        let result: T = try await bridge.request(method, path: "/api/nodes/\(device)\(path)", body: body)
        Task { await refresh() }
        return result
    }

    func perform(_ device: String, _ method: String, _ path: String, body: Encodable? = nil) async throws {
        _ = try await perform(device, method, path, body: body, as: JSONValue.self)
    }

    /// Gateway errors and failed connections mean the change should wait.
    private func isOffline(_ error: Error) -> Bool {
        if error is CancellationError { return false }
        if case LeverCoreError.http(let status, _) = error { return [502, 503, 504].contains(status) }
        return true
    }

    func flush() async {
        guard !flushing else { return }
        flushing = true
        defer { flushing = false }
        var blocked = Set<String>()
        for change in changes where !change.mailboxed && !blocked.contains(change.deviceId) {
            do {
                try await uploadAssets(change, mailbox: false)
                let result: JSONValue = try await bridge.request(change.method, path: "/api/nodes/\(change.deviceId)\(change.path)", body: change.body)
                finish(change, result: result)
            } catch {
                if isOffline(error) {
                    blocked.insert(change.deviceId)
                    unreachable.insert(change.deviceId)
                    await leaveAtHub(change)
                } else if case LeverCoreError.http(409, _) = error, let noteId = change.noteId {
                    markConflict(change.deviceId, noteId)
                    remove(change)
                } else {
                    notice = error.localizedDescription
                    remove(change)
                }
            }
        }
        await collectMailbox()
    }

    private func remove(_ change: WorkChange) {
        changes.removeAll { $0.id == change.id }
        db.saveKV(changes, forKey: "works-outbox")
    }

    private func finish(_ change: WorkChange, result: JSONValue?) {
        remove(change)
        if let noteId = change.noteId, let result, let saved = try? JSONDecoder().decode(TaskNote.self, from: JSONEncoder().encode(result)) {
            noteSaved(change.deviceId, noteId, saved, sent: change.body)
        }
    }

    // MARK: Hub mailbox

    private func leaveAtHub(_ change: WorkChange) async {
        guard !store.isDirectMode, let space = store.spacePath,
              device(change.deviceId)?.node?.features.contains("mailbox_v1") == true else { return }
        do {
            try await uploadAssets(change, mailbox: true)
            let request = HubChange(id: change.id, method: change.method, path: change.path, body: change.body, assets: change.assets)
            try await bridge.requestVoid("POST", path: "\(space)/outbox/\(change.deviceId)", body: request)
            if let index = changes.firstIndex(where: { $0.id == change.id }) {
                changes[index].mailboxed = true
                db.saveKV(changes, forKey: "works-outbox")
            }
        } catch {
            // Keep it on the phone until the device or the Hub is reachable.
        }
    }

    private struct HubChange: Encodable {
        let id, method, path: String
        let body: JSONValue?
        let assets: [String]
    }

    private func collectMailbox() async {
        guard let space = store.spacePath else { return }
        for device in Set(changes.filter(\.mailboxed).map(\.deviceId)) {
            guard let items: [MailboxItem] = try? await bridge.request("GET", path: "\(space)/outbox/\(device)") else { continue }
            var finished = false
            for item in items where item.status != "queued" {
                finished = true
                if let change = changes.first(where: { $0.id == item.id }) {
                    switch item.status {
                    case "applied": finish(change, result: item.result?.body)
                    case "conflict":
                        remove(change)
                        if let noteId = change.noteId { discardDraft(device, noteId) }
                        notice = "离线修改与电脑上的修改冲突，已另存为一份笔记"
                    default:
                        remove(change)
                        notice = "一项离线修改未能应用"
                    }
                }
                try? await bridge.requestVoid("DELETE", path: "\(space)/outbox/\(device)/\(item.id)")
            }
            if finished { unreachable.remove(device) }
        }
    }

    // MARK: Note assets

    static let assetDirectory: URL = {
        let dir = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0].appendingPathComponent("NoteAssets", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir
    }()

    /// Stores an attachment under its content hash, as the Owner names it.
    static func storeAsset(_ data: Data) throws -> String {
        let hash = SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined()
        let url = assetDirectory.appendingPathComponent(hash)
        if !FileManager.default.fileExists(atPath: url.path) { try data.write(to: url, options: .atomic) }
        return hash
    }

    private struct AssetUpload: Encodable { let name: String; let data: String }

    private func uploadAssets(_ change: WorkChange, mailbox: Bool) async throws {
        for hash in change.assets {
            guard let data = try? Data(contentsOf: Self.assetDirectory.appendingPathComponent(hash)) else { continue }
            let upload = AssetUpload(name: hash, data: data.base64EncodedString())
            if mailbox, let space = store.spacePath {
                try await bridge.requestVoid("PUT", path: "\(space)/outbox/\(change.deviceId)/assets/\(hash)", body: upload)
            } else {
                try await bridge.requestVoid("POST", path: "/api/nodes/\(change.deviceId)/tasks/note-assets", body: upload)
            }
        }
    }

    // MARK: Notes

    func note(_ device: String, _ id: String) async -> TaskNote? {
        let key = Self.key(device, id)
        if let cached = notes[key] { return cached }
        let stored = await db.loadKVAsync("note:\(key)", as: TaskNote.self)
        notes[key] = stored
        return stored
    }

    @discardableResult
    func reloadNote(_ device: String, _ id: String) async -> TaskNote? {
        guard let fresh: TaskNote = try? await bridge.request("GET", path: "/api/nodes/\(device)/tasks/notes/\(id)") else { return nil }
        cacheNote(device, fresh)
        return fresh
    }

    private func cacheNote(_ device: String, _ note: TaskNote) {
        let key = Self.key(device, note.id)
        notes[key] = note
        db.saveKV(note, forKey: "note:\(key)")
    }

    /// Records an edit and saves it shortly after typing pauses.
    func editNote(_ device: String, base: TaskNote, title: String, project: String? = nil, content: JSONValue, assets: [String] = []) {
        let key = Self.key(device, base.id)
        let resolvedProject = project ?? drafts[key]?.project ?? base.project ?? ""
        if drafts[key] == nil && title == base.title && resolvedProject == (base.project ?? "") && content == base.content && assets.isEmpty { return }
        var draft = drafts[key] ?? NoteDraft(base: base, title: title, project: resolvedProject, content: content)
        draft.title = title
        draft.project = resolvedProject
        draft.content = content
        draft.assets = Array(Set(draft.assets + assets))
        drafts[key] = draft
        db.saveKV(drafts, forKey: "note-drafts")
        if let idx = works[device]?.notes.firstIndex(where: { $0.id == base.id }) {
            works[device]?.notes[idx].title = title
            works[device]?.notes[idx].project = resolvedProject.isEmpty ? nil : resolvedProject
        }
        guard !draft.conflict else { return }
        draftTasks[key]?.cancel()
        draftTasks[key] = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(700))
            guard !Task.isCancelled else { return }
            self?.saveDraft(device, base.id)
        }
    }

    func flushNoteDraftImmediately(_ device: String, _ id: String) {
        let key = Self.key(device, id)
        if let pendingTask = draftTasks.removeValue(forKey: key) {
            pendingTask.cancel()
            if drafts[key]?.conflict != true {
                saveDraft(device, id)
            }
        }
    }

    func flushAndSyncNote(_ device: String, _ id: String) async {
        flushNoteDraftImmediately(device, id)
        await flush()
    }

    private func saveDraft(_ device: String, _ id: String) {
        let key = Self.key(device, id)
        draftTasks.removeValue(forKey: key)
        guard let draft = drafts[key] else { return }
        var note = draft.base
        let trimmedTitle = draft.title.trimmingCharacters(in: .whitespacesAndNewlines)
        note.title = trimmedTitle.isEmpty ? "未命名笔记" : String(trimmedTitle.prefix(100))
        note.project = draft.project?.trimmingCharacters(in: .whitespacesAndNewlines)
        note.content = draft.content
        note.base = TaskNoteBase(title: draft.base.title, project: draft.base.project, content: draft.base.content)
        guard let body = try? JSONDecoder().decode(JSONValue.self, from: JSONEncoder().encode(note)) else { return }
        queue(device, "PUT", "/tasks/notes/\(id)", body: body, assets: draft.assets, noteId: id)
    }

    private func noteSaved(_ device: String, _ id: String, _ saved: TaskNote, sent: JSONValue?) {
        cacheNote(device, saved)
        if let idx = works[device]?.notes.firstIndex(where: { $0.id == id }) {
            works[device]?.notes[idx].title = saved.title
            works[device]?.notes[idx].project = saved.project
            works[device]?.notes[idx].version = saved.version
        }
        let key = Self.key(device, id)
        guard var draft = drafts[key] else { return }
        if sent?["content"] == draft.content && sent?["title"]?.string == draft.title && (sent?["project"]?.string ?? "") == (draft.project ?? "") {
            drafts[key] = nil
        } else {
            // Edits made while saving continue from the saved version.
            draft.base = saved
            drafts[key] = draft
        }
        db.saveKV(drafts, forKey: "note-drafts")
    }

    private func markConflict(_ device: String, _ id: String) {
        drafts[Self.key(device, id)]?.conflict = true
        db.saveKV(drafts, forKey: "note-drafts")
    }

    func discardDraft(_ device: String, _ id: String) {
        drafts[Self.key(device, id)] = nil
        db.saveKV(drafts, forKey: "note-drafts")
        Task { await reloadNote(device, id) }
    }

    /// Resolves a conflict by replacing the saved note with the local edit.
    func overwriteNote(_ device: String, _ id: String) async {
        let key = Self.key(device, id)
        guard let latest = await reloadNote(device, id), var draft = drafts[key] else { return }
        draft.base = latest
        draft.conflict = false
        drafts[key] = draft
        saveDraft(device, id)
    }

    /// Resolves a conflict by keeping the local edit as a separate note.
    func keepNoteCopy(_ device: String, _ id: String) async {
        let key = Self.key(device, id)
        guard let draft = drafts[key] else { return }
        let copy: [String: JSONValue] = [
            "id": .string(UUID().uuidString.lowercased()),
            "title": .string(String((draft.title + "（副本）").prefix(100))),
            "project": .string(draft.base.project ?? ""),
            "content": Self.renewTasks(draft.content),
        ]
        queue(device, "POST", "/tasks/notes", body: .object(copy), assets: draft.assets)
        discardDraft(device, id)
    }

    /// Gives copied task lines new IDs so the board keeps them apart.
    static func renewTasks(_ value: JSONValue) -> JSONValue {
        switch value {
        case .array(let items): return .array(items.map(renewTasks))
        case .object(var object):
            if case .object(var attrs)? = object["attrs"], attrs["taskId"]?.string != nil {
                attrs["taskId"] = .string(UUID().uuidString.lowercased())
                attrs["done"] = .bool(false)
                object["attrs"] = .object(attrs)
            }
            if let content = object["content"] { object["content"] = renewTasks(content) }
            return .object(object)
        default: return value
        }
    }

    func createNote(_ device: String, title: String, project: String = "") -> TaskNote {
        let id = UUID().uuidString.lowercased()
        let safeTitle = title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "未命名笔记" : String(title.trimmingCharacters(in: .whitespacesAndNewlines).prefix(100))
        let safeProject = project.trimmingCharacters(in: .whitespacesAndNewlines)
        let content: JSONValue = .object(["type": .string("doc"), "content": .array([.object(["type": .string("paragraph")])])])
        let note = TaskNote(id: id, title: safeTitle, project: safeProject.isEmpty ? nil : safeProject, state: "active", version: "", path: "", content: content)
        var payload: [String: JSONValue] = ["id": .string(id), "title": .string(safeTitle), "content": content]
        if !safeProject.isEmpty { payload["project"] = .string(safeProject) }
        queue(device, "POST", "/tasks/notes", body: .object(payload), noteId: id)
        cacheNote(device, note)
        works[device]?.notes.insert(TaskNoteSummary(id: id, title: safeTitle, project: safeProject.isEmpty ? nil : safeProject, state: "active"), at: 0)
        return note
    }

    func setNoteState(_ device: String, _ id: String, state: String) {
        queue(device, "PATCH", "/tasks/notes/\(id)", body: .object(["state": .string(state)]))
        if let idx = works[device]?.notes.firstIndex(where: { $0.id == id }) {
            works[device]?.notes[idx].state = state
        }
        let key = Self.key(device, id)
        if var cached = notes[key] {
            cached.state = state
            cacheNote(device, cached)
        }
    }

    func cachedNotePlainText(_ device: String, _ id: String) -> String {
        let key = Self.key(device, id)
        if let hit = noteTextCache[key], hit.rev == notesRevision {
            return hit.plainText
        }
        let text = (drafts[key]?.content ?? notes[key]?.content)?.plainText ?? ""
        noteTextCache[key] = (notesRevision, text)
        return text
    }

    func noteFirstPreviewLine(_ device: String, _ id: String, excludingTitle shownTitle: String) -> String? {
        let raw = cachedNotePlainText(device, id)
        guard !raw.isEmpty else { return nil }
        for line in raw.split(whereSeparator: \.isNewline) {
            let clean = line.trimmingCharacters(in: .whitespaces)
            if !clean.isEmpty && clean != shownTitle {
                return clean.count <= 96 ? clean : String(clean.prefix(96)) + "…"
            }
        }
        return nil
    }

    func matchesNoteSearch(_ device: String, _ summary: TaskNoteSummary, term: String) -> Bool {
        guard !term.isEmpty else { return true }
        let key = Self.key(device, summary.id)
        let draft = drafts[key]
        if (draft?.title ?? summary.title).lowercased().contains(term) { return true }
        if (draft?.project ?? summary.project ?? "").lowercased().contains(term) { return true }
        let body = cachedNotePlainText(device, summary.id)
        if !body.isEmpty && body.lowercased().contains(term) { return true }
        return false
    }

    func noteBodySnippet(_ device: String, _ id: String, matching term: String) -> String? {
        guard !term.isEmpty else { return nil }
        let text = cachedNotePlainText(device, id)
        guard !text.isEmpty else { return nil }
        for line in text.split(whereSeparator: \.isNewline) {
            let clean = line.trimmingCharacters(in: .whitespaces)
            if clean.lowercased().contains(term) {
                return clean.count <= 90 ? clean : String(clean.prefix(90)) + "…"
            }
        }
        return nil
    }

    func loadNoteHandover(_ device: String, _ id: String) async -> NoteHandover {
        let key = Self.key(device, id)
        if let fresh: NoteHandover = try? await bridge.request("GET", path: "/api/nodes/\(device)/tasks/notes/\(id)/handover") {
            handovers[key] = fresh
            db.saveKV(fresh, forKey: "handover:\(key)")
            return fresh
        }
        if let cached = handovers[key] { return cached }
        let stored = await db.loadKVAsync("handover:\(key)", as: NoteHandover.self) ?? NoteHandover()
        handovers[key] = stored
        return stored
    }

    func saveNoteHandover(_ device: String, _ id: String, _ handover: NoteHandover) {
        let key = Self.key(device, id)
        handovers[key] = handover
        db.saveKV(handover, forKey: "handover:\(key)")
        guard let body = try? JSONDecoder().decode(JSONValue.self, from: JSONEncoder().encode(handover)) else { return }
        queue(device, "PUT", "/tasks/notes/\(id)/handover", body: body)
    }

    // MARK: Saved views, queues & sources

    func saveView(_ device: String, _ view: TaskView) {
        guard let body = try? JSONDecoder().decode(JSONValue.self, from: JSONEncoder().encode(view)) else { return }
        queue(device, "PUT", "/tasks/views/\(view.id)", body: body)
        var saved = view
        saved.revision += 1
        if let idx = works[device]?.views.firstIndex(where: { $0.id == view.id }) {
            works[device]?.views[idx] = saved
        } else {
            works[device]?.views.append(saved)
        }
    }

    func deleteView(_ device: String, _ view: TaskView) {
        queue(device, "DELETE", "/tasks/views/\(view.id)", body: .object(["revision": .int(view.revision)]))
        works[device]?.views.removeAll { $0.id == view.id }
    }

    func agentQueue(_ device: String, _ agentId: String) -> AgentTaskQueueSettings {
        works[device]?.agentQueues?[agentId] ?? AgentTaskQueueSettings(taskConcurrency: 1, taskStartIntervalMinutes: 0, taskQueuePaused: false)
    }

    func updateAgentQueue(_ device: String, agentId: String, _ settings: AgentTaskQueueSettings) async throws {
        try await perform(device, "PATCH", "/agents/\(agentId)/task-queue", body: settings)
        var map = works[device]?.agentQueues ?? [:]
        var cur = map[agentId] ?? AgentTaskQueueSettings()
        if let c = settings.taskConcurrency { cur.taskConcurrency = c }
        if let i = settings.taskStartIntervalMinutes { cur.taskStartIntervalMinutes = i }
        if let p = settings.taskQueuePaused { cur.taskQueuePaused = p }
        map[agentId] = cur
        works[device]?.agentQueues = map
    }

    func setSourceEnabled(_ device: String, _ source: TaskSource, _ enabled: Bool) async throws {
        try await perform(device, "PUT", "/tasks/sources/\(source.id)", body: JSONValue.object(["enabled": .bool(enabled)]))
        if let idx = works[device]?.sources.firstIndex(where: { $0.id == source.id }) {
            works[device]?.sources[idx].enabled = enabled
        }
    }

    func syncSource(_ device: String, _ source: TaskSource) async throws {
        try await perform(device, "POST", "/tasks/sources/\(source.id)/sync")
        if let idx = works[device]?.sources.firstIndex(where: { $0.id == source.id }) {
            works[device]?.sources[idx].syncPending = true
        }
    }

    func deleteSource(_ device: String, _ source: TaskSource) async throws {
        try await perform(device, "DELETE", "/tasks/sources/\(source.id)")
        works[device]?.sources.removeAll { $0.id == source.id }
    }

    // MARK: Board actions

    func setDone(_ task: BoardTask, _ done: Bool) {
        let body: JSONValue = .object(["done": .bool(done)])
        switch task.record {
        case "note":
            guard let noteId = task.noteId else { return }
            queue(task.deviceId, "PATCH", "/tasks/notes/\(noteId)/tasks/\(task.taskId)", body: body)
            if let index = works[task.deviceId]?.noteTasks.firstIndex(where: { $0.id == task.taskId }) {
                works[task.deviceId]?.noteTasks[index].done = done
            }
        case "workItem":
            queue(task.deviceId, "PATCH", "/tasks/work-items/\(task.taskId)", body: body)
            if let index = works[task.deviceId]?.workItems.firstIndex(where: { $0.id == task.taskId }) {
                works[task.deviceId]?.workItems[index].done = done
            }
        case "external":
            queue(task.deviceId, "PUT", "/tasks/external/\(task.taskId)", body: body)
            if let index = works[task.deviceId]?.externalTasks.firstIndex(where: { $0.id == task.taskId }) {
                works[task.deviceId]?.externalTasks[index].done = done
            }
        default:
            queue(task.deviceId, "PATCH", "/tasks/automation-runs/\(task.taskId)", body: body)
        }
    }

    func workflow(_ task: BoardTask, _ action: String) {
        var body: [String: JSONValue] = ["record": .string(task.record), "action": .string(action)]
        if let noteId = task.noteId { body["noteId"] = .string(noteId) }
        if action == "withdraw", let queueId = task.queue?.id { body["queueId"] = .string(queueId) }
        queue(task.deviceId, "PATCH", "/tasks/workflows/\(task.taskId)", body: .object(body))
        guard var snapshot = works[task.deviceId] else { return }
        var flow = snapshot.workflows.first { $0.taskId == task.taskId } ?? TaskWorkflow(taskId: task.taskId, accepted: false, closed: false)
        switch action {
        case "accept": flow.accepted = true
        case "close": flow.closed = true
        case "reopen": flow.closed = false
        case "withdraw": flow.queue = nil
        case "todo": flow.disposition = "todo"
        case "delete": flow.disposition = "deleted"
        default: break
        }
        snapshot.workflows.removeAll { $0.taskId == task.taskId }
        snapshot.workflows.append(flow)
        works[task.deviceId] = snapshot
    }

    func setDeadline(_ task: BoardTask, _ date: Date?) {
        guard let date else {
            queue(task.deviceId, "DELETE", "/tasks/deadlines/\(task.taskId)", body: nil)
            works[task.deviceId]?.deadlines.removeAll { $0.taskId == task.taskId }
            Task { await scheduleReminders() }
            return
        }
        let dueAt = Int64(date.timeIntervalSince1970 * 1000)
        queue(task.deviceId, "PUT", "/tasks/deadlines/\(task.taskId)", body: .object(["dueAt": .int(dueAt)]))
        works[task.deviceId]?.deadlines.removeAll { $0.taskId == task.taskId }
        works[task.deviceId]?.deadlines.append(TaskDeadline(taskId: task.taskId, dueAt: dueAt))
        Task {
            if store.deadlineRemindersEnabled {
                let status = await UNUserNotificationCenter.current().notificationSettings().authorizationStatus
                if status == .notDetermined {
                    _ = await store.requestLocalNotificationAuthorization()
                }
            }
            await scheduleReminders()
        }
    }

    func saveWorkItem(_ device: String, id: String?, title: String, body: String, project: String, priority: String, assignee: String?) {
        var fields: [String: JSONValue] = ["title": .string(title), "body": .string(body), "project": .string(project), "priority": .string(priority)]
        if let id {
            fields["assigneeAgentId"] = .string(assignee ?? "")
            queue(device, "PATCH", "/tasks/work-items/\(id)", body: .object(fields))
            if let index = works[device]?.workItems.firstIndex(where: { $0.id == id }) {
                works[device]?.workItems[index].title = title
                works[device]?.workItems[index].body = body
                works[device]?.workItems[index].project = project
                works[device]?.workItems[index].priority = priority
                works[device]?.workItems[index].assigneeAgentId = assignee
            }
        } else {
            let id = UUID().uuidString.lowercased()
            fields["id"] = .string(id)
            if let assignee { fields["assigneeAgentId"] = .string(assignee) }
            queue(device, "POST", "/tasks/work-items", body: .object(fields))
            let item = WorkItem(id: id, title: title, body: body, project: project, priority: priority, assigneeAgentId: assignee,
                                createdAt: ISO8601DateFormatter().string(from: Date()), done: false)
            works[device]?.workItems.insert(item, at: 0)
        }
    }

    /// Starts an Agent on a task immediately or enqueues it on the Agent's task queue. The device must be online.
    func dispatch(
        _ task: BoardTask,
        agentId: String,
        note: String,
        workingCopyId: String? = nil,
        selection: AutomationSelection? = nil,
        queued: Bool = false,
        promptOverride: String? = nil,
        images: [JSONValue]? = nil
    ) async throws {
        let command = UUID().uuidString.lowercased()
        let trimmedNote = note.trimmingCharacters(in: .whitespacesAndNewlines)
        let selectionJSON: JSONValue? = selection.flatMap { try? JSONDecoder().decode(JSONValue.self, from: JSONEncoder().encode($0)) }
        let basePrompt = (promptOverride?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false)
            ? promptOverride!
            : task.title
        if queued {
            var body: [String: JSONValue] = [
                "record": .string(task.record),
                "taskId": .string(task.taskId),
                "commandId": .string(command),
                "agentId": .string(agentId),
                "title": .string(String(task.title.prefix(80))),
                "text": .string(basePrompt),
            ]
            if !trimmedNote.isEmpty { body["note"] = .string(trimmedNote) }
            if let wc = workingCopyId, !wc.isEmpty { body["workingCopyId"] = .string(wc) }
            if let selectionJSON { body["selection"] = selectionJSON }
            if let images, !images.isEmpty { body["images"] = .array(images) }
            if task.record == "note", let noteId = task.noteId {
                await flushAndSyncNote(task.deviceId, noteId)
                let saved = await reloadNote(task.deviceId, noteId)
                body["noteId"] = .string(noteId)
                body["version"] = .string(saved?.version ?? "")
            }
            try await perform(task.deviceId, "POST", "/tasks/queue", body: JSONValue.object(body))
            return
        }
        switch task.record {
        case "note":
            guard let noteId = task.noteId else { return }
            await flushAndSyncNote(task.deviceId, noteId)
            let saved = await reloadNote(task.deviceId, noteId)
            let text = trimmedNote.isEmpty ? basePrompt : basePrompt + "\n\n" + trimmedNote
            var body: [String: JSONValue] = [
                "taskId": .string(task.taskId), "noteId": .string(noteId), "version": .string(saved?.version ?? ""),
                "commandId": .string(command), "agentId": .string(agentId),
                "title": .string(String(task.title.prefix(80))), "text": .string(text),
            ]
            if let wc = workingCopyId, !wc.isEmpty { body["workingCopyId"] = .string(wc) }
            if let selectionJSON { body["selection"] = selectionJSON }
            if let images, !images.isEmpty { body["images"] = .array(images) }
            try await perform(task.deviceId, "POST", "/tasks/dispatch", body: JSONValue.object(body))
        default:
            let kind = task.record == "workItem" ? "work-items" : "external"
            var body: [String: JSONValue] = ["commandId": .string(command), "agentId": .string(agentId)]
            if !trimmedNote.isEmpty { body["note"] = .string(trimmedNote) }
            if let wc = workingCopyId, !wc.isEmpty { body["workingCopyId"] = .string(wc) }
            if let selectionJSON { body["selection"] = selectionJSON }
            try await perform(task.deviceId, "POST", "/tasks/\(kind)/\(task.taskId)/dispatch", body: JSONValue.object(body))
        }
    }

    // MARK: Automations

    var plans: [(device: String, plan: Automation)] {
        devices.flatMap { device in (automations[device.id]?.automations ?? []).map { (device.id, $0) } }
    }

    var runs: [(device: String, run: AutomationRun)] {
        let hostCount = devices.count
        if let hit = sortedRunsCache, hit.rev == automationsRevision, hit.hostCount == hostCount {
            return hit.runs
        }
        let sorted: [(device: String, run: AutomationRun)] = devices
            .flatMap { device in (automations[device.id]?.runs ?? []).map { (device: device.id, run: $0) } }
            .sorted { $0.run.createdAt > $1.run.createdAt }
        sortedRunsCache = (automationsRevision, hostCount, sorted)
        return sorted
    }

    func setPlanEnabled(_ device: String, _ plan: Automation, _ enabled: Bool) async throws {
        try await perform(device, "PATCH", "/tasks/automations/\(plan.id)", body: JSONValue.object(["enabled": .bool(enabled)]))
        if let index = automations[device]?.automations.firstIndex(where: { $0.id == plan.id }) {
            automations[device]?.automations[index].enabled = enabled
        }
    }

    func runNow(_ device: String, _ plan: Automation, target: String? = nil) async throws {
        var body: [String: JSONValue] = ["commandId": .string(UUID().uuidString.lowercased())]
        if let target { body["targetId"] = .string(target) }
        try await perform(device, "POST", "/tasks/automations/\(plan.id)/run", body: JSONValue.object(body))
    }

    @discardableResult
    func savePlan(_ device: String, id: String?, _ input: AutomationInput) async throws -> Automation {
        let saved: Automation = try await perform(device, id == nil ? "POST" : "PUT", "/tasks/automations" + (id.map { "/\($0)" } ?? ""), body: input, as: Automation.self)
        if let index = automations[device]?.automations.firstIndex(where: { $0.id == saved.id }) {
            automations[device]?.automations[index] = saved
        } else {
            automations[device]?.automations.insert(saved, at: 0)
        }
        return saved
    }

    func archivePlan(_ device: String, _ plan: Automation) async throws {
        try await perform(device, "DELETE", "/tasks/automations/\(plan.id)")
        automations[device]?.automations.removeAll { $0.id == plan.id }
    }

    func markRunDone(_ device: String, _ run: AutomationRun) {
        queue(device, "PATCH", "/tasks/automation-runs/\(run.id)", body: .object(["done": .bool(true)]))
        if let idx = automations[device]?.runs.firstIndex(where: { $0.id == run.id }) {
            automations[device]?.runs[idx].execution?.done = true
        }
        let hKey = Self.key(device, run.automationId)
        if let idx = planHistory[hKey]?.firstIndex(where: { $0.id == run.id }) {
            planHistory[hKey]?[idx].execution?.done = true
        }
    }

    // MARK: - Desktop-Aligned Inbox, Queue Telemetry & Automation Intelligence

    func allDayTime(for device: String) -> String {
        works[device]?.reminderSettings.allDayReminderTime ?? "09:00"
    }

    func pendingRequest(deviceId: String, runId: String?) -> ArchiveRecord? {
        guard let runId, !runId.isEmpty else { return nil }
        let version = store.dataVersion
        let map: [String: ArchiveRecord]
        if let hit = pendingRequestCache, hit.dataVersion == version {
            map = hit.map
        } else {
            var built: [String: ArchiveRecord] = [:]
            for device in store.hostDevices {
                for rec in store.mergedIndex(for: device.id) where rec.kind == "request" && rec.status == "pending" {
                    if let rid = rec.runId, !rid.isEmpty {
                        built["\(device.id)|\(rid)"] = rec
                    }
                }
            }
            for (chatKey, records) in store.chatRecordsByKey {
                guard let pipeIdx = chatKey.firstIndex(of: "|") else { continue }
                let devId = String(chatKey[..<pipeIdx])
                for rec in records where rec.kind == "request" && rec.status == "pending" {
                    if let rid = rec.runId, !rid.isEmpty {
                        built["\(devId)|\(rid)"] = rec
                    }
                }
            }
            pendingRequestCache = (version, built)
            map = built
        }
        return map["\(deviceId)|\(runId)"]
    }

    func hasPendingRequest(deviceId: String, execution: TaskExecution?) -> Bool {
        if pendingRequest(deviceId: deviceId, runId: execution?.runId) != nil {
            return true
        }
        return execution?.status == "waiting_user"
    }

    func inboxReason(for task: BoardTask, now: Date = .now) -> InboxReason? {
        guard task.status != .closed && task.status != .done else { return nil }
        if let runId = task.execution?.runId, pendingRequest(deviceId: task.deviceId, runId: runId) != nil {
            return .request
        }
        if task.execution?.status == "waiting_user" {
            return .request
        }
        if task.status == .attention || (task.queue?.error?.isEmpty == false) {
            return .attention
        }
        if let urgency = task.deadlineUrgency(now: now, allDayTime: allDayTime(for: task.deviceId)),
           urgency == .overdue || urgency == .today {
            return .deadline
        }
        if task.status == .review {
            return .review
        }
        if task.status == .unconfirmed {
            return .unconfirmed
        }
        return nil
    }

    var inboxCount: Int {
        let now = Date()
        return tasks.reduce(0) { count, task in
            count + (inboxReason(for: task, now: now) != nil ? 1 : 0)
        }
    }

    func sortedInboxTasks(_ list: [BoardTask], now: Date = .now) -> [(task: BoardTask, reason: InboxReason)] {
        let pairs: [(task: BoardTask, reason: InboxReason)] = list.compactMap { task in
            guard let reason = inboxReason(for: task, now: now) else { return nil }
            return (task, reason)
        }
        return pairs.sorted { lhs, rhs in
            if lhs.reason.rank != rhs.reason.rank { return lhs.reason.rank < rhs.reason.rank }
            let dueA = lhs.task.dueAt ?? 0
            let dueB = rhs.task.dueAt ?? 0
            if dueA > 0 && dueB > 0 && dueA != dueB { return dueA < dueB }
            if dueA > 0 && dueB == 0 { return true }
            if dueB > 0 && dueA == 0 { return false }
            let pA = Self.priorityRank(lhs.task.priority)
            let pB = Self.priorityRank(rhs.task.priority)
            if pA != pB { return pA < pB }
            return (lhs.task.execution?.activityAt ?? "") > (rhs.task.execution?.activityAt ?? "")
        }
    }

    static func priorityRank(_ p: String) -> Int {
        switch p {
        case "urgent": 0
        case "high": 1
        case "medium": 2
        case "low": 3
        default: 4
        }
    }

    func existingProjects(on device: String) -> [String] {
        var set = Set<String>()
        if let snap = works[device] {
            for item in snap.workItems {
                if let p = item.project?.trimmingCharacters(in: .whitespacesAndNewlines), !p.isEmpty { set.insert(p) }
            }
            for note in snap.notes {
                if let p = note.project?.trimmingCharacters(in: .whitespacesAndNewlines), !p.isEmpty { set.insert(p) }
            }
        }
        return set.sorted { $0.localizedStandardCompare($1) == .orderedAscending }
    }

    func agentQueueMetrics(for scopedDevices: [String]) -> [AgentQueueMetric] {
        var result: [AgentQueueMetric] = []
        for dev in scopedDevices {
            let devTasks = boardTasks(dev)
            let records = store.mergedIndex(for: dev).filter { $0.kind == "agent" }
            for rec in records {
                let q = agentQueue(dev, rec.id)
                let concurrency = max(1, q.taskConcurrency ?? 1)
                let paused = q.taskQueuePaused ?? false
                let interval = max(0, q.taskStartIntervalMinutes ?? 0)
                var running = 0
                var queued = 0
                var attention = 0
                for t in devTasks where t.agentId == rec.id {
                    if let st = t.execution?.status, ["queued", "starting", "running", "cancelling"].contains(st) {
                        running += 1
                    } else if t.status == .queued {
                        queued += 1
                    }
                    if t.status == .attention || t.execution?.status == "waiting_user" {
                        attention += 1
                    }
                }
                result.append(AgentQueueMetric(
                    deviceId: dev,
                    agentId: rec.id,
                    name: rec.title ?? "Agent",
                    avatar: rec.avatar,
                    avatarSpec: rec.avatarSpec,
                    running: running,
                    concurrency: concurrency,
                    queued: queued,
                    attention: attention,
                    paused: paused,
                    intervalMinutes: interval
                ))
            }
        }
        return result
    }

    func queueWaitSummary(for task: BoardTask) -> String? {
        guard let q = task.queue else { return nil }
        if let err = q.error, !err.isEmpty { return err }
        let settings = agentQueue(task.deviceId, q.agentId)
        if settings.taskQueuePaused == true { return "队列已暂停消费" }
        let concurrency = max(1, settings.taskConcurrency ?? 1)
        let activeCount = boardTasks(task.deviceId).filter {
            $0.agentId == q.agentId && ["queued", "starting", "running", "cancelling"].contains($0.execution?.status ?? "")
        }.count
        if activeCount >= concurrency {
            return "槽位已满 (\(activeCount)/\(concurrency))"
        }
        return "准备启动"
    }

    func patchWorkItem(
        _ device: String,
        id: String,
        title: String? = nil,
        body: String? = nil,
        project: String? = nil,
        priority: String? = nil,
        assignee: String?? = nil
    ) {
        var fields: [String: JSONValue] = [:]
        if let title { fields["title"] = .string(title) }
        if let body { fields["body"] = .string(body) }
        if let project { fields["project"] = .string(project) }
        if let priority { fields["priority"] = .string(priority) }
        if let assignee { fields["assigneeAgentId"] = .string(assignee ?? "") }
        guard !fields.isEmpty else { return }
        queue(device, "PATCH", "/tasks/work-items/\(id)", body: .object(fields))
        if let index = works[device]?.workItems.firstIndex(where: { $0.id == id }) {
            if let title { works[device]?.workItems[index].title = title }
            if let body { works[device]?.workItems[index].body = body }
            if let project { works[device]?.workItems[index].project = project }
            if let priority { works[device]?.workItems[index].priority = priority }
            if let assignee { works[device]?.workItems[index].assigneeAgentId = assignee }
        }
    }

    @discardableResult
    func createWorkItem(_ device: String, title: String, body: String, project: String, priority: String, assignee: String?) -> WorkItem {
        let id = UUID().uuidString.lowercased()
        var fields: [String: JSONValue] = [
            "id": .string(id),
            "title": .string(title),
            "body": .string(body),
            "project": .string(project),
            "priority": .string(priority),
        ]
        if let assignee, !assignee.isEmpty { fields["assigneeAgentId"] = .string(assignee) }
        queue(device, "POST", "/tasks/work-items", body: .object(fields))
        let item = WorkItem(
            id: id,
            title: title,
            body: body,
            project: project,
            priority: priority,
            assigneeAgentId: assignee,
            createdAt: ISO8601DateFormatter().string(from: Date()),
            done: false
        )
        works[device]?.workItems.insert(item, at: 0)
        return item
    }

    func sendFollowUp(deviceId: String, execution: TaskExecution, text: String) async throws {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        let mode: SendTargetMode = execution.topic == true ? .topicReply(execution.sessionId) : .main
        let isBusy = ["queued", "starting", "running", "cancelling"].contains(execution.status)
        _ = try await store.sendMessage(
            deviceId: deviceId,
            agentId: execution.agentId,
            chatId: execution.chatId,
            isPrivate: false,
            text: trimmed,
            mode: mode,
            delivery: isBusy ? "queue" : nil
        )
        Task { await refresh() }
    }

    func workItem(_ device: String, _ id: String) -> WorkItem? {
        works[device]?.workItems.first { $0.id == id }
    }

    func workflow(_ device: String, _ taskId: String) -> TaskWorkflow? {
        works[device]?.workflows.first { $0.taskId == taskId }
    }

    func execution(_ device: String, _ taskId: String) -> TaskExecution? {
        works[device]?.executions.first { $0.taskId == taskId }
    }

    func notifyPolicy(of plan: Automation) -> String {
        if let p = plan.notifyPolicy, ["always", "actionable", "silent"].contains(p) { return p }
        return plan.quiet == true ? "silent" : "always"
    }

    func deliveryMode(of plan: Automation) -> String {
        if let m = plan.deliveryMode, ["deliver", "audit", "propose", "curate"].contains(m) { return m }
        return plan.workItem == true ? "propose" : "deliver"
    }

    func plan(_ device: String, _ planId: String) -> Automation? {
        automations[device]?.automations.first { $0.id == planId }
    }

    func isSilentOutcome(_ run: AutomationRun, plan: Automation?) -> Bool {
        if run.status == "failed" || run.status == "waiting_user" { return false }
        if let ids = run.workItemIds, !ids.isEmpty { return false }
        if run.status == "skipped" { return true }
        if let plan, notifyPolicy(of: plan) == "silent", run.status == "completed" { return true }
        return false
    }

    func hasPendingRunWorkItems(_ device: String, _ run: AutomationRun) -> Bool {
        for id in run.workItemIds ?? [] {
            guard let item = workItem(device, id), !item.done else { continue }
            let wf = workflow(device, id)
            let ex = execution(device, id)
            if wf?.accepted != true && wf?.closed != true && wf?.queue == nil && ex == nil {
                return true
            }
        }
        return false
    }

    func runNeedsAttention(_ device: String, _ run: AutomationRun) -> Bool {
        if run.execution?.done == true { return false }
        if run.status == "failed" || run.status == "waiting_user" { return true }
        if let runId = run.execution?.runId, pendingRequest(deviceId: device, runId: runId) != nil {
            return true
        }
        return hasPendingRunWorkItems(device, run)
    }

    static func isAskPermissionString(_ raw: String?) -> Bool {
        guard let raw, !raw.isEmpty else { return false }
        let normalized = raw.lowercased().replacingOccurrences(of: "-", with: "_").replacingOccurrences(of: " ", with: "_")
        return normalized == "ask" || normalized == "request_review"
    }

    private func permissionCatalog(device: String, agentId: String, providerOverride: String?) -> PermissionHelper.EffectiveCatalog {
        let agent = agentRecord(device, agentId)
        let pid = (providerOverride?.isEmpty == false) ? providerOverride : agent?.provider
        let provCatalog = store.providerCatalogs(deviceId: device, fallbackAgent: agent)
            .first(where: { $0.id == pid })
        return PermissionHelper.effectiveCatalog(
            for: provCatalog,
            fallbackProviderType: pid,
            globalMode: store.effectiveGlobalPermissionMode(for: device)
        )
    }

    func planHasAskPermission(_ device: String, _ plan: Automation) -> Bool {
        for target in plan.effectiveTargets where target.enabled != false {
            let sel = target.selection ?? plan.selection
            let cat = permissionCatalog(device: device, agentId: target.agentId, providerOverride: sel?.provider)
            let explicit = sel?.permission?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let effectivePerm = explicit.isEmpty
                ? cat.resolveAgentPolicy(agentRecord(device, target.agentId)?.permission)
                : explicit
            if PermissionHelper.isAskPermission(effectivePerm, catalog: cat) {
                return true
            }
        }
        return false
    }

    func planNeedsAttention(_ device: String, _ plan: Automation) -> Bool {
        if plan.error != nil || plan.sourceError != nil || plan.sourceDisabled == true {
            return true
        }
        if plan.enabled && planHasAskPermission(device, plan) {
            return true
        }
        return (automations[device]?.runs ?? []).contains { $0.automationId == plan.id && runNeedsAttention(device, $0) }
    }

    var attentionAutomationCount: Int {
        var count = 0
        for entry in runs where runNeedsAttention(entry.device, entry.run) {
            count += 1
        }
        for entry in plans {
            if entry.plan.error != nil || entry.plan.sourceError != nil || entry.plan.sourceDisabled == true {
                count += 1
            }
        }
        return count
    }

    @discardableResult
    func switchPlanToAutoPermission(_ device: String, _ plan: Automation) async throws -> Automation {
        let globalMode = store.effectiveGlobalPermissionMode(for: device)
        var next = plan.input
        if var targets = next.targets, !targets.isEmpty {
            for idx in targets.indices where targets[idx].enabled != false {
                let effectiveSel = targets[idx].selection ?? plan.selection
                let cat = permissionCatalog(device: device, agentId: targets[idx].agentId, providerOverride: effectiveSel?.provider)
                let explicit = effectiveSel?.permission?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
                let effective = explicit.isEmpty
                    ? cat.resolveAgentPolicy(agentRecord(device, targets[idx].agentId)?.permission)
                    : explicit
                if PermissionHelper.isAskPermission(effective, catalog: cat),
                   let rec = PermissionHelper.recommendedUnattendedPermission(for: cat, globalMode: globalMode) {
                    var sel = targets[idx].selection ?? AutomationSelection()
                    sel.permission = rec.id
                    targets[idx].selection = sel
                }
            }
            next.targets = targets
        } else {
            let primaryAgentId = plan.effectiveTargets.first?.agentId ?? plan.destination.agentId ?? ""
            let cat = permissionCatalog(device: device, agentId: primaryAgentId, providerOverride: next.selection?.provider)
            if let rec = PermissionHelper.recommendedUnattendedPermission(for: cat, globalMode: globalMode) {
                var sel = next.selection ?? AutomationSelection()
                sel.permission = rec.id
                next.selection = sel
            }
        }
        return try await savePlan(device, id: plan.id, next)
    }

    func loadPlanHistory(_ device: String, _ planId: String) async {
        guard let fetched: [AutomationRun] = try? await bridge.request("GET", path: "/api/nodes/\(device)/tasks/automations/\(planId)/history") else {
            return
        }
        planHistory[Self.key(device, planId)] = fetched
    }

    func runsForPlan(_ device: String, _ planId: String) -> [AutomationRun] {
        let hKey = Self.key(device, planId)
        let snapRuns = (automations[device]?.runs ?? []).filter { $0.automationId == planId }
        guard let hist = planHistory[hKey], !hist.isEmpty else { return snapRuns }
        var map = Dictionary(uniqueKeysWithValues: hist.map { ($0.id, $0) })
        for r in snapRuns {
            map[r.id] = r
        }
        return map.values.sorted { $0.createdAt > $1.createdAt }
    }

    func resolveRunAgentRecord(_ device: String, run: AutomationRun, plan: Automation?) -> ArchiveRecord? {
        if let aid = run.agentId ?? run.execution?.agentId, let rec = agentRecord(device, aid) {
            return rec
        }
        if let plan {
            if let tid = run.targetId, let target = plan.effectiveTargets.first(where: { $0.id == tid }),
               let rec = agentRecord(device, target.agentId) {
                return rec
            }
            if let firstAid = plan.effectiveTargets.first?.agentId, let rec = agentRecord(device, firstAid) {
                return rec
            }
        }
        return nil
    }
}
