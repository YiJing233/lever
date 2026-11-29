import ActivityKit
import Foundation
import UIKit

@MainActor
final class LiveActivityCoordinator {
    typealias Live = Activity<LeverActivityAttributes>

    struct Snapshot: Equatable {
        let attributes: LeverActivityAttributes
        let state: LeverActivityAttributes.ContentState
    }

    private struct Desired {
        var enabled: Bool = false
        var snapshot: Snapshot? = nil
        var hub: String? = nil
        var push: Bool = false
        var allowStartToken: Bool = false
    }

    private var desired = Desired()
    private var revision = 0
    private var worker: Task<Void, Never>?
    private var tokenTask: Task<Void, Never>?
    private var startTokenTask: Task<Void, Never>?
    private var activityUpdatesTask: Task<Void, Never>?
    private var observedID: String?
    private var registeredToken: String?
    private var registeredStartToken: String?
    private var retryAfter = Date.distantPast
    private var startRetryAfter = Date.distantPast

    var hasActiveActivity: Bool {
        Live.activities.contains { $0.activityState == .active || $0.activityState == .stale }
    }

    func startSystemObservers() {
        if activityUpdatesTask == nil {
            activityUpdatesTask = Task { [weak self] in
                for await activity in Live.activityUpdates {
                    guard !Task.isCancelled, let self else { return }
                    await self.observeToken(for: activity)
                }
            }
        }
        if startTokenTask == nil {
            startTokenTask = Task { [weak self] in
                for await token in Live.pushToStartTokenUpdates {
                    guard !Task.isCancelled, let self else { return }
                    await self.registerStartToken(token)
                }
            }
        }
    }

    func reconcile(
        enabled: Bool,
        snapshot: Snapshot?,
        hub: String?,
        push: Bool = false,
        allowStartToken: Bool = false
    ) {
        startSystemObservers()
        desired = Desired(
            enabled: enabled,
            snapshot: snapshot,
            hub: hub,
            push: push,
            allowStartToken: allowStartToken
        )
        revision &+= 1
        guard worker == nil else { return }
        worker = Task { [weak self] in
            guard let self else { return }
            var done: Int
            repeat {
                done = self.revision
                await self.apply()
            } while done != self.revision
            self.worker = nil
        }
    }

    private func apply() async {
        let currentDesired = desired
        let activeList = Live.activities.filter { $0.activityState == .active || $0.activityState == .stale }
        var activity = activeList.first

        // End duplicate stale activities if any accumulated.
        if activeList.count > 1 {
            for extra in activeList.dropFirst() {
                await extra.end(nil, dismissalPolicy: .immediate)
                await unregister(extra, hub: currentDesired.hub)
            }
        }

        // Sync Push-to-Start token lifecycle with Hub.
        if currentDesired.allowStartToken, currentDesired.push, let hub = currentDesired.hub {
            if let rawToken = Live.pushToStartToken, Date() >= startRetryAfter {
                await registerStartToken(rawToken, hub: hub)
            }
        } else if registeredStartToken != nil {
            await unregisterStartToken(hub: currentDesired.hub)
        }

        if !currentDesired.enabled {
            tokenTask?.cancel()
            tokenTask = nil
            observedID = nil
            registeredToken = nil
            for item in Live.activities {
                await item.end(nil, dismissalPolicy: .immediate)
                await unregister(item, hub: currentDesired.hub)
            }
            return
        }

        if !currentDesired.push {
            tokenTask?.cancel()
            tokenTask = nil
            if observedID != nil, let activity {
                await unregister(activity, hub: currentDesired.hub)
            }
            observedID = nil
            registeredToken = nil
        }

        guard let snapshot = currentDesired.snapshot else {
            // No active or recent terminal snapshot: close any orphaned live activity to prevent zombies.
            if let activity {
                await activity.end(nil, dismissalPolicy: .immediate)
                await unregister(activity, hub: currentDesired.hub)
            }
            tokenTask?.cancel()
            tokenTask = nil
            observedID = nil
            registeredToken = nil
            return
        }

        if let old = activity, !old.attributes.space.isEmpty, old.attributes.space != snapshot.attributes.space {
            await old.end(nil, dismissalPolicy: .immediate)
            await unregister(old, hub: currentDesired.hub)
            activity = nil
        }

        if snapshot.state.ended {
            if let activity {
                let endContent = ActivityContent(state: snapshot.state, staleDate: nil)
                await activity.end(endContent, dismissalPolicy: .after(Date().addingTimeInterval(120)))
                await unregister(activity, hub: currentDesired.hub)
            }
            tokenTask?.cancel()
            tokenTask = nil
            observedID = nil
            registeredToken = nil
            return
        }

        let staleInterval: TimeInterval = (currentDesired.hub != nil && currentDesired.push) ? 15 * 60 : 90
        let content = ActivityContent(state: snapshot.state, staleDate: Date().addingTimeInterval(staleInterval))

        if activity == nil {
            guard UIApplication.shared.applicationState == .active,
                  ActivityAuthorizationInfo().areActivitiesEnabled else {
                return
            }
            if currentDesired.hub != nil {
                activity = try? Live.request(attributes: snapshot.attributes, content: content, pushType: .token)
            }
            if activity == nil {
                activity = try? Live.request(attributes: snapshot.attributes, content: content)
            }
        } else if let activity, activity.content.state != snapshot.state || activity.activityState == .stale {
            await activity.update(content)
        }

        guard let activity else { return }
        await observeToken(for: activity)
    }

