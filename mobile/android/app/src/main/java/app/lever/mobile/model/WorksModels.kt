package app.lever.mobile.model

import androidx.compose.runtime.Immutable
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put

fun JsonElement.extractPlainText(): String {
    val obj = this as? JsonObject ?: return ""
    obj["text"]?.jsonPrimitive?.contentOrNull?.let { return it }
    val children = obj["content"] as? JsonArray ?: return ""
    val isBlock = obj["type"]?.jsonPrimitive?.contentOrNull in setOf("paragraph", "heading", "codeBlock")
    return children.joinToString(if (isBlock) "" else "\n") { it.extractPlainText() }
}

@Immutable
@Serializable
data class TaskNoteSummary(
    val id: String,
    val title: String = "",
    val project: String? = null,
    val version: String? = null,
    val updatedAt: Long? = null,
    val state: String = "active",
    val markdown: Boolean? = null,
    val links: List<String>? = null,
    val directory: String? = null,
    val conflict: String? = null,
)

@Immutable
@Serializable
data class TaskNoteBase(
    val title: String,
    val project: String? = null,
    val content: JsonElement,
)

@Immutable
@Serializable
data class TaskNote(
    val id: String,
    val title: String = "",
    val project: String? = null,
    val state: String? = null,
    val version: String = "",
    val path: String = "",
    val directory: String? = null,
    val content: JsonElement = JsonNull,
    val base: TaskNoteBase? = null,
    val mutationId: String? = null,
    val merged: Boolean? = null,
) {
    val isMarkdown: Boolean
        get() = path.lowercase().endsWith(".md") || path.lowercase().endsWith(".markdown")

    val markdownSource: String
        get() = (content as? JsonObject)?.get("content")?.let { it as? JsonArray }?.firstOrNull()?.extractPlainText().orEmpty()

    companion object {
        fun markdownContent(source: String): JsonObject = buildJsonObject {
            put("type", "doc")
            put(
                "content",
                buildJsonArray {
                    add(
                        buildJsonObject {
                            put("type", "codeBlock")
                            put(
                                "content",
                                buildJsonArray {
                                    if (source.isNotEmpty()) {
                                        add(
                                            buildJsonObject {
                                                put("type", "text")
                                                put("text", source)
                                            },
                                        )
                                    }
                                },
                            )
                        },
                    )
                },
            )
        }
    }
}

@Immutable
@Serializable
data class NoteTask(
    val id: String,
    val noteId: String = "",
    val title: String = "",
    val done: Boolean? = null,
    val agentId: String? = null,
    val repository: String? = null,
)

@Immutable
@Serializable
data class RunLocation(
    val chatId: String = "",
    val sessionId: String = "",
    val runId: String = "",
    val topic: Boolean? = null,
)

@Immutable
@Serializable
data class WorkItem(
    val id: String,
    val title: String = "",
    val body: String? = null,
    val project: String? = null,
    val priority: String? = null,
    val createdByAgentId: String? = null,
    val assigneeAgentId: String? = null,
    val origin: RunLocation? = null,
    val createdAt: String = "",
    val done: Boolean = false,
)

@Immutable
@Serializable
data class ExternalTask(
    val id: String,
    val source: String = "",
    val project: String = "",
    val intakeMode: String? = null,
    val reference: String = "",
    val kind: String = "",
    val state: String = "",
    val title: String = "",
    val done: Boolean = false,
    val url: String? = null,
    val body: String? = null,
    val dueAt: Long? = null,
    val dueDate: String? = null,
)

@Immutable
@Serializable
data class TaskExecution(
    val automationId: String? = null,
    val title: String? = null,
    val topic: Boolean? = null,
    val record: String? = null,
    val taskId: String = "",
    val noteId: String? = null,
    val chatId: String = "",
    val agentId: String = "",
    val sessionId: String = "",
    val runId: String = "",
    val status: String = "",
    val activityAt: String? = null,
    val done: Boolean = false,
)

@Immutable
@Serializable
data class TaskQueueEntry(
    val id: String,
    val agentId: String = "",
    val position: Int? = null,
    val error: String? = null,
)

@Immutable
@Serializable
data class TaskWorkflow(
    val disposition: String? = null,
    val taskId: String,
    val accepted: Boolean = false,
    val closed: Boolean = false,
    val snoozedUntil: Long? = null,
    val queue: TaskQueueEntry? = null,
)

@Immutable
@Serializable
data class TaskViewFilters(
    val status: List<String>? = null,
    val project: List<String>? = null,
    val agent: List<String>? = null,
    val note: List<String>? = null,
    val source: List<String>? = null,
    val kind: List<String>? = null,
    val remote: List<String>? = null,
    val due: List<String>? = null,
)

