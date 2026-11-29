import Foundation

extension LeverStore {
    // MARK: - Sync Engine (Change-Gated + Backend Progressive Pagination)

    func refreshAll(silent: Bool = false) async {
        guard isPaired, !inFlightRefresh else { return }
        let revision = workspaceRevision
        inFlightRefresh = true
        if !silent { isSyncing = true }
        defer {
            if revision == workspaceRevision { inFlightRefresh = false; isSyncing = false }
        }

        do {
            let me: AccountInfo = try await bridge.request("GET", path: "/api/me")
            guard revision == workspaceRevision else { return }
            if account != me {
                account = me
                db.saveKV(me, forKey: "account")
            }

            guard let sPath = spacePath else { return }

            var projectionsDirty = false

            let fetchedDevices: [DeviceInfo] = try await bridge.request("GET", path: "\(sPath)/devices")
            guard revision == workspaceRevision else { return }
            let devicesProjectionChanged = devices.count != fetchedDevices.count
                || zip(devices, fetchedDevices).contains { !$0.isProjectionEqual(to: $1) }
            if devicesProjectionChanged {
                let oldIds = Set(hostDevices.map(\.id))
                devices = fetchedDevices
                db.saveKV(fetchedDevices, forKey: "devices")
                let activeIds = Set(hostDevices.map(\.id))
                for removedId in oldIds.subtracting(activeIds) {
                    liveRunsByDevice[removedId] = nil
                    overviewRunsByDevice.removeValue(forKey: removedId)
                    let removedPrefix = "\(removedId):"
                    comparisonResultsByKey = comparisonResultsByKey.filter { !$0.key.hasPrefix(removedPrefix) }
                    comparisonErrorByKey = comparisonErrorByKey.filter { !$0.key.hasPrefix(removedPrefix) }
                    for old in indexByDevice[removedId] ?? [] where old.kind == "chat" {
                        forgetHistory(device: removedId, chat: old.id)
                    }
                    indexByDevice.removeValue(forKey: removedId)
                    privateIndexByDevice.removeValue(forKey: removedId)
                    indexCursors.removeValue(forKey: removedId)
                    providersByDevice.removeValue(forKey: removedId)
                    starredModelsByDevice.removeValue(forKey: removedId)
                    removeComposerDrafts(forDevice: removedId)
                    removeLastExitedChats(forDevice: removedId)
                    removeAgentOrderState(forDevice: removedId)
                    let devPrefix = "\(removedId):"
                    let hadAgentSel = rememberedSelectionsByAgent.keys.contains { $0.hasPrefix(devPrefix) }
                    if hadAgentSel {
                        rememberedSelectionsByAgent = rememberedSelectionsByAgent.filter { !$0.key.hasPrefix(devPrefix) }
                        db.saveKV(rememberedSelectionsByAgent, forKey: "composer_selections")
                    }
                    let hadSessSel = rememberedSelectionsBySession.keys.contains { $0.hasPrefix(devPrefix) }
                    if hadSessSel {
                        rememberedSelectionsBySession = rememberedSelectionsBySession.filter { !$0.key.hasPrefix(devPrefix) }
                        db.saveKV(rememberedSelectionsBySession, forKey: "composer_session_selections")
                    }
                    db.deleteScope("index:\(removedId)")
                    db.deleteScope("priv:\(removedId)")
                    db.deleteKV("index_cursor:\(removedId)")
                }
                projectionsDirty = true
            }

            if !isDirectMode {
                if let cursors: [String: [String: Int64]] = try? await bridge.request("GET", path: "\(sPath)/read"),
                   hubReadCursors != cursors {
                    hubReadCursors = cursors
                    db.saveKV(cursors, forKey: "hub_read_cursors")
                    projectionsDirty = true
                }
                if let cleared: [String: [String: Int64]] = try? await bridge.request("GET", path: "\(sPath)/cleared"),
                   hubClearedCursors != cleared {
                    hubClearedCursors = cleared
                    db.saveKV(cleared, forKey: "hub_cleared_cursors")
                    projectionsDirty = true
                }
                if let fetchedTasks: [SharedTask] = try? await bridge.request("GET", path: "\(sPath)/tasks"),
                   tasks != fetchedTasks {
                    tasks = fetchedTasks
                }
            }

            for host in hostDevices where !host.revoked {
                guard revision == workspaceRevision else { return }
                let changed = await syncDeviceIndex(deviceId: host.id, spacePath: sPath)
                if changed { projectionsDirty = true }
            }

            guard revision == workspaceRevision else { return }
            if projectionsDirty {
                invalidateAllProjections()
            }

            if let key = activeChatKey {
                if let tid = activeTopicId,
                   let parsed = parseChatKey(key) {
                    await refreshTopic(
                        deviceId: parsed.deviceId,
                        chatId: parsed.chatId,
                        isPrivate: parsed.isPrivate,
                        topicId: tid,
                        spacePath: sPath,
                        showLoading: false
                    )
                } else {
                    await refreshChatByKey(key, spacePath: sPath, showLoading: false)
                }
            } else if projectionsDirty || prefetchedTopicKeys.isEmpty {
                scheduleHotTopicPrefetch(spacePath: sPath)
            }

            openPendingActivity()
            consumePendingPushNotice()
            updateLiveActivity()
            if !silent || projectionsDirty || lastSyncAt == nil {
                lastSyncAt = Date()
            }
            if errorMessage != nil {
                errorMessage = nil
            }
        } catch {
            if !silent && revision == workspaceRevision && !(error is CancellationError) {
                errorMessage = error.localizedDescription
            }
        }
    }

    func hasNativeOwner(_ deviceId: String) -> Bool {
        guard let node = devices.first(where: { $0.id == deviceId })?.node else { return false }
        return node.supportsChat && ["chat", "workspace", "admin"].contains(node.accessLevel)
    }

    private struct HistoryPage {
        let records: [ArchiveRecord]
        let queuedRuns: [ArchiveRecord]
        let comparisons: [ComparisonRecord]
        let hasMore: Bool?
        let nextBefore: Int64?
        let minEntrySequence: Int64?
    }

