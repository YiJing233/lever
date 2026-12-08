import Foundation

/// Arbitrary JSON kept intact between the Owner and the note editor.
enum JSONValue: Codable, Sendable, Hashable {
    case null, bool(Bool), int(Int64), number(Double), string(String), array([JSONValue]), object([String: JSONValue])

    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() { self = .null }
        else if let v = try? c.decode(Bool.self) { self = .bool(v) }
        else if let v = try? c.decode(Int64.self) { self = .int(v) }
        else if let v = try? c.decode(Double.self) { self = .number(v) }
        else if let v = try? c.decode(String.self) { self = .string(v) }
        else if let v = try? c.decode([JSONValue].self) { self = .array(v) }
        else { self = .object(try c.decode([String: JSONValue].self)) }
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        switch self {
        case .null: try c.encodeNil()
        case .bool(let v): try c.encode(v)
        case .int(let v): try c.encode(v)
        case .number(let v): try c.encode(v)
        case .string(let v): try c.encode(v)
        case .array(let v): try c.encode(v)
        case .object(let v): try c.encode(v)
        }
    }

    subscript(key: String) -> JSONValue? {
        if case .object(let o) = self { return o[key] }
        return nil
    }
    var string: String? { if case .string(let s) = self { return s }; return nil }
    var bool: Bool? { if case .bool(let b) = self { return b }; return nil }
    var int64: Int64? {
        switch self {
        case .int(let v): return v
        case .number(let v): return Int64(v)
        default: return nil
        }
    }
    var array: [JSONValue]? { if case .array(let a) = self { return a }; return nil }

    /// The text of a document, for search and previews.
    var plainText: String {
        if let text = self["text"]?.string { return text }
        guard let children = self["content"]?.array else { return "" }
        let block = ["paragraph", "heading", "codeBlock"].contains(self["type"]?.string ?? "")
        return children.map(\.plainText).joined(separator: block ? "" : "\n")
    }
}

// MARK: - Works

struct TaskNoteSummary: Codable, Sendable, Hashable, Identifiable {
    let id: String
    var title: String
    var project: String? = nil
    var version: String? = nil
    var updatedAt: Int64? = nil
    var state: String
    var markdown: Bool? = nil
    var links: [String]? = nil
    var directory: String? = nil
    var conflict: String? = nil
}

struct TaskNoteBase: Codable, Sendable, Hashable {
    let title: String
    let project: String?
    let content: JSONValue
}

struct TaskNote: Codable, Sendable, Hashable {
    let id: String
    var title: String
    var project: String? = nil
    var state: String? = nil
    var version: String
    var path: String
    var directory: String? = nil
    var content: JSONValue
    var base: TaskNoteBase? = nil
    var mutationId: String? = nil
    var merged: Bool? = nil

    var isMarkdown: Bool { path.lowercased().hasSuffix(".md") || path.lowercased().hasSuffix(".markdown") }

    /// Markdown notes are stored as a single code block holding the source.
    var markdownSource: String { content["content"]?.array?.first?.plainText ?? "" }
    static func markdownContent(_ source: String) -> JSONValue {
        let text: [JSONValue] = source.isEmpty ? [] : [.object(["type": .string("text"), "text": .string(source)])]
        return .object(["type": .string("doc"), "content": .array([.object(["type": .string("codeBlock"), "content": .array(text)])])])
    }
}

struct NoteTask: Codable, Sendable, Hashable {
    let id: String
    let noteId: String
    var title: String
    var done: Bool? = nil
    var agentId: String? = nil
    var repository: String? = nil
}

struct RunLocation: Codable, Sendable, Hashable {
    let chatId: String
    let sessionId: String
    let runId: String
    var topic: Bool? = nil
}

struct WorkItem: Codable, Sendable, Hashable, Identifiable {
    let id: String
    var title: String
    var body: String? = nil
    var project: String? = nil
    var priority: String? = nil
    var createdByAgentId: String? = nil
    var assigneeAgentId: String? = nil
    var origin: RunLocation? = nil
    var createdAt: String
    var done: Bool
}

