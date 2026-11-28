import Foundation

extension LeverStore {
    // MARK: - Bidirectional Read-State & Cleared-State Sync

    func effectiveReadCursor(deviceId: String, session: ArchiveRecord) -> Int64 {
        let serverSeq = session.readSequence ?? 0
        let hubSeq = hubReadCursors[deviceId]?[session.id] ?? 0
        let localSeq = localReadCursors["\(deviceId):\(session.id)"] ?? 0
        return max(serverSeq, max(hubSeq, localSeq))
    }

    func isSessionUnread(deviceId: String, session: ArchiveRecord) -> Bool {
        let unread = session.unreadSequence ?? 0
        guard unread > 0 else { return false }
        return unread > effectiveReadCursor(deviceId: deviceId, session: session)
    }

    func effectiveClearedCursor(deviceId: String, session: ArchiveRecord) -> Int64 {
        let key = "\(deviceId):\(session.id)"
        if let local = localClearedCursors[key] {
            if local == 0 { return 0 }
            let server = max(session.clearedSequence ?? 0, hubClearedCursors[deviceId]?[session.id] ?? 0)
            return max(local, server)
        }
        return max(session.clearedSequence ?? 0, hubClearedCursors[deviceId]?[session.id] ?? 0)
    }

    // MARK: - Active Session Protection (Running / Pending / Queued Cannot Be Cleared)

    func activeSessionOverlay(for deviceId: String) -> [String: (status: String, pending: Int)] {
        var map: [String: (status: String, pending: Int)] = [:]
        func merge(sessionId: String, status: String, pending: Int) {
            guard !sessionId.isEmpty else { return }
            let prev = map[sessionId]
            let bestStatus: String
            if let prev, runStatusPriority(prev.status) > runStatusPriority(status) {
                bestStatus = prev.status
            } else {
                bestStatus = status
            }
            map[sessionId] = (bestStatus, (prev?.pending ?? 0) + pending)
        }

        for run in liveRunsByDevice[deviceId] ?? [] where run.superseded != true {
            guard let sid = run.sessionId else { continue }
            let st = run.status ?? ""
            let pending = run.pendingCount ?? 0
            if blocksClearingRunStatus(st) || pending > 0 {
                merge(sessionId: sid, status: st, pending: pending)
            }
        }

        // Also overlay the currently open conversation's freshly loaded runs/requests
        // so newly started runs immediately block clearing before the next overview poll.
        if let activeKey = activeChatKey,
           let parsed = parseChatKey(activeKey),
           parsed.deviceId == deviceId,
           let records = chatRecordsByKey[activeKey] {
            var pendingBySession: [String: Int] = [:]
            for req in records where req.kind == "request" && req.status == "pending" {
                if let sid = req.sessionId, !sid.isEmpty {
                    pendingBySession[sid, default: 0] += 1
                }
            }
            for run in records where run.kind == "run" && run.superseded != true {
                guard let sid = run.sessionId, !sid.isEmpty else { continue }
                let st = run.status ?? ""
                if blocksClearingRunStatus(st) {
                    merge(sessionId: sid, status: st, pending: 0)
                }
            }
            for (sid, count) in pendingBySession where count > 0 {
                merge(sessionId: sid, status: "waiting_user", pending: count)
            }
        }
        return map
    }

    func effectiveSessionActiveState(
        deviceId: String,
        session: ArchiveRecord,
        overlay: [String: (status: String, pending: Int)]? = nil
    ) -> (status: String, pending: Int, blocked: Bool) {
        let ov = (overlay ?? activeSessionOverlay(for: deviceId))[session.id]
        let baseStatus = session.activeStatus ?? ""
        let overlayStatus = ov?.status ?? ""
        let status = runStatusPriority(overlayStatus) > runStatusPriority(baseStatus) ? overlayStatus : baseStatus
        let pending = max(session.pendingCount ?? 0, ov?.pending ?? 0)
        let blocked = pending > 0 || blocksClearingRunStatus(status)
        return (status, pending, blocked)
    }

    func isSessionBlockedFromClearing(deviceId: String, sessionId: String) -> Bool {
        guard !sessionId.isEmpty else { return false }
        let overlay = activeSessionOverlay(for: deviceId)
        if let ov = overlay[sessionId], ov.pending > 0 || blocksClearingRunStatus(ov.status) {
            return true
        }
        if let sess = mergedIndex(for: deviceId).first(where: { $0.kind == "session" && $0.id == sessionId }) {
            return effectiveSessionActiveState(deviceId: deviceId, session: sess, overlay: overlay).blocked
        }
        return false
    }

