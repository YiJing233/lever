package app.lever.mobile.store

import androidx.compose.runtime.Immutable
import app.lever.mobile.core.LeverBridge
import app.lever.mobile.core.LeverCoreException
import app.lever.mobile.core.push.DeadlineReminderScheduler
import app.lever.mobile.model.*
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.encodeToJsonElement
import kotlinx.serialization.json.put
import java.io.File
import java.security.MessageDigest
import java.util.UUID

@Immutable
data class WorksUiState(
    val worksByDevice: Map<String, WorksSnapshot> = emptyMap(),
    val automationsByDevice: Map<String, AutomationSnapshot> = emptyMap(),
    val unifiedTasks: List<UnifiedTaskItem> = emptyList(),
    val pendingChangesCount: Int = 0,
    val noteDrafts: Map<String, NoteDraft> = emptyMap(),
    val isSyncing: Boolean = false,
    val selectedDeviceFilter: String? = null,
    val noteConflict: NoteConflictState? = null,
)

@Immutable
data class NoteConflictState(
    val deviceId: String,
    val noteId: String,
    val localTitle: String,
    val localProject: String?,
    val localContent: JsonElement,
    val serverNote: TaskNote,
)

/**
 * Cross-device Works, Notes (offline TipTap + Markdown + 3-way merge),
 * Automations, and Offline WorkChange Outbox / Hub Mailbox store
 * mirroring iOS WorksStore.swift.
 */
class WorksStore(private val parent: LeverStore) {
    private val _state = MutableStateFlow(WorksUiState())
    val state: StateFlow<WorksUiState> = _state.asStateFlow()

    private val outboxChanges = mutableListOf<WorkChange>()
    private val noteAssetsDir: File = File(parent.appContext.filesDir, "NoteAssets").apply { mkdirs() }

    fun bootstrap() {
        parent.scope.launch {
            val savedChanges = parent.db.loadKV<List<WorkChange>>("works-outbox").orEmpty()
            outboxChanges.clear()
            outboxChanges.addAll(savedChanges)
            val savedDrafts = parent.db.loadKV<Map<String, NoteDraft>>("note-drafts").orEmpty()

            val cachedWorks = mutableMapOf<String, WorksSnapshot>()
            val cachedAutos = mutableMapOf<String, AutomationSnapshot>()
            for (dev in parent.state.value.hostDevices) {
                parent.db.loadKV<WorksSnapshot>("works:${dev.id}")?.let { cachedWorks[dev.id] = it }
                parent.db.loadKV<AutomationSnapshot>("automations:${dev.id}")?.let { cachedAutos[dev.id] = it }
            }
            _state.update {
                it.copy(
                    worksByDevice = cachedWorks,
                    automationsByDevice = cachedAutos,
                    noteDrafts = savedDrafts,
                    pendingChangesCount = outboxChanges.size,
                )
            }
            rebuildUnifiedTasks()
            refreshAll(silent = true)
        }
    }

    fun selectDeviceFilter(deviceId: String?) {
        _state.update { it.copy(selectedDeviceFilter = deviceId) }
    }

