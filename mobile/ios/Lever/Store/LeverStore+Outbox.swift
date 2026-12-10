import Foundation

extension LeverStore {
    private static let outboxMaxConcurrentScopes = 2
    private static let outboxMaxAttempts = 12

    /// Persists the command in SQLite BEFORE optimistic UI/network dispatch,
    /// marks `enqueue_started = 1` BEFORE POSTing, and reconciles via
    /// `GET /nodes/{device}/commands/{id}` if a transient failure or restart
    /// interrupts the response.
    func enqueueDurableCommand(_ intent: CommandIntent, space: String) async throws -> InboxItem {
        let now = Date().timeIntervalSince1970
        let scopeKey = intent.chatId ?? intent.sessionId ?? intent.agentId ?? intent.deviceId
        let encoded = try JSONEncoder().encode(intent)
        let row = AppDatabase.OutboxRow(
            id: intent.id,
            deviceId: intent.deviceId,
            scopeKey: scopeKey,
            kind: intent.kind,
            payload: encoded,
            state: "queued",
            enqueueStarted: false,
            attempts: 0,
            error: "",
            createdAt: now,
            updatedAt: now
        )
        await db.upsertOutbox(row)
        outboxPendingCount = max(1, outboxPendingCount + 1)

        await db.markOutboxEnqueueStarted(id: intent.id)
        do {
            let item = try await submit(intent, space: space)
            db.deleteOutbox(id: intent.id)
            outboxPendingCount = max(0, outboxPendingCount - 1)
            return item
        } catch {
            if isDefinitiveRejection(error) {
                db.deleteOutbox(id: intent.id)
                outboxPendingCount = max(0, outboxPendingCount - 1)
            } else {
                // Keep row queued with enqueue_started=1 so drainDurableOutbox
                // checks GET /commands/{id} first and retries idempotently.
                db.updateOutboxState(
                    id: intent.id,
                    state: "queued",
                    attempts: 1,
                    error: error.localizedDescription
                )
            }
            throw error
        }
    }

    func scheduleDurableOutboxDrain() {
        guard isPaired, spacePath != nil else { return }
        if outboxDrainTask != nil { return }
        let revision = workspaceRevision
        outboxDrainTask = Task { [weak self] in
            defer { self?.outboxDrainTask = nil }
            guard let self, self.workspaceRevision == revision else { return }
            await self.drainDurableOutbox()
        }
    }

    /// Drains persisted SQLite outbox rows using strict per-(deviceId, scopeKey)
    /// FIFO ordering and cross-scope round-robin concurrency (`maxConcurrent = 2`).
    func drainDurableOutbox() async {
        guard isPaired, let sPath = spacePath else { return }
        let revision = workspaceRevision
        let rows = await db.loadPendingOutbox()
        guard revision == workspaceRevision else { return }
        outboxPendingCount = rows.count
        guard !rows.isEmpty else { return }

        // Group FIFO queues per (deviceId, scopeKey) preserving global created_at order.
        var scopeOrder: [String] = []
        var queues: [String: [AppDatabase.OutboxRow]] = [:]
        for row in rows {
            let key = "\(row.deviceId)|\(row.scopeKey)"
            if queues[key] == nil {
                scopeOrder.append(key)
            }
            queues[key, default: []].append(row)
        }

        // Round-robin dispatch across independent scopes up to maxConcurrentScopes.
        let decoder = JSONDecoder()
        var activeScopes = scopeOrder
        while !activeScopes.isEmpty && !Task.isCancelled && workspaceRevision == revision {
            let batch = Array(activeScopes.prefix(Self.outboxMaxConcurrentScopes))
            activeScopes.removeFirst(batch.count)
            var nextRound: [String] = []

            for scope in batch {
                guard var list = queues[scope], let row = list.first else { continue }
                guard let intent = try? decoder.decode(CommandIntent.self, from: row.payload) else {
                    db.deleteOutbox(id: row.id)
                    list.removeFirst()
                    queues[scope] = list
                    if !list.isEmpty { nextRound.append(scope) }
                    continue
                }
                guard let dev = hostDevices.first(where: { $0.id == intent.deviceId }), dev.online else {
                    // Device offline: keep FIFO head intact for this scope.
                    continue
                }
                if row.attempts >= Self.outboxMaxAttempts {
                    db.updateOutboxState(id: row.id, state: "failed", attempts: row.attempts, error: L("达到最大重试次数", "Maximum retries reached"))
                    list.removeFirst()
                    queues[scope] = list
                    if !list.isEmpty { nextRound.append(scope) }
                    continue
                }

                let succeeded = await replayOutboxRow(row: row, intent: intent, spacePath: sPath)
                if succeeded {
                    list.removeFirst()
                    queues[scope] = list
                    if !list.isEmpty {
                        nextRound.append(scope)
                    }
                }
                // On transient failure for a scope head, stop draining THAT scope
                // to preserve strict per-scope FIFO order.
            }
            activeScopes.append(contentsOf: nextRound)
        }

        let remaining = await db.loadPendingOutbox()
        if workspaceRevision == revision {
            outboxPendingCount = remaining.count
        }
    }

    private func replayOutboxRow(row: AppDatabase.OutboxRow, intent: CommandIntent, spacePath: String) async -> Bool {
        let base = "\(spacePath)/nodes/\(intent.deviceId)"
        // Crash/restart safety: if enqueue_started was persisted before crash/disconnect,
        // ALWAYS verify command status on Host first before retrying POST.
        if row.enqueueStarted {
            if let existing: CommandReceipt = try? await bridge.request("GET", path: "\(base)/commands/\(intent.id)") {
                db.deleteOutbox(id: row.id)
                confirmPendingSend(localId: intent.id, receipt: existing)
                if let chatId = existing.chatId ?? intent.chatId {
                    if let sid = intent.sessionId, activeTopicId == sid {
                        await refreshTopic(deviceId: intent.deviceId, chatId: chatId, isPrivate: intent.privateFlag == true, topicId: sid, forceFresh: true)
                    } else {
                        let key = chatKey(deviceId: intent.deviceId, chatId: chatId, isPrivate: intent.privateFlag == true)
                        await refreshChatByKey(key, spacePath: spacePath, showLoading: false, forceFresh: true)
                    }
                }
                scheduleTargetedIndexSync(deviceId: intent.deviceId)
                return true
            }
        } else {
            await db.markOutboxEnqueueStarted(id: row.id)
        }

        do {
            let item = try await submit(intent, space: spacePath)
            db.deleteOutbox(id: row.id)
            confirmPendingSend(localId: intent.id, receipt: item.receipt)
            if let chatId = item.receipt.chatId ?? intent.chatId {
                if let sid = intent.sessionId, activeTopicId == sid {
                    await refreshTopic(deviceId: intent.deviceId, chatId: chatId, isPrivate: intent.privateFlag == true, topicId: sid, forceFresh: true)
                } else {
                    let key = chatKey(deviceId: intent.deviceId, chatId: chatId, isPrivate: intent.privateFlag == true)
                    await refreshChatByKey(key, spacePath: spacePath, showLoading: false, forceFresh: true)
                }
            }
            scheduleTargetedIndexSync(deviceId: intent.deviceId)
            return true
        } catch {
            if isDefinitiveRejection(error) {
                db.deleteOutbox(id: row.id)
                failPendingSend(localId: intent.id)
                return true
            }
            db.updateOutboxState(
                id: row.id,
                state: "queued",
                attempts: row.attempts + 1,
                error: error.localizedDescription
            )
            return false
        }
    }
}
