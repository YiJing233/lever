package app.lever.mobile.ui.automations

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.*
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.lever.mobile.i18n.L
import app.lever.mobile.model.*
import app.lever.mobile.store.LeverStore
import app.lever.mobile.store.LeverUiState
import app.lever.mobile.store.WorksStore
import app.lever.mobile.theme.LeverHaptics
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.iosPressClickable
import app.lever.mobile.ui.chat.MarkdownContentView
import kotlinx.coroutines.launch

private enum class AutomationTab {
    RUNS,
    PLANS;

    val label: String
        get() = when (this) {
            RUNS -> L("收件箱", "Inbox")
            PLANS -> L("计划列表", "Plans")
        }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AutomationsScreen(
    store: LeverStore,
    state: LeverUiState,
    worksStore: WorksStore,
) {
    val colors = LeverTheme.colors
    val view = LocalView.current
    val scope = rememberCoroutineScope()
    val worksState by worksStore.state.collectAsState()

    var activeTab by remember { mutableStateOf(AutomationTab.RUNS) }
    var selectedRun by remember { mutableStateOf<Pair<String, AutomationRun>?>(null) }
    var editingPlan by remember { mutableStateOf<Pair<String, Automation?>?>(null) }
    var memoryPlan by remember { mutableStateOf<Pair<String, Automation>?>(null) }

    val deviceFilter = worksState.selectedDeviceFilter

    val runs = remember(worksState.automationsByDevice, deviceFilter) {
        buildList {
            for ((devId, snap) in worksState.automationsByDevice) {
                if (deviceFilter != null && devId != deviceFilter) continue
                val devName = store.deviceById(devId)?.name ?: devId
                snap.runs.forEach { add(Triple(devId, devName, it)) }
            }
        }.sortedByDescending { LeverDate.timestamp(it.third.createdAt) }
    }

    val plans = remember(worksState.automationsByDevice, deviceFilter) {
        buildList {
            for ((devId, snap) in worksState.automationsByDevice) {
                if (deviceFilter != null && devId != deviceFilter) continue
                val devName = store.deviceById(devId)?.name ?: devId
                snap.automations.forEach { add(Triple(devId, devName, it)) }
            }
        }
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .background(colors.canvas),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .statusBarsPadding()
                .padding(horizontal = 16.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(L("自动化", "Automations"), style = MaterialTheme.typography.headlineSmall, color = colors.inkPrimary)
            val adminDevice = state.hostDevices.firstOrNull { it.node?.accessLevel == "admin" }
            if (adminDevice != null) {
                Box(
                    contentAlignment = Alignment.Center,
                    modifier = Modifier
                        .size(36.dp)
                        .clip(CircleShape)
                        .background(colors.surfaceInset)
                        .iosPressClickable {
                            LeverHaptics.light(view)
                            editingPlan = adminDevice.id to null
                        },
                ) {
                    Icon(Icons.Outlined.Add, contentDescription = L("新建自动化", "New Automation"), tint = colors.inkPrimary, modifier = Modifier.size(20.dp))
                }
            }
        }

        // Segmented Tabs
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 16.dp, vertical = 4.dp)
                .clip(RoundedCornerShape(12.dp))
                .background(colors.surfaceInset)
                .padding(3.dp),
        ) {
            AutomationTab.entries.forEach { tab ->
                val picked = activeTab == tab
                Box(
                    contentAlignment = Alignment.Center,
                    modifier = Modifier
                        .weight(1f)
                        .clip(RoundedCornerShape(9.dp))
                        .background(if (picked) colors.segmentedThumb else Color.Transparent)
                        .iosPressClickable { activeTab = tab }
                        .padding(vertical = 7.dp),
                ) {
                    Text(
                        text = tab.label,
                        fontSize = 13.sp,
                        fontWeight = if (picked) FontWeight.SemiBold else FontWeight.Normal,
                        color = if (picked) colors.inkPrimary else colors.inkSecondary,
                    )
                }
            }
        }