struct ExternalTask: Codable, Sendable, Hashable, Identifiable {
    let id: String
    var sourceId: String? = nil
    let source: String
    let project: String
    var intakeMode: String? = nil
    var defaultAgentId: String? = nil
    let reference: String
    let kind: String
    let state: String
    var title: String
    var done: Bool
    var url: String? = nil
    var body: String? = nil
    var dueAt: Int64? = nil
    var dueDate: String? = nil
}

struct TaskExecution: Codable, Sendable, Hashable {
    var automationId: String? = nil
    var title: String? = nil
    var topic: Bool? = nil
    var record: String? = nil
    let taskId: String
    var noteId: String? = nil
    let chatId: String
    let agentId: String
    let sessionId: String
    let runId: String
    var status: String
    var activityAt: String? = nil
    var done: Bool
}

struct TaskQueueEntry: Codable, Sendable, Hashable {
    let id: String
    let agentId: String
    var position: Int? = nil
    var error: String? = nil
}

struct TaskWorkflow: Codable, Sendable, Hashable {
    var disposition: String? = nil
    let taskId: String
    var accepted: Bool
    var closed: Bool
    var snoozedUntil: Int64? = nil
    var queue: TaskQueueEntry? = nil
}

struct TaskViewFilters: Codable, Sendable, Hashable {
    var status, project, agent, note, source, kind, remote, due: [String]?
}

struct TaskView: Codable, Sendable, Hashable, Identifiable {
    let id: String
    var name: String
    var group: String
    var sort: String? = nil
    var filters: TaskViewFilters
    var quickFilter: String? = nil
    var revision: Int64
}

struct TaskDeadline: Codable, Sendable, Hashable {
    let taskId: String
    var dueAt: Int64? = nil
    var dueDate: String? = nil
    var remindOffsets: [Int]? = nil
    var snoozedUntil: Int64? = nil
}

struct TaskSource: Codable, Sendable, Hashable, Identifiable {
    let id: String
    let pluginId: String
    let contributionId: String
    var name: String
    var summary: String? = nil
    var intakeMode: String? = nil
    var defaultAgentId: String? = nil
    var autoQueue: Bool? = nil
    var safePlanOnly: Bool? = nil
    var enabled: Bool
    var pluginEnabled: Bool
    var syncPending: Bool
    var lastSyncedAt: Int64? = nil
    var error: String? = nil
}

struct TaskReminderSettings: Codable, Sendable, Hashable {
    var defaultRemindOffsets: [Int]
    var allDayReminderTime: String
}

struct AgentTaskQueueSettings: Codable, Sendable, Hashable {
    var taskConcurrency: Int? = nil
    var taskStartIntervalMinutes: Int? = nil
    var taskQueuePaused: Bool? = nil
}

struct NoteHandover: Codable, Sendable, Hashable {
    var agentId: String? = nil
    var chatId: String? = nil
    var oneClick: Bool? = nil
}

struct WorksSnapshot: Codable, Sendable, Equatable {
    var notes: [TaskNoteSummary]
    var noteTasks: [NoteTask]
    var workItems: [WorkItem]
    var externalTasks: [ExternalTask]
    var executions: [TaskExecution]
    var workflows: [TaskWorkflow]
    var views: [TaskView]
    var deadlines: [TaskDeadline]
    var sources: [TaskSource]
    var reminderSettings: TaskReminderSettings
    var agentQueues: [String: AgentTaskQueueSettings]? = nil
    var notesError: String? = nil
}

// MARK: - Automations

struct AutomationSchedule: Codable, Sendable, Hashable {
    var date: String? = nil
    var time: String? = nil
    var timezone: String? = nil
    var weekdays: [Int]? = nil
    var dayOfMonth: Int? = nil
    var intervalMinutes: Int? = nil
}

struct AutomationEventSource: Codable, Sendable, Hashable {
    var pluginId: String
    var contributionId: String
    var config: [String: String]? = nil
}

