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
import app.lever.mobile.i18n.L
import app.lever.mobile.model.*
import app.lever.mobile.store.LeverStore
import app.lever.mobile.store.LeverUiState
import app.lever.mobile.store.WorksIssueApi
import app.lever.mobile.store.WorksStore
import app.lever.mobile.theme.LeverHaptics
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.TabularNumberStyle
import app.lever.mobile.theme.iosPressClickable
import kotlinx.coroutines.launch

private enum class WorksSubTab {
    INBOX,
    ACTIVE,
    NOTES,
    SOURCES;

    val label: String
        get() = when (this) {
            INBOX -> L("待办", "To-Do")
            ACTIVE -> L("进行中", "Active")
            NOTES -> L("笔记", "Notes")
            SOURCES -> L("任务源", "Sources")
        }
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
    val agentNamesByKey = remember(state.feedRows) {
        state.feedRows.associate { "${it.device.id}:${it.agentId}" to it.name }
    }
    val filteredTasks = remember(worksState.unifiedTasks, deviceFilter, searchQuery, activeTab) {
        worksState.unifiedTasks.filter { t ->
            (deviceFilter == null || t.deviceId == deviceFilter) &&
                (searchQuery.isBlank() ||
                    t.title.contains(searchQuery, ignoreCase = true) ||
                    t.project.orEmpty().contains(searchQuery, ignoreCase = true) ||
                    t.localNote.orEmpty().contains(searchQuery, ignoreCase = true) ||
                    t.externalRef.orEmpty().contains(searchQuery, ignoreCase = true)) &&
                when (activeTab) {
                    WorksSubTab.ACTIVE -> t.isActiveExecution || t.isQueued || t.needsAttention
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
                Text(L("工作", "Works"), style = MaterialTheme.typography.headlineSmall, color = colors.inkPrimary)
                if (worksState.pendingChangesCount > 0) {
                    Text(
                        text = L("${worksState.pendingChangesCount} 待同步", "${worksState.pendingChangesCount} pending"),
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
                    Icon(Icons.Outlined.Add, contentDescription = L("新建", "New"), tint = colors.inkPrimary, modifier = Modifier.size(20.dp))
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
                SmallFilterChip(L("全部设备", "All Devices"), deviceFilter == null) { worksStore.selectDeviceFilter(null) }
                state.hostDevices.forEach { dev ->
                    SmallFilterChip(dev.name.ifBlank { dev.id }, deviceFilter == dev.id) { worksStore.selectDeviceFilter(dev.id) }
                }
            }
        }

        // Compact Search Bar
        OutlinedTextField(
            value = searchQuery,
            onValueChange = { searchQuery = it },
            placeholder = { Text(L("筛选任务或笔记…", "Filter tasks or notes…"), color = colors.inkTertiary, fontSize = 13.5.sp) },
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
                            title = if (activeTab == WorksSubTab.ACTIVE) L("当前没有进行中的任务", "No active tasks") else L("暂无待办任务", "No tasks yet"),
                            subtitle = L("点击右上角 + 可快速创建任务，离线修改也会自动排队同步。", "Tap + in the top right to create a task. Offline edits sync automatically."),
                        )
                    } else {
                        LazyColumn(
                            contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            items(filteredTasks, key = { it.compositeId }) { task ->
                                val assigneeName = task.assigneeAgentId?.let { agentNamesByKey["${task.deviceId}:$it"] }
                                TaskRowCard(
                                    task = task,
                                    assigneeName = assigneeName,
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
                            title = L("暂无工作笔记", "No notes yet"),
                            subtitle = L("点击右上角 + 创建富文本或 Markdown 笔记，与桌面端三方合并无损互通。", "Tap + in the top right to create a rich-text or Markdown note synced losslessly with Desktop."),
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
                                        imageVector = Icons.AutoMirrored.Outlined.Article,
                                        contentDescription = null,
                                        tint = colors.inkSecondary,
                                        modifier = Modifier.size(20.dp),
                                    )
                                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                            Text(
                                                text = note.title.ifBlank { L("未命名笔记", "Untitled Note") },
                                                style = MaterialTheme.typography.titleSmall,
                                                color = colors.inkPrimary,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                            if (hasLocalDraft) {
                                                Text(L("未同步", "Unsynced"), fontSize = 10.sp, color = colors.approvalAmber)
                                            }
                                        }
                                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                            note.project?.takeIf { it.isNotBlank() }?.let { proj ->
                                                Text(proj, fontSize = 11.5.sp, color = colors.inkSecondary)
                                            }
                                            note.taskStats?.takeIf { it.total > 0 }?.let { stats ->
                                                Text(
                                                    L("${stats.done}/${stats.total} 待办", "${stats.done}/${stats.total} tasks"),
                                                    fontSize = 11.sp,
                                                    color = if (stats.hasActiveWork) colors.runningEmerald else colors.inkTertiary,
                                                    style = TabularNumberStyle,
                                                )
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
                            title = L("未配置外部任务源", "No external task sources"),
                            subtitle = L("在桌面端 Lever 绑定外部任务源后，可在此查看同步状态与错误。", "Connect external task sources in Lever Desktop to view sync status and errors here."),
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
                                            text = if (src.enabled) L("已启用", "Enabled") else L("已暂停", "Paused"),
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
                onCreate = { devId, title, proj ->
                    showCreateNote = false
                    scope.launch {
                        worksStore.createNote(devId, title, proj)
                            .onSuccess { created -> onOpenNote(devId, created.id) }
                            .onFailure { store.showBanner(it.message ?: L("新建笔记失败", "Failed to create note")) }
                    }
                },
            )
        } else {
            showCreateNote = false
        }
    }

    // Task Detail Sheet
    selectedTask?.let { initialTask ->
        val task = worksState.unifiedTasks.firstOrNull { it.compositeId == initialTask.compositeId } ?: initialTask
        val hostOnline = store.deviceById(task.deviceId)?.online == true
        TaskDetailModal(
            task = task,
            agents = state.feedRows.filter { it.device.id == task.deviceId },
            hostOnline = hostOnline,
            onDismiss = { selectedTask = null },
            onToggleDone = {
                worksStore.toggleTaskDone(task)
                selectedTask = null
            },
            onAccept = if (task.boardStatus == "triage") {
                {
                    worksStore.updateIssue(task.deviceId, task.taskId, action = "accept", successBanner = L("已采纳进看板", "Accepted to board"))
                    selectedTask = null
                }
            } else null,
            onUpdatePriority = { prio ->
                worksStore.updateIssue(task.deviceId, task.taskId, priority = prio)
            },
            onUpdateAssignee = { agentId ->
                worksStore.updateIssue(task.deviceId, task.taskId, assigneeAgentId = agentId)
            },
            onUpdateLocalNote = { noteText ->
                worksStore.updateIssue(task.deviceId, task.taskId, localNote = noteText, successBanner = L("已保存补充说明", "Note saved"))
            },
            onSnoozeMinutes = { mins ->
                val until = System.currentTimeMillis() + mins * 60_000L
                worksStore.snoozeTask(task.deviceId, task.taskId, until)
                selectedTask = null
            },
            onUnsnooze = if (task.isSnoozed()) {
                {
                    worksStore.snoozeTask(task.deviceId, task.taskId, 0L)
                    selectedTask = null
                }
            } else null,
            onToggleArchive = {
                worksStore.updateIssue(
                    task.deviceId,
                    task.taskId,
                    archived = !task.isArchived,
                    successBanner = if (task.isArchived) L("已重新打开", "Reopened") else L("已归档", "Archived"),
                )
                selectedTask = null
            },
            onDispatch = { agentId ->
                worksStore.dispatchTaskToAgent(task.deviceId, task.taskId, agentId)
                selectedTask = null
            },
            onDelete = if (task.sourceKind != "automation") {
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
    assigneeName: String?,
    showDevice: Boolean,
    onToggleDone: () -> Unit,
    onClick: () -> Unit,
    onJumpToExecution: (() -> Unit)?,
) {
    val colors = LeverTheme.colors
    val completed = task.isCompletedOrClosed
    val prioLabel = WorksIssueApi.priorityLabel(task.priority)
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
                imageVector = if (completed) Icons.Outlined.CheckCircle else Icons.Outlined.RadioButtonUnchecked,
                contentDescription = L("完成状态", "Completion status"),
                tint = if (completed) colors.runningEmerald else colors.inkTertiary,
                modifier = Modifier.size(20.dp),
            )
        }
        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Text(
                text = task.title,
                style = MaterialTheme.typography.bodyMedium,
                fontWeight = FontWeight.Medium,
                color = if (completed) colors.inkTertiary else colors.inkPrimary,
                textDecoration = if (completed) TextDecoration.LineThrough else TextDecoration.None,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            task.localNote?.trim()?.takeIf { it.isNotEmpty() }?.let { note ->
                Text(
                    text = note,
                    fontSize = 12.sp,
                    color = colors.inkSecondary,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            Row(
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.CenterVertically,
                modifier = Modifier.horizontalScroll(rememberScrollState()),
            ) {
                boardStatusBadge(task)?.let { (label, tone) ->
                    Text(
                        text = label,
                        fontSize = 11.sp,
                        fontWeight = FontWeight.Medium,
                        color = tone,
                        modifier = Modifier
                            .clip(RoundedCornerShape(6.dp))
                            .background(tone.copy(alpha = 0.14f))
                            .let { mod ->
                                if (task.execution != null && onJumpToExecution != null) {
                                    mod.iosPressClickable { onJumpToExecution() }
                                } else mod
                            }
                            .padding(horizontal = 6.dp, vertical = 1.5.dp),
                    )
                }
                if (prioLabel.isNotEmpty()) {
                    val prioColor = when (WorksIssueApi.normalizePriority(task.priority)) {
                        "urgent" -> colors.unreadRed
                        "high" -> colors.approvalAmber
                        else -> colors.inkSecondary
                    }
                    Text(
                        text = prioLabel,
                        fontSize = 11.sp,
                        fontWeight = FontWeight.Medium,
                        color = prioColor,
                        modifier = Modifier
                            .clip(RoundedCornerShape(6.dp))
                            .background(colors.surfaceInset)
                            .padding(horizontal = 6.dp, vertical = 1.5.dp),
                    )
                }
                task.externalRef?.takeIf { it.isNotBlank() }?.let { ref ->
                    Text(
                        text = ref,
                        fontSize = 11.sp,
                        color = colors.inkSecondary,
                        modifier = Modifier
                            .clip(RoundedCornerShape(6.dp))
                            .background(colors.surfaceInset)
                            .padding(horizontal = 6.dp, vertical = 1.5.dp),
                    )
                }
                assigneeName?.takeIf { it.isNotBlank() }?.let { name ->
                    Text(
                        text = "@$name",
                        fontSize = 11.sp,
                        color = colors.inkSecondary,
                    )
                }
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
            }
        }
    }
}

@Composable
private fun boardStatusBadge(task: UnifiedTaskItem): Pair<String, Color>? {
    val colors = LeverTheme.colors
    if (task.isSnoozed()) return L("已暂缓", "Snoozed") to colors.inkSecondary
    return when (task.boardStatus) {
        "triage" -> L("待确认", "Triage") to colors.approvalAmber
        "queued" -> L("排队中", "Queued") to colors.inkSecondary
        "running" -> (task.execution?.let { runStatusLabel(it.status) } ?: L("执行中", "Running")) to colors.runningEmerald
        "attention" -> (task.execution?.let { runStatusLabel(it.status) } ?: L("需处理", "Needs Attention")) to colors.unreadRed
        "review" -> L("待验收", "In Review") to colors.runningEmerald
        "archived" -> L("已归档", "Archived") to colors.inkTertiary
        else -> null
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
    var priority by remember { mutableStateOf("") }

    ModalBottomSheet(onDismissRequest = onDismiss, containerColor = colors.surface) {
        Column(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Text(L("新建待办任务", "New Task"), style = MaterialTheme.typography.titleMedium, color = colors.inkPrimary)
            if (hosts.size > 1) {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.horizontalScroll(rememberScrollState())) {
                    hosts.forEach { h ->
                        SmallFilterChip(h.name, h.id == deviceId) { deviceId = h.id }
                    }
                }
            }
            OutlinedTextField(value = title, onValueChange = { title = it }, label = { Text(L("标题", "Title")) }, singleLine = true, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp))
            OutlinedTextField(value = body, onValueChange = { body = it }, label = { Text(L("补充说明（可选）", "Notes (optional)")) }, minLines = 2, maxLines = 4, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp))
            OutlinedTextField(value = project, onValueChange = { project = it }, label = { Text(L("项目分组（可选）", "Project (optional)")) }, singleLine = true, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.horizontalScroll(rememberScrollState())) {
                WorksIssueApi.priorityChoices.forEach { (k, label) ->
                    SmallFilterChip(label, priority == k) { priority = k }
                }
            }
            Button(
                onClick = { onCreate(deviceId, title, body, project, priority) },
                enabled = title.isNotBlank(),
                modifier = Modifier.fillMaxWidth().height(46.dp),
                shape = RoundedCornerShape(12.dp),
            ) {
                Text(L("创建任务", "Create Task"))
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
    onCreate: (deviceId: String, title: String, project: String?) -> Unit,
) {
    val colors = LeverTheme.colors
    var deviceId by remember { mutableStateOf(initialDeviceId) }
    var title by remember { mutableStateOf("") }
    var project by remember { mutableStateOf("") }

    ModalBottomSheet(onDismissRequest = onDismiss, containerColor = colors.surface) {
        Column(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Text(L("新建笔记", "New Note"), style = MaterialTheme.typography.titleMedium, color = colors.inkPrimary)
            if (hosts.size > 1) {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.horizontalScroll(rememberScrollState())) {
                    hosts.forEach { h -> SmallFilterChip(h.name, h.id == deviceId) { deviceId = h.id } }
                }
            }
            OutlinedTextField(value = title, onValueChange = { title = it }, label = { Text(L("笔记标题", "Note Title")) }, singleLine = true, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp))
            OutlinedTextField(value = project, onValueChange = { project = it }, label = { Text(L("所属项目（可选）", "Project (optional)")) }, singleLine = true, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp))
            Button(
                onClick = { onCreate(deviceId, title, project) },
                modifier = Modifier.fillMaxWidth().height(46.dp),
                shape = RoundedCornerShape(12.dp),
            ) {
                Text(L("创建并编辑", "Create & Edit"))
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun TaskDetailModal(
    task: UnifiedTaskItem,
    agents: List<AgentFeedRow>,
    hostOnline: Boolean,
    onDismiss: () -> Unit,
    onToggleDone: () -> Unit,
    onAccept: (() -> Unit)?,
    onUpdatePriority: (String) -> Unit,
    onUpdateAssignee: (String) -> Unit,
    onUpdateLocalNote: (String) -> Unit,
    onSnoozeMinutes: (Int) -> Unit,
    onUnsnooze: (() -> Unit)?,
    onToggleArchive: () -> Unit,
    onDispatch: (String) -> Unit,
    onDelete: (() -> Unit)?,
) {
    val colors = LeverTheme.colors
    var localNoteDraft by remember(task.taskId, task.localNote) { mutableStateOf(task.localNote.orEmpty()) }
    ModalBottomSheet(onDismissRequest = onDismiss, containerColor = colors.surface) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 16.dp)
                .padding(bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text(task.title, style = MaterialTheme.typography.titleMedium, color = colors.inkPrimary)
            task.body?.takeIf { it.isNotBlank() }?.let {
                Text(it, style = MaterialTheme.typography.bodyMedium, color = colors.inkSecondary)
            }

            if (task.canEditIssue) {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(L("优先级", "Priority"), style = MaterialTheme.typography.labelMedium, color = colors.inkSecondary)
                    Row(
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        modifier = Modifier.horizontalScroll(rememberScrollState()),
                    ) {
                        val currentPrio = WorksIssueApi.normalizePriority(task.priority)
                        WorksIssueApi.priorityChoices.forEach { (key, label) ->
                            SmallFilterChip(label, currentPrio == key) { onUpdatePriority(key) }
                        }
                    }
                }
                if (agents.isNotEmpty()) {
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(L("负责人", "Assignee"), style = MaterialTheme.typography.labelMedium, color = colors.inkSecondary)
                        Row(
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                            modifier = Modifier.horizontalScroll(rememberScrollState()),
                        ) {
                            SmallFilterChip(L("未指派", "Unassigned"), task.assigneeAgentId.isNullOrBlank()) { onUpdateAssignee("") }
                            agents.forEach { a ->
                                SmallFilterChip(a.name, task.assigneeAgentId == a.agentId) { onUpdateAssignee(a.agentId) }
                            }
                        }
                    }
                }
            }

            if (task.sourceKind != "automation") {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(L("本地补充说明", "Local Note"), style = MaterialTheme.typography.labelMedium, color = colors.inkSecondary)
                        if (localNoteDraft != task.localNote.orEmpty()) {
                            TextButton(
                                onClick = { onUpdateLocalNote(localNoteDraft) },
                                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 0.dp),
                            ) {
                                Text(L("保存", "Save"), fontSize = 12.5.sp)
                            }
                        }
                    }
                    OutlinedTextField(
                        value = localNoteDraft,
                        onValueChange = { localNoteDraft = it },
                        placeholder = { Text(L("仅保存在本地，派发给 Agent 时会自动附带…", "Saved locally and attached automatically when dispatched to an agent…"), fontSize = 13.sp, color = colors.inkTertiary) },
                        minLines = 2,
                        maxLines = 4,
                        modifier = Modifier.fillMaxWidth(),
                        shape = RoundedCornerShape(12.dp),
                    )
                }
            }

            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.horizontalScroll(rememberScrollState())) {
                if (onAccept != null) {
                    SmallFilterChip(L("采纳进看板", "Accept"), true, onAccept)
                }
                SmallFilterChip(if (task.done) L("标记未完成", "Mark Incomplete") else L("标记完成", "Mark Done"), false, onToggleDone)
                if (onUnsnooze != null) {
                    SmallFilterChip(L("取消暂缓", "Unsnooze"), false, onUnsnooze)
                } else if (!task.isCompletedOrClosed) {
                    SmallFilterChip(L("暂缓 1 小时", "Snooze 1h"), false) { onSnoozeMinutes(60) }
                    SmallFilterChip(L("暂缓 3 小时", "Snooze 3h"), false) { onSnoozeMinutes(180) }
                    SmallFilterChip(L("暂缓至明天", "Snooze Tomorrow"), false) { onSnoozeMinutes(24 * 60) }
                }
                SmallFilterChip(if (task.isArchived) L("取消归档", "Unarchive") else L("归档", "Archive"), false, onToggleArchive)
            }

            if (agents.isNotEmpty() && task.sourceKind != "automation") {
                Text(
                    text = if (hostOnline) L("派发给 Agent 执行", "Dispatch to Agent") else L("派发给 Agent（设备离线，暂不可派发）", "Dispatch to Agent (device offline)"),
                    style = MaterialTheme.typography.labelMedium,
                    color = colors.inkSecondary,
                )
                if (hostOnline) {
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.horizontalScroll(rememberScrollState())) {
                        agents.forEach { a ->
                            SmallFilterChip(a.name, false) { onDispatch(a.agentId) }
                        }
                    }
                }
            }
            if (onDelete != null) {
                TextButton(onClick = onDelete) {
                    Text(L("删除任务", "Delete Task"), color = colors.unreadRed)
                }
            }
        }
    }
}
