import Foundation
import os

extension LeverStore {
    // MARK: - Sync Engine (Change-Gated + Backend Progressive Pagination)

    func refreshAll(silent: Bool = false, forceReconnect: Bool = false) async {
        guard isPaired else { return }
        if inFlightRefresh {
            pendingRefresh = true
            if !silent { pendingRefreshSilent = false }
            if forceReconnect { pendingRefreshForceReconnect = true }
            if !silent, let task = inFlightRefreshTask {
                await task.value
            }
            return
        }
        let task = Task<Void, Never> { @MainActor [weak self] in
            guard let self else { return }
            await self.runRefreshLoop(initialSilent: silent, initialForceReconnect: forceReconnect)
        }
        inFlightRefreshTask = task
        await task.value
    }

    private func runRefreshLoop(initialSilent: Bool, initialForceReconnect: Bool) async {
        let revision = workspaceRevision
        inFlightRefresh = true
        var currentSilent = initialSilent
        var currentForceReconnect = initialForceReconnect
        defer {
            if revision == workspaceRevision {
                inFlightRefresh = false
                inFlightRefreshTask = nil
                isSyncing = false
                pendingRefresh = false
                pendingRefreshSilent = true
                pendingRefreshForceReconnect = false
            }
        }
        while isPaired && revision == workspaceRevision {
            if !currentSilent { isSyncing = true }
            if currentForceReconnect {
                await bridge.prepareReconnect()
                guard revision == workspaceRevision else { return }
            }
            await performSingleRefresh(silent: currentSilent, revision: revision)
            guard revision == workspaceRevision else { return }
            if pendingRefresh {
                currentSilent = pendingRefreshSilent
                currentForceReconnect = pendingRefreshForceReconnect
                pendingRefresh = false
                pendingRefreshSilent = true
                pendingRefreshForceReconnect = false
                continue
            }
            break
        }
    }