        PullToRefreshBox(
            isRefreshing = worksState.isSyncing,
            onRefresh = { worksStore.refreshAll(silent = false) },
            modifier = Modifier.weight(1f),
        ) {
            when (activeTab) {
                AutomationTab.RUNS -> {
                    if (runs.isEmpty()) {
                        Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                            Column(horizontalAlignment = Alignment.CenterHorizontally, modifier = Modifier.padding(32.dp)) {
                                Icon(Icons.Outlined.Bolt, contentDescription = null, tint = colors.inkTertiary, modifier = Modifier.size(36.dp))
                                Spacer(Modifier.height(10.dp))
                                Text(L("暂无自动化运行记录", "No automation runs yet"), style = MaterialTheme.typography.titleSmall, color = colors.inkPrimary)
                            }
                        }
                    } else {
                        LazyColumn(
                            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            items(runs, key = { "${it.first}:${it.third.id}" }) { (devId, devName, run) ->
                                val statusColor = when (run.status) {
                                    "waiting_user" -> colors.approvalAmber
                                    "failed" -> colors.unreadRed
                                    "running", "starting" -> colors.runningEmerald
                                    else -> colors.inkTertiary
                                }
                                Column(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(RoundedCornerShape(14.dp))
                                        .background(colors.surface)
                                        .border(0.5.dp, colors.hairline, RoundedCornerShape(14.dp))
                                        .iosPressClickable { selectedRun = devId to run }
                                        .padding(14.dp),
                                    verticalArrangement = Arrangement.spacedBy(5.dp),
                                ) {
                                    Row(
                                        modifier = Modifier.fillMaxWidth(),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.SpaceBetween,
                                    ) {
                                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.weight(1f)) {
                                            Box(Modifier.size(7.dp).clip(CircleShape).background(statusColor))
                                            Text(run.name.ifBlank { run.automationId }, style = MaterialTheme.typography.titleSmall, color = colors.inkPrimary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                        }
                                        Text(LeverDate.compact(run.createdAt), fontSize = 11.sp, color = colors.inkTertiary)
                                    }
                                    val snippet = run.summary?.takeIf { it.isNotBlank() } ?: run.error ?: runStatusLabel(run.status)
                                    Text(
                                        text = stripMarkdownPreview(snippet),
                                        style = MaterialTheme.typography.bodySmall,
                                        color = if (!run.error.isNullOrBlank()) colors.unreadRed else colors.inkSecondary,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                                        Text(runStatusLabel(run.status), fontSize = 11.sp, color = statusColor, fontWeight = FontWeight.Medium)
                                        if (run.done == true) {
                                            Text(L("已处理", "Done"), fontSize = 11.sp, color = colors.inkTertiary)
                                        }
                                        if (state.hostDevices.size > 1) {
                                            Text(devName, fontSize = 11.sp, color = colors.inkTertiary)
                                        }
                                    }
                                }
                            }
                            item { Spacer(Modifier.height(16.dp)) }
                        }
                    }
                }

                AutomationTab.PLANS -> {
                    if (plans.isEmpty()) {
                        Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                            Text(L("暂无自动化计划", "No automation plans yet"), color = colors.inkTertiary)
                        }
                    } else {
                        LazyColumn(
                            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            items(plans, key = { "${it.first}:${it.third.id}" }) { (devId, devName, plan) ->
                                val isAdmin = store.deviceById(devId)?.node?.accessLevel == "admin"
                                Column(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(RoundedCornerShape(14.dp))
                                        .background(colors.surface)
                                        .border(0.5.dp, colors.hairline, RoundedCornerShape(14.dp))
                                        .padding(14.dp),
                                    verticalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    Row(
                                        modifier = Modifier.fillMaxWidth(),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.SpaceBetween,
                                    ) {
                                        Column(modifier = Modifier.weight(1f)) {
                                            Text(plan.name.ifBlank { plan.id }, style = MaterialTheme.typography.titleSmall, color = colors.inkPrimary)
                                            Text(
                                                text = describeTrigger(plan.trigger) + if (state.hostDevices.size > 1) " · $devName" else "",
                                                style = MaterialTheme.typography.bodySmall,
                                                color = colors.inkTertiary,
                                            )
                                        }
                                        Switch(
                                            checked = plan.enabled,
                                            onCheckedChange = {
                                                LeverHaptics.light(view)
                                                worksStore.toggleAutomation(devId, plan)
                                            },
                                            enabled = isAdmin,
                                        )
                                    }
                                    if (plan.prompt.isNotBlank()) {
                                        Text(plan.prompt, style = MaterialTheme.typography.bodySmall, color = colors.inkSecondary, maxLines = 2, overflow = TextOverflow.Ellipsis)
                                    }
                                    plan.error?.takeIf { it.isNotBlank() }?.let { err ->
                                        Text(err, style = MaterialTheme.typography.bodySmall, color = colors.unreadRed)
                                    }
                                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                        if (isAdmin) {
                                            Text(
                                                text = L("立即运行", "Run Now"),
                                                fontSize = 12.sp,
                                                fontWeight = FontWeight.Medium,
                                                color = colors.inkPrimary,
                                                modifier = Modifier
                                                    .clip(RoundedCornerShape(8.dp))
                                                    .background(colors.surfaceInset)
                                                    .iosPressClickable {
                                                        LeverHaptics.confirm(view)
                                                        worksStore.runAutomationNow(devId, plan.id)
                                                    }
                                                    .padding(horizontal = 10.dp, vertical = 5.dp),
                                            )
                                            Text(
                                                text = L("编辑", "Edit"),
                                                fontSize = 12.sp,
                                                color = colors.inkSecondary,
                                                modifier = Modifier
                                                    .clip(RoundedCornerShape(8.dp))
                                                    .background(colors.surfaceInset)
                                                    .iosPressClickable { editingPlan = devId to plan }
                                                    .padding(horizontal = 10.dp, vertical = 5.dp),
                                            )
                                        }
                                        if (plan.supportsMemory) {
                                            Text(
                                                text = if (plan.isMemoryEnabled) L("记忆 · 开", "Memory · On") else L("记忆", "Memory"),
                                                fontSize = 12.sp,
                                                color = colors.inkSecondary,
                                                modifier = Modifier
                                                    .clip(RoundedCornerShape(8.dp))
                                                    .background(colors.surfaceInset)
                                                    .iosPressClickable { memoryPlan = devId to plan }
                                                    .padding(horizontal = 10.dp, vertical = 5.dp),
                                            )
                                        }
                                        if (!isAdmin) {
                                            Text(L("需桌面端授予管理员权限以编辑或运行", "Admin permission from Desktop required to edit or run"), fontSize = 11.sp, color = colors.inkTertiary)
                                        }
                                    }
                                }
                            }
                            item { Spacer(Modifier.height(16.dp)) }
                        }
                    }
                }
            }
        }
    }

    // Run Reader BottomSheet
    selectedRun?.let { (devId, run) ->
        ModalBottomSheet(onDismissRequest = { selectedRun = null }, containerColor = colors.surface) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .fillMaxHeight(0.82f)
                    .verticalScroll(rememberScrollState())
                    .padding(horizontal = 16.dp)
                    .padding(bottom = 28.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(run.name, style = MaterialTheme.typography.titleMedium, color = colors.inkPrimary, modifier = Modifier.weight(1f))
                    TextButton(
                        onClick = {
                            worksStore.markAutomationRunDone(devId, run.id, done = run.done != true)
                            selectedRun = null
                        },
                    ) {
                        Text(if (run.done == true) L("标为未处理", "Mark Undone") else L("标为已处理", "Mark Done"), color = colors.inkPrimary)
                    }
                }
                Text("${runStatusLabel(run.status)} · ${LeverDate.compact(run.createdAt)}", style = MaterialTheme.typography.bodySmall, color = colors.inkTertiary)
                run.summary?.takeIf { it.isNotBlank() }?.let { summary ->
                    MarkdownContentView(text = summary)
                }
                run.error?.takeIf { it.isNotBlank() }?.let { err ->
                    Text(err, style = MaterialTheme.typography.bodySmall, color = colors.unreadRed)
                }
                run.execution?.let { exec ->
                    Button(
                        onClick = {
                            selectedRun = null
                            store.openChat(
                                ChatRoute(
                                    deviceId = devId,
                                    agentId = exec.agentId,
                                    chatId = exec.chatId,
                                    initialTopicId = if (exec.topic == true) exec.sessionId else null,
                                ),
                            )
                        },
                        modifier = Modifier.fillMaxWidth(),
                        shape = RoundedCornerShape(12.dp),
                    ) {
                        Text(L("查看关联对话", "Open Linked Chat"))
                    }
                }
            }
        }
    }

    // Create / Edit Automation Sheet
    editingPlan?.let { (devId, existing) ->
        val deviceAgents = state.feedRows.filter { it.device.id == devId }
        AutomationEditorModal(
            existing = existing,
            agents = deviceAgents,
            onDismiss = { editingPlan = null },
            onSave = { input ->
                scope.launch {
                    worksStore.saveAutomation(devId, existing?.id, input)
                        .onSuccess { editingPlan = null }
                        .onFailure { store.showBanner(it.message ?: L("保存自动化失败", "Failed to save automation")) }
                }
            },
        )
    }

    // Automation Memory Sheet
    memoryPlan?.let { (devId, plan) ->
        val isAdmin = store.deviceById(devId)?.node?.accessLevel == "admin"
        val livePlan = worksState.automationsByDevice[devId]?.automations?.find { it.id == plan.id } ?: plan
        AutomationMemoryModal(
            deviceId = devId,
            plan = livePlan,
            isAdmin = isAdmin,
            worksStore = worksStore,
            onDismiss = { memoryPlan = null },
            onError = { store.showBanner(it) },
        )
    }
}