    func isSessionCleared(deviceId: String, session: ArchiveRecord, isActiveRun: Bool = false) -> Bool {
        let state = effectiveSessionActiveState(deviceId: deviceId, session: session)
        if isActiveRun || state.blocked || isSessionUnread(deviceId: deviceId, session: session) {
            return false
        }
        let cleared = effectiveClearedCursor(deviceId: deviceId, session: session)
        guard cleared > 0 else { return false }
        let unreadSeq = session.unreadSequence ?? 0
        return unreadSeq <= cleared
    }

    func clearSessions(
        deviceId: String,
        marks: [ClearMark],
        alsoMarkRead readMarks: [ReadMark] = [],
        banner: String? = nil
    ) {
        let overlay = activeSessionOverlay(for: deviceId)
        let sessionsById = Dictionary(
            mergedIndex(for: deviceId)
                .filter { $0.kind == "session" }
                .map { ($0.id, $0) },
            uniquingKeysWith: { _, new in new }
        )
        var skippedActive = 0
        let normalized = marks.compactMap { m -> ClearMark? in
            guard !m.sessionId.isEmpty else { return nil }
            let blocked: Bool
            if let sess = sessionsById[m.sessionId] {
                blocked = effectiveSessionActiveState(deviceId: deviceId, session: sess, overlay: overlay).blocked
            } else if let ov = overlay[m.sessionId] {
                blocked = ov.pending > 0 || blocksClearingRunStatus(ov.status)
            } else {
                blocked = false
            }
            if blocked {
                skippedActive += 1
                return nil
            }
            return ClearMark(sessionId: m.sessionId, sequence: max(m.sequence, 1))
        }
        guard !normalized.isEmpty else {
            if skippedActive > 0 {
                showBanner("运行中的会话或话题暂不支持清理")
            }
            return
        }
        let allowedSessionIds = Set(normalized.map(\.sessionId))
        Haptics.light()

        // Mark unread idle sessions read atomically so Desktop & Mobile agree on readAndIdle + cleared
        let filteredReadMarks = readMarks.filter { mark in
            guard !mark.sessionId.isEmpty, mark.sequence > 0, allowedSessionIds.contains(mark.sessionId) else { return false }
            let key = "\(deviceId):\(mark.sessionId)"
            let current = max(
                localReadCursors[key] ?? 0,
                hubReadCursors[deviceId]?[mark.sessionId] ?? 0
            )
            return mark.sequence > current
        }
        if !filteredReadMarks.isEmpty {
            for mark in filteredReadMarks {
                let key = "\(deviceId):\(mark.sessionId)"
                localReadCursors[key] = max(localReadCursors[key] ?? 0, mark.sequence)
            }
            db.saveKV(localReadCursors, forKey: "read_cursors")
        }

        for m in normalized {
            let key = "\(deviceId):\(m.sessionId)"
            localClearedCursors[key] = max(localClearedCursors[key] ?? 0, m.sequence)
        }
        db.saveKV(localClearedCursors, forKey: "cleared_cursors")
        invalidateAllProjections()
        if let banner { showBanner(banner) }
        guard let sPath = spacePath else { return }
        let clearPayload = ClearSyncRequest(deviceId: deviceId, items: normalized)
        let readPayload = filteredReadMarks.isEmpty ? nil : ReadSyncRequest(deviceId: deviceId, items: filteredReadMarks)
        Task {
            if let readPayload {
                try? await bridge.requestVoid("POST", path: hasNativeOwner(deviceId) ? "\(sPath)/nodes/\(deviceId)/read" : "\(sPath)/read", body: readPayload)
            }
            try? await bridge.requestVoid("POST", path: "\(sPath)/cleared", body: clearPayload)
        }
    }

    func clearAgentCompleted(_ row: AgentFeedRow) {
        guard !row.clearableMarks.isEmpty else {
            if row.isRunning || row.pendingApprovalCount > 0 {
                showBanner("「\(row.name)」运行中的会话暂不支持清理")
            } else {
                showBanner("「\(row.name)」暂无可清理的已完成会话")
            }
            return
        }
        let count = row.clearableMarks.count
        let hasActive = row.isRunning || row.pendingApprovalCount > 0
        let banner = hasActive
            ? "已清理「\(row.name)」\(count) 个已完成会话（运行中已保留）"
            : "已清理「\(row.name)」\(count) 个已完成会话并同步桌面"
        clearSessions(
            deviceId: row.device.id,
            marks: row.clearableMarks,
            alsoMarkRead: row.clearableReadMarks,
            banner: banner
        )
    }