    fun refreshAll(silent: Boolean = false) {
        if (!parent.state.value.isPaired) return
        parent.scope.launch {
            if (!silent) _state.update { it.copy(isSyncing = true) }
            drainWorkChanges()
            val hosts = parent.state.value.hostDevices
            val nextWorks = _state.value.worksByDevice.toMutableMap()
            val nextAutos = _state.value.automationsByDevice.toMutableMap()

            coroutineScope {
                hosts.map { host ->
                    async {
                        if (host.node?.supportsWorks != false) {
                            runCatching {
                                LeverBridge.requestWithSource<WorksSnapshot>(
                                    "GET",
                                    "/api/nodes/${LeverStore.enc(host.id)}/tasks/snapshot",
                                )
                            }.getOrNull()?.let { res ->
                                nextWorks[host.id] = res.value
                                parent.db.saveKV("works:${host.id}", res.value)
                            }
                        }
                        if (host.node?.supportsAutomations != false) {
                            runCatching {
                                LeverBridge.requestWithSource<AutomationSnapshot>(
                                    "GET",
                                    "/api/nodes/${LeverStore.enc(host.id)}/tasks/automation-snapshot",
                                )
                            }.getOrNull()?.let { res ->
                                nextAutos[host.id] = res.value
                                parent.db.saveKV("automations:${host.id}", res.value)
                            }
                        }
                    }
                }.awaitAll()
            }

            _state.update {
                it.copy(
                    worksByDevice = nextWorks,
                    automationsByDevice = nextAutos,
                    isSyncing = false,
                )
            }
            rebuildUnifiedTasks()
        }
    }

    // MARK: - Task Mutations (WorkItems, NoteTasks, Deadlines, Workflows, Dispatch)

    fun createWorkItem(deviceId: String, title: String, body: String?, project: String?, priority: String?) {
        val payload = buildJsonObject {
            put("title", title.trim())
            body?.takeIf { it.isNotBlank() }?.let { put("body", it) }
            project?.takeIf { it.isNotBlank() }?.let { put("project", it) }
            priority?.takeIf { it.isNotBlank() }?.let { put("priority", it) }
        }
        queueOrSendChange(deviceId, "POST", "/tasks/work-items", payload, successBanner = "已新建任务")
    }

    fun toggleTaskDone(item: UnifiedTaskItem) {
        val nextDone = !item.done
        when (item.sourceKind) {
            "noteTask" -> {
                val noteId = item.noteId ?: return
                val payload = buildJsonObject { put("done", nextDone) }
                queueOrSendChange(
                    item.deviceId,
                    "PATCH",
                    "/tasks/notes/${LeverStore.enc(noteId)}/tasks/${LeverStore.enc(item.taskId)}",
                    payload,
                )
            }
            "workItem" -> {
                val payload = buildJsonObject { put("done", nextDone) }
                queueOrSendChange(item.deviceId, "PATCH", "/tasks/work-items/${LeverStore.enc(item.taskId)}", payload)
            }
            else -> {
                val payload = buildJsonObject { put("closed", nextDone) }
                queueOrSendChange(item.deviceId, "PUT", "/tasks/workflows/${LeverStore.enc(item.taskId)}", payload)
            }
        }
    }

    fun setTaskDeadline(deviceId: String, taskId: String, dueAt: Long?, dueDate: String?, snoozedUntil: Long? = null) {
        val payload = buildJsonObject {
            dueAt?.let { put("dueAt", it) }
            dueDate?.let { put("dueDate", it) }
            snoozedUntil?.let { put("snoozedUntil", it) }
        }
        queueOrSendChange(deviceId, "PUT", "/tasks/deadlines/${LeverStore.enc(taskId)}", payload, successBanner = "已更新截止时间")
    }

    fun deleteWorkItem(deviceId: String, workItemId: String) {
        queueOrSendChange(deviceId, "DELETE", "/tasks/work-items/${LeverStore.enc(workItemId)}", null, successBanner = "已删除任务")
    }

    fun dispatchTaskToAgent(deviceId: String, taskId: String, agentId: String) {
        parent.scope.launch {
            runCatching {
                val body = LeverJson.encodeToString(
                    buildJsonObject {
                        put("taskId", taskId)
                        put("agentId", agentId)
                    },
                )
                LeverBridge.requestVoid("POST", "/api/nodes/${LeverStore.enc(deviceId)}/tasks/dispatch", body)
                parent.showBanner("已派发给 Agent 执行")
                refreshAll(silent = true)
            }.onFailure { parent.showBanner(it.message ?: "派发失败（需在线且具备工作区权限）") }
        }
    }

