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
import app.lever.mobile.model.*
import app.lever.mobile.store.LeverStore
import app.lever.mobile.store.LeverUiState
import app.lever.mobile.store.WorksStore
import app.lever.mobile.theme.LeverHaptics
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.iosPressClickable
import app.lever.mobile.ui.chat.MarkdownContentView
import kotlinx.coroutines.launch

private enum class AutomationTab(val label: String) {
    RUNS("收件箱"),
    PLANS("计划列表"),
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
            Text("自动化", style = MaterialTheme.typography.headlineSmall, color = colors.inkPrimary)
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
                    Icon(Icons.Outlined.Add, contentDescription = "新建自动化", tint = colors.inkPrimary, modifier = Modifier.size(20.dp))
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
                                Text("暂无自动化运行记录", style = MaterialTheme.typography.titleSmall, color = colors.inkPrimary)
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
                                            Text("已处理", fontSize = 11.sp, color = colors.inkTertiary)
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
                            Text("暂无自动化计划", color = colors.inkTertiary)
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
                                                text = "立即运行",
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
                                                text = "编辑",
                                                fontSize = 12.sp,
                                                color = colors.inkSecondary,
                                                modifier = Modifier
                                                    .clip(RoundedCornerShape(8.dp))
                                                    .background(colors.surfaceInset)
                                                    .iosPressClickable { editingPlan = devId to plan }
                                                    .padding(horizontal = 10.dp, vertical = 5.dp),
                                            )
                                        } else {
                                            Text("需桌面端授予管理员权限以编辑或运行", fontSize = 11.sp, color = colors.inkTertiary)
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
                        Text(if (run.done == true) "标为未处理" else "标为已处理", color = colors.inkPrimary)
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
                        Text("查看关联对话")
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
                        .onFailure { store.showBanner(it.message ?: "保存自动化失败") }
                }
            },
        )
    }
}

private fun describeTrigger(trigger: AutomationTrigger): String = when (trigger.kind) {
    "interval" -> "每 ${trigger.schedule?.intervalMinutes ?: 60} 分钟"
    "daily" -> "每天 ${trigger.schedule?.time ?: "09:00"}"
    "weekly" -> "每周 ${trigger.schedule?.time ?: "09:00"}"
    "event" -> "事件触发"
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

    ModalBottomSheet(onDismissRequest = onDismiss, containerColor = colors.surface) {
        Column(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Text(if (existing == null) "新建自动化" else "编辑自动化", style = MaterialTheme.typography.titleMedium, color = colors.inkPrimary)
            OutlinedTextField(value = name, onValueChange = { name = it }, label = { Text("名称") }, singleLine = true, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp))
            OutlinedTextField(value = prompt, onValueChange = { prompt = it }, label = { Text("执行提示词") }, minLines = 3, maxLines = 6, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp))
            OutlinedTextField(value = intervalMinutes, onValueChange = { intervalMinutes = it.filter { ch -> ch.isDigit() } }, label = { Text("执行间隔（分钟）") }, singleLine = true, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp))
            if (agents.isNotEmpty()) {
                Text("目标 Agent", style = MaterialTheme.typography.labelMedium, color = colors.inkSecondary)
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
            Button(
                onClick = {
                    val mins = (intervalMinutes.toIntOrNull() ?: 60).coerceIn(5, 10080)
                    val input = existing?.toInput()?.copy(
                        name = name.trim(),
                        prompt = prompt.trim(),
                        trigger = existing.trigger.copy(schedule = (existing.trigger.schedule ?: AutomationSchedule()).copy(intervalMinutes = mins)),
                        destination = existing.destination.copy(agentId = selectedAgentId),
                    ) ?: AutomationInput(
                        name = name.trim(),
                        prompt = prompt.trim(),
                        trigger = AutomationTrigger(kind = "interval", schedule = AutomationSchedule(intervalMinutes = mins)),
                        destination = AutomationDestination(mode = "agent", agentId = selectedAgentId),
                    )
                    onSave(input)
                },
                enabled = name.isNotBlank() && prompt.isNotBlank() && selectedAgentId.isNotBlank(),
                modifier = Modifier.fillMaxWidth().height(46.dp),
                shape = RoundedCornerShape(12.dp),
            ) {
                Text("保存自动化")
            }
        }
    }
}