@Immutable
@Serializable
data class TaskView(
    val id: String,
    val name: String = "",
    val group: String = "",
    val sort: String? = null,
    val filters: TaskViewFilters = TaskViewFilters(),
    val quickFilter: String? = null,
    val revision: Long = 0L,
)

@Immutable
@Serializable
data class TaskDeadline(
    val taskId: String,
    val dueAt: Long? = null,
    val dueDate: String? = null,
    val remindOffsets: List<Int>? = null,
    val snoozedUntil: Long? = null,
)

@Immutable
@Serializable
data class TaskSource(
    val id: String,
    val pluginId: String = "",
    val contributionId: String = "",
    val name: String = "",
    val summary: String? = null,
    val intakeMode: String? = null,
    val defaultAgentId: String? = null,
    val autoQueue: Boolean = false,
    val safePlanOnly: Boolean = true,
    val enabled: Boolean = false,
    val pluginEnabled: Boolean = false,
    val syncPending: Boolean = false,
    val lastSyncedAt: Long? = null,
    val error: String? = null,
)

@Immutable
@Serializable
data class TaskReminderSettings(
    val defaultRemindOffsets: List<Int> = listOf(15),
    val allDayReminderTime: String = "09:00",
)

@Immutable
@Serializable
data class AgentTaskQueueSettings(
    val taskConcurrency: Int? = null,
    val taskStartIntervalMinutes: Int? = null,
    val taskQueuePaused: Boolean? = null,
)

@Immutable
@Serializable
data class WorksSnapshot(
    val notes: List<TaskNoteSummary> = emptyList(),
    val noteTasks: List<NoteTask> = emptyList(),
    val workItems: List<WorkItem> = emptyList(),
    val externalTasks: List<ExternalTask> = emptyList(),
    val executions: List<TaskExecution> = emptyList(),
    val workflows: List<TaskWorkflow> = emptyList(),
    val views: List<TaskView> = emptyList(),
    val deadlines: List<TaskDeadline> = emptyList(),
    val sources: List<TaskSource> = emptyList(),
    val reminderSettings: TaskReminderSettings = TaskReminderSettings(),
    val agentQueues: Map<String, AgentTaskQueueSettings>? = null,
    val notesError: String? = null,
)

// MARK: - Automations

@Immutable
@Serializable
data class AutomationSchedule(
    val date: String? = null,
    val time: String? = null,
    val timezone: String? = null,
    val weekdays: List<Int>? = null,
    val dayOfMonth: Int? = null,
    val intervalMinutes: Int? = null,
)

@Immutable
@Serializable
data class AutomationEventSource(
    val pluginId: String = "",
    val contributionId: String = "",
    val config: Map<String, String>? = null,
)

@Immutable
@Serializable
data class AutomationTrigger(
    val kind: String = "interval",
    val schedule: AutomationSchedule? = null,
    val batchSize: Int? = null,
    val source: AutomationEventSource? = null,
)

@Immutable
@Serializable
data class AutomationDestination(
    val mode: String = "agent",
    val chatId: String? = null,
    val agentId: String? = null,
    val workingCopyId: String? = null,
)

@Immutable
@Serializable
data class AutomationSelection(
    val provider: String? = null,
    val model: String? = null,
    val permission: String? = null,
    val effort: String? = null,
    val speed: String? = null,
    val fast: Boolean? = null,
)

@Immutable
@Serializable
data class AutomationTarget(
    val id: String = "primary",
    val agentId: String = "",
    val chatId: String? = null,
    val workingCopyId: String? = null,
    val selection: AutomationSelection? = null,
    val prompt: String? = null,
    val enabled: Boolean? = true,
)

@Serializable
data class AutomationInput(
    val name: String,
    val prompt: String,
    val trigger: AutomationTrigger,
    val destination: AutomationDestination,
    val selection: AutomationSelection? = null,
    val targets: List<AutomationTarget>? = null,
    val notifyPolicy: String? = null,
    val deliveryMode: String? = null,
    val workItem: Boolean? = null,
    val quiet: Boolean? = null,
)

@Immutable
@Serializable
data class AutomationRunSummary(
    val runId: String? = null,
    val targetId: String? = null,
    val agentId: String? = null,
    val status: String = "",
    val done: Boolean? = null,
    val createdAt: String = "",
)