    // MARK: - Notes Load, Save (3-Way Merge + Offline Outbox), Conflict Resolution & Assets

    suspend fun loadNote(deviceId: String, noteId: String): TaskNote? {
        val draftKey = "$deviceId|$noteId"
        val draft = _state.value.noteDrafts[draftKey]
        val fresh = runCatching {
            LeverBridge.request<TaskNote>("GET", "/api/nodes/${LeverStore.enc(deviceId)}/tasks/notes/${LeverStore.enc(noteId)}")
        }.getOrNull()
        if (fresh != null) {
            parent.db.saveNoteDoc(deviceId, fresh, fresh.content.extractPlainText())
            if (draft != null) {
                return fresh.copy(title = draft.title, project = draft.project, content = draft.content)
            }
            return fresh
        }
        val cached = parent.db.loadNoteDoc(deviceId, noteId)
        if (draft != null) {
            return (cached ?: draft.base).copy(title = draft.title, project = draft.project, content = draft.content)
        }
        return cached
    }

    suspend fun createNote(deviceId: String, title: String, project: String?, markdown: Boolean): Result<TaskNote> = runCatching {
        val body = LeverJson.encodeToString(
            buildJsonObject {
                put("title", title.trim().ifEmpty { "未命名笔记" })
                project?.takeIf { it.isNotBlank() }?.let { put("project", it) }
                if (markdown) put("markdown", true)
            },
        )
        val created = LeverBridge.request<TaskNote>("POST", "/api/nodes/${LeverStore.enc(deviceId)}/tasks/notes", body)
        parent.db.saveNoteDoc(deviceId, created, created.content.extractPlainText())
        refreshAll(silent = true)
        created
    }

    suspend fun saveNote(
        deviceId: String,
        baseNote: TaskNote,
        title: String,
        project: String?,
        content: JsonElement,
        assets: List<String> = emptyList(),
        forceOverwrite: Boolean = false,
    ): Result<TaskNote> {
        val draftKey = "$deviceId|${baseNote.id}"
        val draft = NoteDraft(
            base = baseNote,
            title = title,
            project = project,
            content = content,
            assets = assets,
        )
        persistNoteDraft(draftKey, draft)

        val mutationId = UUID.randomUUID().toString().lowercase()
        val body = buildJsonObject {
            put("title", title)
            project?.let { put("project", it) }
            put("content", content)
            put("version", baseNote.version)
            put("mutationId", mutationId)
            if (!forceOverwrite) {
                put("base", LeverJson.encodeToJsonElement(TaskNoteBase(baseNote.title, baseNote.project, baseNote.content)))
            } else {
                put("force", true)
            }
        }

        return try {
            for (hash in assets) {
                uploadCachedNoteAsset(deviceId, hash, viaMailbox = false)
            }
            val saved = LeverBridge.request<TaskNote>(
                "PUT",
                "/api/nodes/${LeverStore.enc(deviceId)}/tasks/notes/${LeverStore.enc(baseNote.id)}",
                LeverJson.encodeToString(body),
            )
            parent.db.saveNoteDoc(deviceId, saved, saved.content.extractPlainText())
            removeNoteDraft(draftKey)
            _state.update { it.copy(noteConflict = null) }
            refreshAll(silent = true)
            Result.success(saved)
        } catch (err: Throwable) {
            if (err is LeverCoreException.Http && err.status == 409) {
                val latest = runCatching {
                    LeverBridge.request<TaskNote>("GET", "/api/nodes/${LeverStore.enc(deviceId)}/tasks/notes/${LeverStore.enc(baseNote.id)}")
                }.getOrNull()
                if (latest != null) {
                    _state.update {
                        it.copy(noteConflict = NoteConflictState(deviceId, baseNote.id, title, project, content, latest))
                    }
                }
                return Result.failure(err)
            }
            // Offline or transient failure: queue into durable WorkChange outbox + Hub mailbox
            val change = WorkChange(
                id = mutationId,
                deviceId = deviceId,
                method = "PUT",
                path = "/tasks/notes/${LeverStore.enc(baseNote.id)}",
                body = body,
                assets = assets,
                noteId = baseNote.id,
            )
            enqueueWorkChange(change)
            val localPreview = baseNote.copy(title = title, project = project, content = content)
            parent.db.saveNoteDoc(deviceId, localPreview, content.extractPlainText())
            parent.showBanner("离线已暂存，联网或电脑唤醒后自动同步")
            Result.success(localPreview)
        }
    }

