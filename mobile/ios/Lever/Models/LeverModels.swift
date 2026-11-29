import Foundation

// MARK: - Core Status & Account

struct CoreStatus: Codable, Sendable, Equatable {
    let paired: Bool
    let direct: Bool?
    let hostName: String?
    let hostPlatform: String?
    let origin: String?
    let hubId: String?
    let spaceId: String?
    let deviceId: String?
    let userId: String?
    let pushEnabled: Bool?
    var directPeerIds: [String]? = nil
}

struct RemoteIdentity: Codable, Sendable, Equatable {
    let id: String
    let publicKey: String?
}

struct SpaceInfo: Codable, Sendable, Equatable, Identifiable {
    let id: String
    let name: String
    let kind: String
}

struct AccountInfo: Codable, Sendable, Equatable {
    let hub: RemoteIdentity
    let userId: String
    let spaces: [SpaceInfo]
    let deviceId: String?
    let origin: String?
}

struct DeviceInfo: Codable, Sendable, Equatable, Identifiable {
    var node: PeerNodeInfo? = nil
    let id: String
    let spaceId: String
    let name: String
    let role: String
    let platform: String
    let online: Bool
    let desktopActive: Bool?
    let draining: Bool
    let revoked: Bool
    let lastSeen: Int64
    let version: Int64

    var isDesktopActive: Bool {
        online && desktopActive == true
    }

    /// Compares all UI/projection-relevant device fields while ignoring heartbeat timestamps
    /// (`lastSeen`, `version`) so periodic Hub pings do not trigger full feed/timeline rebuilds.
    func isProjectionEqual(to other: DeviceInfo) -> Bool {
        id == other.id
            && spaceId == other.spaceId
            && name == other.name
            && role == other.role
            && platform == other.platform
            && online == other.online
            && desktopActive == other.desktopActive
            && draining == other.draining
            && revoked == other.revoked
            && node == other.node
    }
}

// MARK: - Archive Wire Contract (mirrors internal/remoteproto/types.go)

struct AvatarSpec: Codable, Sendable, Equatable, Hashable {
    let kind: String // "preset" | "image" | "lucide" | "emoji" | "monogram"
    let value: String?
    let color: String?
}

struct ModelOption: Codable, Sendable, Equatable, Identifiable, Hashable {
    let id: String
    let name: String?
    let description: String?
    let resolvedModel: String?
    let efforts: [String]?
    let defaultEffort: String?
    let fast: Bool?
    let speeds: [String]?

    var availableSpeeds: [String] {
        let raw = (speeds?.isEmpty == false ? speeds! : (fast == true ? ["fast"] : []))
        var out: [String] = []
        if raw.contains("fast") || raw.contains("priority") { out.append("fast") }
        if raw.contains("ultrafast") { out.append("ultrafast") }
        return out
    }

    var displayName: String {
        if let name, !name.isEmpty { return name }
        return id
    }

    var compactDisplayName: String {
        compactModelDisplayName(displayName)
    }

    var subtitleText: String? {
        if let resolvedModel, !resolvedModel.isEmpty, resolvedModel.lowercased() != displayName.lowercased() {
            return resolvedModel
        }
        if let description, !description.isEmpty {
            return description
        }
        return nil
    }
}

struct ModelSelection: Codable, Sendable, Equatable, Hashable {
    var provider: String?
    var model: String?
    var effort: String?
    var fast: Bool?
    var speed: String?
    var permission: String?
}

struct ProfileSelectionSnapshot: Codable, Sendable, Equatable {
    var provider: String
    var model: String
    var effort: String
    var speed: String