    private func observeToken(for activity: Live) async {
        guard desired.enabled, desired.push, let hub = desired.hub else { return }
        guard activity.activityState == .active || activity.activityState == .stale else { return }
        if observedID != activity.id {
            tokenTask?.cancel()
            observedID = activity.id
            registeredToken = nil
            retryAfter = .distantPast
            tokenTask = Task { [weak self] in
                for await token in activity.pushTokenUpdates {
                    guard !Task.isCancelled, let self else { return }
                    await self.register(token, activity: activity, hub: hub)
                }
            }
        }
        if let token = activity.pushToken, Date() >= retryAfter {
            await register(token, activity: activity, hub: hub)
        }
    }

    private func register(_ token: Data, activity: Live, hub: String) async {
        let value = token.map { String(format: "%02x", $0) }.joined()
        guard registeredToken != value, observedID == activity.id,
              desired.enabled, desired.push, desired.hub == hub else { return }
        do {
            try await LeverBridge.shared.requestVoid("PUT", path: hub + "/push/live-activity", body: [
                "activityId": activity.id,
                "token": value,
            ])
            if observedID == activity.id {
                registeredToken = value
            }
        } catch {
            retryAfter = Date().addingTimeInterval(30)
        }
    }

    private func unregister(_ activity: Live, hub: String?) async {
        guard let hub else { return }
        try? await LeverBridge.shared.requestVoid("DELETE", path: hub + "/push/live-activity", body: [
            "activityId": activity.id,
        ])
    }

    private func registerStartToken(_ token: Data, hub explicitHub: String? = nil) async {
        guard let hub = explicitHub ?? desired.hub, desired.allowStartToken, desired.push else { return }
        let value = token.map { String(format: "%02x", $0) }.joined()
        guard registeredStartToken != value else { return }
        do {
            try await LeverBridge.shared.requestVoid("PUT", path: hub + "/push/live-activity-start", body: [
                "token": value,
            ])
            if desired.hub == hub {
                registeredStartToken = value
            }
        } catch {
            startRetryAfter = Date().addingTimeInterval(30)
        }
    }

    private func unregisterStartToken(hub: String?) async {
        registeredStartToken = nil
        guard let hub else { return }
        try? await LeverBridge.shared.requestVoid("DELETE", path: hub + "/push/live-activity-start")
    }
}

struct TrackedRunMeta: Equatable {
    let deviceId: String
    let runId: String
    let chatId: String
    let sessionId: String
    let agentId: String
    let agentName: String
    let title: String
    let isTopic: Bool
    let startedAt: Date
}

extension LeverStore {
    private static func clipActivityText(_ raw: String?, limit: Int) -> String? {
        guard let raw else { return nil }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        if trimmed.count <= limit { return trimmed }
        return String(trimmed.prefix(limit - 1)) + "…"
    }

