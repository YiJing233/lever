import ActivityKit
import AppIntents
import SwiftUI
import WidgetKit

@main
struct LeverLiveActivity: Widget {
    var body: some WidgetConfiguration {
        ActivityConfiguration(for: LeverActivityAttributes.self) { context in
            lockScreenView(context)
                .widgetURL(context.state.destination(space: context.attributes.space))
        } dynamicIsland: { context in
            let state = context.state
            let dest = state.destination(space: context.attributes.space)
            return DynamicIsland {
                DynamicIslandExpandedRegion(.leading) {
                    HStack(spacing: 6) {
                        statusIcon(state, size: 15)
                        Text(state.headline)
                            .font(.subheadline.weight(.semibold))
                            .lineLimit(1)
                    }
                    .padding(.leading, 4)
                }
                DynamicIslandExpandedRegion(.trailing) {
                    Group {
                        if context.isStale && !state.ended {
                            Text(L("连接中断", "Disconnected"))
                                .font(.caption2.weight(.medium))
                                .foregroundStyle(.secondary)
                        } else if !state.ended, let started = state.startedDate {
                            Text(started, style: .timer)
                                .font(.caption.monospacedDigit())
                                .foregroundStyle(.secondary)
                                .multilineTextAlignment(.trailing)
                                .frame(minWidth: 36, alignment: .trailing)
                        } else {
                            Text("Lever")
                                .font(.caption2.weight(.medium))
                                .foregroundStyle(.secondary)
                        }
                    }
                    .padding(.trailing, 4)
                }
                DynamicIslandExpandedRegion(.bottom) {
                    HStack(spacing: 10) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(context.isStale && !state.ended ? L("实时连接已中断", "Live connection lost") : state.focusHeadline)
                                .font(.footnote.weight(.semibold))
                                .lineLimit(1)
                            Text(context.isStale && !state.ended ? L("打开 Lever 重新同步最新进度", "Open Lever to resync progress") : state.focusSubtitle)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                        }
                        Spacer(minLength: 6)
                        expandedActions(state: state, space: context.attributes.space, destination: dest, isStale: context.isStale && !state.ended)
                    }
                    .padding(.horizontal, 4)
                    .padding(.top, 2)
                }
            } compactLeading: {
                statusIcon(state, size: 14)
            } compactTrailing: {
                Text(context.isStale && !state.ended ? L("离线", "Offline") : state.compactBadgeText)
                    .font(.caption2.weight(.semibold))
                    .monospacedDigit()
                    .foregroundStyle(compactTextColor(state, isStale: context.isStale && !state.ended))
                    .lineLimit(1)
            } minimal: {
                statusIcon(state, size: 14)
            }
            .widgetURL(dest)
        }
    }

    @ViewBuilder
    private func lockScreenView(_ context: ActivityViewContext<LeverActivityAttributes>) -> some View {
        let state = context.state
        let isStale = context.isStale && !state.ended
        let dest = state.destination(space: context.attributes.space)
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 7) {
                statusIcon(state, size: 16)
                Text(state.headline)
                    .font(.subheadline.weight(.semibold))
                    .lineLimit(1)
                Spacer(minLength: 8)
                if isStale {
                    Text(L("连接中断", "Disconnected"))
                        .font(.caption)
                        .foregroundStyle(.secondary)
                } else if !state.ended, let started = state.startedDate {
                    Text(started, style: .timer)
                        .font(.caption.monospacedDigit())
                        .foregroundStyle(.secondary)
                } else {
                    Text("Lever")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
            HStack(spacing: 10) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(isStale ? L("打开 Lever 重新同步最新状态", "Open Lever to resync status") : state.focusHeadline)
                        .font(.footnote.weight(.medium))
                        .lineLimit(1)
                    if !isStale {
                        Text(state.focusSubtitle)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                }
                Spacer(minLength: 8)
                expandedActions(state: state, space: context.attributes.space, destination: dest, isStale: isStale)
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 13)
    }

    @ViewBuilder
    private func expandedActions(
        state: LeverActivityAttributes.ContentState,
        space: String,
        destination: URL?,
        isStale: Bool
    ) -> some View {
        if state.ended {
            HStack(spacing: 6) {
                if let destination {
                    Link(destination: destination) {
                        Text(L("查看", "View"))
                            .font(.caption.weight(.semibold))
                            .padding(.horizontal, 10)
                            .padding(.vertical, 5)
                            .background(.primary.opacity(0.12), in: Capsule())
                    }
                    .buttonStyle(.plain)
                }
                Button(intent: DismissLeverLiveActivityIntent()) {
                    Text(L("收起", "Dismiss"))
                        .font(.caption.weight(.medium))
                        .foregroundStyle(.secondary)
                        .padding(.horizontal, 9)
                        .padding(.vertical, 5)
                        .background(.primary.opacity(0.08), in: Capsule())
                }
                .buttonStyle(.plain)
            }
        } else if isStale {
            if let overview = state.overviewDestination(space: space) {
                Link(destination: overview) {
                    Text(L("同步", "Sync"))
                        .font(.caption.weight(.semibold))
                        .padding(.horizontal, 10)
                        .padding(.vertical, 5)
                        .background(.primary.opacity(0.12), in: Capsule())
                }
                .buttonStyle(.plain)
            }
        } else if state.phase == .waitingUser {
            HStack(spacing: 6) {
                if state.focusRequestKind == "approval",
                   let deviceId = state.focusDevice, !deviceId.isEmpty,
                   let chatId = state.focusChat, !chatId.isEmpty,
                   let requestId = state.focusRequestId, !requestId.isEmpty {
                    let sessionId = state.focusSessionId ?? ""
                    Button(intent: AnswerLeverApprovalIntent(
                        deviceId: deviceId,
                        chatId: chatId,
                        sessionId: sessionId,
                        requestId: requestId,
                        allow: false,
                        optionId: state.focusDenyOptionId
                    )) {
                        Text(L("拒绝", "Deny"))
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.secondary)
                            .padding(.horizontal, 9)
                            .padding(.vertical, 5)
                            .background(.primary.opacity(0.08), in: Capsule())
                    }
                    .buttonStyle(.plain)
                    Button(intent: AnswerLeverApprovalIntent(
                        deviceId: deviceId,
                        chatId: chatId,
                        sessionId: sessionId,
                        requestId: requestId,
                        allow: true,
                        optionId: state.focusAllowOptionId
                    )) {
                        Text(L("允许", "Allow"))
                            .font(.caption.weight(.semibold))
                            .foregroundStyle(.white)
                            .padding(.horizontal, 11)
                            .padding(.vertical, 5)
                            .background(Color.orange, in: Capsule())
                    }
                    .buttonStyle(.plain)
                } else if let destination {
                    Link(destination: destination) {
                        Text(L("去处理", "Review"))
                            .font(.caption.weight(.semibold))
                            .foregroundStyle(.white)
                            .padding(.horizontal, 11)
                            .padding(.vertical, 5)
                            .background(Color.orange, in: Capsule())
                    }
                    .buttonStyle(.plain)
                }
            }
        } else {
            HStack(spacing: 6) {
                if state.runningCount > 1, let overview = state.overviewDestination(space: space) {
                    Link(destination: overview) {
                        Text(L("全部", "All"))
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.secondary)
                            .padding(.horizontal, 9)
                            .padding(.vertical, 5)
                            .background(.primary.opacity(0.08), in: Capsule())
                    }
                    .buttonStyle(.plain)
                }
                if let destination {
                    Link(destination: destination) {
                        Text(L("查看", "View"))
                            .font(.caption.weight(.semibold))
                            .padding(.horizontal, 10)
                            .padding(.vertical, 5)
                            .background(.primary.opacity(0.12), in: Capsule())
                    }
                    .buttonStyle(.plain)
                }
            }
        }
    }

    private func statusIcon(_ state: LeverActivityAttributes.ContentState, size: CGFloat) -> some View {
        let name: String
        let color: Color
        switch state.phase {
        case .waitingUser:
            name = "exclamationmark.circle.fill"
            color = .orange
        case .running:
            name = "play.circle.fill"
            color = .green
        case .completed:
            name = "checkmark.circle.fill"
            color = .green
        case .failed:
            name = "exclamationmark.triangle.fill"
            color = .red
        }
        return Image(systemName: name)
            .font(.system(size: size, weight: .semibold))
            .foregroundStyle(color)
    }

    private func compactTextColor(_ state: LeverActivityAttributes.ContentState, isStale: Bool) -> Color {
        if isStale { return .secondary }
        switch state.phase {
        case .waitingUser: return .orange
        case .failed: return .red
        case .completed: return .green
        case .running: return .primary
        }
    }
}