    func clearSingleTopic(deviceId: String, topicId: String, unreadSequence: Int64, title: String) {
        let readMarks = unreadSequence > 0 ? [ReadMark(sessionId: topicId, sequence: unreadSequence)] : []
        clearSessions(
            deviceId: deviceId,
            marks: [ClearMark(sessionId: topicId, sequence: max(unreadSequence, 1))],
            alsoMarkRead: readMarks,
            banner: "已清理话题「\(title)」并同步桌面"
        )
    }

    func restoreSessions(deviceId: String, sessionIds: [String], banner: String? = nil) {
        let ids = sessionIds.filter { !$0.isEmpty }
        guard !ids.isEmpty else { return }
        Haptics.light()
        let marks = ids.map { ClearMark(sessionId: $0, sequence: 0) }
        for id in ids {
            localClearedCursors["\(deviceId):\(id)"] = 0
        }
        db.saveKV(localClearedCursors, forKey: "cleared_cursors")
        invalidateAllProjections()
        if let banner { showBanner(banner) }
        guard let sPath = spacePath else { return }
        let payload = ClearSyncRequest(deviceId: deviceId, items: marks)
        Task {
            try? await bridge.requestVoid("POST", path: "\(sPath)/cleared", body: payload)
        }
    }

    func markSessionsRead(deviceId: String, marks: [ReadMark], banner: String? = nil) {
        let filtered = marks.filter { mark in
            guard !mark.sessionId.isEmpty, mark.sequence > 0 else { return false }
            let key = "\(deviceId):\(mark.sessionId)"
            let current = max(
                localReadCursors[key] ?? 0,
                hubReadCursors[deviceId]?[mark.sessionId] ?? 0
            )
            return mark.sequence > current
        }
        guard !filtered.isEmpty else { return }

        for mark in filtered {
            let key = "\(deviceId):\(mark.sessionId)"
            localReadCursors[key] = max(localReadCursors[key] ?? 0, mark.sequence)
        }
        db.saveKV(localReadCursors, forKey: "read_cursors")
        invalidateAllProjections()

        if let banner {
            showBanner(banner)
        }

        guard let sPath = spacePath else { return }
        let payload = ReadSyncRequest(deviceId: deviceId, items: filtered)
        Task {
            try? await bridge.requestVoid("POST", path: hasNativeOwner(deviceId) ? "\(sPath)/nodes/\(deviceId)/read" : "\(sPath)/read", body: payload)
        }
    }

    func markAgentRead(_ row: AgentFeedRow) {
        guard !row.unreadSessionMarks.isEmpty else { return }
        Haptics.light()
        markSessionsRead(
            deviceId: row.device.id,
            marks: row.unreadSessionMarks,
            banner: "「\(row.name)」已标为已读并同步到桌面"
        )
    }

    func markAllRead(deviceId: String? = nil) {
        var grouped: [String: [ReadMark]] = [:]
        for row in cachedFeedRows where !row.unreadSessionMarks.isEmpty {
            if let deviceId, row.device.id != deviceId { continue }
            grouped[row.device.id, default: []].append(contentsOf: row.unreadSessionMarks)
        }
        guard !grouped.isEmpty else { return }
        Haptics.medium()
        for (devId, marks) in grouped {
            markSessionsRead(deviceId: devId, marks: marks)
        }
        if let deviceId, let name = hostDevices.first(where: { $0.id == deviceId })?.name {
            showBanner("「\(name)」已全部标为已读并同步至桌面")
        } else {
            showBanner("全部已读状态已同步至桌面")
        }
    }

    // MARK: - Pinning

    func isPinned(_ rowId: String) -> Bool {
        pinnedAgentKeys.contains(rowId)
    }

    func togglePin(_ rowId: String) {
        Haptics.light()
        if let idx = pinnedAgentKeys.firstIndex(of: rowId) {
            pinnedAgentKeys.remove(at: idx)
        } else {
            pinnedAgentKeys.insert(rowId, at: 0)
        }
        UserDefaults.standard.set(pinnedAgentKeys, forKey: "lever.pinnedAgents")
        invalidateAllProjections()
    }
}