struct AutomationTrigger: Codable, Sendable, Hashable {
    var kind: String
    var schedule: AutomationSchedule? = nil
    var batchSize: Int? = nil
    var source: AutomationEventSource? = nil
}

struct AutomationDestination: Codable, Sendable, Hashable {
    var mode: String
    var chatId: String? = nil
    var agentId: String? = nil
    var workingCopyId: String? = nil
}

struct AutomationSelection: Codable, Sendable, Hashable {
    var provider, model, permission, effort, speed: String?
    var fast: Bool?
}

struct AutomationTarget: Codable, Sendable, Hashable, Identifiable {
    var id: String
    var agentId: String
    var chatId: String? = nil
    var workingCopyId: String? = nil
    var selection: AutomationSelection? = nil
    var prompt: String? = nil
    var enabled: Bool? = nil
}

/// The editable part of an automation, sent back unchanged where the app has no control.
struct AutomationInput: Codable, Sendable, Hashable {
    var name: String
    var prompt: String
    var trigger: AutomationTrigger
    var destination: AutomationDestination
    var selection: AutomationSelection? = nil
    var targets: [AutomationTarget]? = nil
    var notifyPolicy: String? = nil
    var deliveryMode: String? = nil
    var workItem: Bool? = nil
    var quiet: Bool? = nil
}

struct AutomationRunSummary: Codable, Sendable, Hashable {
    var runId: String? = nil
    var targetId: String? = nil
    var agentId: String? = nil
    var status: String
    var done: Bool? = nil
    var createdAt: String
}

struct Automation: Codable, Sendable, Hashable, Identifiable {
    let id: String
    var name: String
    var prompt: String
    var trigger: AutomationTrigger
    var destination: AutomationDestination
    var selection: AutomationSelection? = nil
    var targets: [AutomationTarget]? = nil
    var notifyPolicy: String? = nil
    var deliveryMode: String? = nil
    var workItem: Bool? = nil
    var quiet: Bool? = nil
    var enabled: Bool
    var nextAt: Int64? = nil
    var pendingEvents: Int
    var eventUrl: String? = nil
    var eventToken: String? = nil
    var error: String? = nil
    var sourceReady: Bool? = nil
    var sourceError: String? = nil
    var sourceDisabled: Bool? = nil
    var sourceSecrets: [String]? = nil
    var boundChatId: String? = nil
    var boundChats: [String: String]? = nil
    var recentRuns: [AutomationRunSummary]? = nil

    var input: AutomationInput {
        AutomationInput(name: name, prompt: prompt, trigger: trigger, destination: destination, selection: selection,
                        targets: targets, notifyPolicy: notifyPolicy, deliveryMode: deliveryMode, workItem: workItem, quiet: quiet)
    }
    var effectiveTargets: [AutomationTarget] {
        if let targets, !targets.isEmpty { return targets }
        guard let agentId = destination.agentId else { return [] }
        return [AutomationTarget(id: "primary", agentId: agentId, chatId: destination.chatId,
                                 workingCopyId: destination.workingCopyId, selection: selection, enabled: true)]
    }
    var agentIds: [String] {
        effectiveTargets.filter { $0.enabled != false }.map(\.agentId)
    }
}

struct AutomationPullRequest: Codable, Sendable, Hashable {
    let repository: String
    let number: String
    var label: String? = nil
}

struct AutomationChangeSummary: Codable, Sendable, Hashable {
    let files, additions, deletions: Int
}

struct AutomationRun: Codable, Sendable, Hashable, Identifiable {
    var canPause: Bool? = nil
    let id: String
    let automationId: String
    var targetId: String? = nil
    var agentId: String? = nil
    var name: String
    var trigger: String
    var createdAt: String
    var finishedAt: String? = nil
    var plannedAt: Int64? = nil
    var eventCount: Int? = nil
    var eventPayload: String? = nil
    var status: String
    var done: Bool? = nil
    var error: String? = nil
    var summary: String? = nil
    var pullRequests: [AutomationPullRequest]? = nil
    var reportItems: [String]? = nil
    var changeSummary: AutomationChangeSummary? = nil
    var scopePath: String? = nil
    var replyCount: Int? = nil
    var workItemIds: [String]? = nil
    var execution: TaskExecution? = nil
}

