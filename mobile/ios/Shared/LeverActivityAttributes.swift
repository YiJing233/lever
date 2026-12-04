import ActivityKit
import AppIntents
import Foundation

/// Process-local hook registered by the main app to notify Hub/Host when a Live
/// Activity is dismissed from the lock screen / Dynamic Island button.
enum LeverLiveActivityHooks {
    nonisolated(unsafe) static var onDismissActivities: (@Sendable ([(id: String, scope: String)]) async -> Void)?
    nonisolated(unsafe) static var onAnswerApproval: (@Sendable (String, String, String, String, Bool, String?) async -> Void)?
}

struct LeverActivityAttributes: ActivityAttributes, Hashable {
    struct ContentState: Codable, Hashable {
        enum Phase: String, Codable, Hashable {
            case running, waitingUser, completed, failed
        }

        let phase: Phase
        let runningCount: Int
        let waitingCount: Int
        let completedCount: Int
        let failedCount: Int
        var startedAt: Int64? = nil
        var focusAgent: String? = nil
        var focusTitle: String? = nil
        var focusDevice: String? = nil
        var focusChat: String? = nil
        var focusAgentId: String? = nil
        var focusTopic: String? = nil
        var focusRequestId: String? = nil
        var focusRequestKind: String? = nil
        var focusSessionId: String? = nil
        var focusAllowOptionId: String? = nil
        var focusDenyOptionId: String? = nil

        var ended: Bool { phase == .completed || phase == .failed }
        var activeCount: Int { max(0, runningCount) + max(0, waitingCount) }

        var startedDate: Date? {
            guard let startedAt, startedAt > 0 else { return nil }
            return Date(timeIntervalSince1970: TimeInterval(startedAt))
        }

        func aggregateEquals(_ other: ContentState) -> Bool {
            phase == other.phase
                && runningCount == other.runningCount
                && waitingCount == other.waitingCount
                && completedCount == other.completedCount
                && failedCount == other.failedCount
        }

        var compactBadgeText: String {
            switch phase {
            case .waitingUser:
                return "\(max(1, waitingCount)) 待处理"
            case .running:
                return "\(max(1, runningCount)) 运行"
            case .completed:
                return "已完成"
            case .failed:
                return "异常"
            }
        }

        var headline: String {
            switch phase {
            case .waitingUser:
                let w = max(1, waitingCount)
                if runningCount > 0 {
                    return "\(w) 项待处理 · \(runningCount) 运行"
                }
                return "\(w) 项等待处理"
            case .running:
                if completedCount > 0 {
                    return "\(max(1, runningCount)) 运行 · \(completedCount) 已完成"
                }
                return "\(max(1, runningCount)) 个任务运行中"
            case .completed:
                return completedCount > 1 ? "\(completedCount) 个任务已完成" : "任务已完成"
            case .failed:
                return failedCount > 1 ? "\(failedCount) 个任务异常" : "执行已停止"
            }
        }

        var focusHeadline: String {
            if let agent = focusAgent, !agent.isEmpty {
                return agent
            }
            switch phase {
            case .waitingUser: return "等待你确认"
            case .running: return "Lever 后台运行中"
            case .completed: return "任务已完成"
            case .failed: return "执行需要查看"
            }
        }

        var focusSubtitle: String {
            if let title = focusTitle, !title.isEmpty {
                return title
            }
            switch phase {
            case .waitingUser: return "点击前往审批或回答"
            case .running:
                if completedCount > 0 {
                    return "已有 \(completedCount) 个任务完成，点击查看进度"
                }
                return "点击查看最新对话进度"
            case .completed: return "点击查看回复结果"
            case .failed: return "点击查看失败或中断详情"
            }
        }

        func destination(space: String) -> URL? {
            var link = URLComponents()
            link.scheme = "leverdevice"
            link.host = "open"
            var items: [URLQueryItem] = []
            if !space.isEmpty {
                items.append(URLQueryItem(name: "space", value: space))
            }
            if let device = focusDevice, !device.isEmpty,
               let chat = focusChat, !chat.isEmpty,
               let agentId = focusAgentId, !agentId.isEmpty {
                items.append(URLQueryItem(name: "device", value: device))
                items.append(URLQueryItem(name: "agent", value: agentId))
                items.append(URLQueryItem(name: "chat", value: chat))
                if let topic = focusTopic, !topic.isEmpty {
                    items.append(URLQueryItem(name: "topic", value: topic))
                }
            } else {
                let focusKind = (phase == .waitingUser || phase == .failed) ? "attention" : "active"
                items.append(URLQueryItem(name: "focus", value: focusKind))
                if space.hasPrefix("direct:") {
                    let hostId = String(space.dropFirst("direct:".count))
                    if !hostId.isEmpty {
                        items.append(URLQueryItem(name: "device", value: hostId))
                    }
                }
            }
            link.queryItems = items
            return link.url
        }

        func overviewDestination(space: String) -> URL? {
            var link = URLComponents()
            link.scheme = "leverdevice"
            link.host = "open"
            var items: [URLQueryItem] = [URLQueryItem(name: "tab", value: "chats")]
            if !space.isEmpty {
                items.append(URLQueryItem(name: "space", value: space))
            }
            link.queryItems = items
            return link.url
        }
    }

    /// Opaque scope tag: "hub" (or legacy space UUID / "") for Hub-aggregated
    /// activities, or "direct:<hostId>" for direct LAN host activities.
    let space: String
}

/// Immediately dismisses the current Lever Live Activity locally and notifies
/// Hub/Host in the background so future Push-to-Start waves are never blocked.
struct DismissLeverLiveActivityIntent: LiveActivityIntent {
    static var title: LocalizedStringResource = "收起实时状态"
    static var description = IntentDescription("立即收起 Lever 灵动岛与锁屏实时状态")

    func perform() async throws -> some IntentResult {
        let existing = Activity<LeverActivityAttributes>.activities
        let dismissed = existing.map { (id: $0.id, scope: $0.attributes.space) }
        for activity in existing {
            await activity.end(nil, dismissalPolicy: .immediate)
        }
        if !dismissed.isEmpty {
            await LeverLiveActivityHooks.onDismissActivities?(dismissed)
        }
        return .result()
    }
}

/// Directly allows or denies a pending approval card from the Lock Screen or
/// Dynamic Island without unlocking into the app.
struct AnswerLeverApprovalIntent: LiveActivityIntent {
    static var title: LocalizedStringResource = "审批待处理请求"
    static var description = IntentDescription("在锁屏或灵动岛直接允许或拒绝 Lever 待审批操作")

    @Parameter(title: "设备") var deviceId: String
    @Parameter(title: "对话") var chatId: String
    @Parameter(title: "会话") var sessionId: String
    @Parameter(title: "请求") var requestId: String
    @Parameter(title: "允许") var allow: Bool
    @Parameter(title: "选项") var optionId: String?

    init() {}

    init(deviceId: String, chatId: String, sessionId: String, requestId: String, allow: Bool, optionId: String?) {
        self.deviceId = deviceId
        self.chatId = chatId
        self.sessionId = sessionId
        self.requestId = requestId
        self.allow = allow
        self.optionId = optionId
    }

    func perform() async throws -> some IntentResult {
        guard !deviceId.isEmpty, !chatId.isEmpty, !requestId.isEmpty else {
            return .result()
        }
        await LeverLiveActivityHooks.onAnswerApproval?(deviceId, chatId, sessionId, requestId, allow, optionId)
        return .result()
    }
}
