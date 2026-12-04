package app.lever.mobile.ui.works

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.Article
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
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.lever.mobile.model.*
import app.lever.mobile.store.LeverStore
import app.lever.mobile.store.LeverUiState
import app.lever.mobile.store.WorksStore
import app.lever.mobile.theme.LeverHaptics
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.TabularNumberStyle
import app.lever.mobile.theme.iosPressClickable
import kotlinx.coroutines.launch

private enum class WorksSubTab(val label: String) {
    INBOX("待办"),
    ACTIVE("进行中"),
    NOTES("笔记"),
    SOURCES("任务源"),
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun WorksScreen(
    store: LeverStore,
    state: LeverUiState,
    worksStore: WorksStore,
    onOpenNote: (deviceId: String, noteId: String) -> Unit,
) {
    val colors = LeverTheme.colors
    val view = LocalView.current
    val scope = rememberCoroutineScope()
    val worksState by worksStore.state.collectAsState()

    var activeTab by remember { mutableStateOf(WorksSubTab.INBOX) }
    var searchQuery by remember { mutableStateOf("") }
    var showCreateTask by remember { mutableStateOf(false) }
    var showCreateNote by remember { mutableStateOf(false) }
    var selectedTask by remember { mutableStateOf<UnifiedTaskItem?>(null) }

    val deviceFilter = worksState.selectedDeviceFilter
    val filteredTasks = remember(worksState.unifiedTasks, deviceFilter, searchQuery, activeTab) {
        worksState.unifiedTasks.filter { t ->
            (deviceFilter == null || t.deviceId == deviceFilter) &&
                (searchQuery.isBlank() || t.title.contains(searchQuery, ignoreCase = true) || t.project.orEmpty().contains(searchQuery, ignoreCase = true)) &&
                when (activeTab) {
                    WorksSubTab.ACTIVE -> t.isActiveExecution || t.needsAttention
                    else -> true
                }
        }
    }

    val allNotes = remember(worksState.worksByDevice, deviceFilter, searchQuery) {
        buildList {
            for ((devId, snap) in worksState.worksByDevice) {
                if (deviceFilter != null && devId != deviceFilter) continue
                val devName = store.deviceById(devId)?.name ?: devId
                snap.notes.filter { it.state != "archived" }.forEach { n ->
                    if (searchQuery.isBlank() || n.title.contains(searchQuery, ignoreCase = true) || n.project.orEmpty().contains(searchQuery, ignoreCase = true)) {
                        add(Triple(devId, devName, n))
                    }
                }
            }
        }.sortedByDescending { it.third.updatedAt ?: 0L }
    }

    val allSources = remember(worksState.worksByDevice, deviceFilter) {
        buildList {
            for ((devId, snap) in worksState.worksByDevice) {
                if (deviceFilter != null && devId != deviceFilter) continue
                val devName = store.deviceById(devId)?.name ?: devId
                snap.sources.forEach { src -> add(Triple(devId, devName, src)) }
            }
        }
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .background(colors.canvas),
    ) {
        // Header
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .statusBarsPadding()
                .padding(horizontal = 16.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Text("工作", style = MaterialTheme.typography.headlineSmall, color = colors.inkPrimary)
                if (worksState.pendingChangesCount > 0) {
                    Text(
                        text = "${worksState.pendingChangesCount} 待同步",
                        fontSize = 11.sp,
                        color = colors.approvalAmber,
                        modifier = Modifier
                            .clip(RoundedCornerShape(9.dp))
                            .background(colors.approvalAmberSoft)
                            .padding(horizontal = 7.dp, vertical = 2.dp),
                    )
                }
            }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Box(
                    contentAlignment = Alignment.Center,
                    modifier = Modifier
                        .size(36.dp)
                        .clip(CircleShape)
                        .background(colors.surfaceInset)
                        .iosPressClickable {
                            LeverHaptics.light(view)
                            if (activeTab == WorksSubTab.NOTES) showCreateNote = true else showCreateTask = true
                        },
                ) {
                    Icon(Icons.Outlined.Add, contentDescription = "新建", tint = colors.inkPrimary, modifier = Modifier.size(20.dp))
                }
            }
        }