    fun dismissNoteConflict() {
        _state.update { it.copy(noteConflict = null) }
    }

    fun storeLocalNoteAsset(bytes: ByteArray): String {
        val digest = MessageDigest.getInstance("SHA-256").digest(bytes)
        val hash = digest.joinToString("") { "%02x".format(it) }
        val file = File(noteAssetsDir, hash)
        if (!file.exists()) file.writeBytes(bytes)
        return hash
    }

    private suspend fun uploadCachedNoteAsset(deviceId: String, hash: String, viaMailbox: Boolean) {
        val file = File(noteAssetsDir, hash)
        if (!file.exists()) return
        val b64 = android.util.Base64.encodeToString(file.readBytes(), android.util.Base64.NO_WRAP)
        val payload = LeverJson.encodeToString(buildJsonObject { put("sha256", hash); put("data", b64) })
        if (viaMailbox) {
            val space = parent.state.value.spacePath ?: return
            LeverBridge.requestVoid("PUT", "$space/outbox/${LeverStore.enc(deviceId)}/assets/$hash", payload)
        } else {
            LeverBridge.requestVoid("POST", "/api/nodes/${LeverStore.enc(deviceId)}/tasks/note-assets", payload)
        }
    }

    // MARK: - Automations CRUD & Run Control

    fun toggleAutomation(deviceId: String, automation: Automation) {
        parent.scope.launch {
            runCatching {
                val action = if (automation.enabled) "disable" else "enable"
                LeverBridge.requestVoid(
                    "POST",
                    "/api/nodes/${LeverStore.enc(deviceId)}/tasks/automations/${LeverStore.enc(automation.id)}/$action",
                )
                parent.showBanner(if (automation.enabled) "已暂停自动化" else "已启用自动化")
                refreshAll(silent = true)
            }.onFailure { parent.showBanner(it.message ?: "操作失败（需要管理员权限）") }
        }
    }

    fun runAutomationNow(deviceId: String, automationId: String) {
        parent.scope.launch {
            runCatching {
                LeverBridge.requestVoid(
                    "POST",
                    "/api/nodes/${LeverStore.enc(deviceId)}/tasks/automations/${LeverStore.enc(automationId)}/run",
                )
                parent.showBanner("已触发立即运行")
                refreshAll(silent = true)
            }.onFailure { parent.showBanner(it.message ?: "运行失败（需在线且具备管理员权限）") }
        }
    }

    fun markAutomationRunDone(deviceId: String, runId: String, done: Boolean = true) {
        val payload = buildJsonObject { put("done", done) }
        queueOrSendChange(
            deviceId,
            "PATCH",
            "/tasks/automations/runs/${LeverStore.enc(runId)}",
            payload,
            successBanner = if (done) "已标为已处理" else "已恢复未处理",
        )
    }

    suspend fun saveAutomation(deviceId: String, existingId: String?, input: AutomationInput): Result<Unit> = runCatching {
        val body = LeverJson.encodeToString(input)
        if (existingId == null) {
            LeverBridge.requestVoid("POST", "/api/nodes/${LeverStore.enc(deviceId)}/tasks/automations", body)
            parent.showBanner("已创建自动化")
        } else {
            LeverBridge.requestVoid("PUT", "/api/nodes/${LeverStore.enc(deviceId)}/tasks/automations/${LeverStore.enc(existingId)}", body)
            parent.showBanner("已更新自动化")
        }
        refreshAll(silent = true)
    }