    init(provider: String?, model: String?, effort: String?, speed: String?) {
        self.provider = (provider ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        self.model = (model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        self.effort = (effort ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        self.speed = Self.normalizeSpeed(speed)
    }

    static func normalizeSpeed(_ raw: String?) -> String {
        let s = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if s == "ultrafast" { return "ultrafast" }
        if s == "fast" || s == "priority" { return "fast" }
        return ""
    }
}

struct RememberedModelSelection: Codable, Sendable, Equatable {
    var provider: String
    var model: String
    var effort: String?
    var speed: String
    var baselineProfile: ProfileSelectionSnapshot?

    var asProfileSnapshot: ProfileSelectionSnapshot {
        ProfileSelectionSnapshot(provider: provider, model: model, effort: effort, speed: speed)
    }
}

struct RememberedSessionSelection: Codable, Sendable, Equatable {
    var provider: String
    var model: String
    var effort: String?
    var speed: String
    var baseRunSequence: Int64
}

struct PersistedDraftAttachment: Codable, Sendable, Equatable, Identifiable {
    let id: UUID
    let fileName: String
    let isImage: Bool
    let uploaded: AttachmentRef
}

/// Persistent per-chat / per-topic / per-new-chat composer draft matching Desktop `composerDraft.ts`.
struct ComposerDraft: Codable, Sendable, Equatable {
    var text: String = ""
    var composeNewTopic: Bool = true
    var workingCopyId: String? = nil
    var references: [MessageReference] = []
    var attachments: [PersistedDraftAttachment] = []
    var afterRunIds: [String]? = nil
    var comparisonAgents: [String]? = nil
    var comparisonSharedScope: Bool? = nil
    var updatedAt: TimeInterval = 0

    var hasInput: Bool {
        !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || !attachments.isEmpty
            || !references.isEmpty
    }

    func shouldPersist(isChatComposer: Bool) -> Bool {
        if hasInput { return true }
        if afterRunIds != nil || comparisonAgents != nil { return true }
        if isChatComposer && (!composeNewTopic || workingCopyId != nil) { return true }
        return false
    }

    func sameContent(as other: ComposerDraft) -> Bool {
        text == other.text
            && composeNewTopic == other.composeNewTopic
            && workingCopyId == other.workingCopyId
            && references == other.references
            && attachments == other.attachments
            && afterRunIds == other.afterRunIds
            && comparisonAgents == other.comparisonAgents
            && comparisonSharedScope == other.comparisonSharedScope
    }

    var previewText: String {
        let normalized = text
            .replacingOccurrences(of: "\\s+", with: " ", options: .regularExpression)
            .trimmingCharacters(in: .whitespacesAndNewlines)
        if !normalized.isEmpty {
            return normalized.count <= 120 ? normalized : String(normalized.prefix(120)) + "…"
        }
        if !attachments.isEmpty {
            if attachments.count == 1 {
                return "附件：\(attachments[0].fileName)"
            }
            return "\(attachments.count) 个附件"
        }
        if let firstRef = references.first {
            let prefix = firstRef.kind == "skill" ? "$" : "@"
            return "\(prefix)\(firstRef.name)"
        }
        return ""
    }
}

struct AttachmentRef: Codable, Sendable, Equatable, Identifiable, Hashable {
    let id: String
    let name: String
    let mediaType: String?
    let size: Int64?

    var isImage: Bool {
        (mediaType ?? "").hasPrefix("image/")
    }
}

struct AttachmentUploadRequest: Codable, Sendable, Equatable {
    let chatId: String?
    let agentId: String?
    let name: String
    let data: String
}

struct MessageReference: Codable, Sendable, Equatable, Hashable, Identifiable {
    let kind: String // "topic" | "chat" | "agent" | "skill"
    let name: String
    let refId: String?
    let path: String?
    let provider: String?
    let description: String?
    let argumentHint: String?
    let start: Int?
    let end: Int?

    enum CodingKeys: String, CodingKey {
        case kind, name, path, provider, description, argumentHint, start, end
        case refId = "id"
    }

    var id: String {
        "\(kind):\(refId ?? path ?? name)"
    }
}

struct SlashCommandOption: Codable, Sendable, Equatable, Hashable, Identifiable {
    let name: String
    let description: String?
    let argumentHint: String?

    var id: String { name }
}

struct ProviderCapabilities: Codable, Sendable, Equatable, Hashable {
    var steering: Bool?
    var images: Bool?
    var files: Bool?
    var mcp: Bool?
    var skills: Bool?
    var resume: Bool?
}

struct ProviderCatalog: Codable, Sendable, Equatable, Hashable, Identifiable {
    let id: String
    let name: String
    let type: String
    let pluginId: String?
    let models: [ModelOption]?
    let commands: [SlashCommandOption]?
    var capabilities: ProviderCapabilities? = nil
}

struct ComposerMeta: Codable, Sendable, Equatable {
    let providers: [ProviderCatalog]
    let starredModels: [String: [String]]
    let skills: [MessageReference]
}

struct DirectoryGroup: Codable, Sendable, Equatable, Identifiable {
    let id: String
    let name: String
    let state: String?
}

struct WorkspaceRoot: Codable, Sendable, Equatable, Hashable, Identifiable {
    let id: String
    let path: String

    var displayName: String {
        let trimmed = path.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        if let last = trimmed.split(separator: "/").last, !last.isEmpty {
            return String(last)
        }
        return path.isEmpty ? id : path
    }
}

struct CitationSource: Codable, Sendable, Equatable, Hashable {
    let title: String?
    let url: String
}

struct Citation: Codable, Sendable, Equatable, Hashable {
    let offset: Int
    let sources: [CitationSource]
}

struct RunItemMessage: Codable, Sendable, Equatable {
    let id: String
    let input: String
    let attachments: [AttachmentRef]?
    let references: [MessageReference]?
    let createdAt: String?
}

struct RunItem: Codable, Sendable, Equatable, Identifiable {
    let id: String
    let kind: String
    let title: String?
    let text: String?
    let truncated: Bool?
    var status: String? = nil
    var message: RunItemMessage? = nil
    var citations: [Citation]? = nil

    var displayText: String {
        let raw = (text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !raw.isEmpty { return text ?? "" }
        return message?.input ?? ""
    }

    var displayAttachments: [AttachmentRef] {
        message?.attachments ?? []
    }
}

struct RunDependency: Codable, Sendable, Equatable, Hashable, Identifiable {
    let runId: String
    let sessionId: String
    let chatId: String
    let agentId: String
    let topic: Bool?
    let title: String
    let status: String
    let blocked: Bool?

    var id: String { runId }
}

struct ComparisonOrigin: Codable, Sendable, Equatable, Hashable {
    let id: String
    let chatId: String
    let modelName: String?
}

struct ComparisonRecord: Codable, Sendable, Equatable, Identifiable {
    let id: String
    let chatId: String
    let sequence: Int64
    let sessionIds: [String]
    let message: RunItemMessage
}

struct ComparisonSelectionPayload: Encodable, Sendable, Equatable {
    var provider: String
    var model: String
    var effort: String
    var fast: Bool
    var speed: String?
    var permission: String?
    var modelName: String?
}

struct ComparisonCreateBody: Encodable, Sendable {
    var commandId: String
    var chatId: String
    var agentId: String?
    var agentIds: [String]
    var sharedScope: Bool?
    var selections: [String: ComparisonSelectionPayload]?
    var text: String
    var attachmentIds: [String]?
    var references: [MessageReference]?
}

struct ComparisonResultItem: Equatable, Identifiable {
    let session: ArchiveRecord
    let run: ArchiveRecord
    let requests: [ArchiveRecord]

    var id: String { session.id }
}

struct WaitableRunCandidate: Equatable, Identifiable {
    let run: ArchiveRecord
    let title: String
    let agent: ArchiveRecord?
    let chatTitle: String?
    let directoryLabel: String
    let sameScope: Bool

    var id: String { run.id }
}

struct FileStat: Codable, Sendable, Equatable, Hashable {
    let name: String
    let additions: Int
    let deletions: Int
}

struct DiffSummary: Codable, Sendable, Equatable, Hashable {
    let files: Int?
    let additions: Int?
    let deletions: Int?
}

struct RequestOption: Codable, Sendable, Equatable, Identifiable {
    let id: String
    let name: String
    let description: String?
    let preview: String?
    let recommended: Bool?
    let allow: Bool?

    init(
        id: String,
        name: String,
        description: String? = nil,
        preview: String? = nil,
        recommended: Bool? = nil,
        allow: Bool? = nil
    ) {
        self.id = id
        self.name = name
        self.description = description
        self.preview = preview
        self.recommended = recommended
        self.allow = allow
    }
}

extension RequestOption {
    private enum WireKey: String, CodingKey { case id, name, label, description, preview, recommended, allow }
    init(from decoder: Decoder) throws {
        let fields = try decoder.container(keyedBy: WireKey.self)
        id = try fields.decode(String.self, forKey: .id)
        name = try fields.decodeIfPresent(String.self, forKey: .name) ?? fields.decode(String.self, forKey: .label)
        description = try fields.decodeIfPresent(String.self, forKey: .description)
        preview = try fields.decodeIfPresent(String.self, forKey: .preview)
        recommended = try fields.decodeIfPresent(Bool.self, forKey: .recommended)
        allow = try fields.decodeIfPresent(Bool.self, forKey: .allow)
    }
}

struct RequestQuestion: Codable, Sendable, Equatable, Identifiable {
    let id: String
    let header: String?
    let text: String
    let multiple: Bool?
    let allowCustom: Bool?
    let required: Bool?
    let initialAnswer: String?
    let placeholder: String?
    let inputType: String?
    let secret: Bool?
    let options: [RequestOption]?

    var isRequired: Bool { required ?? true }
    var allowsCustom: Bool { allowCustom ?? true }
}

struct RequestAnswer: Codable, Sendable, Equatable {
    let allow: Bool
    let optionId: String?
    let answers: [String: [String]]?
}

struct ArchiveRecord: Codable, Sendable, Equatable, Identifiable {
    let kind: String
    let id: String
    var privateFlag: Bool?
    var agentId: String?
    var chatId: String?
    var sessionId: String?
    var runId: String?
    var taskId: String?
    var dispatchId: String?
    var title: String?
    var status: String?
    var type: String?
    var model: String?
    var effort: String?
    var fast: Bool?
    var speed: String?
    var provider: String?
    var models: [ModelOption]?
    var avatar: String?
    var avatarSpec: AvatarSpec?
    var description: String?
    var permission: String?
    var workspaceRoots: [WorkspaceRoot]?
    var primaryRootId: String?
    var groups: [DirectoryGroup]?
    var attachments: [AttachmentRef]?
    var text: String?
    var items: [RunItem]?
    var stepCount: Int?
    var files: [FileStat]?
    var diff: DiffSummary?
    var error: String?
    var truncated: Bool?
    var superseded: Bool?
    var canSteer: Bool?
    var steerPending: Bool?
    var canPause: Bool?
    var pauseRequested: Bool?
    var allowApprovals: Bool?
    var permissionMutable: Bool?
    var operation: String?
    var delivery: String?
    var steerRunId: String?
    var afterRunIds: [String]?
    var waitingOn: [RunDependency]?
    var scopePaths: [String]?
    var references: [MessageReference]?
    var comparisonId: String?
    var comparison: ComparisonOrigin?
    var quiet: Bool?
    var queuePaused: Bool?
    var workingCopyId: String?
    var workingCopyName: String?
    var answeredByUserId: String?
    var unreadSequence: Int64?
    var readSequence: Int64?
    var clearedSequence: Int64?
    var preview: String?
    var messageAt: String?
    var finishedAt: String?
    var activeStatus: String?
    var pendingCount: Int?
    var replyCount: Int?
    var sourceRunId: String?
    var sequence: Int64?
    var createdAt: String?
    var updatedAt: String?
    var questions: [RequestQuestion]?
    var options: [RequestOption]?
    var answer: RequestAnswer?
    var allowOnce: RequestAnswer?
    var expiresAt: String?
    var autoAnswered: Bool?

    enum CodingKeys: String, CodingKey {
        case kind, id, agentId, chatId, sessionId, runId, taskId, dispatchId
        case title, status, type, model, effort, fast, speed, provider, models, avatar, avatarSpec, description, permission
        case workspaceRoots, primaryRootId
        case groups, attachments, text, items, stepCount, files, diff, error, truncated, superseded, canSteer, steerPending, canPause, pauseRequested
        case allowApprovals, permissionMutable, operation, delivery, steerRunId, afterRunIds, waitingOn, scopePaths, references, comparisonId, comparison, quiet
        case queuePaused, workingCopyId, workingCopyName, answeredByUserId
        case unreadSequence, readSequence, clearedSequence, preview, messageAt, finishedAt, activeStatus
        case pendingCount, replyCount, sourceRunId, sequence, createdAt, updatedAt
        case questions, options, answer, allowOnce, expiresAt, autoAnswered
        case privateFlag = "private"
    }

    var isPrivate: Bool { privateFlag == true }

    /// Latest activity timestamp for a session record (`max(messageAt, finishedAt)`, falling back to `createdAt`)
    /// so completing a run or work task immediately advances sorting and displayed time.
    var latestSessionActivity: (raw: String?, timestamp: TimeInterval) {
        let msgRaw = (messageAt?.isEmpty == false) ? messageAt : nil
        let finRaw = (finishedAt?.isEmpty == false) ? finishedAt : nil
        let msgTs = LeverDate.timestamp(msgRaw)
        let finTs = LeverDate.timestamp(finRaw)
        if finTs > 0 && finTs >= msgTs {
            return (finRaw, finTs)
        }
        if msgTs > 0 {
            return (msgRaw, msgTs)
        }
        let createdRaw = (createdAt?.isEmpty == false) ? createdAt : nil
        return (createdRaw, LeverDate.timestamp(createdRaw))
    }

    var resolvedSpeed: String {
        let raw = (speed ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if raw == "ultrafast" { return "ultrafast" }
        if raw == "fast" { return "fast" }
        if raw == "standard" || raw == "default" { return "" }
        return fast == true ? "fast" : ""
    }

    /// Simplified aggregate file diff (+additions / -deletions), preferring backend `diff`
    /// and seamlessly falling back to aggregating legacy per-file `files`.
    var resolvedDiff: (files: Int, additions: Int, deletions: Int)? {
        if let d = diff {
            let f = d.files ?? 0
            let a = d.additions ?? 0
            let del = d.deletions ?? 0
            if f > 0 || a > 0 || del > 0 {
                return (f, a, del)
            }
        }
        if let list = files, !list.isEmpty {
            var a = 0
            var del = 0
            for item in list {
                a += item.additions
                del += item.deletions
            }
            if a > 0 || del > 0 || !list.isEmpty {
                return (list.count, a, del)
            }
        }
        return nil
    }
}

struct ArchiveChange: Codable, Sendable, Equatable {
    let record: ArchiveRecord
    let deleted: Bool

    enum CodingKeys: String, CodingKey {
        case deleted
    }

    init(record: ArchiveRecord, deleted: Bool = false) {
        self.record = record
        self.deleted = deleted
    }

    init(from decoder: Decoder) throws {
        self.record = try ArchiveRecord(from: decoder)
        let container = try decoder.container(keyedBy: CodingKeys.self)
        self.deleted = try container.decodeIfPresent(Bool.self, forKey: .deleted) ?? false
    }

    func encode(to encoder: Encoder) throws {
        try record.encode(to: encoder)
        if deleted {
            var container = encoder.container(keyedBy: CodingKeys.self)
            try container.encode(true, forKey: .deleted)
        }
    }
}

struct ArchiveCursor: Codable, Sendable, Equatable {
    let epoch: String
    let version: Int64
    let stream: String
}

struct ArchivePage: Codable, Sendable, Equatable {
    let cursor: ArchiveCursor
    let full: Bool
    let changes: [ArchiveChange]
}

struct AvatarImageResponse: Codable, Sendable, Equatable {
    let mediaType: String
    let data: String
}

// MARK: - Commands, Receipts, Read/Clear Sync, Push & Tasks

struct CommandIntent: Codable, Sendable, Equatable {
    var privateFlag: Bool?
    var id: String
    var kind: String
    var deviceId: String
    var agentId: String?
    var workingCopyId: String?
    var chatId: String?
    var sessionId: String?
    var runId: String?
    var requestId: String?
    var operation: String?
    var delivery: String?
    var steerRunId: String? = nil
    var afterRunIds: [String]? = nil
    var editRunId: String? = nil
    var referenceSource: Bool? = nil
    var allowApprovals: Bool? = nil
    var text: String?
    var selection: ModelSelection?
    var attachmentIds: [String]?
    var references: [MessageReference]?
    var answer: RequestAnswer?

    enum CodingKeys: String, CodingKey {
        case id, kind, deviceId, agentId, workingCopyId, chatId, sessionId
        case runId, requestId, operation, delivery, steerRunId, afterRunIds, editRunId, referenceSource, allowApprovals
        case text, selection, attachmentIds, references, answer
        case privateFlag = "private"
    }
}

struct CommandReceipt: Codable, Sendable, Equatable {
    let id: String
    let status: String
    let chatId: String?
    let sessionId: String?
    let runId: String?
    let detail: String?
}

struct InboxItem: Codable, Sendable, Equatable {
    let intent: CommandIntent
    let receipt: CommandReceipt
}

struct ReadMark: Codable, Sendable, Equatable {
    let sessionId: String
    let sequence: Int64
}

struct ReadSyncRequest: Codable, Sendable, Equatable {
    let deviceId: String
    let items: [ReadMark]
}

struct ClearMark: Codable, Sendable, Equatable {
    let sessionId: String
    let sequence: Int64
}

struct ClearSyncRequest: Codable, Sendable, Equatable {
    let deviceId: String
    let items: [ClearMark]
}

enum LiveActivityMode: String, Codable, CaseIterable, Identifiable, Sendable {
    case always
    case attention
    case off

    var id: String { rawValue }

    var label: String {
        switch self {
        case .always: "运行时常驻"
        case .attention: "仅待处理"
        case .off: "关闭"
        }
    }

    var descriptionText: String {
        switch self {
        case .always: "有任务运行时在灵动岛持续显示数量，出现待审批立即高亮，结束后短暂停留自动收起"
        case .attention: "平时不占灵动岛，仅在需要审批、回答或执行异常时亮起提醒"
        case .off: "关闭灵动岛与锁屏实时状态卡片"
        }
    }
}

struct PushSettings: Codable, Sendable, Equatable {
    let available: Bool
    let enabled: Bool
    let silenceWhenDesktopActive: Bool?
    let notifyRequests: Bool?
    let notifyResults: Bool?
    let notifyFailures: Bool?
    let liveActivityMode: String?
    let liveActivitySilence: Bool?

    init(
        available: Bool,
        enabled: Bool,
        silenceWhenDesktopActive: Bool? = true,
        notifyRequests: Bool? = true,
        notifyResults: Bool? = true,
        notifyFailures: Bool? = true,
        liveActivityMode: String? = LiveActivityMode.always.rawValue,
        liveActivitySilence: Bool? = false
    ) {
        self.available = available
        self.enabled = enabled
        self.silenceWhenDesktopActive = silenceWhenDesktopActive
        self.notifyRequests = notifyRequests
        self.notifyResults = notifyResults
        self.notifyFailures = notifyFailures
        self.liveActivityMode = liveActivityMode
        self.liveActivitySilence = liveActivitySilence
    }
}

struct PushPreferencesRequest: Codable, Sendable, Equatable {
    var silenceWhenDesktopActive: Bool? = nil
    var notifyRequests: Bool? = nil
    var notifyResults: Bool? = nil
    var notifyFailures: Bool? = nil
    var liveActivityMode: String? = nil
    var liveActivitySilence: Bool? = nil
}

struct PushNotice: Codable, Sendable, Equatable {
    let hubId: String
    let spaceId: String
    let deviceId: String
    let chatId: String?
    let sessionId: String?
    let runId: String?
    let requestId: String?
    let kind: String
    let deviceName: String?
    let agentId: String?
    let agentName: String?
    let sessionTitle: String?
    let summary: String?
}

struct SharedTask: Codable, Sendable, Equatable, Identifiable {
    let id: String
    let title: String
    let body: String
    let project: String?
    let deviceId: String?
    let version: Int64
    let status: String
    let dispatchId: String?
}

// MARK: - UI Navigation & Derived View Models

enum AppThemePreference: String, CaseIterable, Identifiable {
    case system = "system"
    case light = "light"
    case dark = "dark"

    var id: String { rawValue }

    var label: String {
        switch self {
        case .system: return "跟随系统"
        case .light: return "浅色"
        case .dark: return "深色"
        }
    }
}

enum AgentSortPreference: String, CaseIterable, Identifiable {
    case recent = "recent"
    case name = "name"
    case manual = "manual"

    var id: String { rawValue }

    var label: String {
        switch self {
        case .recent: return "最近活跃"
        case .name: return "按名称"
        case .manual: return "手动排序"
        }
    }

    var descriptionText: String {
        switch self {
        case .recent:
            return "按最新消息、回复及工作任务完成时间自动排序；置顶对话保持在顶部。"
        case .name:
            return "按 Agent 名称顺序排列；置顶对话保持在顶部。"
        case .manual:
            return "按你设定的顺序固定排列，不会因新消息或工作任务完成而变化。"
        }
    }
}

enum AgentFeedSorting {
    static func sortFeedRows(
        _ rows: [AgentFeedRow],
        preference: AgentSortPreference,
        prioritizePendingApprovals: Bool,
        pinnedIds: Set<String>,
        manualOrder: [String]
    ) -> [AgentFeedRow] {
        switch preference {
        case .manual:
            var positions: [String: Int] = Dictionary(minimumCapacity: manualOrder.count)
            for (index, id) in manualOrder.enumerated() where positions[id] == nil {
                positions[id] = index
            }
            let fallbackPos = manualOrder.count
            return rows.sorted { lhs, rhs in
                let lp = positions[lhs.id] ?? fallbackPos
                let rp = positions[rhs.id] ?? fallbackPos
                if lp != rp { return lp < rp }
                if lhs.createdTimestamp != rhs.createdTimestamp {
                    return lhs.createdTimestamp < rhs.createdTimestamp
                }
                let nameOrder = lhs.name.localizedStandardCompare(rhs.name)
                if nameOrder != .orderedSame {
                    return nameOrder == .orderedAscending
                }
                return lhs.id < rhs.id
            }

        case .name:
            return rows.sorted { lhs, rhs in
                let lPin = pinnedIds.contains(lhs.id)
                let rPin = pinnedIds.contains(rhs.id)
                if lPin != rPin { return lPin }
                if prioritizePendingApprovals && lhs.pendingApprovalCount != rhs.pendingApprovalCount {
                    return lhs.pendingApprovalCount > rhs.pendingApprovalCount
                }
                let nameOrder = lhs.name.localizedStandardCompare(rhs.name)
                if nameOrder != .orderedSame {
                    return nameOrder == .orderedAscending
                }
                let deviceOrder = lhs.device.name.localizedStandardCompare(rhs.device.name)
                if deviceOrder != .orderedSame {
                    return deviceOrder == .orderedAscending
                }
                return lhs.id < rhs.id
            }

        case .recent:
            return rows.sorted { lhs, rhs in
                let lPin = pinnedIds.contains(lhs.id)
                let rPin = pinnedIds.contains(rhs.id)
                if lPin != rPin { return lPin }
                if prioritizePendingApprovals && lhs.pendingApprovalCount != rhs.pendingApprovalCount {
                    return lhs.pendingApprovalCount > rhs.pendingApprovalCount
                }
                if lhs.sortTimestamp != rhs.sortTimestamp {
                    return lhs.sortTimestamp > rhs.sortTimestamp
                }
                if lhs.unreadSessionCount != rhs.unreadSessionCount {
                    return lhs.unreadSessionCount > rhs.unreadSessionCount
                }
                if lhs.device.online != rhs.device.online {
                    return lhs.device.online
                }
                let nameOrder = lhs.name.localizedStandardCompare(rhs.name)
                if nameOrder != .orderedSame {
                    return nameOrder == .orderedAscending
                }
                return lhs.id < rhs.id
            }
        }
    }

    /// Replaces the slots occupied by `visibleIds` inside `base` with `reorderedVisible`,
    /// preserving the exact positions of any IDs belonging to other devices not currently shown.
    static func applySubsequenceOrder(base: [String], visibleIds: [String], reorderedVisible: [String]) -> [String] {
        var result = base
        let visibleSet = Set(visibleIds)
        var iter = reorderedVisible.makeIterator()
        for idx in result.indices where visibleSet.contains(result[idx]) {
            if let next = iter.next() {
                result[idx] = next
            }
        }
        while let remaining = iter.next() {
            if !result.contains(remaining) {
                result.append(remaining)
            }
        }
        return result
    }
}

struct ActiveTopicCue: Equatable, Identifiable {
    let id: String
    let chatId: String
    let isPrivate: Bool
    let title: String
    let status: String // "approval" | "running" | "unread" | "idle"
    let pendingCount: Int
    let isUnread: Bool
    let unreadSequence: Int64
    let canClear: Bool
    let replyCount: Int
    let preview: String
    let updatedText: String
    var draftPreview: String? = nil
    var draftKey: String? = nil

    var hasDraft: Bool { draftKey != nil }
}

struct AgentFeedRow: Identifiable, Equatable {
    let id: String // "\(device.id):\(agentId)"
    let device: DeviceInfo
    let agentId: String
    let name: String
    let avatar: String?
    let avatarSpec: AvatarSpec?
    let model: String?
    let provider: String?
    let models: [ModelOption]
    let latestChat: ArchiveRecord?
    let chatCount: Int
    let unreadSessionCount: Int
    let pendingApprovalCount: Int
    let isRunning: Bool
    let sortTimestamp: TimeInterval
    var createdTimestamp: TimeInterval = 0
    let timeText: String
    let preview: String
    var cleanPreview: String = ""
    let isPrivate: Bool
    let activeTopics: [ActiveTopicCue]
    let unreadSessionMarks: [ReadMark]
    let clearableMarks: [ClearMark]
    let clearableReadMarks: [ReadMark]
    let clearableCount: Int
    var chatDraftPreview: String? = nil
    var chatDraftKey: String? = nil
    var topicDraftPreview: String? = nil
    var draftCount: Int = 0

    static func == (lhs: AgentFeedRow, rhs: AgentFeedRow) -> Bool {
        lhs.id == rhs.id
            && lhs.device.isProjectionEqual(to: rhs.device)
            && lhs.agentId == rhs.agentId
            && lhs.name == rhs.name
            && lhs.avatar == rhs.avatar
            && lhs.avatarSpec == rhs.avatarSpec
            && lhs.model == rhs.model
            && lhs.provider == rhs.provider
            && lhs.models == rhs.models
            && lhs.latestChat == rhs.latestChat
            && lhs.chatCount == rhs.chatCount
            && lhs.unreadSessionCount == rhs.unreadSessionCount
            && lhs.pendingApprovalCount == rhs.pendingApprovalCount
            && lhs.isRunning == rhs.isRunning
            && lhs.sortTimestamp == rhs.sortTimestamp
            && lhs.createdTimestamp == rhs.createdTimestamp
            && lhs.timeText == rhs.timeText
            && lhs.preview == rhs.preview
            && lhs.isPrivate == rhs.isPrivate
            && lhs.activeTopics == rhs.activeTopics
            && lhs.unreadSessionMarks == rhs.unreadSessionMarks
            && lhs.clearableMarks == rhs.clearableMarks
            && lhs.clearableReadMarks == rhs.clearableReadMarks
            && lhs.clearableCount == rhs.clearableCount
            && lhs.chatDraftPreview == rhs.chatDraftPreview
            && lhs.chatDraftKey == rhs.chatDraftKey
            && lhs.topicDraftPreview == rhs.topicDraftPreview
            && lhs.draftCount == rhs.draftCount
    }
}

struct AgentDrawerTopicItem: Identifiable, Equatable {
    let id: String // sessionId
    let chatId: String
    let chatTitle: String
    let isPrivate: Bool
    let title: String
    let preview: String
    let status: String // "approval" | "running" | "unread" | "idle"
    let isUnread: Bool
    let isCleared: Bool
    let canClear: Bool
    let unreadSequence: Int64
    let replyCount: Int
    let sortTimestamp: TimeInterval
    let timeText: String
    var draftPreview: String? = nil
    var draftKey: String? = nil

    var hasDraft: Bool { draftKey != nil }
}

struct AgentDrawerChatItem: Identifiable, Equatable {
    let id: String // chatId
    let isPrivate: Bool
    let title: String
    let preview: String
    let topicCount: Int
    let activeTopicCount: Int
    let hasMainUnread: Bool
    let mainIsRunning: Bool
    let mainPendingCount: Int
    let isHistory: Bool
    let clearMarks: [ClearMark]
    let clearReadMarks: [ReadMark]
    let sortTimestamp: TimeInterval
    let timeText: String
    var draftPreview: String? = nil
    var draftKey: String? = nil

    var hasDraft: Bool { draftKey != nil }
}

struct AgentDrawerData: Equatable {
    let activeTopics: [AgentDrawerTopicItem]
    let activeChats: [AgentDrawerChatItem]
    let clearedTopics: [AgentDrawerTopicItem]
    let historyChats: [AgentDrawerChatItem]
    let clearableMarks: [ClearMark]
    let clearableReadMarks: [ReadMark]
    let hasActiveSessions: Bool
    var newChatDraftPreview: String? = nil
    var newChatDraftKey: String? = nil

    var clearableCount: Int {
        clearableMarks.count
    }

    var clearedTotalCount: Int {
        clearedTopics.count + historyChats.count
    }
}

struct GlobalSearchHit: Identifiable, Equatable {
    enum Kind: String {
        case agent = "Agent"
        case chat = "对话"
        case message = "消息"
        case topic = "话题"
    }
    let id: String
    let kind: Kind
    let deviceId: String
    var deviceName: String = ""
    let agentId: String
    let agentName: String
    let avatar: String?
    let avatarSpec: AvatarSpec?
    let chatId: String?
    let topicId: String?
    let isPrivate: Bool
    let title: String
    let subtitle: String
    let timeText: String
}

struct RecentConversationItem: Identifiable, Equatable {
    enum Kind: String, Equatable {
        case topic = "话题"
        case chat = "对话"
    }

    let id: String // "\(deviceId):topic:\(topicId)" or "\(deviceId):chat:\(chatId)"
    let kind: Kind
    let deviceId: String
    let deviceName: String
    let agentId: String
    let agentName: String
    let avatar: String?
    let avatarSpec: AvatarSpec?
    let chatId: String
    let chatTitle: String
    let topicId: String?
    let isPrivate: Bool
    let title: String
    let preview: String
    let secondarySummary: String
    let status: String // "approval" | "running" | "unread" | "idle"
    let isUnread: Bool
    let isCleared: Bool
    let hasDraft: Bool
    let draftPreview: String?
    let topicCount: Int
    let sortTimestamp: TimeInterval
    let timeText: String
}

struct ChatRoute: Hashable, Identifiable {
    let deviceId: String
    let agentId: String
    let chatId: String?
    let isPrivate: Bool
    let initialTopicId: String?

    var id: String { "\(deviceId):\(agentId):\(chatId ?? "new"):\(isPrivate)" }
}

struct TopicRoute: Hashable, Identifiable {
    let deviceId: String
    let agentId: String
    let chatId: String
    let isPrivate: Bool
    let topicId: String

    var id: String { "\(deviceId):\(chatId):\(topicId)" }
}

enum TimelineEntry: Identifiable, Equatable {
    case mainRun(ArchiveRecord, requests: [ArchiveRecord])
    case topicCard(TopicSummary)
    case comparisonCard(ComparisonRecord)

    var id: String {
        switch self {
        case .mainRun(let run, _): return "run:\(run.id)"
        case .topicCard(let topic): return "topic:\(topic.id)"
        case .comparisonCard(let comparison): return "comparison:\(comparison.id)"
        }
    }

    var sortDate: TimeInterval {
        switch self {
        case .mainRun(let run, _): return LeverDate.timestamp(run.createdAt)
        case .topicCard(let topic): return topic.anchorTimestamp
        case .comparisonCard(let comparison): return LeverDate.timestamp(comparison.message.createdAt)
        }
    }

    var sortSequence: Int64? {
        switch self {
        case .mainRun(let run, _): return run.sequence
        case .topicCard(let topic): return topic.oldestRunSequence
        case .comparisonCard(let comparison): return comparison.sequence
        }
    }
}

struct TopicPreviewLine: Identifiable, Equatable {
    let id: String
    let isUser: Bool
    let text: String
}

struct TopicSummary: Identifiable, Equatable {
    let id: String
    let chatId: String
    let title: String
    let rootPrompt: String
    let latestReplyText: String
    let latestReplyIsUser: Bool
    let previewLines: [TopicPreviewLine]
    let pendingRequest: ArchiveRecord?
    let status: String // "sending" | "approval" | "running" | "failed" | "done"
    let model: String?
    let effort: String?
    let fast: Bool
    let speed: String
    let provider: String?
    let replyCount: Int
    let unreadSequence: Int64
    let isUnread: Bool
    let isCleared: Bool
    let canClear: Bool
    let anchorTimestamp: TimeInterval
    let updatedTimestamp: TimeInterval
    let runs: [ArchiveRecord]
    let requestsByRun: [String: [ArchiveRecord]]
    let oldestRunSequence: Int64?
    var queuedRuns: [ArchiveRecord] = []
    var queuePaused: Bool = false
    var activeRun: ArchiveRecord? = nil
    var resumableRun: ArchiveRecord? = nil
    var comparison: ComparisonOrigin? = nil
    var draftPreview: String? = nil
    var draftKey: String? = nil

    var hasDraft: Bool { draftKey != nil }
}

struct TimelineSnapshot: Equatable {
    let entries: [TimelineEntry]
    let topics: [TopicSummary]
    let mainSession: ArchiveRecord?
    let mainHasQueuedRuns: Bool
    var mainQueuedRuns: [ArchiveRecord] = []
    var mainActiveRun: ArchiveRecord? = nil
    var mainResumableRun: ArchiveRecord? = nil
    var comparisons: [ComparisonRecord] = []
    let mainProvider: String?
    let mainModel: String?
    let mainEffort: String?
    let mainFast: Bool
    let mainSpeed: String
    let oldestMainSequence: Int64?

    static let empty = TimelineSnapshot(
        entries: [],
        topics: [],
        mainSession: nil,
        mainHasQueuedRuns: false,
        mainQueuedRuns: [],
        mainActiveRun: nil,
        mainResumableRun: nil,
        comparisons: [],
        mainProvider: nil,
        mainModel: nil,
        mainEffort: nil,
        mainFast: false,
        mainSpeed: "",
        oldestMainSequence: nil
    )
}

func formatByteSize(_ bytes: Int64?) -> String {
    guard let bytes, bytes > 0 else { return "" }
    if bytes < 1024 { return "\(bytes) B" }
    let kb = Double(bytes) / 1024.0
    if kb < 1024 { return String(format: "%.0f KB", kb) }
    return String(format: "%.1f MB", kb / 1024.0)
}

// MARK: - Formatting Helpers (Cached to Eliminate ISO8601DateFormatter Overhead)

enum LeverDate {
    private static let lock = NSLock()
    private static let tsCache = NSCache<NSString, NSNumber>()
    private static let compactCache = NSCache<NSString, NSString>()

    private static let isoFrac: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()
    private static let isoPlain: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        return f
    }()
    private static let timeOnly: DateFormatter = {
        let f = DateFormatter()
        f.dateFormat = "HH:mm"
        return f
    }()
    private static let monthDay: DateFormatter = {
        let f = DateFormatter()
        f.dateFormat = "M/d"
        return f
    }()

    static func isoString(from date: Date = Date()) -> String {
        lock.lock()
        defer { lock.unlock() }
        return isoFrac.string(from: date)
    }

    static func parse(_ raw: String?) -> Date? {
        guard let raw, !raw.isEmpty else { return nil }
        let ts = timestamp(raw)
        return ts > 0 ? Date(timeIntervalSince1970: ts) : nil
    }

    static func timestamp(_ raw: String?) -> TimeInterval {
        guard let raw, !raw.isEmpty else { return 0 }
        let key = raw as NSString
        if let hit = tsCache.object(forKey: key) {
            return hit.doubleValue
        }
        lock.lock()
        let parsed = isoFrac.date(from: raw) ?? isoPlain.date(from: raw)
        lock.unlock()
        let value = parsed?.timeIntervalSince1970 ?? 0
        tsCache.setObject(NSNumber(value: value), forKey: key)
        return value
    }

    static func compact(_ raw: String?) -> String {
        guard let raw, !raw.isEmpty else { return "" }
        let key = raw as NSString
        if let hit = compactCache.object(forKey: key) {
            return hit as String
        }
        guard let date = parse(raw) else { return "" }
        let cal = Calendar.current
        let result: String
        lock.lock()
        if cal.isDateInToday(date) {
            result = timeOnly.string(from: date)
        } else if cal.isDateInYesterday(date) {
            result = "昨天"
        } else {
            result = monthDay.string(from: date)
        }
        lock.unlock()
        compactCache.setObject(result as NSString, forKey: key)
        return result
    }
}

func formatEffortLabel(_ raw: String) -> String {
    switch raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
    case "default": return "Default"
    case "none": return "None"
    case "off": return "Off"
    case "minimal": return "Minimal"
    case "low": return "Low"
    case "medium", "med": return "Medium"
    case "high": return "High"
    case "xhigh", "extra_high", "extra-high", "extra high": return "XHigh"
    case "max": return "Max"
    case "ultra": return "Ultra"
    default: return raw.capitalized
    }
}

/// Formats model names compactly by removing redundant vendor/family prefixes
/// (e.g. `gpt-`, `GPT-`, `Claude `, `Gemini `, `DeepSeek `) and humanizing
/// hyphenated slugs (`gpt-6.2-sol` -> `6.2 Sol`, `Gemini 4 Neon` -> `4 Neon`,
/// `Claude Opus 5.5` -> `Opus 5.5`).
func compactModelDisplayName(_ raw: String) -> String {
    let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty else { return trimmed }

    var working = trimmed

    // 1. Strip optional known vendor namespace (e.g. "openai/gpt-6.2-sol").
    if let slash = working.lastIndex(of: "/") {
        let vendor = working[..<slash].lowercased()
        let tail = String(working[working.index(after: slash)...]).trimmingCharacters(in: .whitespacesAndNewlines)
        let knownVendors: Set<String> = [
            "openai", "anthropic", "google", "deepseek", "xai", "x-ai",
            "meta", "meta-llama", "mistral", "mistralai", "qwen", "zhipu", "moonshot", "moonshotai",
        ]
        if !tail.isEmpty && knownVendors.contains(vendor) {
            working = tail
        }
    }

    // 2. Strip redundant family prefix when followed by separator and non-empty remainder.
    let familyPrefixes = ["chatgpt", "deepseek", "claude", "gemini", "gpt"]
    let lower = working.lowercased()
    var strippedPrefix = false
    for prefix in familyPrefixes {
        if lower.hasPrefix(prefix), working.count > prefix.count {
            let afterPrefix = working.index(working.startIndex, offsetBy: prefix.count)
            let sep = working[afterPrefix]
            if sep == "-" || sep == "_" || sep == " " {
                let remainder = working[afterPrefix...]
                    .drop(while: { $0 == "-" || $0 == "_" || $0 == " " })
                if !remainder.isEmpty {
                    working = String(remainder)
                    strippedPrefix = true
                    break
                }
            }
        }
    }

    // 3. Humanize hyphenated slugs (or single-token lowercase remainders after stripping a slug prefix)
    //    into spaced display labels.
    let isSlug = !working.contains(" ") && working.contains("-")
    let isLowerSlug = isSlug && working == working.lowercased()
    let isLowerSingleAfterStrip = strippedPrefix && !working.contains(" ") && working == working.lowercased()
    if (strippedPrefix && isSlug) || isLowerSingleAfterStrip || (isLowerSlug && working.range(of: #"^[a-z0-9][a-z0-9._\[\]-]*$"#, options: .regularExpression) != nil) {
        let rawTokens = working.split(separator: "-", omittingEmptySubsequences: true).map(String.init)
        var merged: [String] = []
        var i = 0
        while i < rawTokens.count {
            let cur = rawTokens[i]
            let prevIsNumber = merged.last?.allSatisfy(\.isNumber) == true
            if i + 1 < rawTokens.count,
               !prevIsNumber,
               cur.count == 1, cur.allSatisfy(\.isNumber) {
                let next = rawTokens[i + 1]
                if next.count == 1 && next.allSatisfy(\.isNumber) {
                    merged.append("\(cur).\(next)")
                    i += 2
                    continue
                }
                if let bracket = next.firstIndex(of: "["),
                   next[..<bracket].count == 1,
                   next[..<bracket].allSatisfy(\.isNumber) {
                    merged.append("\(cur).\(next)")
                    i += 2
                    continue
                }
            }
            merged.append(cur)
            i += 1
        }

        let acronyms: Set<String> = ["ai", "api", "oss", "vl", "hd", "xl", "llm"]
        let formatted = merged.map { token -> String in
            let lowerToken = token.lowercased()
            if acronyms.contains(lowerToken) { return lowerToken.uppercased() }
            // Preserve OpenAI o-series lowercase (e.g. o1, o3, o4).
            if lowerToken.count >= 2, lowerToken.first == "o", lowerToken.dropFirst().allSatisfy(\.isNumber) {
                return lowerToken
            }
            // Short letter+version markers like v4, v3.5, r1, k2 -> V4, V3.5, R1, K2.
            if token == lowerToken, token.count >= 2, let first = token.first, first.isLetter {
                let rest = token.dropFirst()
                if rest.first?.isNumber == true, rest.allSatisfy({ $0.isNumber || $0 == "." }) {
                    return String(first).uppercased() + rest
                }
            }
            // Preserve tokens starting with a digit (e.g. 6.2, 4, 4o, 5.5[1m]).
            if token.first?.isNumber == true {
                return token
            }
            // Preserve already-capitalized/mixed-case words; Title-Case all-lowercase words.
            if token == lowerToken {
                return token.prefix(1).uppercased() + token.dropFirst()
            }
            return token
        }
        let joined = formatted.joined(separator: " ")
        if !joined.isEmpty { return joined }
    }

    return working
}

func stripMarkdownPreview(_ raw: String) -> String {
    guard !raw.isEmpty else { return "" }
    var cleanedLines: [String] = []
    raw.enumerateLines { line, _ in
        var slice = line[...]
        while let first = slice.first, first == " " || first == "\t" {
            slice.removeFirst()
        }
        while let first = slice.first, first == "#" || first == ">" || first == "-" || first == "*" {
            slice.removeFirst()
            while let ws = slice.first, ws == " " || ws == "\t" {
                slice.removeFirst()
            }
        }
        while let last = slice.last, last == " " || last == "\t" {
            slice.removeLast()
        }
        if !slice.isEmpty && !slice.hasPrefix("```") {
            cleanedLines.append(String(slice))
        }
    }
    var joined = cleanedLines.joined(separator: " ")
    if joined.contains("**") {
        joined = joined.replacingOccurrences(of: "**", with: "")
    }
    if joined.contains("`") {
        joined = joined.replacingOccurrences(of: "`", with: "")
    }
    return joined
}

func isActiveRunStatus(_ status: String?) -> Bool {
    switch status {
    case "starting", "running", "waiting_user", "cancelling", "unknown":
        return true
    default:
        return false
    }
}

func blocksClearingRunStatus(_ status: String?) -> Bool {
    switch status {
    case "starting", "running", "waiting_user", "cancelling", "unknown", "queued":
        return true
    default:
        return false
    }
}

func runStatusPriority(_ status: String?) -> Int {
    switch status {
    case "waiting_user": return 6
    case "running": return 5
    case "starting": return 4
    case "cancelling": return 3
    case "unknown": return 2
    case "queued": return 1
    case "paused": return 0
    default: return -1
    }
}

func runStatusLabel(_ status: String?) -> String {
    switch status {
    case "sending": return "发送中…"
    case "starting": return "启动中"
    case "running": return "运行中"
    case "waiting_user": return "等你审批"
    case "cancelling": return "停止中"
    case "queued": return "排队中"
    case "paused": return "已暂停"
    case "completed": return "已完成"
    case "failed": return "执行失败"
    case "interrupted", "cancelled": return "已停止"
    case "unknown": return "需确认"
    case "pending": return "等待确认"
    case "answered": return "已处理"
    default: return status ?? ""
    }
}

// Native Owner responses are decoded directly. Older paired devices keep their
// archive decoder. Both feed the same SwiftUI presentation types.
struct PeerNodeInfo: Codable, Sendable, Equatable {
    let protocolVersion: Int
    let minCompatibleProtocol: Int
    let features: [String]
    let accessLevel: String
    let cacheEpoch: String?
    var draining: Bool? = nil
    var readOnlyFs: Bool? = nil
    var supportsChat: Bool { minCompatibleProtocol <= 1 && protocolVersion >= 1 && features.contains("peer_v1") }
}

struct PeerIndex: Decodable {
    struct Agent: Decodable {
        struct Profile: Decodable {
            let description, provider, model, effort, speed, permission: String?
            let fast: Bool?
            let roots: [WorkspaceRoot]?
            let primaryRootId: String?
        }
        let id, name: String
        let createdAt: String?
        let avatar: AvatarSpec?
        let profile: Profile
        var record: ArchiveRecord {
            var r = ArchiveRecord(kind: "agent", id: id)
            r.title = name; r.createdAt = createdAt; r.avatarSpec = avatar; r.description = profile.description
            r.provider = profile.provider; r.model = profile.model
            r.effort = profile.effort; r.fast = profile.fast; r.speed = profile.speed
            r.permission = profile.permission
            r.workspaceRoots = profile.roots; r.primaryRootId = profile.primaryRootId
            return r
        }
    }
    struct Chat: Decodable {
        let id, agentId, title: String
        let createdAt, updatedAt: String?
        var record: ArchiveRecord {
            ArchiveRecord(kind: "chat", id: id, agentId: agentId, title: title, createdAt: createdAt, updatedAt: updatedAt)
        }
    }
    struct Session: Decodable {
        let id, chatId, agentId, kind: String
        let title, preview, messageAt, finishedAt, sourceRunId, workingCopyId, workingCopyName: String?
        let unreadSequence, readSequence, clearedSequence: Int64?
        let queuePaused: Bool?
        let createdAt: String?
        let selection: ModelSelection?
        let comparison: ComparisonOrigin?
        var record: ArchiveRecord {
            var r = ArchiveRecord(kind: "session", id: id, agentId: agentId, chatId: chatId, title: title, type: kind)
            r.preview = preview; r.messageAt = messageAt; r.finishedAt = finishedAt; r.sourceRunId = sourceRunId
            r.workingCopyId = workingCopyId; r.workingCopyName = workingCopyName
            r.unreadSequence = unreadSequence; r.readSequence = readSequence; r.clearedSequence = clearedSequence
            r.queuePaused = queuePaused; r.createdAt = createdAt; r.comparison = comparison
            r.provider = selection?.provider; r.model = selection?.model; r.effort = selection?.effort
            r.fast = selection?.fast; r.speed = selection?.speed; r.permission = selection?.permission
            return r
        }
    }
    let agents: [Agent]?
    let chats: [Chat]?
    let conversations: [Session]?
    let activeRuns: [ArchiveRecord]?
    let runs: [PeerHistory.Run]?
    var records: [ArchiveRecord] {
        var activeBySession: [String: (status: String, pending: Int)] = [:]
        for run in activeRuns ?? [] where run.superseded != true {
            guard let sid = run.sessionId, !sid.isEmpty else { continue }
            let st = run.status ?? ""
            let pending = run.pendingCount ?? 0
            let prev = activeBySession[sid]
            let bestStatus: String
            if let prev, runStatusPriority(prev.status) > runStatusPriority(st) {
                bestStatus = prev.status
            } else {
                bestStatus = st
            }
            activeBySession[sid] = (bestStatus, (prev?.pending ?? 0) + pending)
        }
        let sessions = (conversations ?? []).map { sess -> ArchiveRecord in
            var r = sess.record
            if let active = activeBySession[sess.id] {
                let alreadyCleared = (sess.clearedSequence ?? 0) > 0 && (sess.clearedSequence ?? 0) >= (sess.unreadSequence ?? 0)
                if !(alreadyCleared && active.status == "paused") && !active.status.isEmpty {
                    r.activeStatus = active.status
                }
                if active.pending > 0 {
                    r.pendingCount = active.pending
                }
            }
            return r
        }
        return (agents ?? []).map(\.record) + (chats ?? []).map(\.record) + sessions
    }
}

struct PeerHistory: Decodable {
    struct Run: Decodable {
        let id, sessionId, chatId, input, status: String
        let agentId: String?
        let error, createdAt, updatedAt, finishedAt: String?
        let superseded: Bool?
        let canSteer: Bool?
        let steerPending: Bool?
        let canPause: Bool?
        let pauseRequested: Bool?
        let allowApprovals: Bool?
        let permissionMutable: Bool?
        let quiet: Bool?
        let operation, delivery, steerRunId, comparisonId: String?
        let afterRunIds: [String]?
        let waitingOn: [RunDependency]?
        let scopePaths: [String]?
        let sequence, unreadSequence: Int64?
        let attachments: [AttachmentRef]?
        let references: [MessageReference]?
        let items: [RunItem]?
        let stepCount: Int?
        let selection: ModelSelection?
        var record: ArchiveRecord {
            var r = ArchiveRecord(kind: "run", id: id, agentId: agentId, chatId: chatId, sessionId: sessionId, status: status)
            r.superseded = superseded
            r.canSteer = canSteer
            r.steerPending = steerPending
            r.canPause = canPause
            r.pauseRequested = pauseRequested
            r.allowApprovals = allowApprovals
            r.permissionMutable = permissionMutable
            r.quiet = quiet
            r.operation = operation
            r.delivery = delivery
            r.steerRunId = steerRunId
            r.comparisonId = comparisonId
            r.afterRunIds = afterRunIds
            r.waitingOn = waitingOn
            r.scopePaths = scopePaths
            r.text = input
            r.items = items
            r.stepCount = stepCount
            r.sequence = sequence
            r.unreadSequence = unreadSequence
            r.attachments = attachments
            r.references = references
            r.error = error
            r.createdAt = createdAt
            r.updatedAt = updatedAt
            r.finishedAt = finishedAt
            r.provider = selection?.provider
            r.model = selection?.model
            r.effort = selection?.effort
            r.fast = selection?.fast
            r.speed = selection?.speed
            r.permission = selection?.permission
            return r
        }
    }
    struct RunEnvelope: Decodable {
        let run: Run
    }
    struct Request: Decodable {
        let id, sessionId, chatId, runId, kind, status, title: String
        let detail: String?
        let options: [RequestOption]?
        let questions: [RequestQuestion]?
        let answer, allowOnce: RequestAnswer?
        let expiresAt: String?
        let autoAnswered: Bool?
        var record: ArchiveRecord {
            var r = ArchiveRecord(kind: "request", id: id, chatId: chatId, sessionId: sessionId, runId: runId, title: title,
                                  status: status, type: kind, text: detail, questions: questions, options: options, answer: answer, allowOnce: allowOnce)
            r.expiresAt = expiresAt
            r.autoAnswered = autoAnswered
            return r
        }
    }
    struct Entry: Decodable {
        let sequence: Int64?
        let kind: String?
        let comparisonId: String?
    }
    let chat: PeerIndex.Chat?
    let session: PeerIndex.Session?
    let sessions: [PeerIndex.Session]?
    let entries: [Entry]?
    let runs: [Run]?
    let queuedRuns: [Run]?
    let requests: [Request]?
    let comparisons: [ComparisonRecord]?
    let hasMore: Bool?
    let nextBefore: Int64?
    var records: [ArchiveRecord] {
        let turns = (runs ?? []).map(\.record)
        let prompts = (requests ?? []).map(\.record)
        let singleSession = [session?.record].compactMap { $0 }
        return [chat?.record].compactMap { $0 } + singleSession + (sessions ?? []).map(\.record) + turns + prompts
    }
    var queuedRecords: [ArchiveRecord] {
        (queuedRuns ?? []).map(\.record)
    }
}

struct PeerComparisonResponse: Decodable {
    struct Item: Decodable {
        let session: PeerIndex.Session
        let run: PeerHistory.Run
    }
    let results: [Item]
    let requests: [PeerHistory.Request]?
}

struct PeerCommandBody: Encodable {
    var intent: CommandIntent
    enum Keys: String, CodingKey { case commandId, action, steerRunId, allow }
    func encode(to encoder: Encoder) throws {
        switch intent.kind {
        case "send":
            try intent.encode(to: encoder)
        case "answer":
            try intent.answer?.encode(to: encoder)
        case "queue_action":
            var c = encoder.container(keyedBy: Keys.self)
            try c.encodeIfPresent(intent.operation, forKey: .action)
            try c.encodeIfPresent(intent.steerRunId, forKey: .steerRunId)
        case "allow_run":
            var c = encoder.container(keyedBy: Keys.self)
            try c.encodeIfPresent(intent.allowApprovals, forKey: .allow)
        default:
            break
        }
        var container = encoder.container(keyedBy: Keys.self)
        try container.encode(intent.id, forKey: .commandId)
    }
}