        // Sub-Tab Segmented Control
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 16.dp, vertical = 4.dp)
                .clip(RoundedCornerShape(12.dp))
                .background(colors.surfaceInset)
                .padding(3.dp),
        ) {
            WorksSubTab.entries.forEach { tab ->
                val picked = activeTab == tab
                Box(
                    contentAlignment = Alignment.Center,
                    modifier = Modifier
                        .weight(1f)
                        .clip(RoundedCornerShape(9.dp))
                        .background(if (picked) colors.segmentedThumb else Color.Transparent)
                        .iosPressClickable {
                            LeverHaptics.light(view)
                            activeTab = tab
                        }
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

        // Cross-device Filter Pills (hidden when single device)
        if (state.hostDevices.size > 1) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .horizontalScroll(rememberScrollState())
                    .padding(horizontal = 16.dp, vertical = 6.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                SmallFilterChip("全部设备", deviceFilter == null) { worksStore.selectDeviceFilter(null) }
                state.hostDevices.forEach { dev ->
                    SmallFilterChip(dev.name.ifBlank { dev.id }, deviceFilter == dev.id) { worksStore.selectDeviceFilter(dev.id) }
                }
            }
        }

        // Compact Search Bar
        OutlinedTextField(
            value = searchQuery,
            onValueChange = { searchQuery = it },
            placeholder = { Text("筛选任务或笔记…", color = colors.inkTertiary, fontSize = 13.5.sp) },
            leadingIcon = { Icon(Icons.Outlined.Search, contentDescription = null, tint = colors.inkTertiary, modifier = Modifier.size(18.dp)) },
            singleLine = true,
            shape = RoundedCornerShape(12.dp),
            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 4.dp),
            colors = OutlinedTextFieldDefaults.colors(
                focusedBorderColor = colors.inkPrimary,
                unfocusedBorderColor = colors.hairline,
                focusedContainerColor = colors.surface,
                unfocusedContainerColor = colors.surface,
                focusedTextColor = colors.inkPrimary,
                unfocusedTextColor = colors.inkPrimary,
            ),
        )

        PullToRefreshBox(
            isRefreshing = worksState.isSyncing,
            onRefresh = { worksStore.refreshAll(silent = false) },
            modifier = Modifier.weight(1f),
        ) {
            when (activeTab) {
                WorksSubTab.INBOX, WorksSubTab.ACTIVE -> {
                    if (filteredTasks.isEmpty()) {
                        EmptyWorksPlaceholder(
                            icon = Icons.Outlined.Checklist,
                            title = if (activeTab == WorksSubTab.ACTIVE) "当前没有进行中的任务" else "暂无待办任务",
                            subtitle = "点击右上角 + 可快速创建任务，离线修改也会自动排队同步。",
                        )
                    } else {
                        LazyColumn(
                            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            items(filteredTasks, key = { it.compositeId }) { task ->
                                TaskRowCard(
                                    task = task,
                                    showDevice = state.hostDevices.size > 1,
                                    onToggleDone = {
                                        LeverHaptics.confirm(view)
                                        worksStore.toggleTaskDone(task)
                                    },
                                    onClick = { selectedTask = task },
                                    onJumpToExecution = task.execution?.let { exec ->
                                        {
                                            store.openChat(
                                                ChatRoute(
                                                    deviceId = task.deviceId,
                                                    agentId = exec.agentId,
                                                    chatId = exec.chatId,
                                                    initialTopicId = if (exec.topic == true) exec.sessionId else null,
                                                ),
                                            )
                                        }
                                    },
                                )
                            }
                            item { Spacer(Modifier.height(16.dp)) }
                        }
                    }
                }

                WorksSubTab.NOTES -> {
                    if (allNotes.isEmpty()) {
                        EmptyWorksPlaceholder(
                            icon = Icons.Outlined.Description,
                            title = "暂无工作笔记",
                            subtitle = "点击右上角 + 创建富文本或 Markdown 笔记，与桌面端三方合并无损互通。",
                        )
                    } else {
                        LazyColumn(
                            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            items(allNotes, key = { "${it.first}:${it.third.id}" }) { (devId, devName, note) ->
                                val hasLocalDraft = worksState.noteDrafts.containsKey("$devId|${note.id}")
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(RoundedCornerShape(14.dp))
                                        .background(colors.surface)
                                        .border(0.5.dp, colors.hairline, RoundedCornerShape(14.dp))
                                        .iosPressClickable {
                                            LeverHaptics.light(view)
                                            onOpenNote(devId, note.id)
                                        }
                                        .padding(horizontal = 14.dp, vertical = 12.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                                ) {
                                    Icon(
                                        imageVector = if (note.markdown == true) Icons.Outlined.Code else Icons.AutoMirrored.Outlined.Article,
                                        contentDescription = null,
                                        tint = colors.inkSecondary,
                                        modifier = Modifier.size(20.dp),
                                    )
                                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                            Text(
                                                text = note.title.ifBlank { "未命名笔记" },
                                                style = MaterialTheme.typography.titleSmall,
                                                color = colors.inkPrimary,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                            if (hasLocalDraft) {
                                                Text("未同步", fontSize = 10.sp, color = colors.approvalAmber)
                                            }
                                        }
                                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                            note.project?.takeIf { it.isNotBlank() }?.let { proj ->
                                                Text(proj, fontSize = 11.5.sp, color = colors.inkSecondary)
                                            }
                                            if (state.hostDevices.size > 1) {
                                                Text(devName, fontSize = 11.sp, color = colors.inkTertiary)
                                            }
                                        }
                                    }
                                    Icon(Icons.Outlined.ChevronRight, contentDescription = null, tint = colors.inkTertiary, modifier = Modifier.size(18.dp))
                                }
                            }
                            item { Spacer(Modifier.height(16.dp)) }
                        }
                    }
                }

                WorksSubTab.SOURCES -> {
                    if (allSources.isEmpty()) {
                        EmptyWorksPlaceholder(
                            icon = Icons.Outlined.Sync,
                            title = "未配置外部任务源",
                            subtitle = "在桌面端 Lever 绑定外部任务源后，可在此查看同步状态与错误。",
                        )
                    } else {
                        LazyColumn(
                            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            items(allSources, key = { "${it.first}:${it.third.id}" }) { (_, devName, src) ->
                                Column(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(RoundedCornerShape(14.dp))
                                        .background(colors.surface)
                                        .border(0.5.dp, colors.hairline, RoundedCornerShape(14.dp))
                                        .padding(14.dp),
                                    verticalArrangement = Arrangement.spacedBy(4.dp),
                                ) {
                                    Row(
                                        modifier = Modifier.fillMaxWidth(),
                                        horizontalArrangement = Arrangement.SpaceBetween,
                                        verticalAlignment = Alignment.CenterVertically,
                                    ) {
                                        Text(src.name.ifBlank { src.id }, style = MaterialTheme.typography.titleSmall, color = colors.inkPrimary)
                                        Text(
                                            text = if (src.enabled) "已启用" else "已暂停",
                                            fontSize = 11.sp,
                                            color = if (src.enabled) colors.runningEmerald else colors.inkTertiary,
                                        )
                                    }
                                    src.summary?.takeIf { it.isNotBlank() }?.let {
                                        Text(it, style = MaterialTheme.typography.bodySmall, color = colors.inkSecondary)
                                    }
                                    src.error?.takeIf { it.isNotBlank() }?.let {
                                        Text(it, style = MaterialTheme.typography.bodySmall, color = colors.unreadRed)
                                    }
                                    if (state.hostDevices.size > 1) {
                                        Text(devName, fontSize = 11.sp, color = colors.inkTertiary)
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    // Create WorkItem Modal
    if (showCreateTask) {
        val defaultDeviceId = deviceFilter ?: state.hostDevices.firstOrNull()?.id
        if (defaultDeviceId != null) {
            CreateWorkItemModal(
                hosts = state.hostDevices,
                initialDeviceId = defaultDeviceId,
                onDismiss = { showCreateTask = false },
                onCreate = { devId, title, body, proj, prio ->
                    worksStore.createWorkItem(devId, title, body, proj, prio)
                    showCreateTask = false
                },
            )
        } else {
            showCreateTask = false
        }
    }

    // Create Note Modal
    if (showCreateNote) {
        val defaultDeviceId = deviceFilter ?: state.hostDevices.firstOrNull()?.id
        if (defaultDeviceId != null) {
            CreateNoteModal(
                hosts = state.hostDevices,
                initialDeviceId = defaultDeviceId,
                onDismiss = { showCreateNote = false },
                onCreate = { devId, title, proj, isMd ->
                    showCreateNote = false
                    scope.launch {
                        worksStore.createNote(devId, title, proj, isMd)
                            .onSuccess { created -> onOpenNote(devId, created.id) }
                            .onFailure { store.showBanner(it.message ?: "新建笔记失败") }
                    }
                },
            )
        } else {
            showCreateNote = false
        }
    }

    // Task Detail Sheet
    selectedTask?.let { task ->
        TaskDetailModal(
            task = task,
            agents = state.feedRows.filter { it.device.id == task.deviceId },
            onDismiss = { selectedTask = null },
            onToggleDone = {
                worksStore.toggleTaskDone(task)
                selectedTask = null
            },
            onSnoozeMinutes = { mins ->
                val until = System.currentTimeMillis() + mins * 60_000L
                worksStore.setTaskDeadline(task.deviceId, task.taskId, dueAt = until, dueDate = null, snoozedUntil = until)
                selectedTask = null
            },
            onDispatch = { agentId ->
                worksStore.dispatchTaskToAgent(task.deviceId, task.taskId, agentId)
                selectedTask = null
            },
            onDelete = if (task.sourceKind == "workItem") {
                {
                    worksStore.deleteWorkItem(task.deviceId, task.taskId)
                    selectedTask = null
                }
            } else null,
        )
    }
}

@Composable
private fun TaskRowCard(
    task: UnifiedTaskItem,
    showDevice: Boolean,
    onToggleDone: () -> Unit,
    onClick: () -> Unit,
    onJumpToExecution: (() -> Unit)?,
) {
    val colors = LeverTheme.colors
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(14.dp))
            .background(colors.surface)
            .border(0.5.dp, colors.hairline, RoundedCornerShape(14.dp))
            .iosPressClickable { onClick() }
            .padding(horizontal = 12.dp, vertical = 11.dp),
        verticalAlignment = Alignment.Top,
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        IconButton(onClick = onToggleDone, modifier = Modifier.size(24.dp)) {
            Icon(
                imageVector = if (task.done) Icons.Outlined.CheckCircle else Icons.Outlined.RadioButtonUnchecked,
                contentDescription = "完成状态",
                tint = if (task.done) colors.runningEmerald else colors.inkTertiary,
                modifier = Modifier.size(20.dp),
            )
        }
        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Text(
                text = task.title,
                style = MaterialTheme.typography.bodyMedium,
                fontWeight = FontWeight.Medium,
                color = if (task.done) colors.inkTertiary else colors.inkPrimary,
                textDecoration = if (task.done) TextDecoration.LineThrough else TextDecoration.None,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            Row(
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                task.project?.takeIf { it.isNotBlank() }?.let { proj ->
                    Text(
                        text = proj,
                        fontSize = 11.sp,
                        color = colors.inkSecondary,
                        modifier = Modifier
                            .clip(RoundedCornerShape(6.dp))
                            .background(colors.surfaceInset)
                            .padding(horizontal = 6.dp, vertical = 1.5.dp),
                    )
                }
                task.dueDate?.takeIf { it.isNotBlank() }?.let { due ->
                    Text(due, fontSize = 11.sp, color = colors.approvalAmber, style = TabularNumberStyle)
                }
                if (showDevice) {
                    Text(task.deviceName, fontSize = 11.sp, color = colors.inkTertiary)
                }
                task.execution?.let { exec ->
                    val statusColor = when (exec.status) {
                        "waiting_user" -> colors.approvalAmber
                        "failed" -> colors.unreadRed
                        "running", "starting" -> colors.runningEmerald
                        else -> colors.inkSecondary
                    }
                    Text(
                        text = runStatusLabel(exec.status),
                        fontSize = 11.sp,
                        fontWeight = FontWeight.Medium,
                        color = statusColor,
                        modifier = Modifier
                            .clip(RoundedCornerShape(6.dp))
                            .background(statusColor.copy(alpha = 0.14f))
                            .iosPressClickable { onJumpToExecution?.invoke() }
                            .padding(horizontal = 6.dp, vertical = 1.5.dp),
                    )
                }
            }
        }
    }
}

@Composable
private fun SmallFilterChip(label: String, selected: Boolean, onClick: () -> Unit) {
    val colors = LeverTheme.colors
    Text(
        text = label,
        fontSize = 12.sp,
        fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
        color = if (selected) colors.userBubbleInk else colors.inkSecondary,
        modifier = Modifier
            .clip(RoundedCornerShape(14.dp))
            .background(if (selected) colors.userBubbleBg else colors.surface)
            .border(0.5.dp, colors.hairline, RoundedCornerShape(14.dp))
            .iosPressClickable { onClick() }
            .padding(horizontal = 11.dp, vertical = 5.dp),
    )
}

@Composable
private fun EmptyWorksPlaceholder(
    icon: androidx.compose.ui.graphics.vector.ImageVector,
    title: String,
    subtitle: String,
) {
    val colors = LeverTheme.colors
    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        Column(horizontalAlignment = Alignment.CenterHorizontally, modifier = Modifier.padding(32.dp)) {
            Icon(icon, contentDescription = null, tint = colors.inkTertiary, modifier = Modifier.size(36.dp))
            Spacer(Modifier.height(10.dp))
            Text(title, style = MaterialTheme.typography.titleSmall, color = colors.inkPrimary)
            Spacer(Modifier.height(4.dp))
            Text(subtitle, style = MaterialTheme.typography.bodySmall, color = colors.inkTertiary)
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun CreateWorkItemModal(
    hosts: List<DeviceInfo>,
    initialDeviceId: String,
    onDismiss: () -> Unit,
    onCreate: (deviceId: String, title: String, body: String?, project: String?, priority: String?) -> Unit,
) {
    val colors = LeverTheme.colors
    var deviceId by remember { mutableStateOf(initialDeviceId) }
    var title by remember { mutableStateOf("") }
    var body by remember { mutableStateOf("") }
    var project by remember { mutableStateOf("") }
    var priority by remember { mutableStateOf("normal") }

    ModalBottomSheet(onDismissRequest = onDismiss, containerColor = colors.surface) {
        Column(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Text("新建待办任务", style = MaterialTheme.typography.titleMedium, color = colors.inkPrimary)
            if (hosts.size > 1) {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.horizontalScroll(rememberScrollState())) {
                    hosts.forEach { h ->
                        SmallFilterChip(h.name, h.id == deviceId) { deviceId = h.id }
                    }
                }
            }
            OutlinedTextField(value = title, onValueChange = { title = it }, label = { Text("标题") }, singleLine = true, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp))
            OutlinedTextField(value = body, onValueChange = { body = it }, label = { Text("补充说明（可选）") }, minLines = 2, maxLines = 4, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp))
            OutlinedTextField(value = project, onValueChange = { project = it }, label = { Text("项目分组（可选）") }, singleLine = true, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                listOf("low" to "低", "normal" to "常规", "high" to "高").forEach { (k, label) ->
                    SmallFilterChip(label, priority == k) { priority = k }
                }
            }
            Button(
                onClick = { onCreate(deviceId, title, body, project, priority) },
                enabled = title.isNotBlank(),
                modifier = Modifier.fillMaxWidth().height(46.dp),
                shape = RoundedCornerShape(12.dp),
            ) {
                Text("创建任务")
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun CreateNoteModal(
    hosts: List<DeviceInfo>,
    initialDeviceId: String,
    onDismiss: () -> Unit,
    onCreate: (deviceId: String, title: String, project: String?, markdown: Boolean) -> Unit,
) {
    val colors = LeverTheme.colors
    var deviceId by remember { mutableStateOf(initialDeviceId) }
    var title by remember { mutableStateOf("") }
    var project by remember { mutableStateOf("") }
    var isMarkdown by remember { mutableStateOf(false) }

    ModalBottomSheet(onDismissRequest = onDismiss, containerColor = colors.surface) {
        Column(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Text("新建笔记", style = MaterialTheme.typography.titleMedium, color = colors.inkPrimary)
            if (hosts.size > 1) {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.horizontalScroll(rememberScrollState())) {
                    hosts.forEach { h -> SmallFilterChip(h.name, h.id == deviceId) { deviceId = h.id } }
                }
            }
            OutlinedTextField(value = title, onValueChange = { title = it }, label = { Text("笔记标题") }, singleLine = true, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp))
            OutlinedTextField(value = project, onValueChange = { project = it }, label = { Text("所属项目（可选）") }, singleLine = true, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                SmallFilterChip("富文本 (.xml)", !isMarkdown) { isMarkdown = false }
                SmallFilterChip("Markdown (.md)", isMarkdown) { isMarkdown = true }
            }
            Button(
                onClick = { onCreate(deviceId, title, project, isMarkdown) },
                modifier = Modifier.fillMaxWidth().height(46.dp),
                shape = RoundedCornerShape(12.dp),
            ) {
                Text("创建并编辑")
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun TaskDetailModal(
    task: UnifiedTaskItem,
    agents: List<AgentFeedRow>,
    onDismiss: () -> Unit,
    onToggleDone: () -> Unit,
    onSnoozeMinutes: (Int) -> Unit,
    onDispatch: (String) -> Unit,
    onDelete: (() -> Unit)?,
) {
    val colors = LeverTheme.colors
    ModalBottomSheet(onDismissRequest = onDismiss, containerColor = colors.surface) {
        Column(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text(task.title, style = MaterialTheme.typography.titleMedium, color = colors.inkPrimary)
            task.body?.takeIf { it.isNotBlank() }?.let {
                Text(it, style = MaterialTheme.typography.bodyMedium, color = colors.inkSecondary)
            }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.horizontalScroll(rememberScrollState())) {
                SmallFilterChip(if (task.done) "标记未完成" else "标记完成", false, onToggleDone)
                SmallFilterChip("15 分钟后提醒", false) { onSnoozeMinutes(15) }
                SmallFilterChip("1 小时后提醒", false) { onSnoozeMinutes(60) }
                SmallFilterChip("明天提醒", false) { onSnoozeMinutes(24 * 60) }
            }
            if (agents.isNotEmpty()) {
                Text("派发给 Agent 执行", style = MaterialTheme.typography.labelMedium, color = colors.inkSecondary)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.horizontalScroll(rememberScrollState())) {
                    agents.forEach { a ->
                        SmallFilterChip(a.name, false) { onDispatch(a.agentId) }
                    }
                }
            }
            if (onDelete != null) {
                TextButton(onClick = onDelete) {
                    Text("删除任务", color = colors.unreadRed)
                }
            }
        }
    }
}