    // MARK: - Offline Outbox & Hub Staggered Mailbox Sync

    private fun queueOrSendChange(
        deviceId: String,
        method: String,
        path: String,
        body: JsonElement?,
        successBanner: String? = null,
    ) {
        val change = WorkChange(
            id = UUID.randomUUID().toString().lowercase(),
            deviceId = deviceId,
            method = method,
            path = path,
            body = body,
        )
        parent.scope.launch {
            runCatching {
                val raw = body?.let { LeverJson.encodeToString(JsonElement.serializer(), it) }.orEmpty()
                LeverBridge.requestVoid(method, "/api/nodes/${LeverStore.enc(deviceId)}$path", raw)
                successBanner?.let { parent.showBanner(it) }
                refreshAll(silent = true)
            }.onFailure { err ->
                if (err is LeverCoreException.Http && err.status in 400..499) {
                    parent.showBanner(err.message ?: "操作被拒绝")
                } else {
                    enqueueWorkChange(change)
                    parent.showBanner("离线已暂存，恢复连接后自动同步")
                }
            }
        }
    }

    private suspend fun enqueueWorkChange(change: WorkChange) {
        outboxChanges.add(change)
        parent.db.saveKV("works-outbox", outboxChanges.toList())
        _state.update { it.copy(pendingChangesCount = outboxChanges.size) }
        drainWorkChanges()
    }

    private suspend fun drainWorkChanges() {
        if (outboxChanges.isEmpty()) return
        val remaining = mutableListOf<WorkChange>()
        val space = parent.state.value.spacePath
        val isDirect = parent.state.value.isDirectMode

        for (change in outboxChanges) {
            val device = parent.deviceById(change.deviceId)
            val rawBody = change.body?.let { LeverJson.encodeToString(JsonElement.serializer(), it) }.orEmpty()
            if (device?.online == true) {
                val ok = runCatching {
                    for (h in change.assets) uploadCachedNoteAsset(change.deviceId, h, viaMailbox = false)
                    LeverBridge.requestVoid(change.method, "/api/nodes/${LeverStore.enc(change.deviceId)}${change.path}", rawBody)
                    true
                }.getOrDefault(false)
                if (ok) {
                    change.noteId?.let { removeNoteDraft("${change.deviceId}|$it") }
                    continue
                }
            }
            // Device offline + Hub available + mailbox_v1: hand off to Hub staggered mailbox
            if (!isDirect && space != null && !change.mailboxed && device?.node?.supportsMailbox == true) {
                val handedOff = runCatching {
                    for (h in change.assets) uploadCachedNoteAsset(change.deviceId, h, viaMailbox = true)
                    val envelope = LeverJson.encodeToString(
                        buildJsonObject {
                            put("id", change.id)
                            put("method", change.method)
                            put("path", change.path)
                            change.body?.let { put("body", it) }
                        },
                    )
                    LeverBridge.requestVoid("POST", "$space/outbox/${LeverStore.enc(change.deviceId)}", envelope)
                    true
                }.getOrDefault(false)
                if (handedOff) {
                    remaining.add(change.copy(mailboxed = true))
                    continue
                }
            }
            remaining.add(change)
        }
        outboxChanges.clear()
        outboxChanges.addAll(remaining)
        parent.db.saveKV("works-outbox", outboxChanges.toList())
        _state.update { it.copy(pendingChangesCount = outboxChanges.size) }
    }

    private suspend fun persistNoteDraft(key: String, draft: NoteDraft) {
        val next = _state.value.noteDrafts + (key to draft)
        _state.update { it.copy(noteDrafts = next) }
        parent.db.saveKV("note-drafts", next)
    }