struct EventSourceField: Codable, Sendable, Hashable {
    let id: String
    let label: String
    let kind: String
    var required: Bool? = nil
    var `default`: String? = nil
    var placeholder: String? = nil
}

struct EventSourceContribution: Codable, Sendable, Hashable {
    let id: String
    let name: String
    let fields: [EventSourceField]
}

struct AutomationEventType: Codable, Sendable, Hashable {
    let pluginId: String
    let enabled: Bool
    let label: String
    let contribution: EventSourceContribution
}

struct AutomationSnapshot: Codable, Sendable, Equatable {
    var automations: [Automation]
    var runs: [AutomationRun]
    var eventTypes: [AutomationEventType]
}

// MARK: - Offline changes

/// A Works change for one device, sent directly or left in the Hub mailbox.
struct WorkChange: Codable, Sendable, Identifiable {
    let id: String
    let deviceId: String
    var method: String
    var path: String
    var body: JSONValue?
    var assets: [String] = []
    /// The note whose local draft this change saves.
    var noteId: String? = nil
    /// Local draft edit generation (WorksStore monotonic counter) when this change was queued.
    var sentGeneration: Int? = nil
    /// Exact WebView editor editGen counter that produced this change.
    var clientEditGen: Int? = nil
    /// WebView editor session token paired with `clientEditGen`.
    var clientSessionId: String? = nil
    /// Set once the change has been transmitted on the wire; its `(id, body)` then stays immutable for idempotent retry.
    var attempted = false
    /// Bounded retry count for stale-base 409 self-recovery.
    var versionRetries = 0
    /// Set once the Hub holds the change for an offline device.
    var mailboxed = false

    init(
        id: String,
        deviceId: String,
        method: String,
        path: String,
        body: JSONValue?,
        assets: [String] = [],
        noteId: String? = nil,
        sentGeneration: Int? = nil,
        clientEditGen: Int? = nil,
        clientSessionId: String? = nil,
        attempted: Bool = false,
        versionRetries: Int = 0,
        mailboxed: Bool = false
    ) {
        self.id = id
        self.deviceId = deviceId
        self.method = method
        self.path = path
        self.body = body
        self.assets = assets
        self.noteId = noteId
        self.sentGeneration = sentGeneration
        self.clientEditGen = clientEditGen
        self.clientSessionId = clientSessionId
        self.attempted = attempted
        self.versionRetries = versionRetries
        self.mailboxed = mailboxed
    }

    enum CodingKeys: String, CodingKey {
        case id, deviceId, method, path, body, assets, noteId, sentGeneration, clientEditGen, clientSessionId, attempted, versionRetries, mailboxed
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        deviceId = try c.decode(String.self, forKey: .deviceId)
        method = try c.decode(String.self, forKey: .method)
        path = try c.decode(String.self, forKey: .path)
        body = try c.decodeIfPresent(JSONValue.self, forKey: .body)
        assets = try c.decodeIfPresent([String].self, forKey: .assets) ?? []
        noteId = try c.decodeIfPresent(String.self, forKey: .noteId)
        sentGeneration = try c.decodeIfPresent(Int.self, forKey: .sentGeneration)
        clientEditGen = try c.decodeIfPresent(Int.self, forKey: .clientEditGen)
        clientSessionId = try c.decodeIfPresent(String.self, forKey: .clientSessionId)
        attempted = try c.decodeIfPresent(Bool.self, forKey: .attempted) ?? false
        versionRetries = try c.decodeIfPresent(Int.self, forKey: .versionRetries) ?? 0
        mailboxed = try c.decodeIfPresent(Bool.self, forKey: .mailboxed) ?? false
    }
}

struct MailboxResult: Codable, Sendable {
    let status: Int
    var body: JSONValue? = nil
    var copyId: String? = nil
}

struct MailboxItem: Codable, Sendable {
    let id: String
    let status: String
    var result: MailboxResult? = nil
}