    private func performSingleRefresh(silent: Bool, revision: Int) async {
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
                    delegationSettingsByDevice.removeValue(forKey: removedId)
                    permissionSettingsByDevice.removeValue(forKey: removedId)
                    remoteTargetsByDevice.removeValue(forKey: removedId)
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
                    removeTopicPinState(forDevice: removedId)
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
                    scheduleChatTopicPrefetch(forChatKey: key, spacePath: sPath)
                }
            } else {
                scheduleFeedPreload(spacePath: sPath)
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
        let delegations: ChatDelegationsSpec?
        let hasMore: Bool?
        let nextBefore: Int64?
        let minEntrySequence: Int64?
    }

    private func ownerHistory(device: String, space: String, chat: String, topic: String? = nil, before: Int64? = nil, after: Int64 = 0, legacy: String) async throws -> HistoryPage {
        guard hasNativeOwner(device) else {
            let records: [ArchiveRecord] = try await bridge.request("GET", path: legacy)
            return HistoryPage(records: records, queuedRuns: [], comparisons: [], delegations: nil, hasMore: nil, nextBefore: nil, minEntrySequence: nil)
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
                delegations: page.delegations,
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
        case "set_permission": path = "runs/\(intent.runId ?? "")/permission"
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
            chatDelegationsByKey.removeValue(forKey: key)
            hasMoreMainByKey.removeValue(forKey: key)
            chatNextBeforeByKey.removeValue(forKey: key)
            loadedTailKeys.remove(key)
            loadedTailKeys = loadedTailKeys.filter { !$0.hasPrefix(topicPrefix) }
            hydratedMainChatKeys.remove(key)
            hydratedTopicKeys = hydratedTopicKeys.filter { !$0.hasPrefix(topicPrefix) }
            prefetchedChatSignatureByKey.removeValue(forKey: key)
            prefetchedTopicSignatureByKey = prefetchedTopicSignatureByKey.filter { !$0.key.hasPrefix(topicPrefix) }
            if let chatEntry = inFlightChatRefreshTasks.removeValue(forKey: key) {
                chatEntry.task.cancel()
            }
            for (tKey, entry) in inFlightTopicRefreshTasks where tKey.hasPrefix(topicPrefix) {
                entry.task.cancel()
                inFlightTopicRefreshTasks.removeValue(forKey: tKey)
            }
            for (tKey, task) in inFlightTopicDiskHydrationTasks where tKey.hasPrefix(topicPrefix) {
                task.cancel()
                inFlightTopicDiskHydrationTasks.removeValue(forKey: tKey)
            }
            if let chatHydration = inFlightChatHydrationTasks.removeValue(forKey: key) {
                chatHydration.cancel()
            }
            if chatTopicPrefetchTargetChatKey == key {
                chatTopicPrefetchTask?.cancel()
                chatTopicPrefetchTask = nil
                chatTopicPrefetchTargetChatKey = nil
            }
            hasMoreTopicByKey = hasMoreTopicByKey.filter { !$0.key.hasPrefix(topicPrefix) }
            topicNextBeforeByKey = topicNextBeforeByKey.filter { !$0.key.hasPrefix(topicPrefix) }
            savedScrollStateByKey.removeValue(forKey: key)
            savedScrollStateByKey = savedScrollStateByKey.filter { !$0.key.hasPrefix(topicPrefix) }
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
                var delegationSettingsChanged = false
                if let ds = index.delegationSettings, delegationSettingsByDevice[deviceId] != ds {
                    delegationSettingsByDevice[deviceId] = ds
                    db.saveKV(delegationSettingsByDevice, forKey: "delegation_settings_by_device")
                    delegationSettingsChanged = true
                }
                var permissionSettingsChanged = false
                if let ps = index.permissionSettings, permissionSettingsByDevice[deviceId] != ps {
                    permissionSettingsByDevice[deviceId] = ps
                    db.saveKV(permissionSettingsByDevice, forKey: "permission_settings_by_device")
                    permissionSettingsChanged = true
                }
                let nextOverviewRuns = (index.runs ?? []).map(\.record)
                let overviewRunsChanged = overviewRunsByDevice[deviceId] != nextOverviewRuns
                if overviewRunsChanged {
                    overviewRunsByDevice[deviceId] = nextOverviewRuns
                }
                let overviewMetaById = Dictionary(
                    nextOverviewRuns.map { ($0.id, ($0.quiet, $0.localDelegation)) },
                    uniquingKeysWith: { first, _ in first }
                )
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
                    for idx in active.indices {
                        if let meta = overviewMetaById[active[idx].id] {
                            if active[idx].quiet == nil { active[idx].quiet = meta.0 }
                            if active[idx].localDelegation == nil { active[idx].localDelegation = meta.1 }
                        }
                    }
                    liveRunsByDevice[deviceId] = active
                } else {
                    liveRunsByDevice[deviceId] = []
                }
                let nextOverlaySig = liveRunOverlaySignature(liveRunsByDevice[deviceId])
                let rows = sortRecords(index.records)
                let pinReconciled = reconcileTopicPinOverrides(deviceId: deviceId, records: rows)
                let changed = indexByDevice[deviceId] != rows
                    || !(privateIndexByDevice[deviceId] ?? []).isEmpty
                    || prevOverlaySig != nextOverlaySig
                    || overviewRunsChanged
                    || delegationSettingsChanged
                    || permissionSettingsChanged
                    || pinReconciled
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
                if reconcileTopicPinOverrides(deviceId: deviceId, records: merged) {
                    didChange = true
                }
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

    func topicKey(deviceId: String, chatId: String, isPrivate: Bool, topicId: String) -> String {
        topicPageKey(chatKey: chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate), topicId: topicId)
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

    func hasChatTailInMemory(deviceId: String, chatId: String, isPrivate: Bool) -> Bool {
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        return hydratedMainChatKeys.contains(key) || loadedTailKeys.contains(key)
    }

    func hasTopicTailInMemory(deviceId: String, chatId: String, isPrivate: Bool, topicId: String) -> Bool {
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        let tKey = topicPageKey(chatKey: key, topicId: topicId)
        return hydratedTopicKeys.contains(tKey) || loadedTailKeys.contains(tKey)
    }

    func hasLoadedChatTail(deviceId: String, chatId: String, isPrivate: Bool) -> Bool {
        loadedTailKeys.contains(chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate))
    }

    func hasLoadedTopicTail(deviceId: String, chatId: String, isPrivate: Bool, topicId: String) -> Bool {
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        return loadedTailKeys.contains(topicPageKey(chatKey: key, topicId: topicId))
    }

    private func invalidateDrawerCache(forDevice deviceId: String) {
        let prefix = "\(deviceId):"
        for key in Array(drawerDataCache.keys) where key.hasPrefix(prefix) {
            drawerDataCache.removeValue(forKey: key)
        }
    }

    private func awaitTaskBounded(_ task: Task<Void, Never>, timeout: Duration) async {
        guard !Task.isCancelled else { return }
        struct WaitState {
            var resumed = false
            var cont: CheckedContinuation<Void, Never>?
            var timer: Task<Void, Never>?
        }
        let gate = OSAllocatedUnfairLock(initialState: WaitState())
        let resumeOnce: @Sendable () -> Void = {
            let (cont, timer) = gate.withLock { st -> (CheckedContinuation<Void, Never>?, Task<Void, Never>?) in
                guard !st.resumed else { return (nil, nil) }
                st.resumed = true
                let c = st.cont
                let t = st.timer
                st.cont = nil
                st.timer = nil
                return (c, t)
            }
            timer?.cancel()
            cont?.resume()
        }
        await withTaskCancellationHandler {
            await withCheckedContinuation { (continuation: CheckedContinuation<Void, Never>) in
                let alreadyDone = gate.withLock { st -> Bool in
                    if st.resumed { return true }
                    st.cont = continuation
                    st.timer = Task.detached(priority: .userInitiated) {
                        try? await Task.sleep(for: timeout)
                        resumeOnce()
                    }
                    return false
                }
                if alreadyDone {
                    continuation.resume()
                    return
                }
                Task.detached(priority: .userInitiated) {
                    await task.value
                    resumeOnce()
                }
            }
        } onCancel: {
            resumeOnce()
        }
    }

    private func registerInFlightChatTask(
        forKey key: String,
        isBackground: Bool,
        priority: TaskPriority,
        operation: @escaping @MainActor () async -> Bool
    ) -> Task<Bool, Never> {
        let taskId = UUID()
        let task = Task<Bool, Never>(priority: priority) { [weak self] in
            defer {
                if let self, self.inFlightChatRefreshTasks[key]?.id == taskId {
                    self.inFlightChatRefreshTasks.removeValue(forKey: key)
                }
            }
            return await operation()
        }
        inFlightChatRefreshTasks[key] = (id: taskId, task: task, isBackground: isBackground)
        return task
    }

    private func hydrateChatTailFromDisk(
        chatKey key: String,
        revision: Int,
        isBackground: Bool
    ) async {
        guard !hydratedMainChatKeys.contains(key) && !loadedTailKeys.contains(key) else { return }
        if let existingTask = inFlightChatHydrationTasks[key] {
            await existingTask.value
            return
        }
        let task = Task<Void, Never>(priority: isBackground ? .utility : .userInitiated) { [weak self] in
            defer {
                if let self, self.workspaceRevision == revision {
                    self.inFlightChatHydrationTasks.removeValue(forKey: key)
                }
            }
            guard let self else { return }
            let scope = "chat:\(key)"
            let cachedRecords = await self.db.loadChatTailRecordsAsync(scope: scope, topicId: nil, runLimit: self.pageSize * 2)
            guard !Task.isCancelled, revision == self.workspaceRevision else { return }
            if !cachedRecords.isEmpty {
                let mainSess = cachedRecords.first(where: { $0.kind == "session" && $0.type == "main" })
                let mainSessId = mainSess?.id
                await self.prewarmMarkdownNow(
                    from: cachedRecords,
                    focusSessionId: mainSessId,
                    maxPriorityRuns: 12,
                    maxConcurrent: isBackground ? 2 : 4,
                    priority: isBackground ? .utility : .userInitiated,
                    timeout: isBackground ? .milliseconds(300) : .milliseconds(100)
                )
                guard !Task.isCancelled, revision == self.workspaceRevision else { return }
                let diff = self.mergeRecordsDiff(existing: self.chatRecordsByKey[key] ?? [], incoming: cachedRecords)
                if !diff.changed.isEmpty {
                    self.chatRecordsByKey[key] = diff.merged
                    self.invalidateChatCache(forKey: key)
                }
                let hasMainRuns: Bool = {
                    if let mainSessId {
                        return cachedRecords.contains { $0.kind == "run" && $0.sessionId == mainSessId && $0.superseded != true }
                    }
                    return cachedRecords.contains { $0.kind == "run" && $0.superseded != true }
                }()
                if hasMainRuns || (mainSess != nil && (mainSess?.replyCount ?? 0) == 0) {
                    self.hydratedMainChatKeys.insert(key)
                }
            }
        }
        inFlightChatHydrationTasks[key] = task
        await task.value
    }

    /// Kicks off high-priority local SQLite hydration, Markdown pre-warming & coalesced network refresh
    /// immediately when the user selects a Chat so it lands ready on Frame 0.
    func prepareChatForOpen(deviceId: String, chatId: String, isPrivate: Bool) {
        guard isPaired, !deviceId.isEmpty, !chatId.isEmpty else { return }
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        cancelBackgroundTopicPrefetches(exceptChatKey: key)

        if let existing = chatRecordsByKey[key], !existing.isEmpty {
            let mainSessId = existing.first(where: { $0.kind == "session" && $0.type == "main" })?.id
            prewarmMarkdownUrgent(from: existing, focusSessionId: mainSessId, maxRuns: 12)
        }

        if inFlightChatRefreshTasks[key] != nil {
            return
        }
        guard let sPath = spacePath else {
            if !hydratedMainChatKeys.contains(key) && !loadedTailKeys.contains(key) && inFlightChatHydrationTasks[key] == nil {
                let revision = workspaceRevision
                Task(priority: .userInitiated) { [weak self] in
                    await self?.hydrateChatTailFromDisk(chatKey: key, revision: revision, isBackground: false)
                }
            }
            return
        }
        let revision = workspaceRevision
        _ = registerInFlightChatTask(forKey: key, isBackground: false, priority: .userInitiated) { [weak self] in
            guard let self else { return false }
            await self.hydrateChatTailFromDisk(chatKey: key, revision: revision, isBackground: false)
            guard !Task.isCancelled, revision == self.workspaceRevision else { return false }
            return await self.performChatRefresh(
                key,
                spacePath: sPath,
                showLoading: false,
                isBackground: false
            )
        }
    }

    func awaitChatReadyForSwitch(
        deviceId: String,
        chatId: String,
        isPrivate: Bool,
        timeout: Duration = .milliseconds(55)
    ) async {
        guard isPaired, !deviceId.isEmpty, !chatId.isEmpty else { return }
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        if !hydratedMainChatKeys.contains(key) && !loadedTailKeys.contains(key) {
            if let existing = inFlightChatHydrationTasks[key] {
                await awaitTaskBounded(existing, timeout: timeout)
            } else {
                let revision = workspaceRevision
                let task = Task<Void, Never>(priority: .userInitiated) { [weak self] in
                    guard let self else { return }
                    await self.hydrateChatTailFromDisk(chatKey: key, revision: revision, isBackground: false)
                }
                await awaitTaskBounded(task, timeout: timeout)
            }
            return
        }
        if let existing = chatRecordsByKey[key] {
            let mainSessId = existing.first(where: { $0.kind == "session" && $0.type == "main" })?.id
            await prewarmMarkdownNow(from: existing, focusSessionId: mainSessId, maxPriorityRuns: 12, timeout: timeout)
        }
    }

    func loadChat(deviceId: String, chatId: String, isPrivate: Bool) async {
        let revision = workspaceRevision
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        activeChatKey = key
        chatLoadErrorByKey.removeValue(forKey: key)
        cancelBackgroundTopicPrefetches(exceptChatKey: key)

        if let existing = inFlightChatRefreshTasks[key] {
            let hasTail = hydratedMainChatKeys.contains(key) || loadedTailKeys.contains(key)
            let insertedLoading = !hasTail && loadingChatKeys.insert(key).inserted
            let succeeded = await existing.task.value
            if insertedLoading {
                loadingChatKeys.remove(key)
            }
            guard !Task.isCancelled, revision == workspaceRevision else { return }
            if succeeded {
                if activeChatKey == key, activeTopicId == nil, let sPath = spacePath {
                    scheduleChatTopicPrefetch(forChatKey: key, spacePath: sPath)
                }
                return
            }
        }

        // Read the indexed tail before requesting the next Owner page, and pre-parse
        // Markdown off-main-thread before publishing so the first rendered frame never flashes raw text.
        if !hydratedMainChatKeys.contains(key) && !loadedTailKeys.contains(key) {
            await hydrateChatTailFromDisk(chatKey: key, revision: revision, isBackground: false)
            guard !Task.isCancelled, revision == workspaceRevision else { return }
        } else if let existing = chatRecordsByKey[key] {
            let mainSessId = existing.first(where: { $0.kind == "session" && $0.type == "main" })?.id
            prewarmMarkdownBackground(from: existing, focusSessionId: mainSessId)
        }

        guard let sPath = spacePath else { return }
        let hasTail = hydratedMainChatKeys.contains(key) || loadedTailKeys.contains(key)
        await refreshChatByKey(key, spacePath: sPath, showLoading: !hasTail, recordError: true)
        if revision == workspaceRevision, activeChatKey == key, activeTopicId == nil {
            scheduleChatTopicPrefetch(forChatKey: key, spacePath: sPath)
        }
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

    func prewarmActiveConversationMarkdown() {
        guard let key = activeChatKey, let records = chatRecordsByKey[key], !records.isEmpty else { return }
        prewarmMarkdownBackground(from: records, focusSessionId: activeTopicId)
    }

    private nonisolated static func orderedRunsForPrewarm(from records: [ArchiveRecord], focusSessionId: String? = nil) -> [ArchiveRecord] {
        let runs = records.filter { $0.kind == "run" && $0.superseded != true }
        return runs.sorted { lhs, rhs in
            if let focusSessionId {
                let lf = lhs.sessionId == focusSessionId
                let rf = rhs.sessionId == focusSessionId
                if lf != rf { return lf }
            }
            let ls = lhs.sequence ?? 0
            let rs = rhs.sequence ?? 0
            if ls != rs { return ls > rs }
            return lhs.id > rhs.id
        }
    }

    private func prewarmMarkdownUrgent(
        from records: [ArchiveRecord],
        focusSessionId: String? = nil,
        maxRuns: Int = 12
    ) {
        guard !records.isEmpty else { return }
        Task.detached(priority: .userInitiated) {
            let ordered = Self.orderedRunsForPrewarm(from: records, focusSessionId: focusSessionId)
            guard !ordered.isEmpty else { return }
            let prioritySlice = Array(ordered.prefix(maxRuns))
            let batches = MarkdownRenderExtractor.prewarmBatches(from: prioritySlice)
            if !batches.final.isEmpty || !batches.streaming.isEmpty {
                await CachedMarkdownParser.shared.prewarmNow(
                    final: batches.final,
                    streaming: batches.streaming,
                    maxConcurrent: 4,
                    priority: .userInitiated,
                    timeout: nil
                )
            }
            if ordered.count > maxRuns {
                let rest = Array(ordered.dropFirst(maxRuns))
                let restBatches = MarkdownRenderExtractor.prewarmBatches(from: rest)
                if !restBatches.final.isEmpty || !restBatches.streaming.isEmpty {
                    CachedMarkdownParser.shared.prewarmBackground(
                        final: restBatches.final,
                        streaming: restBatches.streaming,
                        maxConcurrent: 2
                    )
                }
            }
        }
    }

    private func prewarmMarkdownNow(
        from records: [ArchiveRecord],
        focusSessionId: String? = nil,
        maxPriorityRuns: Int = 12,
        maxConcurrent: Int = 4,
        priority: TaskPriority = .userInitiated,
        timeout: Duration? = .milliseconds(160)
    ) async {
        guard !records.isEmpty else { return }
        let extracted = await Task.detached(priority: priority) { () -> (priority: (final: [String], streaming: [String]), rest: [ArchiveRecord]) in
            let ordered = Self.orderedRunsForPrewarm(from: records, focusSessionId: focusSessionId)
            guard !ordered.isEmpty else { return (([], []), []) }
            let head = Array(ordered.prefix(maxPriorityRuns))
            let tail = ordered.count > maxPriorityRuns ? Array(ordered.dropFirst(maxPriorityRuns)) : []
            return (MarkdownRenderExtractor.prewarmBatches(from: head), tail)
        }.value
        let batches = extracted.priority
        if !batches.final.isEmpty || !batches.streaming.isEmpty {
            await CachedMarkdownParser.shared.prewarmNow(
                final: batches.final,
                streaming: batches.streaming,
                maxConcurrent: maxConcurrent,
                priority: priority,
                timeout: timeout
            )
        }
        if !extracted.rest.isEmpty {
            let rest = extracted.rest
            Task.detached(priority: .utility) {
                let restBatches = MarkdownRenderExtractor.prewarmBatches(from: rest)
                if !restBatches.final.isEmpty || !restBatches.streaming.isEmpty {
                    CachedMarkdownParser.shared.prewarmBackground(
                        final: restBatches.final,
                        streaming: restBatches.streaming,
                        maxConcurrent: 2
                    )
                }
            }
        }
    }

    private func prewarmMarkdownBackground(
        from records: [ArchiveRecord],
        focusSessionId: String? = nil
    ) {
        guard !records.isEmpty else { return }
        Task.detached(priority: .utility) {
            let ordered = Self.orderedRunsForPrewarm(from: records, focusSessionId: focusSessionId)
            guard !ordered.isEmpty else { return }
            let batches = MarkdownRenderExtractor.prewarmBatches(from: ordered)
            guard !batches.final.isEmpty || !batches.streaming.isEmpty else { return }
            CachedMarkdownParser.shared.prewarmBackground(
                final: batches.final,
                streaming: batches.streaming,
                maxConcurrent: 2
            )
        }
    }

    func refreshChatByKey(
        _ key: String,
        spacePath overridePath: String? = nil,
        showLoading: Bool = false,
        recordError: Bool? = nil
    ) async {
        guard let sPath = overridePath ?? spacePath else { return }
        let shouldRecordError = recordError ?? showLoading

        if let existing = inFlightChatRefreshTasks[key] {
            let insertedLoading = showLoading && loadingChatKeys.insert(key).inserted
            let succeeded = await existing.task.value
            if insertedLoading {
                loadingChatKeys.remove(key)
            }
            if succeeded || Task.isCancelled { return }
        }

        let task = registerInFlightChatTask(
            forKey: key,
            isBackground: false,
            priority: showLoading ? .userInitiated : .medium
        ) { [weak self] in
            guard let self else { return false }
            return await self.performChatRefresh(
                key,
                spacePath: sPath,
                showLoading: showLoading,
                isBackground: false,
                recordError: shouldRecordError
            )
        }
        _ = await task.value
    }

    private func performChatRefresh(
        _ key: String,
        spacePath sPath: String,
        showLoading: Bool,
        isBackground: Bool,
        recordError: Bool? = nil
    ) async -> Bool {
        guard let parsed = parseChatKey(key) else { return false }
        let revision = workspaceRevision
        let shouldRecordError = recordError ?? !isBackground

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
            guard !Task.isCancelled, revision == workspaceRevision else { return false }
            let incoming = page.records
            let mainSessId = incoming.first(where: { $0.kind == "session" && $0.type == "main" })?.id
                ?? (chatRecordsByKey[key] ?? []).first(where: { $0.kind == "session" && $0.type == "main" })?.id
            await prewarmMarkdownNow(
                from: incoming,
                focusSessionId: mainSessId,
                maxPriorityRuns: 12,
                maxConcurrent: isBackground ? 2 : 4,
                priority: isBackground ? .utility : .userInitiated,
                timeout: isBackground ? .milliseconds(400) : .milliseconds(160)
            )
            guard !Task.isCancelled, revision == workspaceRevision else { return false }
            var chatChanged = false
            let diff = mergeRecordsDiff(existing: chatRecordsByKey[key] ?? [], incoming: incoming)
            if !diff.changed.isEmpty {
                chatRecordsByKey[key] = diff.merged
                chatChanged = true
                db.upsertRecords(scope: "chat:\(key)", records: diff.changed)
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
                if let incomingDel = page.delegations, chatDelegationsByKey[key] != incomingDel {
                    chatDelegationsByKey[key] = incomingDel
                    chatChanged = true
                }
            }
            reconcilePendingSends(deviceId: parsed.deviceId, chatId: parsed.chatId, isPrivate: parsed.isPrivate)
            if chatChanged {
                invalidateChatCache(forKey: key)
                if key == activeChatKey {
                    invalidateDrawerCache(forDevice: parsed.deviceId)
                }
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
            hydratedMainChatKeys.insert(key)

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
                        ?? diff.merged.first(where: { $0.kind == "session" && $0.type == "main" })?.id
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
            return true
        } catch {
            if shouldRecordError && !(error is CancellationError) {
                chatLoadErrorByKey[key] = error.localizedDescription
            }
            return false
        }
    }

    func loadOlderChatRuns(deviceId: String, chatId: String, isPrivate: Bool) async {
        guard let sPath = spacePath else { return }
        let revision = workspaceRevision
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
            guard revision == workspaceRevision else { return }
            let incoming = page.records
            let mainId = snapshot.mainSession?.id
            await prewarmMarkdownNow(from: incoming, focusSessionId: mainId, timeout: .milliseconds(250))
            guard revision == workspaceRevision else { return }
            let olderMainRuns = incoming.filter {
                $0.kind == "run" && $0.sessionId == mainId && $0.superseded != true && ($0.sequence ?? Int64.max) < oldestSeq
            }
            let diff = mergeRecordsDiff(existing: chatRecordsByKey[key] ?? [], incoming: incoming)
            var changed = false
            if !diff.changed.isEmpty {
                chatRecordsByKey[key] = diff.merged
                changed = true
                db.upsertRecords(scope: "chat:\(key)", records: diff.changed)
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

    private func cancelBackgroundTopicPrefetches(exceptChatKey keepChatKey: String? = nil, exceptTopicKey keepTopicKey: String? = nil) {
        chatTopicPrefetchTask?.cancel()
        chatTopicPrefetchTask = nil
        chatTopicPrefetchTargetChatKey = nil
        feedPreloadTask?.cancel()
        feedPreloadTask = nil
        feedDiskHydrationTask?.cancel()
        feedDiskHydrationTask = nil
        drawerPrewarmTask?.cancel()
        drawerPrewarmTask = nil
        for (cKey, entry) in inFlightChatRefreshTasks where entry.isBackground && cKey != keepChatKey {
            entry.task.cancel()
            inFlightChatRefreshTasks.removeValue(forKey: cKey)
        }
        if let keepChatKey, let existing = inFlightChatRefreshTasks[keepChatKey], existing.isBackground {
            inFlightChatRefreshTasks[keepChatKey] = (id: existing.id, task: existing.task, isBackground: false)
        }
        for (tKey, entry) in inFlightTopicRefreshTasks where entry.isBackground && tKey != keepTopicKey {
            entry.task.cancel()
            inFlightTopicRefreshTasks.removeValue(forKey: tKey)
        }
        if let keepTopicKey, let existing = inFlightTopicRefreshTasks[keepTopicKey], existing.isBackground {
            inFlightTopicRefreshTasks[keepTopicKey] = (id: existing.id, task: existing.task, isBackground: false)
        }
    }

    private func registerInFlightTopicTask(
        forKey tKey: String,
        isBackground: Bool,
        priority: TaskPriority,
        operation: @escaping @MainActor () async -> Bool
    ) -> Task<Bool, Never> {
        let taskId = UUID()
        let task = Task<Bool, Never>(priority: priority) { [weak self] in
            defer {
                if let self, self.inFlightTopicRefreshTasks[tKey]?.id == taskId {
                    self.inFlightTopicRefreshTasks.removeValue(forKey: tKey)
                }
            }
            return await operation()
        }
        inFlightTopicRefreshTasks[tKey] = (id: taskId, task: task, isBackground: isBackground)
        return task
    }

    private func hydrateTopicTailFromDisk(
        chatKey key: String,
        topicKey tKey: String,
        topicId: String,
        revision: Int,
        isBackground: Bool
    ) async {
        guard !hydratedTopicKeys.contains(tKey) && !loadedTailKeys.contains(tKey) else { return }
        if let existingTask = inFlightTopicDiskHydrationTasks[tKey] {
            await existingTask.value
            return
        }
        let task = Task<Void, Never>(priority: isBackground ? .utility : .userInitiated) { [weak self] in
            defer {
                if let self, self.workspaceRevision == revision {
                    self.inFlightTopicDiskHydrationTasks.removeValue(forKey: tKey)
                }
            }
            guard let self else { return }
            let scope = "chat:\(key)"
            let cachedRecords = await self.db.loadChatTailRecordsAsync(scope: scope, topicId: topicId, runLimit: self.pageSize * 2)
            guard !Task.isCancelled, revision == self.workspaceRevision, !cachedRecords.isEmpty else { return }
            let focusRuns = cachedRecords.filter { $0.kind == "run" && $0.sessionId == topicId && $0.superseded != true }
            if !focusRuns.isEmpty {
                await self.prewarmMarkdownNow(
                    from: focusRuns,
                    focusSessionId: topicId,
                    maxPriorityRuns: 12,
                    maxConcurrent: isBackground ? 2 : 4,
                    priority: isBackground ? .utility : .userInitiated,
                    timeout: isBackground ? .milliseconds(300) : .milliseconds(100)
                )
                guard !Task.isCancelled, revision == self.workspaceRevision else { return }
            }
            let diff = self.mergeRecordsDiff(existing: self.chatRecordsByKey[key] ?? [], incoming: cachedRecords)
            if !diff.changed.isEmpty {
                self.chatRecordsByKey[key] = diff.merged
                self.invalidateChatCache(forKey: key)
            }
            if !focusRuns.isEmpty {
                self.hydratedTopicKeys.insert(tKey)
            }
        }
        inFlightTopicDiskHydrationTasks[tKey] = task
        await task.value
    }

    func awaitTopicReadyForSwitch(
        deviceId: String,
        chatId: String,
        isPrivate: Bool,
        topicId: String,
        timeout: Duration = .milliseconds(55)
    ) async {
        guard isPaired, !deviceId.isEmpty, !chatId.isEmpty, !topicId.isEmpty else { return }
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        let tKey = topicPageKey(chatKey: key, topicId: topicId)

        if !hydratedTopicKeys.contains(tKey) && !loadedTailKeys.contains(tKey) {
            if let diskTask = inFlightTopicDiskHydrationTasks[tKey] {
                await awaitTaskBounded(diskTask, timeout: timeout)
            } else {
                let revision = workspaceRevision
                let task = Task<Void, Never>(priority: .userInitiated) { [weak self] in
                    guard let self else { return }
                    await self.hydrateTopicTailFromDisk(
                        chatKey: key,
                        topicKey: tKey,
                        topicId: topicId,
                        revision: revision,
                        isBackground: false
                    )
                }
                await awaitTaskBounded(task, timeout: timeout)
            }
            return
        }
        let existingTopicRuns = (chatRecordsByKey[key] ?? []).filter {
            $0.kind == "run" && $0.sessionId == topicId && $0.superseded != true
        }
        if !existingTopicRuns.isEmpty {
            await prewarmMarkdownNow(from: existingTopicRuns, focusSessionId: topicId, maxPriorityRuns: 12, timeout: timeout)
        }
    }

    /// Quietly warms local SQLite records and Markdown cache for the top active items visible
    /// in the right drawer (disk-only, zero network requests) so tapping any topic/chat renders instantly.
    func prewarmDrawerSessionsFromDisk(
        deviceId: String,
        topics: [AgentDrawerTopicItem],
        chats: [AgentDrawerChatItem]
    ) {
        guard isPaired, !deviceId.isEmpty else { return }
        drawerPrewarmTask?.cancel()
        let topTopics = Array(topics.prefix(8))
        let topChats = Array(chats.prefix(5))
        guard !topTopics.isEmpty || !topChats.isEmpty else { return }
        let revision = workspaceRevision
        drawerPrewarmTask = Task(priority: .utility) { [weak self] in
            defer {
                if let self, !Task.isCancelled {
                    self.drawerPrewarmTask = nil
                }
            }
            // Let the drawer open spring finish smoothly before touching SQLite or Markdown prewarm.
            try? await Task.sleep(for: .milliseconds(220))
            guard !Task.isCancelled, let self, revision == self.workspaceRevision else { return }

            for topic in topTopics {
                guard !Task.isCancelled, revision == self.workspaceRevision else { return }
                let key = self.chatKey(deviceId: deviceId, chatId: topic.chatId, isPrivate: topic.isPrivate)
                let tKey = self.topicPageKey(chatKey: key, topicId: topic.id)
                if !self.hydratedTopicKeys.contains(tKey) && !self.loadedTailKeys.contains(tKey) {
                    await self.hydrateTopicTailFromDisk(
                        chatKey: key,
                        topicKey: tKey,
                        topicId: topic.id,
                        revision: revision,
                        isBackground: true
                    )
                } else {
                    let existingRuns = (self.chatRecordsByKey[key] ?? []).filter {
                        $0.kind == "run" && $0.sessionId == topic.id && $0.superseded != true
                    }
                    if !existingRuns.isEmpty {
                        self.prewarmMarkdownBackground(from: existingRuns, focusSessionId: topic.id)
                    }
                }
                await Task.yield()
            }

            for chat in topChats {
                guard !Task.isCancelled, revision == self.workspaceRevision else { return }
                let key = self.chatKey(deviceId: deviceId, chatId: chat.id, isPrivate: chat.isPrivate)
                if !self.hydratedMainChatKeys.contains(key) && !self.loadedTailKeys.contains(key) {
                    await self.hydrateChatTailFromDisk(chatKey: key, revision: revision, isBackground: true)
                } else if let existing = self.chatRecordsByKey[key] {
                    let mainSessId = existing.first(where: { $0.kind == "session" && $0.type == "main" })?.id
                    self.prewarmMarkdownBackground(from: existing, focusSessionId: mainSessId)
                }
                await Task.yield()
            }
        }
    }

    /// Kicks off high-priority Markdown pre-warming & coalesced topic hydration immediately
    /// when the user taps a topic card or drawer item, before the navigation transition finishes.
    func prepareTopicForOpen(deviceId: String, chatId: String, isPrivate: Bool, topicId: String) {
        guard isPaired, !deviceId.isEmpty, !chatId.isEmpty, !topicId.isEmpty else { return }
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        let tKey = topicPageKey(chatKey: key, topicId: topicId)

        cancelBackgroundTopicPrefetches(exceptTopicKey: tKey)

        // Immediately warm priority runs already in memory off-main-thread (0ms skip if cached).
        if let existing = chatRecordsByKey[key] {
            let topicRuns = existing.filter { $0.kind == "run" && $0.sessionId == topicId && $0.superseded != true }
            if !topicRuns.isEmpty {
                prewarmMarkdownUrgent(from: topicRuns, focusSessionId: topicId, maxRuns: 12)
            }
        }

        // Start a coalesced SQLite + network load immediately if not already in flight,
        // so TopicDetailView.task joins an already-running fetch instead of starting cold.
        if inFlightTopicRefreshTasks[tKey] != nil {
            return
        }
        guard let sPath = spacePath else {
            if !hydratedTopicKeys.contains(tKey) && !loadedTailKeys.contains(tKey) && inFlightTopicDiskHydrationTasks[tKey] == nil {
                let revision = workspaceRevision
                Task(priority: .userInitiated) { [weak self] in
                    await self?.hydrateTopicTailFromDisk(
                        chatKey: key,
                        topicKey: tKey,
                        topicId: topicId,
                        revision: revision,
                        isBackground: false
                    )
                }
            }
            return
        }
        let revision = workspaceRevision
        _ = registerInFlightTopicTask(forKey: tKey, isBackground: false, priority: .userInitiated) { [weak self] in
            guard let self else { return false }
            await self.hydrateTopicTailFromDisk(
                chatKey: key,
                topicKey: tKey,
                topicId: topicId,
                revision: revision,
                isBackground: false
            )
            guard !Task.isCancelled, revision == self.workspaceRevision else { return false }
            return await self.performTopicRefresh(
                deviceId: deviceId,
                chatId: chatId,
                isPrivate: isPrivate,
                topicId: topicId,
                spacePath: sPath,
                showLoading: false,
                isBackground: false
            )
        }
    }

    func loadTopic(deviceId: String, chatId: String, isPrivate: Bool, topicId: String) async {
        let revision = workspaceRevision
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        let tKey = topicPageKey(chatKey: key, topicId: topicId)
        activeChatKey = key
        activeTopicId = topicId
        chatLoadErrorByKey.removeValue(forKey: tKey)
        cancelBackgroundTopicPrefetches(exceptTopicKey: tKey)

        // Join an already-running prepare/prefetch task for this exact topic instead of firing a duplicate fetch.
        if let existing = inFlightTopicRefreshTasks[tKey] {
            let hasTail = hydratedTopicKeys.contains(tKey) || loadedTailKeys.contains(tKey)
            let insertedLoading = !hasTail && loadingTopicKeys.insert(tKey).inserted
            let succeeded = await existing.task.value
            if insertedLoading {
                loadingTopicKeys.remove(tKey)
            }
            guard !Task.isCancelled, revision == workspaceRevision else { return }
            if succeeded {
                return
            }
        }

        // Hydrate focused topic tail from SQLite WAL (with Markdown pre-parsed before publishing)
        if !hydratedTopicKeys.contains(tKey) && !loadedTailKeys.contains(tKey) {
            await hydrateTopicTailFromDisk(
                chatKey: key,
                topicKey: tKey,
                topicId: topicId,
                revision: revision,
                isBackground: false
            )
            guard !Task.isCancelled, revision == workspaceRevision else { return }
        } else if let existing = chatRecordsByKey[key] {
            let topicRuns = existing.filter { $0.kind == "run" && $0.sessionId == topicId && $0.superseded != true }
            prewarmMarkdownBackground(from: topicRuns, focusSessionId: topicId)
        }

        guard let sPath = spacePath else { return }
        let hasTail = hydratedTopicKeys.contains(tKey) || loadedTailKeys.contains(tKey)
        await refreshTopic(
            deviceId: deviceId,
            chatId: chatId,
            isPrivate: isPrivate,
            topicId: topicId,
            spacePath: sPath,
            showLoading: !hasTail,
            recordError: true
        )
    }

    func refreshTopic(
        deviceId: String,
        chatId: String,
        isPrivate: Bool,
        topicId: String,
        spacePath overridePath: String? = nil,
        showLoading: Bool = false,
        recordError: Bool? = nil
    ) async {
        guard let sPath = overridePath ?? spacePath else { return }
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        let tKey = topicPageKey(chatKey: key, topicId: topicId)
        let shouldRecordError = recordError ?? showLoading

        if let existing = inFlightTopicRefreshTasks[tKey] {
            if showLoading {
                let insertedLoading = loadingTopicKeys.insert(tKey).inserted
                let succeeded = await existing.task.value
                if insertedLoading {
                    loadingTopicKeys.remove(tKey)
                }
                if succeeded || Task.isCancelled { return }
            } else {
                _ = await existing.task.value
                return
            }
        }

        let task = registerInFlightTopicTask(
            forKey: tKey,
            isBackground: false,
            priority: showLoading ? .userInitiated : .medium
        ) { [weak self] in
            guard let self else { return false }
            return await self.performTopicRefresh(
                deviceId: deviceId,
                chatId: chatId,
                isPrivate: isPrivate,
                topicId: topicId,
                spacePath: sPath,
                showLoading: showLoading,
                isBackground: false,
                recordError: shouldRecordError
            )
        }
        _ = await task.value
    }

    private func performTopicRefresh(
        deviceId: String,
        chatId: String,
        isPrivate: Bool,
        topicId: String,
        spacePath sPath: String,
        showLoading: Bool,
        isBackground: Bool,
        recordError: Bool? = nil
    ) async -> Bool {
        let revision = workspaceRevision
        let key = chatKey(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
        let tKey = topicPageKey(chatKey: key, topicId: topicId)
        let shouldRecordError = recordError ?? !isBackground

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
            guard !Task.isCancelled, revision == workspaceRevision else { return false }
            let incoming = page.records
            await prewarmMarkdownNow(
                from: incoming,
                focusSessionId: topicId,
                maxPriorityRuns: 12,
                maxConcurrent: isBackground ? 2 : 4,
                priority: isBackground ? .utility : .userInitiated,
                timeout: isBackground ? .milliseconds(400) : .milliseconds(160)
            )
            guard !Task.isCancelled, revision == workspaceRevision else { return false }
            var topicChanged = false
            let diff = mergeRecordsDiff(existing: chatRecordsByKey[key] ?? [], incoming: incoming)
            if !diff.changed.isEmpty {
                chatRecordsByKey[key] = diff.merged
                topicChanged = true
                db.upsertRecords(scope: "chat:\(key)", records: diff.changed)
            }
            if hasNativeOwner(deviceId) {
                let sortedQueued = page.queuedRuns.sorted { ($0.sequence ?? 0) < ($1.sequence ?? 0) }
                if queuedRunsByTopicKey[tKey] != sortedQueued {
                    queuedRunsByTopicKey[tKey] = sortedQueued
                    topicChanged = true
                }
                if let incomingDel = page.delegations, chatDelegationsByKey[key] != incomingDel {
                    chatDelegationsByKey[key] = incomingDel
                    topicChanged = true
                }
            }
            reconcilePendingSends(deviceId: deviceId, chatId: chatId, isPrivate: isPrivate)
            if topicChanged {
                invalidateChatCache(forKey: key)
                if key == activeChatKey {
                    invalidateDrawerCache(forDevice: deviceId)
                }
            }
            if chatLoadErrorByKey[tKey] != nil {
                chatLoadErrorByKey.removeValue(forKey: tKey)
            }
            let wasInitialTail = !loadedTailKeys.contains(tKey)
            loadedTailKeys.insert(tKey)
            hydratedTopicKeys.insert(tKey)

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
            return true
        } catch {
            if shouldRecordError && !(error is CancellationError) {
                chatLoadErrorByKey[tKey] = error.localizedDescription
            }
            return false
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

    private enum FeedDiskHydrationTarget: Sendable {
        case topic(chatKey: String, topicKey: String, topicId: String)
        case chat(chatKey: String)
    }

    private enum FeedPreloadTarget: Sendable {
        case topic(deviceId: String, chatId: String, isPrivate: Bool, topicId: String, cKey: String, tKey: String, sig: String)
        case chat(cKey: String, sig: String)
    }

    private func topicPrefetchSignature(id: String, status: String, unreadSequence: Int64, replyCount: Int, updatedStamp: String) -> String {
        // Avoid spamming prefetches while a topic is actively streaming; re-prefetch once settled or updated.
        if status == "running" {
            return "running:\(id)"
        }
        return "settled:\(unreadSequence):\(replyCount):\(updatedStamp)"
    }

    private func chatPrefetchSignature(row: AgentFeedRow, chat: ArchiveRecord) -> String {
        if row.isRunning {
            return "running:\(chat.id)"
        }
        return "settled:\(chat.id):\(Int(row.sortTimestamp)):\(row.pendingApprovalCount):\(chat.updatedAt ?? ""):\(row.preview)"
    }

    /// Quietly prefetches and pre-renders Markdown for the top recent/active/unread topics
    /// inside the currently open Chat so tapping any topic card opens with formatted Markdown on Frame 0.
    func scheduleChatTopicPrefetch(forChatKey key: String, spacePath overridePath: String? = nil) {
        guard isPaired,
              activeChatKey == key,
              activeTopicId == nil,
              let sPath = overridePath ?? spacePath,
              let parsed = parseChatKey(key) else { return }

        if let existing = chatRecordsByKey[key], !existing.isEmpty {
            prewarmMarkdownBackground(from: existing)
        }

        let snap = timelineSnapshot(deviceId: parsed.deviceId, chatId: parsed.chatId, isPrivate: parsed.isPrivate)
        let prioritizedTopics = snap.topics
            .filter { $0.status != "sending" }
            .sorted { lhs, rhs in
                func score(_ t: TopicSummary) -> Int {
                    if t.status == "approval" { return 4 }
                    if t.isUnread { return 3 }
                    if t.status == "running" { return 2 }
                    if t.isPinned { return 1 }
                    return 0
                }
                let ls = score(lhs), rs = score(rhs)
                if ls != rs { return ls > rs }
                if lhs.isCleared != rhs.isCleared { return !lhs.isCleared }
                if lhs.updatedTimestamp != rhs.updatedTimestamp { return lhs.updatedTimestamp > rhs.updatedTimestamp }
                return lhs.id < rhs.id
            }

        var candidates: [(topicId: String, tKey: String, sig: String)] = []
        for topic in prioritizedTopics.prefix(12) {
            let tKey = topicPageKey(chatKey: key, topicId: topic.id)
            let sig = topicPrefetchSignature(
                id: topic.id,
                status: topic.status,
                unreadSequence: topic.unreadSequence,
                replyCount: topic.replyCount,
                updatedStamp: "\(Int(topic.updatedTimestamp))"
            )
            if prefetchedTopicSignatureByKey[tKey] == sig { continue }
            candidates.append((topic.id, tKey, sig))
        }
        guard !candidates.isEmpty else { return }

        if chatTopicPrefetchTask != nil && chatTopicPrefetchTargetChatKey == key {
            return
        }
        chatTopicPrefetchTask?.cancel()
        chatTopicPrefetchTargetChatKey = key
        let revision = workspaceRevision
        chatTopicPrefetchTask = Task(priority: .utility) { [weak self] in
            defer {
                if let self, self.chatTopicPrefetchTargetChatKey == key {
                    self.chatTopicPrefetchTask = nil
                    self.chatTopicPrefetchTargetChatKey = nil
                }
            }
            guard let self else { return }
            let maxConcurrency = 2
            await withTaskGroup(of: Void.self) { group in
                var nextIndex = 0
                func enqueueNext() {
                    guard nextIndex < candidates.count else { return }
                    let item = candidates[nextIndex]
                    nextIndex += 1
                    group.addTask { @MainActor [weak self] in
                        guard !Task.isCancelled,
                              let self,
                              self.isPaired,
                              revision == self.workspaceRevision,
                              self.activeChatKey == key,
                              self.activeTopicId == nil else { return }
                        if self.prefetchedTopicSignatureByKey[item.tKey] == item.sig { return }
                        if self.inFlightTopicRefreshTasks[item.tKey] != nil { return }
                        let task = self.registerInFlightTopicTask(
                            forKey: item.tKey,
                            isBackground: true,
                            priority: .utility
                        ) { [weak self] in
                            guard let self else { return false }
                            await self.hydrateTopicTailFromDisk(
                                chatKey: key,
                                topicKey: item.tKey,
                                topicId: item.topicId,
                                revision: revision,
                                isBackground: true
                            )
                            guard !Task.isCancelled, revision == self.workspaceRevision else { return false }
                            return await self.performTopicRefresh(
                                deviceId: parsed.deviceId,
                                chatId: parsed.chatId,
                                isPrivate: parsed.isPrivate,
                                topicId: item.topicId,
                                spacePath: sPath,
                                showLoading: false,
                                isBackground: true
                            )
                        }
                        let ok = await task.value
                        if ok && revision == self.workspaceRevision {
                            self.prefetchedTopicSignatureByKey[item.tKey] = item.sig
                        }
                    }
                }
                for _ in 0..<min(maxConcurrency, candidates.count) {
                    enqueueNext()
                }
                while await group.next() != nil {
                    guard !Task.isCancelled,
                          self.isPaired,
                          revision == self.workspaceRevision,
                          self.activeChatKey == key,
                          self.activeTopicId == nil else {
                        group.cancelAll()
                        break
                    }
                    enqueueNext()
                }
            }
        }
    }

    /// Hydrates cached SQLite tails & pre-parses Markdown for top visible chats and sub-topics
    /// immediately on the Messages screen (local disk only, zero network) so first-tap open is instant.
    func scheduleFeedDiskHydration() {
        guard isPaired, activeChatKey == nil, !cachedFeedRows.isEmpty else { return }
        var urgentTargets: [FeedDiskHydrationTarget] = []
        var normalTargets: [FeedDiskHydrationTarget] = []
        var seenTopics: Set<String> = []
        var seenChats: Set<String> = []
        var topicCount = 0
        var chatCount = 0
        let maxTopics = 20
        let maxChats = 12

        // Pass 1: high-priority unread / approval / running topics and chats first.
        for row in cachedFeedRows {
            for cue in row.activeTopics where topicCount < maxTopics {
                let isUrgent = cue.status == "approval" || cue.isUnread || cue.status == "running"
                guard isUrgent else { continue }
                let cKey = chatKey(deviceId: row.device.id, chatId: cue.chatId, isPrivate: cue.isPrivate)
                let tKey = topicPageKey(chatKey: cKey, topicId: cue.id)
                guard !hydratedTopicKeys.contains(tKey), !loadedTailKeys.contains(tKey), seenTopics.insert(tKey).inserted else { continue }
                urgentTargets.append(.topic(chatKey: cKey, topicKey: tKey, topicId: cue.id))
                topicCount += 1
            }
            if chatCount < maxChats,
               let chat = row.latestChat,
               (row.pendingApprovalCount > 0 || row.unreadSessionCount > 0 || row.isRunning) {
                let cKey = chatKey(deviceId: row.device.id, chatId: chat.id, isPrivate: chat.isPrivate)
                if !hydratedMainChatKeys.contains(cKey), !loadedTailKeys.contains(cKey), seenChats.insert(cKey).inserted {
                    urgentTargets.append(.chat(chatKey: cKey))
                    chatCount += 1
                }
            }
        }

        // Pass 2: remaining visible active topics & chats in Feed visual order.
        for row in cachedFeedRows {
            if chatCount < maxChats, let chat = row.latestChat {
                let cKey = chatKey(deviceId: row.device.id, chatId: chat.id, isPrivate: chat.isPrivate)
                if !hydratedMainChatKeys.contains(cKey), !loadedTailKeys.contains(cKey), seenChats.insert(cKey).inserted {
                    normalTargets.append(.chat(chatKey: cKey))
                    chatCount += 1
                }
            }
            for cue in row.activeTopics where topicCount < maxTopics {
                let cKey = chatKey(deviceId: row.device.id, chatId: cue.chatId, isPrivate: cue.isPrivate)
                let tKey = topicPageKey(chatKey: cKey, topicId: cue.id)
                guard !hydratedTopicKeys.contains(tKey), !loadedTailKeys.contains(tKey), seenTopics.insert(tKey).inserted else { continue }
                normalTargets.append(.topic(chatKey: cKey, topicKey: tKey, topicId: cue.id))
                topicCount += 1
            }
            if topicCount >= maxTopics && chatCount >= maxChats { break }
        }

        let targets = urgentTargets + normalTargets
        guard !targets.isEmpty else { return }

        feedDiskHydrationTask?.cancel()
        let revision = workspaceRevision
        feedDiskHydrationTask = Task(priority: .utility) { [weak self] in
            defer {
                if let self, self.workspaceRevision == revision {
                    self.feedDiskHydrationTask = nil
                }
            }
            guard let self else { return }
            let maxConcurrency = 2
            await withTaskGroup(of: Void.self) { group in
                var nextIndex = 0
                func enqueueNext() {
                    guard nextIndex < targets.count else { return }
                    let target = targets[nextIndex]
                    nextIndex += 1
                    group.addTask { @MainActor [weak self] in
                        guard !Task.isCancelled,
                              let self,
                              self.isPaired,
                              revision == self.workspaceRevision,
                              self.activeChatKey == nil else { return }
                        switch target {
                        case let .topic(cKey, tKey, topicId):
                            await self.hydrateTopicTailFromDisk(
                                chatKey: cKey,
                                topicKey: tKey,
                                topicId: topicId,
                                revision: revision,
                                isBackground: true
                            )
                        case let .chat(cKey):
                            await self.hydrateChatTailFromDisk(
                                chatKey: cKey,
                                revision: revision,
                                isBackground: true
                            )
                        }
                    }
                }
                for _ in 0..<min(maxConcurrency, targets.count) {
                    enqueueNext()
                }
                while await group.next() != nil {
                    guard !Task.isCancelled,
                          self.isPaired,
                          revision == self.workspaceRevision,
                          self.activeChatKey == nil else {
                        group.cancelAll()
                        break
                    }
                    enqueueNext()
                }
            }
        }
    }

    func scheduleFeedPreloadIfNeeded() {
        guard isPaired, activeChatKey == nil else { return }
        scheduleFeedDiskHydration()
        if let sPath = spacePath {
            scheduleFeedPreload(spacePath: sPath)
        }
    }

    /// Quietly prefetches the tail pages and pre-parses Markdown for visible chats & active sub-topics
    /// directly on the Messages page so opening any chat or sub-topic lands directly at the target
    /// scroll position with zero waiting and zero repositioning.
    func scheduleFeedPreload(spacePath: String) {
        guard isPaired, activeChatKey == nil, !cachedFeedRows.isEmpty else { return }
        if feedPreloadTask != nil { return }

        var urgentTargets: [FeedPreloadTarget] = []
        var normalTargets: [FeedPreloadTarget] = []
        var seenTopics: Set<String> = []
        var seenChats: Set<String> = []
        var topicCount = 0
        var chatCount = 0
        let maxTopics = 16
        let maxChats = 10

        // Pass 1: unread / approval / running sub-topics and chats first.
        for row in cachedFeedRows {
            for cue in row.activeTopics where topicCount < maxTopics {
                let isUrgent = cue.status == "approval" || cue.isUnread || cue.status == "running"
                guard isUrgent else { continue }
                let cKey = chatKey(deviceId: row.device.id, chatId: cue.chatId, isPrivate: cue.isPrivate)
                let tKey = topicPageKey(chatKey: cKey, topicId: cue.id)
                let sig = topicPrefetchSignature(
                    id: cue.id,
                    status: cue.status,
                    unreadSequence: cue.unreadSequence,
                    replyCount: cue.replyCount,
                    updatedStamp: "\(cue.pendingCount):\(cue.preview)"
                )
                guard seenTopics.insert(tKey).inserted else { continue }
                topicCount += 1
                guard prefetchedTopicSignatureByKey[tKey] != sig else { continue }
                urgentTargets.append(.topic(
                    deviceId: row.device.id,
                    chatId: cue.chatId,
                    isPrivate: cue.isPrivate,
                    topicId: cue.id,
                    cKey: cKey,
                    tKey: tKey,
                    sig: sig
                ))
            }
            if chatCount < maxChats,
               let chat = row.latestChat,
               (row.pendingApprovalCount > 0 || row.unreadSessionCount > 0 || row.isRunning) {
                let cKey = chatKey(deviceId: row.device.id, chatId: chat.id, isPrivate: chat.isPrivate)
                let sig = chatPrefetchSignature(row: row, chat: chat)
                if seenChats.insert(cKey).inserted {
                    chatCount += 1
                    if prefetchedChatSignatureByKey[cKey] != sig {
                        urgentTargets.append(.chat(cKey: cKey, sig: sig))
                    }
                }
            }
        }

        // Pass 2: remaining visible active topics & chats in Feed visual order.
        for row in cachedFeedRows {
            if chatCount < maxChats, let chat = row.latestChat {
                let cKey = chatKey(deviceId: row.device.id, chatId: chat.id, isPrivate: chat.isPrivate)
                let sig = chatPrefetchSignature(row: row, chat: chat)
                if seenChats.insert(cKey).inserted {
                    chatCount += 1
                    if prefetchedChatSignatureByKey[cKey] != sig {
                        normalTargets.append(.chat(cKey: cKey, sig: sig))
                    }
                }
            }
            for cue in row.activeTopics where topicCount < maxTopics {
                let cKey = chatKey(deviceId: row.device.id, chatId: cue.chatId, isPrivate: cue.isPrivate)
                let tKey = topicPageKey(chatKey: cKey, topicId: cue.id)
                let sig = topicPrefetchSignature(
                    id: cue.id,
                    status: cue.status,
                    unreadSequence: cue.unreadSequence,
                    replyCount: cue.replyCount,
                    updatedStamp: "\(cue.pendingCount):\(cue.preview)"
                )
                guard seenTopics.insert(tKey).inserted else { continue }
                topicCount += 1
                guard prefetchedTopicSignatureByKey[tKey] != sig else { continue }
                normalTargets.append(.topic(
                    deviceId: row.device.id,
                    chatId: cue.chatId,
                    isPrivate: cue.isPrivate,
                    topicId: cue.id,
                    cKey: cKey,
                    tKey: tKey,
                    sig: sig
                ))
            }
            if topicCount >= maxTopics && chatCount >= maxChats { break }
        }

        let targets = urgentTargets + normalTargets
        guard !targets.isEmpty else { return }

        let revision = workspaceRevision
        feedPreloadTask = Task(priority: .utility) { [weak self] in
            defer {
                if let self, self.workspaceRevision == revision {
                    self.feedPreloadTask = nil
                }
            }
            guard let self else { return }
            let maxConcurrency = 3
            await withTaskGroup(of: Void.self) { group in
                var nextIndex = 0
                func enqueueNext() {
                    guard nextIndex < targets.count else { return }
                    let target = targets[nextIndex]
                    nextIndex += 1
                    group.addTask { @MainActor [weak self] in
                        await self?.runFeedPreloadTarget(target, spacePath: spacePath, revision: revision)
                    }
                }
                for _ in 0..<min(maxConcurrency, targets.count) {
                    enqueueNext()
                }
                while await group.next() != nil {
                    guard !Task.isCancelled,
                          self.isPaired,
                          revision == self.workspaceRevision,
                          self.activeChatKey == nil else {
                        group.cancelAll()
                        break
                    }
                    enqueueNext()
                }
            }
        }
    }

    private func runFeedPreloadTarget(_ target: FeedPreloadTarget, spacePath: String, revision: Int) async {
        guard !Task.isCancelled,
              isPaired,
              revision == workspaceRevision,
              activeChatKey == nil else { return }

        switch target {
        case let .topic(deviceId, chatId, isPrivate, topicId, cKey, tKey, sig):
            if prefetchedTopicSignatureByKey[tKey] == sig { return }
            if inFlightTopicRefreshTasks[tKey] != nil { return }
            let task = registerInFlightTopicTask(
                forKey: tKey,
                isBackground: true,
                priority: .utility
            ) { [weak self] in
                guard let self else { return false }
                await self.hydrateTopicTailFromDisk(
                    chatKey: cKey,
                    topicKey: tKey,
                    topicId: topicId,
                    revision: revision,
                    isBackground: true
                )
                guard !Task.isCancelled, revision == self.workspaceRevision else { return false }
                return await self.performTopicRefresh(
                    deviceId: deviceId,
                    chatId: chatId,
                    isPrivate: isPrivate,
                    topicId: topicId,
                    spacePath: spacePath,
                    showLoading: false,
                    isBackground: true
                )
            }
            let ok = await task.value
            if ok && revision == workspaceRevision {
                prefetchedTopicSignatureByKey[tKey] = sig
            }

        case let .chat(cKey, sig):
            if prefetchedChatSignatureByKey[cKey] == sig { return }
            if inFlightChatRefreshTasks[cKey] != nil { return }
            let task = registerInFlightChatTask(
                forKey: cKey,
                isBackground: true,
                priority: .utility
            ) { [weak self] in
                guard let self else { return false }
                await self.hydrateChatTailFromDisk(
                    chatKey: cKey,
                    revision: revision,
                    isBackground: true
                )
                guard !Task.isCancelled, revision == self.workspaceRevision else { return false }
                return await self.performChatRefresh(
                    cKey,
                    spacePath: spacePath,
                    showLoading: false,
                    isBackground: true
                )
            }
            let ok = await task.value
            if ok && revision == workspaceRevision {
                prefetchedChatSignatureByKey[cKey] = sig
            }
        }
    }

    func loadOlderTopicRuns(deviceId: String, chatId: String, isPrivate: Bool, topicId: String) async {
        guard let sPath = spacePath else { return }
        let revision = workspaceRevision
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
            guard revision == workspaceRevision else { return }
            let incoming = page.records
            await prewarmMarkdownNow(from: incoming, focusSessionId: topicId, timeout: .milliseconds(250))
            guard revision == workspaceRevision else { return }
            let olderTopicRuns = incoming.filter {
                $0.kind == "run" && $0.sessionId == topicId && $0.superseded != true && ($0.sequence ?? Int64.max) < oldestSeq
            }
            let diff = mergeRecordsDiff(existing: chatRecordsByKey[key] ?? [], incoming: incoming)
            var changed = false
            if !diff.changed.isEmpty {
                chatRecordsByKey[key] = diff.merged
                changed = true
                db.upsertRecords(scope: "chat:\(key)", records: diff.changed)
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
        mergeRecordsDiff(existing: existing, incoming: incoming).merged
    }

    private func mergeRecordsDiff(existing: [ArchiveRecord], incoming: [ArchiveRecord]) -> (merged: [ArchiveRecord], changed: [ArchiveRecord]) {
        guard !incoming.isEmpty else { return (existing, []) }
        var map: [String: ArchiveRecord] = Dictionary(minimumCapacity: existing.count + incoming.count)
        for r in existing {
            map["\(r.kind):\(r.id)"] = r
        }
        var changed: [ArchiveRecord] = []
        for r in incoming {
            let k = "\(r.kind):\(r.id)"
            if map[k] != r {
                map[k] = r
                changed.append(r)
            }
        }
        if changed.isEmpty {
            return (existing, [])
        }
        return (sortRecords(Array(map.values)), changed)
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
        localTopicPinOverrides = await db.loadKVAsync("pinned_topics", as: [String: LocalPinOverride].self) ?? [:]
        starredModelsByDevice = await db.loadKVAsync("starred_models", as: [String: [String: [String]]].self) ?? [:]
        providersByDevice = await db.loadKVAsync("providers_by_device", as: [String: [ProviderCatalog]].self) ?? [:]
        delegationSettingsByDevice = await db.loadKVAsync("delegation_settings_by_device", as: [String: DelegationSettingsSpec].self) ?? [:]
        permissionSettingsByDevice = await db.loadKVAsync("permission_settings_by_device", as: [String: PermissionSettingsSpec].self) ?? [:]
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
                } else if self.isDirectMode && self.hostDevices.allSatisfy({ !$0.online }) {
                    intervalNs = 3_000_000_000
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
            await prewarmMarkdownNow(from: items.map(\.run), timeout: .milliseconds(200))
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
