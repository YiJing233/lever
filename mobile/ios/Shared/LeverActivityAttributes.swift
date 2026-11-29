import ActivityKit
import AppIntents
import Foundation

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

        var ended: Bool { phase == .completed || phase == .failed }
        var activeCount: Int { max(0, runningCount) + max(0, waitingCount) }

        var startedDate: Date? {
            guard let startedAt, startedAt > 0 else { return nil }
            return Date(timeIntervalSince1970: TimeInterval(startedAt))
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
            case .completed: return "全部执行完成"
            case .failed: return "执行需要查看"
            }
        }

        var focusSubtitle: String {
            if let title = focusTitle, !title.isEmpty {
                return title
            }
            switch phase {
            case .waitingUser: return "点击前往审批或回答"
            case .running: return "点击查看最新对话进度"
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

    let space: String
}

/// Immediately dismisses the current Lever Live Activity locally without network latency.
struct DismissLeverLiveActivityIntent: LiveActivityIntent {
    static var title: LocalizedStringResource = "收起实时状态"
    static var description = IntentDescription("立即收起 Lever 灵动岛与锁屏实时状态")

    func perform() async throws -> some IntentResult {
        for activity in Activity<LeverActivityAttributes>.activities {
            await activity.end(nil, dismissalPolicy: .immediate)
        }
        return .result()
    }
}