    private suspend fun removeNoteDraft(key: String) {
        if (!_state.value.noteDrafts.containsKey(key)) return
        val next = _state.value.noteDrafts - key
        _state.update { it.copy(noteDrafts = next) }
        parent.db.saveKV("note-drafts", next)
    }

    private fun rebuildUnifiedTasks() {
        val devicesById = parent.state.value.hostDevices.associateBy { it.id }
        val items = mutableListOf<UnifiedTaskItem>()

        for ((devId, snap) in _state.value.worksByDevice) {
            val devName = devicesById[devId]?.name ?: devId
            val wfByTask = snap.workflows.associateBy { it.taskId }
            val dlByTask = snap.deadlines.associateBy { it.taskId }
            val execByTask = snap.executions.groupBy { it.taskId }.mapValues { (_, list) -> list.lastOrNull() }

            for (wi in snap.workItems) {
                val wf = wfByTask[wi.id]
                val dl = dlByTask[wi.id]
                items.add(
                    UnifiedTaskItem(
                        deviceId = devId,
                        deviceName = devName,
                        taskId = wi.id,
                        sourceKind = "workItem",
                        title = wi.title,
                        body = wi.body,
                        project = wi.project,
                        priority = wi.priority,
                        assigneeAgentId = wi.assigneeAgentId,
                        done = wi.done,
                        closed = wf?.closed == true,
                        accepted = wf?.accepted == true,
                        dueAt = dl?.dueAt,
                        dueDate = dl?.dueDate,
                        snoozedUntil = wf?.snoozedUntil ?: dl?.snoozedUntil,
                        execution = execByTask[wi.id],
                        createdAt = wi.createdAt,
                    ),
                )
            }
            for (nt in snap.noteTasks) {
                val wf = wfByTask[nt.id]
                val dl = dlByTask[nt.id]
                items.add(
                    UnifiedTaskItem(
                        deviceId = devId,
                        deviceName = devName,
                        taskId = nt.id,
                        sourceKind = "noteTask",
                        title = nt.title,
                        noteId = nt.noteId,
                        assigneeAgentId = nt.agentId,
                        done = nt.done == true,
                        closed = wf?.closed == true,
                        accepted = wf?.accepted == true,
                        dueAt = dl?.dueAt,
                        dueDate = dl?.dueDate,
                        snoozedUntil = wf?.snoozedUntil ?: dl?.snoozedUntil,
                        execution = execByTask[nt.id],
                    ),
                )
            }
            for (ext in snap.externalTasks) {
                val wf = wfByTask[ext.id]
                val dl = dlByTask[ext.id]
                items.add(
                    UnifiedTaskItem(
                        deviceId = devId,
                        deviceName = devName,
                        taskId = ext.id,
                        sourceKind = "external",
                        title = ext.title,
                        body = ext.body,
                        project = ext.project,
                        done = ext.done,
                        closed = wf?.closed == true,
                        accepted = wf?.accepted == true,
                        dueAt = dl?.dueAt ?: ext.dueAt,
                        dueDate = dl?.dueDate ?: ext.dueDate,
                        snoozedUntil = wf?.snoozedUntil ?: dl?.snoozedUntil,
                        execution = execByTask[ext.id],
                        externalUrl = ext.url,
                    ),
                )
            }
        }

        items.sortWith(
            compareBy<UnifiedTaskItem> { it.done || it.closed }
                .thenByDescending { it.needsAttention }
                .thenByDescending { it.isActiveExecution }
                .thenBy { it.dueAt ?: Long.MAX_VALUE }
                .thenByDescending { LeverDate.timestamp(it.createdAt) },
        )
        _state.update { it.copy(unifiedTasks = items) }
        rescheduleDeadlines()
    }

    fun rescheduleDeadlines() {
        DeadlineReminderScheduler.syncReminders(
            context = parent.appContext,
            enabled = parent.state.value.deadlineRemindersEnabled,
            tasks = _state.value.unifiedTasks,
        )
    }
}