    private func ownerHistory(device: String, space: String, chat: String, topic: String? = nil, before: Int64? = nil, after: Int64 = 0, legacy: String) async throws -> HistoryPage {
        guard hasNativeOwner(device) else {
            let records: [ArchiveRecord] = try await bridge.request("GET", path: legacy)
            return HistoryPage(records: records, queuedRuns: [], comparisons: [], hasMore: nil, nextBefore: nil, minEntrySequence: nil)
        }
        let resource = topic.map { "sessions/\($0)/runs" } ?? "chats/\(chat)"
        var path = "\(space)/nodes/\(device)/\(resource)?limit=\(pageSize)&before=\(before ?? 0)&steps=lazy"
        if after > 0 {
            path += "&after=\(after)"
        }
        do {
            let page: PeerHistory = try await bridge.request("GET", path: path)
            let minEntry = page.entries?.compactMap(\.sequence).filter { $0 > 0 }.min()
            return HistoryPage(
                records: page.records,
                queuedRuns: page.queuedRecords,
                comparisons: page.comparisons ?? [],
                hasMore: page.hasMore,
                nextBefore: page.nextBefore,
                minEntrySequence: minEntry
            )
        } catch {
            if case LeverCoreError.http(let code, _) = error, [401,403,404].contains(code) {
                forgetHistory(device: device, chat: chat)
            }
            throw error
        }
    }

    func submit(_ intent: CommandIntent, space: String) async throws -> InboxItem {
        guard hasNativeOwner(intent.deviceId) else { return try await bridge.request("POST", path: "\(space)/commands", body: intent) }
        var path: String
        switch intent.kind {
        case "send": path = "messages"
        case "answer": path = "requests/\(intent.requestId ?? "")/answer"
        case "cancel_request_timeout": path = "requests/\(intent.requestId ?? "")/cancel-timeout"
        case "allow_run": path = "runs/\(intent.runId ?? "")/approvals"
        case "queue_action": path = "runs/\(intent.runId ?? "")/queue"
        case "stop": path = "runs/\(intent.runId ?? "")/stop"
        case "pause": path = "runs/\(intent.runId ?? "")/pause"
        case "retry": path = "runs/\(intent.runId ?? "")/retry"
        case "resume": path = "runs/\(intent.runId ?? "")/resume"
        case "resolve_unknown": path = "runs/\(intent.runId ?? "")/resolve"
        case "resume_queue": path = "sessions/\(intent.sessionId ?? "")/queue/resume"
        default: throw LeverCoreError.message("此设备不支持该操作")
        }
        let base = "\(space)/nodes/\(intent.deviceId)"
        do {
            let receipt: CommandReceipt = try await bridge.request("POST", path: "\(base)/\(path)", body: PeerCommandBody(intent: intent))
            return InboxItem(intent: intent, receipt: receipt)
        } catch {
            if let receipt: CommandReceipt = try? await bridge.request("GET", path: "\(base)/commands/\(intent.id)") {
                return InboxItem(intent: intent, receipt: receipt)
            }
            throw error
        }
    }

    private func forgetHistory(device: String, chat: String) {
        for isPrivate in [false, true] {
            let key = chatKey(deviceId: device, chatId: chat, isPrivate: isPrivate)
            let topicPrefix = "\(key)|"
            chatRecordsByKey.removeValue(forKey: key)
            chatCursorsByKey.removeValue(forKey: key)
            queuedRunsByChatKey.removeValue(forKey: key)
            queuedRunsByTopicKey = queuedRunsByTopicKey.filter { !$0.key.hasPrefix(topicPrefix) }
            comparisonsByChatKey.removeValue(forKey: key)
            hasMoreMainByKey.removeValue(forKey: key)
            chatNextBeforeByKey.removeValue(forKey: key)
            loadedTailKeys.remove(key)
            loadedTailKeys = loadedTailKeys.filter { !$0.hasPrefix(topicPrefix) }
            hasMoreTopicByKey = hasMoreTopicByKey.filter { !$0.key.hasPrefix(topicPrefix) }
            topicNextBeforeByKey = topicNextBeforeByKey.filter { !$0.key.hasPrefix(topicPrefix) }
            db.deleteScope("chat:\(key)")
            db.deleteKV("chat_cursor:\(key)")
            invalidateChatCache(forKey: key)
        }
    }

    private struct LiveRunOverlayKey: Equatable, Comparable {
        let sessionId: String
        let status: String
        let pendingCount: Int

        static func < (lhs: Self, rhs: Self) -> Bool {
            if lhs.sessionId != rhs.sessionId { return lhs.sessionId < rhs.sessionId }
            if lhs.status != rhs.status { return lhs.status < rhs.status }
            return lhs.pendingCount < rhs.pendingCount
        }
    }

    private func liveRunOverlaySignature(_ runs: [ArchiveRecord]?) -> [LiveRunOverlayKey] {
        guard let runs, !runs.isEmpty else { return [] }
        return runs.compactMap { run in
            guard run.superseded != true, let sid = run.sessionId, !sid.isEmpty else { return nil }
            let st = run.status ?? ""
            let pending = run.pendingCount ?? 0
            guard blocksClearingRunStatus(st) || pending > 0 else { return nil }
            return LiveRunOverlayKey(sessionId: sid, status: st, pendingCount: pending)
        }.sorted()
    }