    func updateLiveActivity() {
        let mode = liveActivityMode
        let space = activeSpace?.id ?? ""
        let hubPath = isDirectMode ? nil : spacePath
        let pushReady = !isDirectMode && (pushSettings.enabled || coreStatus.pushEnabled == true)
        let allowStart = isPaired && mode != .off && pushReady

        guard isPaired, mode != .off else {
            trackedActiveRunsByKey.removeAll()
            recentTerminalRuns.removeAll()
            activities.reconcile(enabled: false, snapshot: nil, hub: hubPath, push: pushReady, allowStartToken: false)
            return
        }

        let now = Date()
        // Prune finished run summaries older than 2 minutes.
        recentTerminalRuns = recentTerminalRuns.filter { now.timeIntervalSince($0.finishedAt) < 120 }

        struct ActiveCandidate {
            let meta: TrackedRunMeta
            let isWaiting: Bool
        }

        var activeNowByKey: [String: ActiveCandidate] = [:]

        for host in hostDevices where host.online && !host.revoked {
            let index = mergedIndex(for: host.id)
            let agents = Dictionary(index.filter { $0.kind == "agent" }.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
            let chats = Dictionary(index.filter { $0.kind == "chat" }.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
            let sessions = Dictionary(index.filter { $0.kind == "session" }.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })

            let runs = liveRunsByDevice[host.id] ?? chatRecordsByKey
                .filter { parseChatKey($0.key)?.deviceId == host.id }
                .flatMap { $0.value.filter { $0.kind == "run" } }

            for run in runs where run.superseded != true {
                guard let chat = run.chatId, let session = run.sessionId, let summary = sessions[session],
                      let agentId = summary.agentId, summary.chatId == chat else { continue }
                let runKey = "\(host.id):\(run.id)"
                let agentName = Self.clipActivityText(agents[agentId]?.title, limit: 24) ?? "Agent"
                let isTopic = summary.type == "topic"
                let rawTitle = (isTopic ? summary.title : nil) ?? chats[chat]?.title ?? (isTopic ? "话题" : "主对话")
                let title = Self.clipActivityText(rawTitle, limit: 34) ?? (isTopic ? "话题" : "主对话")
                let started = LeverDate.parse(run.createdAt) ?? now
                let meta = TrackedRunMeta(
                    deviceId: host.id,
                    runId: run.id,
                    chatId: chat,
                    sessionId: session,
                    agentId: agentId,
                    agentName: agentName,
                    title: title,
                    isTopic: isTopic,
                    startedAt: started
                )

                switch run.status {
                case "waiting_user", "paused":
                    activeNowByKey[runKey] = ActiveCandidate(meta: meta, isWaiting: true)
                case "starting", "running", "cancelling":
                    let waiting = (run.pendingCount ?? 0) > 0
                    activeNowByKey[runKey] = ActiveCandidate(meta: meta, isWaiting: waiting)
                case "completed":
                    if trackedActiveRunsByKey[runKey] != nil {
                        recordRecentTerminal(meta: meta, failed: false, at: now)
                    }
                case "failed", "interrupted", "cancelled":
                    if trackedActiveRunsByKey[runKey] != nil {
                        recordRecentTerminal(meta: meta, failed: true, at: now)
                    }
                default:
                    break
                }
            }
        }

        // Keep track of currently active runs so next refresh knows when they complete.
        trackedActiveRunsByKey = activeNowByKey.mapValues(\.meta)

        let waitingList = activeNowByKey.values.filter(\.isWaiting).sorted { $0.meta.startedAt > $1.meta.startedAt }
        let runningList = activeNowByKey.values.filter { !$0.isWaiting }.sorted { $0.meta.startedAt > $1.meta.startedAt }
        let completedList = recentTerminalRuns.filter { !$0.failed }
        let failedList = recentTerminalRuns.filter(\.failed)

        let phase: LeverActivityAttributes.ContentState.Phase?
        let focusMeta: TrackedRunMeta?
        switch mode {
        case .always:
            if let firstWait = waitingList.first {
                phase = .waitingUser
                focusMeta = firstWait.meta
            } else if let firstRun = runningList.first {
                phase = .running
                focusMeta = firstRun.meta
            } else if activities.hasActiveActivity, let firstFail = failedList.first {
                phase = .failed
                focusMeta = firstFail.meta
            } else if activities.hasActiveActivity, let firstDone = completedList.first {
                phase = .completed
                focusMeta = firstDone.meta
            } else {
                phase = nil
                focusMeta = nil
            }
        case .attention:
            if let firstWait = waitingList.first {
                phase = .waitingUser
                focusMeta = firstWait.meta
            } else if activities.hasActiveActivity, let firstFail = failedList.first {
                phase = .failed
                focusMeta = firstFail.meta
            } else if activities.hasActiveActivity, let firstDone = completedList.first {
                phase = .completed
                focusMeta = firstDone.meta
            } else {
                phase = nil
                focusMeta = nil
            }
        case .off:
            phase = nil
            focusMeta = nil
        }

        let snapshot: LiveActivityCoordinator.Snapshot?
        if let phase {
            let earliestStart = activeNowByKey.values.map(\.meta.startedAt).min() ?? focusMeta?.startedAt
            let state = LeverActivityAttributes.ContentState(
                phase: phase,
                runningCount: runningList.count,
                waitingCount: waitingList.count,
                completedCount: completedList.count,
                failedCount: failedList.count,
                startedAt: earliestStart.map { Int64($0.timeIntervalSince1970) },
                focusAgent: focusMeta?.agentName,
                focusTitle: focusMeta?.title,
                focusDevice: focusMeta?.deviceId,
                focusChat: focusMeta?.chatId,
                focusAgentId: focusMeta?.agentId,
                focusTopic: focusMeta?.isTopic == true ? focusMeta?.sessionId : nil
            )
            snapshot = LiveActivityCoordinator.Snapshot(
                attributes: LeverActivityAttributes(space: space),
                state: state
            )
        } else {
            snapshot = nil
        }

        activities.reconcile(
            enabled: true,
            snapshot: snapshot,
            hub: hubPath,
            push: pushReady,
            allowStartToken: allowStart
        )
    }

    private func recordRecentTerminal(meta: TrackedRunMeta, failed: Bool, at date: Date) {
        recentTerminalRuns.removeAll { $0.meta.deviceId == meta.deviceId && $0.meta.runId == meta.runId }
        recentTerminalRuns.insert(RecentTerminalRun(meta: meta, failed: failed, finishedAt: date), at: 0)
        if recentTerminalRuns.count > 20 {
            recentTerminalRuns = Array(recentTerminalRuns.prefix(20))
        }
    }
}