private fun describeTrigger(trigger: AutomationTrigger): String = when (trigger.kind) {
    "interval" -> {
        val mins = trigger.schedule?.intervalMinutes ?: 60
        L("每 $mins 分钟", "Every $mins min")
    }
    "daily" -> {
        val time = trigger.schedule?.time ?: "09:00"
        L("每天 $time", "Daily at $time")
    }
    "weekly" -> {
        val time = trigger.schedule?.time ?: "09:00"
        L("每周 $time", "Weekly at $time")
    }
    "event" -> L("事件触发", "Event-triggered")
    else -> trigger.kind
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun AutomationEditorModal(
    existing: Automation?,
    agents: List<AgentFeedRow>,
    onDismiss: () -> Unit,
    onSave: (AutomationInput) -> Unit,
) {
    val colors = LeverTheme.colors
    var name by remember { mutableStateOf(existing?.name.orEmpty()) }
    var prompt by remember { mutableStateOf(existing?.prompt.orEmpty()) }
    var intervalMinutes by remember { mutableStateOf((existing?.trigger?.schedule?.intervalMinutes ?: 60).toString()) }
    var selectedAgentId by remember { mutableStateOf(existing?.destination?.agentId ?: agents.firstOrNull()?.agentId.orEmpty()) }
    var memoryEnabled by remember { mutableStateOf(existing?.isMemoryEnabled ?: true) }
    val supportsMemory = existing?.supportsMemory ?: true

    ModalBottomSheet(onDismissRequest = onDismiss, containerColor = colors.surface) {
        Column(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Text(if (existing == null) L("新建自动化", "New Automation") else L("编辑自动化", "Edit Automation"), style = MaterialTheme.typography.titleMedium, color = colors.inkPrimary)
            OutlinedTextField(value = name, onValueChange = { name = it }, label = { Text(L("名称", "Name")) }, singleLine = true, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp))
            OutlinedTextField(value = prompt, onValueChange = { prompt = it }, label = { Text(L("执行提示词", "Prompt")) }, minLines = 3, maxLines = 6, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp))
            OutlinedTextField(value = intervalMinutes, onValueChange = { intervalMinutes = it.filter { ch -> ch.isDigit() } }, label = { Text(L("执行间隔（分钟）", "Interval (minutes)")) }, singleLine = true, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp))
            if (agents.isNotEmpty()) {
                Text(L("目标 Agent", "Target Agent"), style = MaterialTheme.typography.labelMedium, color = colors.inkSecondary)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.horizontalScroll(rememberScrollState())) {
                    agents.forEach { a ->
                        val picked = a.agentId == selectedAgentId
                        Text(
                            text = a.name,
                            fontSize = 12.5.sp,
                            color = if (picked) colors.userBubbleInk else colors.inkPrimary,
                            modifier = Modifier
                                .clip(RoundedCornerShape(10.dp))
                                .background(if (picked) colors.userBubbleBg else colors.surfaceInset)
                                .iosPressClickable { selectedAgentId = a.agentId }
                                .padding(horizontal = 10.dp, vertical = 6.dp),
                        )
                    }
                }
            }
            if (supportsMemory) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Column(modifier = Modifier.weight(1f)) {
                        Text(L("跨轮记忆（MEMORY.md）", "Cross-Run Memory (MEMORY.md)"), style = MaterialTheme.typography.bodyMedium, color = colors.inkPrimary)
                        Text(L("每次触发自动注入，避免重复汇报或遗忘已否决结论", "Injected on every run to avoid repeating reports or forgetting prior decisions"), style = MaterialTheme.typography.bodySmall, color = colors.inkTertiary)
                    }
                    Switch(checked = memoryEnabled, onCheckedChange = { memoryEnabled = it })
                }
            }
            Button(
                onClick = {
                    val mins = (intervalMinutes.toIntOrNull() ?: 60).coerceIn(5, 10080)
                    val input = existing?.toInput()?.copy(
                        name = name.trim(),
                        prompt = prompt.trim(),
                        trigger = existing.trigger.copy(schedule = (existing.trigger.schedule ?: AutomationSchedule()).copy(intervalMinutes = mins)),
                        destination = existing.destination.copy(agentId = selectedAgentId),
                        memoryEnabled = if (supportsMemory) memoryEnabled else false,
                    ) ?: AutomationInput(
                        name = name.trim(),
                        prompt = prompt.trim(),
                        trigger = AutomationTrigger(kind = "schedule", schedule = AutomationSchedule(intervalMinutes = mins)),
                        destination = AutomationDestination(mode = "topic", agentId = selectedAgentId),
                        memoryEnabled = memoryEnabled,
                    )
                    onSave(input)
                },
                enabled = name.isNotBlank() && prompt.isNotBlank() && selectedAgentId.isNotBlank(),
                modifier = Modifier.fillMaxWidth().height(46.dp),
                shape = RoundedCornerShape(12.dp),
            ) {
                Text(L("保存自动化", "Save Automation"))
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun AutomationMemoryModal(
    deviceId: String,
    plan: Automation,
    isAdmin: Boolean,
    worksStore: WorksStore,
    onDismiss: () -> Unit,
    onError: (String) -> Unit,
) {
    val colors = LeverTheme.colors
    val scope = rememberCoroutineScope()
    var loading by remember(plan.id) { mutableStateOf(true) }
    var saving by remember(plan.id) { mutableStateOf(false) }
    var toggling by remember(plan.id) { mutableStateOf(false) }
    var draft by remember(plan.id) { mutableStateOf("") }
    var savedContent by remember(plan.id) { mutableStateOf("") }
    var maxBytes by remember(plan.id) { mutableStateOf(16384) }

    LaunchedEffect(deviceId, plan.id) {
        loading = true
        worksStore.fetchAutomationMemory(deviceId, plan.id)
            .onSuccess { mem ->
                draft = mem.content
                savedContent = mem.content
                if (mem.maxBytes > 0) maxBytes = mem.maxBytes
            }
            .onFailure { onError(it.message ?: L("读取跨轮记忆失败", "Failed to load memory")) }
        loading = false
    }

    val draftBytes = draft.toByteArray(Charsets.UTF_8).size
    val overLimit = draftBytes > maxBytes
    val dirty = draft != savedContent

    ModalBottomSheet(onDismissRequest = onDismiss, containerColor = colors.surface) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .fillMaxHeight(0.82f)
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 16.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Column(modifier = Modifier.weight(1f)) {
                    Text(L("跨轮记忆（MEMORY.md）", "Cross-Run Memory (MEMORY.md)"), style = MaterialTheme.typography.titleMedium, color = colors.inkPrimary)
                    Text(plan.name.ifBlank { plan.id }, style = MaterialTheme.typography.bodySmall, color = colors.inkTertiary)
                }
                Switch(
                    checked = plan.isMemoryEnabled,
                    enabled = isAdmin && !toggling,
                    onCheckedChange = { enabled ->
                        toggling = true
                        scope.launch {
                            worksStore.setAutomationMemoryEnabled(deviceId, plan.id, enabled)
                                .onFailure { onError(it.message ?: L("更新记忆开关失败", "Failed to update memory setting")) }
                            toggling = false
                        }
                    },
                )
            }
            if (!plan.isMemoryEnabled) {
                Text(L("跨轮记忆已关闭，运行自动化时不会注入以下内容；重新开启即可恢复。", "Cross-run memory is off and won't be injected on runs; re-enable anytime."), style = MaterialTheme.typography.bodySmall, color = colors.inkTertiary)
            }
            Text(
                text = if (draftBytes == 0) L("空", "Empty") else "$draftBytes / $maxBytes B",
                style = MaterialTheme.typography.labelSmall,
                color = if (overLimit) colors.unreadRed else colors.inkTertiary,
            )
            if (loading) {
                CircularProgressIndicator(modifier = Modifier.align(Alignment.CenterHorizontally))
            } else {
                OutlinedTextField(
                    value = draft,
                    onValueChange = { if (isAdmin) draft = it },
                    readOnly = !isAdmin,
                    minLines = 8,
                    maxLines = 16,
                    modifier = Modifier.fillMaxWidth(),
                    shape = RoundedCornerShape(12.dp),
                    placeholder = { Text(L("记录已汇报条目、已否决想法或跨轮状态…", "Track reported items, rejected ideas, or state across runs…")) },
                )
            }
            if (isAdmin && !loading) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    if (savedContent.isNotBlank()) {
                        OutlinedButton(
                            onClick = {
                                saving = true
                                scope.launch {
                                    worksStore.saveAutomationMemory(deviceId, plan.id, "")
                                        .onSuccess { mem ->
                                            draft = mem.content
                                            savedContent = mem.content
                                        }
                                        .onFailure { onError(it.message ?: L("清空失败", "Failed to clear")) }
                                    saving = false
                                }
                            },
                            enabled = !saving,
                            shape = RoundedCornerShape(12.dp),
                        ) {
                            Text(L("清空", "Clear"))
                        }
                    }
                    Button(
                        onClick = {
                            saving = true
                            scope.launch {
                                worksStore.saveAutomationMemory(deviceId, plan.id, draft)
                                    .onSuccess { mem ->
                                        draft = mem.content
                                        savedContent = mem.content
                                    }
                                    .onFailure { onError(it.message ?: L("保存失败", "Failed to save")) }
                                saving = false
                            }
                        },
                        enabled = dirty && !overLimit && !saving,
                        modifier = Modifier.weight(1f).height(46.dp),
                        shape = RoundedCornerShape(12.dp),
                    ) {
                        Text(if (saving) L("保存中…", "Saving…") else L("保存记忆", "Save Memory"))
                    }
                }
            }
        }
    }
}