    private func syncDeviceIndex(deviceId: String, spacePath: String) async -> Bool {
        if hasNativeOwner(deviceId) {
            do {
                let index: PeerIndex = try await bridge.request("GET", path: "\(spacePath)/nodes/\(deviceId)/overview?progress=1")
                let prevOverlaySig = liveRunOverlaySignature(liveRunsByDevice[deviceId])
                liveRunsByDevice[deviceId] = index.activeRuns ?? []
                let nextOverviewRuns = (index.runs ?? []).map(\.record)
                let overviewRunsChanged = overviewRunsByDevice[deviceId] != nextOverviewRuns
                if overviewRunsChanged {
                    overviewRunsByDevice[deviceId] = nextOverviewRuns
                }
                if var active = index.activeRuns {
                    let activeIDs = Set(active.map(\.id))
                    let vanished = trackedActiveRunsByKey.values
                        .filter { $0.deviceId == deviceId && !activeIDs.contains($0.runId) }
                        .prefix(3)
                    for meta in vanished where index.chats?.contains(where: { $0.id == meta.chatId }) == true {
                        if let detail: PeerHistory.RunEnvelope = try? await bridge.request("GET", path: "\(spacePath)/nodes/\(deviceId)/runs/\(urlEncode(meta.runId))") {
                            active.append(detail.run.record)
                        }
                    }
                    liveRunsByDevice[deviceId] = active
                }
                let nextOverlaySig = liveRunOverlaySignature(liveRunsByDevice[deviceId])
                let rows = sortRecords(index.records)
                let changed = indexByDevice[deviceId] != rows
                    || !(privateIndexByDevice[deviceId] ?? []).isEmpty
                    || prevOverlaySig != nextOverlaySig
                    || overviewRunsChanged
                if changed {
                    let visible = Set(rows.filter { $0.kind == "chat" }.map(\.id))
                    for old in indexByDevice[deviceId] ?? [] where old.kind == "chat" && !visible.contains(old.id) {
                        forgetHistory(device: deviceId, chat: old.id)
                    }
                    indexByDevice[deviceId] = rows
                    privateIndexByDevice[deviceId] = []
                    db.replaceScopeRecords(scope: "index:\(deviceId)", records: rows)
                    db.replaceScopeRecords(scope: "priv:\(deviceId)", records: [])
                    db.deleteKV("index_cursor:\(deviceId)")
                }
                return changed
            } catch {
                if case LeverCoreError.http(let code, _) = error, [401,403,404].contains(code) {
                    liveRunsByDevice[deviceId] = nil
                    overviewRunsByDevice.removeValue(forKey: deviceId)
                    for old in indexByDevice[deviceId] ?? [] where old.kind == "chat" { forgetHistory(device: deviceId, chat: old.id) }
                    let changed = !(indexByDevice[deviceId] ?? []).isEmpty || !(privateIndexByDevice[deviceId] ?? []).isEmpty
                    indexByDevice[deviceId] = []; privateIndexByDevice[deviceId] = []
                    db.deleteScope("index:\(deviceId)"); db.deleteScope("priv:\(deviceId)")
                    db.deleteKV("index_cursor:\(deviceId)")
                    return changed
                }
                return false
            }
        }
        var didChange = false
        let prev = indexCursors[deviceId]
        var path = "\(spacePath)/archive/\(deviceId)?sync=1"
        if let prev, !prev.epoch.isEmpty {
            path += "&epoch=\(urlEncode(prev.epoch))&version=\(prev.version)&stream=\(urlEncode(prev.stream))"
        }
        if let page: ArchivePage = try? await bridge.request("GET", path: path) {
            if page.full || !page.changes.isEmpty {
                let merged = applyArchivePage(existing: indexByDevice[deviceId] ?? [], page: page)
                if indexByDevice[deviceId] != merged {
                    indexByDevice[deviceId] = merged
                    if page.full {
                        db.replaceScopeRecords(scope: "index:\(deviceId)", records: merged)
                    } else {
                        let upserts = page.changes.filter { !$0.deleted }.map(\.record)
                        let deletes = page.changes.filter(\.deleted).map { (kind: $0.record.kind, id: $0.record.id) }
                        if !upserts.isEmpty {
                            db.upsertRecords(scope: "index:\(deviceId)", records: upserts)
                        }
                        if !deletes.isEmpty {
                            db.deleteRecords(scope: "index:\(deviceId)", keys: deletes)
                        }
                    }
                    didChange = true
                }
            }
            if indexCursors[deviceId] != page.cursor {
                indexCursors[deviceId] = page.cursor
                db.saveKV(page.cursor, forKey: "index_cursor:\(deviceId)")
            }
        }

        if let priv: [ArchiveRecord] = try? await bridge.request("GET", path: "\(spacePath)/private-archive/\(deviceId)") {
            let sortedPriv = sortRecords(priv)
            if privateIndexByDevice[deviceId] != sortedPriv {
                privateIndexByDevice[deviceId] = sortedPriv
                db.replaceScopeRecords(scope: "priv:\(deviceId)", records: sortedPriv)
                didChange = true
            }
        }
        return didChange
    }

    // MARK: - Paginated Chat & Topic Loading

    func chatKey(deviceId: String, chatId: String, isPrivate: Bool) -> String {
        "\(deviceId)|\(chatId)|\(isPrivate ? "1" : "0")"
    }

    func topicPageKey(chatKey: String, topicId: String) -> String {
        "\(chatKey)|\(topicId)"
    }

    func parseChatKey(_ key: String) -> (deviceId: String, chatId: String, isPrivate: Bool)? {
        let parts = key.split(separator: "|", maxSplits: 2).map(String.init)
        guard parts.count == 3 else { return nil }
        return (parts[0], parts[1], parts[2] == "1")
    }