@Immutable
@Serializable
data class Automation(
    val id: String,
    val name: String = "",
    val prompt: String = "",
    val trigger: AutomationTrigger = AutomationTrigger(),
    val destination: AutomationDestination = AutomationDestination(),
    val selection: AutomationSelection? = null,
    val targets: List<AutomationTarget>? = null,
    val notifyPolicy: String? = null,
    val deliveryMode: String? = null,
    val workItem: Boolean? = null,
    val quiet: Boolean? = null,
    val enabled: Boolean = false,
    val nextAt: Long? = null,
    val pendingEvents: Int = 0,
    val eventUrl: String? = null,
    val eventToken: String? = null,
    val error: String? = null,
    val sourceReady: Boolean? = null,
    val sourceError: String? = null,
    val sourceDisabled: Boolean? = null,
    val sourceSecrets: List<String>? = null,
    val boundChatId: String? = null,
    val boundChats: Map<String, String>? = null,
    val recentRuns: List<AutomationRunSummary>? = null,
) {
    fun toInput(): AutomationInput = AutomationInput(
        name = name,
        prompt = prompt,
        trigger = trigger,
        destination = destination,
        selection = selection,
        targets = targets,
        notifyPolicy = notifyPolicy,
        deliveryMode = deliveryMode,
        workItem = workItem,
        quiet = quiet,
    )
}

@Immutable
@Serializable
data class AutomationPullRequest(
    val repository: String = "",
    val number: String = "",
    val label: String? = null,
)

@Immutable
@Serializable
data class AutomationChangeSummary(
    val files: Int = 0,
    val additions: Int = 0,
    val deletions: Int = 0,
)

@Immutable
@Serializable
data class AutomationRun(
    val canPause: Boolean? = null,
    val id: String,
    val automationId: String = "",
    val targetId: String? = null,
    val agentId: String? = null,
    val name: String = "",
    val trigger: String = "",
    val createdAt: String = "",
    val finishedAt: String? = null,
    val plannedAt: Long? = null,
    val eventCount: Int? = null,
    val eventPayload: String? = null,
    val status: String = "",
    val done: Boolean? = null,
    val error: String? = null,
    val summary: String? = null,
    val pullRequests: List<AutomationPullRequest>? = null,
    val reportItems: List<String>? = null,
    val changeSummary: AutomationChangeSummary? = null,
    val scopePath: String? = null,
    val replyCount: Int? = null,
    val workItemIds: List<String>? = null,
    val execution: TaskExecution? = null,
)

@Immutable
@Serializable
data class EventSourceField(
    val id: String,
    val label: String = "",
    val kind: String = "text",
    val required: Boolean? = null,
    val default: String? = null,
    val placeholder: String? = null,
)

@Immutable
@Serializable
data class EventSourceContribution(
    val id: String,
    val name: String = "",
    val fields: List<EventSourceField> = emptyList(),
)

@Immutable
@Serializable
data class AutomationEventType(
    val pluginId: String = "",
    val enabled: Boolean = false,
    val label: String = "",
    val contribution: EventSourceContribution = EventSourceContribution(""),
)

@Immutable
@Serializable
data class AutomationSnapshot(
    val automations: List<Automation> = emptyList(),
    val runs: List<AutomationRun> = emptyList(),
    val eventTypes: List<AutomationEventType> = emptyList(),
)

// MARK: - Offline Work Change & Note Draft

@Serializable
data class WorkChange(
    val id: String,
    val deviceId: String,
    val method: String,
    val path: String,
    val body: JsonElement? = null,
    val assets: List<String> = emptyList(),
    val noteId: String? = null,
    val attempted: Boolean = false,
    val mailboxed: Boolean = false,
)

@Serializable
data class NoteDraft(
    val base: TaskNote,
    val title: String,
    val project: String? = null,
    val content: JsonElement,
    val assets: List<String> = emptyList(),
    val conflict: Boolean = false,
    val updatedAt: Long = System.currentTimeMillis(),
)

@Immutable
data class UnifiedTaskItem(
    val deviceId: String,
    val deviceName: String,
    val taskId: String,
    val sourceKind: String, // "workItem" | "noteTask" | "external"
    val title: String,
    val body: String? = null,
    val project: String? = null,
    val priority: String? = null,
    val noteId: String? = null,
    val assigneeAgentId: String? = null,
    val done: Boolean = false,
    val closed: Boolean = false,
    val accepted: Boolean = false,
    val dueAt: Long? = null,
    val dueDate: String? = null,
    val snoozedUntil: Long? = null,
    val execution: TaskExecution? = null,
    val externalUrl: String? = null,
    val createdAt: String = "",
) {
    val compositeId: String get() = "$deviceId:$taskId"
    val isActiveExecution: Boolean get() = execution != null && isActiveRunStatus(execution.status)
    val needsAttention: Boolean get() = execution?.status == "waiting_user" || execution?.status == "failed"
}