    func isLoadingChat(deviceId: String, chatId: String, isPrivate: Bool) -> Bool {
        loadingChatKeys.contains(chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate))
    }

    func isLoadingTopic(deviceId: String, chatId: String, isPrivate: Bool, topicId: String) -> Bool {
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        return loadingTopicKeys.contains(topicPageKey(chatKey: key, topicId: topicId))
    }

    func isLoadingOlderChat(deviceId: String, chatId: String, isPrivate: Bool) -> Bool {
        loadingOlderKeys.contains(chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate))
    }

    func isLoadingOlderTopic(deviceId: String, chatId: String, isPrivate: Bool, topicId: String) -> Bool {
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        return loadingOlderKeys.contains(topicPageKey(chatKey: key, topicId: topicId))
    }

    func chatLoadError(deviceId: String, chatId: String, isPrivate: Bool) -> String? {
        chatLoadErrorByKey[chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)]
    }

    func topicLoadError(deviceId: String, chatId: String, isPrivate: Bool, topicId: String) -> String? {
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        return chatLoadErrorByKey[topicPageKey(chatKey: key, topicId: topicId)]
    }

    func hasMoreMainRuns(deviceId: String, chatId: String, isPrivate: Bool) -> Bool {
        hasMoreMainByKey[chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)] ?? false
    }

    func hasMoreTopicRuns(deviceId: String, chatId: String, isPrivate: Bool, topicId: String) -> Bool {
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        return hasMoreTopicByKey[topicPageKey(chatKey: key, topicId: topicId)] ?? false
    }

    func chatContiguousMinSequence(deviceId: String, chatId: String, isPrivate: Bool) -> Int64? {
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        guard hasMoreMainByKey[key] == true, let floor = chatNextBeforeByKey[key], floor > 0 else { return nil }
        return floor
    }

    func topicContiguousMinSequence(deviceId: String, chatId: String, isPrivate: Bool, topicId: String) -> Int64? {
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        let tKey = topicPageKey(chatKey: key, topicId: topicId)
        guard hasMoreTopicByKey[tKey] == true, let floor = topicNextBeforeByKey[tKey], floor > 0 else { return nil }
        return floor
    }

    func loadChat(deviceId: String, chatId: String, isPrivate: Bool) async {
        let revision = workspaceRevision
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        activeChatKey = key
        chatLoadErrorByKey.removeValue(forKey: key)

        // Read the indexed tail before requesting the next Owner page.
        if chatRecordsByKey[key] == nil {
            let scope = "chat:\(key)"
            let cachedRecords = await db.loadChatTailRecordsAsync(scope: scope, topicId: nil, runLimit: pageSize * 2)
            guard revision == workspaceRevision else { return }
            if chatRecordsByKey[key] == nil && !cachedRecords.isEmpty {
                chatRecordsByKey[key] = sortRecords(cachedRecords)
                invalidateChatCache(forKey: key)
                prewarmMarkdown(from: cachedRecords)
            }
        }

        guard let sPath = spacePath else { return }
        await refreshChatByKey(key, spacePath: sPath, showLoading: true)
    }

    private func deltaAfterSequence(for runs: [ArchiveRecord]) -> Int64 {
        guard !runs.isEmpty else { return 0 }
        let activeSeqs = runs
            .filter { isActiveRunStatus($0.status) || $0.status == "queued" }
            .compactMap(\.sequence)
        if let oldestActive = activeSeqs.min() {
            return max(0, oldestActive - 1)
        }
        return runs.compactMap(\.sequence).max() ?? 0
    }

    private func prewarmMarkdown(from records: [ArchiveRecord]) {
        var texts: [String] = []
        texts.reserveCapacity(records.count * 2)
        for r in records where r.kind == "run" && !isActiveRunStatus(r.status) {
            if let t = r.text, !t.isEmpty { texts.append(t) }
            for item in r.items ?? [] where item.kind == "text" {
                if let t = item.text, !t.isEmpty { texts.append(t) }
            }
        }
        CachedMarkdownParser.shared.prewarm(texts)
    }

    func refreshChatByKey(_ key: String, spacePath overridePath: String? = nil, showLoading: Bool = false) async {
        guard let sPath = overridePath ?? spacePath,
              let parsed = parseChatKey(key) else { return }

        if showLoading {
            loadingChatKeys.insert(key)
        }
        defer {
            if showLoading {
                loadingChatKeys.remove(key)
            }
        }

        var afterSeq: Int64 = 0
        if loadedTailKeys.contains(key), let existing = chatRecordsByKey[key] {
            let mainSessId = existing.first(where: { $0.kind == "session" && $0.type == "main" })?.id
            let mainRuns = existing.filter { $0.kind == "run" && $0.sessionId == mainSessId && $0.superseded != true }
            afterSeq = deltaAfterSequence(for: mainRuns)
        }

        let endpoint = parsed.isPrivate ? "private-archive" : "archive"
        var path = "\(sPath)/\(endpoint)/\(parsed.deviceId)?chat=\(urlEncode(parsed.chatId))&limit=\(pageSize)&steps=lazy"
        if afterSeq > 0 {
            path += "&after=\(afterSeq)"
        }

        do {
            let page = try await ownerHistory(device: parsed.deviceId, space: sPath, chat: parsed.chatId, after: afterSeq, legacy: path)
            let incoming = page.records
            prewarmMarkdown(from: incoming)
            var chatChanged = false
            let merged = mergeRecords(existing: chatRecordsByKey[key] ?? [], incoming: incoming)
            if chatRecordsByKey[key] != merged {
                chatRecordsByKey[key] = merged
                chatChanged = true
                db.upsertRecords(scope: "chat:\(key)", records: incoming)
            }
            if hasNativeOwner(parsed.deviceId) {
                let sortedQueued = page.queuedRuns.sorted { ($0.sequence ?? 0) < ($1.sequence ?? 0) }
                if queuedRunsByChatKey[key] != sortedQueued {
                    queuedRunsByChatKey[key] = sortedQueued
                    chatChanged = true
                }
                let mergedComps = mergeComparisons(existing: comparisonsByChatKey[key] ?? [], incoming: page.comparisons)
                if comparisonsByChatKey[key] != mergedComps {
                    comparisonsByChatKey[key] = mergedComps
                    chatChanged = true
                }
            }
            reconcilePendingSends(deviceId: parsed.deviceId, chatId: parsed.chatId, isPrivate: parsed.isPrivate)
            if chatChanged {
                invalidateChatCache(forKey: key)
                drawerDataCache.removeAll(keepingCapacity: true)
            }
            if key == activeChatKey, let comps = comparisonsByChatKey[key], !comps.isEmpty {
                refreshActiveComparisons(deviceId: parsed.deviceId, comparisons: comps)
            }
            if chatLoadErrorByKey[key] != nil {
                chatLoadErrorByKey.removeValue(forKey: key)
            }
            let nextStream = parsed.isPrivate ? "lan" : (indexCursors[parsed.deviceId]?.stream ?? "hub")
            if chatRouteStreamByKey[key] != nextStream {
                chatRouteStreamByKey[key] = nextStream
            }
            let wasInitialTail = !loadedTailKeys.contains(key)
            loadedTailKeys.insert(key)

            let deltaHasGap = !wasInitialTail
                && afterSeq > 0
                && page.hasMore == true
                && (page.minEntrySequence ?? 0) > afterSeq

            if wasInitialTail || hasMoreMainByKey[key] == nil || deltaHasGap {
                if let explicitMore = page.hasMore {
                    if explicitMore,
                       let cursor = page.minEntrySequence
                        ?? incoming.filter({ $0.kind == "run" && $0.superseded != true }).compactMap(\.sequence).min(),
                       cursor > 1 {
                        hasMoreMainByKey[key] = true
                        chatNextBeforeByKey[key] = cursor
                    } else {
                        hasMoreMainByKey[key] = false
                        chatNextBeforeByKey.removeValue(forKey: key)
                    }
                } else {
                    let mainSessId = incoming.first(where: { $0.kind == "session" && $0.type == "main" })?.id
                        ?? merged.first(where: { $0.kind == "session" && $0.type == "main" })?.id
                    if let mainSessId {
                        let mainRuns = incoming.filter { $0.kind == "run" && $0.sessionId == mainSessId && $0.superseded != true }
                        let minSeq = mainRuns.compactMap(\.sequence).min() ?? 0
                        let more = mainRuns.count >= pageSize && minSeq > 1
                        hasMoreMainByKey[key] = more
                        if more {
                            chatNextBeforeByKey[key] = minSeq
                        } else {
                            chatNextBeforeByKey.removeValue(forKey: key)
                        }
                    } else {
                        hasMoreMainByKey[key] = false
                        chatNextBeforeByKey.removeValue(forKey: key)
                    }
                }
            }
        } catch {
            if showLoading {
                chatLoadErrorByKey[key] = error.localizedDescription
            }
        }
    }

    func loadOlderChatRuns(deviceId: String, chatId: String, isPrivate: Bool) async {
        guard let sPath = spacePath else { return }
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        guard !loadingOlderKeys.contains(key) else { return }

        let snapshot = timelineSnapshot(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        guard let oldestSeq = chatNextBeforeByKey[key] ?? snapshot.oldestMainSequence, oldestSeq > 1 else {
            hasMoreMainByKey[key] = false
            chatNextBeforeByKey.removeValue(forKey: key)
            return
        }

        loadingOlderKeys.insert(key)
        defer { loadingOlderKeys.remove(key) }

        let endpoint = isPrivate ? "private-archive" : "archive"
        let path = "\(sPath)/\(endpoint)/\(deviceId)?chat=\(urlEncode(chatId))&before=\(oldestSeq)&limit=\(pageSize)&steps=lazy"
        do {
            let page = try await ownerHistory(device: deviceId, space: sPath, chat: chatId, before: oldestSeq, legacy: path)
            let incoming = page.records
            prewarmMarkdown(from: incoming)
            let mainId = snapshot.mainSession?.id
            let olderMainRuns = incoming.filter {
                $0.kind == "run" && $0.sessionId == mainId && $0.superseded != true && ($0.sequence ?? Int64.max) < oldestSeq
            }
            let merged = mergeRecords(existing: chatRecordsByKey[key] ?? [], incoming: incoming)
            var changed = false
            if chatRecordsByKey[key] != merged {
                chatRecordsByKey[key] = merged
                changed = true
                db.upsertRecords(scope: "chat:\(key)", records: incoming)
            }
            if !page.comparisons.isEmpty {
                let mergedComps = mergeComparisons(existing: comparisonsByChatKey[key] ?? [], incoming: page.comparisons)
                if comparisonsByChatKey[key] != mergedComps {
                    comparisonsByChatKey[key] = mergedComps
                    changed = true
                }
            }
            if changed {
                invalidateChatCache(forKey: key)
                drawerDataCache.removeAll(keepingCapacity: true)
            }
            if let explicitMore = page.hasMore {
                let nextCursor = page.minEntrySequence
                    ?? incoming.filter { $0.kind == "run" && $0.superseded != true && ($0.sequence ?? Int64.max) < oldestSeq }.compactMap(\.sequence).min()
                if explicitMore, let nextCursor, nextCursor > 1, nextCursor < oldestSeq {
                    hasMoreMainByKey[key] = true
                    chatNextBeforeByKey[key] = nextCursor
                } else {
                    hasMoreMainByKey[key] = false
                    chatNextBeforeByKey.removeValue(forKey: key)
                }
            } else {
                let minReturned = olderMainRuns.compactMap(\.sequence).min() ?? 0
                if olderMainRuns.count < pageSize || minReturned <= 1 || minReturned >= oldestSeq {
                    hasMoreMainByKey[key] = false
                    chatNextBeforeByKey.removeValue(forKey: key)
                } else {
                    chatNextBeforeByKey[key] = minReturned
                }
            }
        } catch {
            chatLoadErrorByKey[key] = error.localizedDescription
        }
    }

    func loadTopic(deviceId: String, chatId: String, isPrivate: Bool, topicId: String) async {
        let revision = workspaceRevision
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        let tKey = topicPageKey(chatKey: key, topicId: topicId)
        activeChatKey = key
        activeTopicId = topicId
        chatLoadErrorByKey.removeValue(forKey: tKey)

        // Hydrate focused topic tail from SQLite WAL even if main chat already hydrated a preview slice
        if !loadedTailKeys.contains(tKey) {
            let scope = "chat:\(key)"
            let cachedRecords = await db.loadChatTailRecordsAsync(scope: scope, topicId: topicId, runLimit: pageSize * 2)
            guard revision == workspaceRevision else { return }
            if !cachedRecords.isEmpty {
                let merged = mergeRecords(existing: chatRecordsByKey[key] ?? [], incoming: cachedRecords)
                if chatRecordsByKey[key] != merged {
                    chatRecordsByKey[key] = merged
                    invalidateChatCache(forKey: key)
                    prewarmMarkdown(from: cachedRecords)
                }
            }
        }

        guard let sPath = spacePath else { return }
        await refreshTopic(
            deviceId: deviceId,
            chatId: chatId,
            isPrivate: isPrivate,
            topicId: topicId,
            spacePath: sPath,
            showLoading: true
        )
    }

    func refreshTopic(
        deviceId: String,
        chatId: String,
        isPrivate: Bool,
        topicId: String,
        spacePath overridePath: String? = nil,
        showLoading: Bool = false
    ) async {
        guard let sPath = overridePath ?? spacePath else { return }
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        let tKey = topicPageKey(chatKey: key, topicId: topicId)

        if showLoading {
            loadingTopicKeys.insert(tKey)
        }
        defer {
            if showLoading {
                loadingTopicKeys.remove(tKey)
            }
        }

        var afterSeq: Int64 = 0
        if loadedTailKeys.contains(tKey), let existing = chatRecordsByKey[key] {
            let topicRuns = existing.filter { $0.kind == "run" && $0.sessionId == topicId && $0.superseded != true }
            afterSeq = deltaAfterSequence(for: topicRuns)
        }

        let endpoint = isPrivate ? "private-archive" : "archive"
        var path = "\(sPath)/\(endpoint)/\(deviceId)?chat=\(urlEncode(chatId))&session=\(urlEncode(topicId))&limit=\(pageSize)&steps=lazy"
        if afterSeq > 0 {
            path += "&after=\(afterSeq)"
        }

        do {
            let page = try await ownerHistory(device: deviceId, space: sPath, chat: chatId, topic: topicId, after: afterSeq, legacy: path)
            let incoming = page.records
            prewarmMarkdown(from: incoming)
            var topicChanged = false
            let merged = mergeRecords(existing: chatRecordsByKey[key] ?? [], incoming: incoming)
            if chatRecordsByKey[key] != merged {
                chatRecordsByKey[key] = merged
                topicChanged = true
                db.upsertRecords(scope: "chat:\(key)", records: incoming)
            }
            if hasNativeOwner(deviceId) {
                let sortedQueued = page.queuedRuns.sorted { ($0.sequence ?? 0) < ($1.sequence ?? 0) }
                if queuedRunsByTopicKey[tKey] != sortedQueued {
                    queuedRunsByTopicKey[tKey] = sortedQueued
                    topicChanged = true
                }
            }
            reconcilePendingSends(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
            if topicChanged {
                invalidateChatCache(forKey: key)
                drawerDataCache.removeAll(keepingCapacity: true)
            }
            if chatLoadErrorByKey[tKey] != nil {
                chatLoadErrorByKey.removeValue(forKey: tKey)
            }
            let wasInitialTail = !loadedTailKeys.contains(tKey)
            loadedTailKeys.insert(tKey)

            let topicRuns = incoming.filter { $0.kind == "run" && $0.sessionId == topicId && $0.superseded != true }
            let deltaHasGap = !wasInitialTail
                && afterSeq > 0
                && topicRuns.count >= pageSize
                && (page.nextBefore ?? 0) > afterSeq

            if wasInitialTail || hasMoreTopicByKey[tKey] == nil || deltaHasGap {
                let minSeq = topicRuns.compactMap(\.sequence).min() ?? 0
                if let explicitNext = page.nextBefore, explicitNext > 0 {
                    topicNextBeforeByKey[tKey] = explicitNext
                    hasMoreTopicByKey[tKey] = true
                } else if topicRuns.count >= pageSize && minSeq > 1 {
                    topicNextBeforeByKey[tKey] = minSeq
                    hasMoreTopicByKey[tKey] = true
                } else {
                    topicNextBeforeByKey.removeValue(forKey: tKey)
                    hasMoreTopicByKey[tKey] = false
                }
            }
        } catch {
            if showLoading {
                chatLoadErrorByKey[tKey] = error.localizedDescription
            }
        }
    }

    // MARK: - Two-Stage Lazy Tool Steps Hydration

    func runStepsKey(deviceId: String, runId: String) -> String {
        "\(deviceId):\(runId)"
    }

    func runSteps(deviceId: String, runId: String) -> [RunItem]? {
        runStepsByKey[runStepsKey(deviceId: deviceId, runId: runId)]
    }

    func isLoadingRunSteps(deviceId: String, runId: String) -> Bool {
        loadingRunStepsKeys.contains(runStepsKey(deviceId: deviceId, runId: runId))
    }

    /// Lazily fetches intermediate tool/reasoning steps for a single run when the user taps
    /// `> N 个执行步骤`, caching the result in memory and SQLite WAL for 0ms re-expansion.
    func loadRunSteps(deviceId: String, runId: String, expectedCount: Int = 0) async {
        let revision = workspaceRevision
        let key = runStepsKey(deviceId: deviceId, runId: runId)
        let target = max(1, expectedCount)
        if let existing = runStepsByKey[key], existing.count >= target {
            return
        }
        if let cached = await db.steps(device: deviceId, run: runId), !cached.isEmpty {
            guard revision == workspaceRevision else { return }
            runStepsByKey[key] = cached
            if cached.count >= target {
                return
            }
        }
        guard !loadingRunStepsKeys.contains(key), let sPath = spacePath else { return }
        loadingRunStepsKeys.insert(key)
        defer { loadingRunStepsKeys.remove(key) }

        var fetched: [RunItem]?
        if hasNativeOwner(deviceId) {
            if let envelope: PeerHistory.RunEnvelope = try? await bridge.request(
                "GET",
                path: "\(sPath)/nodes/\(deviceId)/runs/\(urlEncode(runId))"
            ) {
                fetched = (envelope.run.items ?? []).filter { $0.kind != "text" && $0.kind != "user" }
            }
        }
        if fetched == nil {
            fetched = try? await bridge.request(
                "GET",
                path: "\(sPath)/runs/\(deviceId)/\(urlEncode(runId))/steps"
            )
        }
        guard revision == workspaceRevision else { return }
        if let steps = fetched {
            runStepsByKey[key] = steps
            if !steps.isEmpty {
                db.saveSteps(steps, device: deviceId, run: runId)
            }
        }
    }

    /// Quietly prefetches the top 3 unread/most-recent topics' latest tail page while on Home Feed
    /// so tapping into hot topics opens instantaneously (0ms wait) with pre-parsed Markdown.
    private func scheduleHotTopicPrefetch(spacePath: String) {
        var candidates: [(deviceId: String, chatId: String, isPrivate: Bool, topicId: String, tKey: String)] = []
        for row in cachedFeedRows {
            for cue in row.activeTopics {
                let cKey = chatKey(deviceId: row.device.id, chatId: cue.chatId, isPrivate: cue.isPrivate)
                let tKey = topicPageKey(chatKey: cKey, topicId: cue.id)
                guard !prefetchedTopicKeys.contains(tKey), !loadedTailKeys.contains(tKey) else { continue }
                candidates.append((row.device.id, cue.chatId, cue.isPrivate, cue.id, tKey))
                if candidates.count >= 3 { break }
            }
            if candidates.count >= 3 { break }
        }
        guard !candidates.isEmpty else { return }
        for item in candidates {
            prefetchedTopicKeys.insert(item.tKey)
        }
        Task(priority: .utility) { [weak self] in
            for item in candidates {
                guard let self, self.isPaired, self.activeChatKey == nil else { break }
                await self.refreshTopic(
                    deviceId: item.deviceId,
                    chatId: item.chatId,
                    isPrivate: item.isPrivate,
                    topicId: item.topicId,
                    spacePath: spacePath,
                    showLoading: false
                )
            }
        }
    }

    func loadOlderTopicRuns(deviceId: String, chatId: String, isPrivate: Bool, topicId: String) async {
        guard let sPath = spacePath else { return }
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        let tKey = topicPageKey(chatKey: key, topicId: topicId)
        guard !loadingOlderKeys.contains(tKey) else { return }

        let snapshot = timelineSnapshot(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        guard let topic = snapshot.topics.first(where: { $0.id == topicId }),
              let oldestSeq = topicNextBeforeByKey[tKey] ?? topic.oldestRunSequence,
              oldestSeq > 1 else {
            hasMoreTopicByKey[tKey] = false
            topicNextBeforeByKey.removeValue(forKey: tKey)
            return
        }

        loadingOlderKeys.insert(tKey)
        defer { loadingOlderKeys.remove(tKey) }

        let endpoint = isPrivate ? "private-archive" : "archive"
        let path = "\(sPath)/\(endpoint)/\(deviceId)?chat=\(urlEncode(chatId))&session=\(urlEncode(topicId))&before=\(oldestSeq)&limit=\(pageSize)&steps=lazy"
        do {
            let page = try await ownerHistory(device: deviceId, space: sPath, chat: chatId, topic: topicId, before: oldestSeq, legacy: path)
            let incoming = page.records
            prewarmMarkdown(from: incoming)
            let olderTopicRuns = incoming.filter {
                $0.kind == "run" && $0.sessionId == topicId && $0.superseded != true && ($0.sequence ?? Int64.max) < oldestSeq
            }
            let merged = mergeRecords(existing: chatRecordsByKey[key] ?? [], incoming: incoming)
            var changed = false
            if chatRecordsByKey[key] != merged {
                chatRecordsByKey[key] = merged
                changed = true
                db.upsertRecords(scope: "chat:\(key)", records: incoming)
            }
            if !page.comparisons.isEmpty {
                let mergedComps = mergeComparisons(existing: comparisonsByChatKey[key] ?? [], incoming: page.comparisons)
                if comparisonsByChatKey[key] != mergedComps {
                    comparisonsByChatKey[key] = mergedComps
                    changed = true
                }
            }
            if changed {
                invalidateChatCache(forKey: key)
                drawerDataCache.removeAll(keepingCapacity: true)
            }
            let minReturned = olderTopicRuns.compactMap(\.sequence).min() ?? 0
            if let explicitNext = page.nextBefore, explicitNext > 0, explicitNext < oldestSeq {
                topicNextBeforeByKey[tKey] = explicitNext
                hasMoreTopicByKey[tKey] = true
            } else if page.nextBefore == nil && olderTopicRuns.count >= pageSize && minReturned > 1 && minReturned < oldestSeq {
                topicNextBeforeByKey[tKey] = minReturned
                hasMoreTopicByKey[tKey] = true
            } else {
                topicNextBeforeByKey.removeValue(forKey: tKey)
                hasMoreTopicByKey[tKey] = false
            }
        } catch {
            chatLoadErrorByKey[tKey] = error.localizedDescription
        }
    }

    private func sortRecords(_ records: [ArchiveRecord]) -> [ArchiveRecord] {
        records.sorted { lhs, rhs in
            if lhs.kind != rhs.kind { return lhs.kind < rhs.kind }
            return lhs.id < rhs.id
        }
    }

    private func mergeRecords(existing: [ArchiveRecord], incoming: [ArchiveRecord]) -> [ArchiveRecord] {
        var map: [String: ArchiveRecord] = Dictionary(minimumCapacity: existing.count + incoming.count)
        for r in existing {
            map["\(r.kind):\(r.id)"] = r
        }
        for r in incoming {
            map["\(r.kind):\(r.id)"] = r
        }
        return sortRecords(Array(map.values))
    }

    private func applyArchivePage(existing: [ArchiveRecord], page: ArchivePage) -> [ArchiveRecord] {
        var map: [String: ArchiveRecord] = [:]
        if !page.full {
            for r in existing {
                map["\(r.kind):\(r.id)"] = r
            }
        }
        for change in page.changes {
            let k = "\(change.record.kind):\(change.record.id)"
            if change.deleted {
                map.removeValue(forKey: k)
            } else {
                map[k] = change.record
            }
        }
        return sortRecords(Array(map.values))
    }

    func restoreCachedWorkspace() async {
        localReadCursors = await db.loadKVAsync("read_cursors", as: [String: Int64].self) ?? [:]
        localClearedCursors = await db.loadKVAsync("cleared_cursors", as: [String: Int64].self) ?? [:]
        starredModelsByDevice = await db.loadKVAsync("starred_models", as: [String: [String: [String]]].self) ?? [:]
        providersByDevice = await db.loadKVAsync("providers_by_device", as: [String: [ProviderCatalog]].self) ?? [:]
        rememberedSelectionsByAgent = await db.loadKVAsync("composer_selections", as: [String: RememberedModelSelection].self) ?? [:]
        rememberedSelectionsBySession = await db.loadKVAsync("composer_session_selections", as: [String: RememberedSessionSelection].self) ?? [:]
        lastExitedChatByAgent = await db.loadKVAsync("last_exited_chat_by_agent", as: [String: String].self) ?? [:]
        composerDrafts = await db.loadKVAsync("composer_drafts", as: [String: ComposerDraft].self) ?? [:]
        account = await db.loadKVAsync("account", as: AccountInfo.self)
        devices = await db.loadKVAsync("devices", as: [DeviceInfo].self) ?? []
        hubReadCursors = await db.loadKVAsync("hub_read_cursors", as: [String: [String: Int64]].self) ?? [:]
        hubClearedCursors = await db.loadKVAsync("hub_cleared_cursors", as: [String: [String: Int64]].self) ?? [:]
        for dev in hostDevices {
            let idxRecords = await db.loadAllRecordsAsync(scope: "index:\(dev.id)")
            let idxCursor = await db.loadKVAsync("index_cursor:\(dev.id)", as: ArchiveCursor.self)
            if !idxRecords.isEmpty {
                indexByDevice[dev.id] = idxRecords
            }
            if let c = idxCursor {
                indexCursors[dev.id] = c
            }

            let privRecords = await db.loadAllRecordsAsync(scope: "priv:\(dev.id)")
            if !privRecords.isEmpty {
                privateIndexByDevice[dev.id] = privRecords
            }
        }
        invalidateAllProjections()
    }

    func startEventListener() {
        guard eventTask == nil else { return }
        eventTask = Task { [weak self] in
            guard let self else { return }
            for await ev in self.bridge.events() {
                if Task.isCancelled { break }
                switch ev.kind {
                case "refresh":
                    self.scheduleCoalescedRefresh()
                case "unpaired":
                    let removed = ev.payload.isEmpty ? nil : ev.payload
                    await self.reloadAfterUnpair(removed: removed)
                default:
                    break
                }
            }
        }
    }

    /// Coalesces rapid SSE refresh signals (e.g. token bursts during live streaming) into smooth ~4Hz updates.
    private func scheduleCoalescedRefresh() {
        refreshDebounceTask?.cancel()
        refreshDebounceTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: 220_000_000)
            guard !Task.isCancelled, let self else { return }
            await self.refreshAll(silent: true)
        }
    }

    func startPollingLoop() {
        pollTask?.cancel()
        pollTask = Task { [weak self] in
            while !Task.isCancelled {
                guard let self, self.isPaired else { break }
                let intervalNs: UInt64
                if self.cachedTotalRunning > 0 || self.cachedTotalPending > 0 {
                    intervalNs = 2_000_000_000
                } else if self.activeChatKey != nil {
                    intervalNs = 5_000_000_000
                } else {
                    intervalNs = self.isDirectMode ? 8_000_000_000 : 12_000_000_000
                }
                try? await Task.sleep(nanoseconds: intervalNs)
                if Task.isCancelled { break }
                await self.refreshAll(silent: true)
            }
        }
    }

    // MARK: - Comparisons Hydration

    func comparisonKey(deviceId: String, comparisonId: String) -> String {
        "\(deviceId):\(comparisonId)"
    }

    func comparisonResults(deviceId: String, comparisonId: String) -> [ComparisonResultItem] {
        comparisonResultsByKey[comparisonKey(deviceId: deviceId, comparisonId: comparisonId)] ?? []
    }

    func isLoadingComparison(deviceId: String, comparisonId: String) -> Bool {
        loadingComparisonKeys.contains(comparisonKey(deviceId: deviceId, comparisonId: comparisonId))
    }

    func comparisonError(deviceId: String, comparisonId: String) -> String? {
        comparisonErrorByKey[comparisonKey(deviceId: deviceId, comparisonId: comparisonId)]
    }

    private func mergeComparisons(existing: [ComparisonRecord], incoming: [ComparisonRecord]) -> [ComparisonRecord] {
        guard !incoming.isEmpty else { return existing }
        var map = Dictionary(uniqueKeysWithValues: existing.map { ($0.id, $0) })
        for comp in incoming {
            map[comp.id] = comp
        }
        return map.values.sorted {
            if $0.sequence != $1.sequence { return $0.sequence < $1.sequence }
            return $0.id < $1.id
        }
    }

    func loadComparisonResults(deviceId: String, comparisonId: String, silent: Bool = false) async {
        guard let sPath = spacePath, hasNativeOwner(deviceId) else { return }
        let key = comparisonKey(deviceId: deviceId, comparisonId: comparisonId)
        guard !loadingComparisonKeys.contains(key) else { return }
        if !silent {
            loadingComparisonKeys.insert(key)
        }
        defer {
            if !silent {
                loadingComparisonKeys.remove(key)
            }
        }
        do {
            let resp: PeerComparisonResponse = try await bridge.request(
                "GET",
                path: "\(sPath)/nodes/\(deviceId)/comparisons/\(urlEncode(comparisonId))?steps=lazy"
            )
            var reqsByRun: [String: [ArchiveRecord]] = [:]
            for req in (resp.requests ?? []).map(\.record) {
                if let rid = req.runId {
                    reqsByRun[rid, default: []].append(req)
                }
            }
            let items = resp.results.map { entry -> ComparisonResultItem in
                let runRec = entry.run.record
                return ComparisonResultItem(
                    session: entry.session.record,
                    run: runRec,
                    requests: reqsByRun[runRec.id] ?? []
                )
            }
            if comparisonResultsByKey[key] != items {
                comparisonResultsByKey[key] = items
            }
            comparisonErrorByKey.removeValue(forKey: key)
        } catch {
            if !silent {
                comparisonErrorByKey[key] = error.localizedDescription
            }
        }
    }

    private func refreshActiveComparisons(deviceId: String, comparisons: [ComparisonRecord]) {
        for comp in comparisons {
            let key = comparisonKey(deviceId: deviceId, comparisonId: comp.id)
            let cached = comparisonResultsByKey[key]
            let needsRefresh = cached == nil || cached!.contains { item in
                let st = item.run.status
                return isActiveRunStatus(st) || st == "queued" || item.requests.contains { $0.status == "pending" }
            }
            guard needsRefresh else { continue }
            Task { [weak self] in
                await self?.loadComparisonResults(deviceId: deviceId, comparisonId: comp.id, silent: cached != nil)
            }
        }
    }
}
