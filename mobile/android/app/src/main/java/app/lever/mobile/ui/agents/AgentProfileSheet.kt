package app.lever.mobile.ui.agents

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.lever.mobile.i18n.L
import app.lever.mobile.model.*
import app.lever.mobile.store.LeverStore
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.MonoCodeFamily
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AgentProfileSheet(
    device: DeviceInfo,
    agent: ArchiveRecord,
    store: LeverStore,
    onDismiss: () -> Unit,
) {
    val colors = LeverTheme.colors
    val scope = rememberCoroutineScope()
    val canEdit = device.online && !device.draining && device.node?.supportsAgentManage == true
    val canViewMemory = device.node?.accessLevel == "admin"

    var name by remember(agent.id) { mutableStateOf(agent.title.orEmpty()) }
    var description by remember(agent.id) { mutableStateOf(agent.description.orEmpty()) }
    var instructions by remember(agent.id) { mutableStateOf(agent.instructions.orEmpty()) }
    var memoryEnabled by remember(agent.id) { mutableStateOf(agent.memoryEnabled != false) }
    var memoryIsolateExternal by remember(agent.id) { mutableStateOf(agent.memoryIsolateExternal != false) }
    var disableNativeMemory by remember(agent.id) { mutableStateOf(agent.disableNativeMemory == true) }
    var acceptDelegations by remember(agent.id) { mutableStateOf(agent.acceptDelegations != false) }
    var allowRemoteDelegation by remember(agent.id) { mutableStateOf(agent.allowRemoteDelegation != false) }
    var memoryPayload by remember(agent.id) { mutableStateOf<AgentMemoryPayload?>(null) }
    var memoryLoading by remember(agent.id) { mutableStateOf(false) }
    var memoryMutating by remember(agent.id) { mutableStateOf(false) }
    var showIgnoredMemory by remember(agent.id) { mutableStateOf(false) }
    var memoryError by remember(agent.id) { mutableStateOf<String?>(null) }
    var showMemoryEditor by remember(agent.id) { mutableStateOf(false) }
    var saving by remember { mutableStateOf(false) }

    LaunchedEffect(device.id, agent.id, canViewMemory) {
        if (!canViewMemory) return@LaunchedEffect
        memoryLoading = true
        memoryError = null
        store.fetchAgentMemory(device.id, agent.id)
            .onSuccess { memoryPayload = it }
            .onFailure { memoryError = it.message }
        memoryLoading = false
    }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = colors.canvas,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .fillMaxHeight(0.86f)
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
                Text(L("Agent 配置", "Agent Settings"), style = MaterialTheme.typography.titleMedium, color = colors.inkPrimary)
                if (canEdit) {
                    TextButton(
                        enabled = !saving && name.isNotBlank(),
                        onClick = {
                            saving = true
                            scope.launch {
                                val res = store.updateAgentProfile(
                                    device.id,
                                    agent.id,
                                    PeerAgentEditBody(
                                        updatedAt = agent.updatedAt,
                                        name = name.trim(),
                                        profile = PeerAgentProfilePatch(
                                            description = description.trim(),
                                            instructions = instructions,
                                            acceptDelegations = acceptDelegations,
                                            allowRemoteDelegation = allowRemoteDelegation,
                                            memoryEnabled = memoryEnabled,
                                            memoryIsolateExternal = memoryIsolateExternal,
                                            disableNativeMemory = disableNativeMemory,
                                        ),
                                    ),
                                )
                                saving = false
                                if (res.isSuccess) onDismiss()
                            }
                        },
                    ) { Text(if (saving) L("保存中…", "Saving…") else L("保存", "Save"), color = colors.inkPrimary, fontWeight = FontWeight.SemiBold) }
                }
            }

            if (!canEdit) {
                Text(
                    text = if (!device.online) {
                        L("设备当前离线，以下配置为只读展示。", "Device is offline. Settings are read-only.")
                    } else {
                        L("当前设备未开放管理员权限（admin），以下配置为只读展示。", "Admin access is not granted on this device. Settings are read-only.")
                    },
                    style = MaterialTheme.typography.bodySmall,
                    color = colors.inkTertiary,
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(10.dp))
                        .background(colors.surfaceInset)
                        .padding(10.dp),
                )
            }

            OutlinedTextField(
                value = name,
                onValueChange = { if (canEdit) name = it },
                readOnly = !canEdit,
                label = { Text(L("名称", "Name")) },
                singleLine = true,
                modifier = Modifier.fillMaxWidth(),
                shape = RoundedCornerShape(12.dp),
            )
            OutlinedTextField(
                value = description,
                onValueChange = { if (canEdit) description = it },
                readOnly = !canEdit,
                label = { Text(L("简介", "Description")) },
                minLines = 2,
                maxLines = 4,
                modifier = Modifier.fillMaxWidth(),
                shape = RoundedCornerShape(12.dp),
            )
            OutlinedTextField(
                value = instructions,
                onValueChange = { if (canEdit) instructions = it },
                readOnly = !canEdit,
                label = { Text(L("系统指令", "System Instructions")) },
                minLines = 3,
                maxLines = 8,
                modifier = Modifier.fillMaxWidth(),
                shape = RoundedCornerShape(12.dp),
            )

            if (canViewMemory) {
                val used = memoryPayload?.bytes ?: 0
                val limit = memoryPayload?.maxBytes ?: 8192
                val ratio = if (limit > 0) (used.toFloat() / limit.toFloat()).coerceIn(0f, 1f) else 0f
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(12.dp))
                        .background(colors.surface)
                        .border(0.5.dp, colors.hairline, RoundedCornerShape(12.dp))
                        .padding(horizontal = 12.dp, vertical = 8.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(modifier = Modifier.weight(1f).padding(end = 8.dp)) {
                            Text(L("持久记忆", "Persistent Memory"), style = MaterialTheme.typography.bodyMedium, color = colors.inkPrimary)
                            Text(
                                L("跨话题与跨运行时共享 MEMORY.md，仅在首轮或 /compact 后冻结注入。", "Shared MEMORY.md across topics and runtimes, injected once at session start or after /compact."),
                                style = MaterialTheme.typography.bodySmall,
                                color = colors.inkTertiary,
                            )
                        }
                        Switch(checked = memoryEnabled, onCheckedChange = { if (canEdit) memoryEnabled = it }, enabled = canEdit)
                    }
                    HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Row(
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text("MEMORY.md", fontFamily = MonoCodeFamily, fontSize = 12.5.sp, color = colors.inkPrimary)
                            Text(
                                text = when {
                                    memoryLoading -> "…"
                                    used == 0 -> L("空（0 注入）", "Empty (0 injected)")
                                    else -> "${formatMemoryBytes(used)} / ${formatMemoryBytes(limit)}"
                                },
                                style = MaterialTheme.typography.bodySmall,
                                color = if (used > limit) MaterialTheme.colorScheme.error else colors.inkTertiary,
                            )
                        }
                        TextButton(
                            enabled = !memoryLoading,
                            onClick = { showMemoryEditor = true },
                        ) {
                            Text(if (canEdit) L("编辑", "Edit") else L("查看", "View"), color = colors.inkPrimary)
                        }
                    }
                    LinearProgressIndicator(
                        progress = { ratio },
                        modifier = Modifier
                            .fillMaxWidth()
                            .height(4.dp)
                            .clip(RoundedCornerShape(2.dp)),
                        color = if (used > limit) MaterialTheme.colorScheme.error else colors.inkSecondary,
                        trackColor = colors.surfaceInset,
                    )
                    if (memoryError != null) {
                        Text(
                            text = if (device.online) L("加载失败：$memoryError", "Failed to load: $memoryError") else L("设备离线，暂无缓存的 MEMORY.md", "Device offline — no cached MEMORY.md"),
                            style = MaterialTheme.typography.bodySmall,
                            color = colors.inkTertiary,
                        )
                    }
                    val pendingList = memoryPayload?.pending.orEmpty()
                    if (pendingList.isNotEmpty()) {
                        HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)
                        Text(
                            text = L("待审建议（${pendingList.size}）", "Pending Suggestions (${pendingList.size})"),
                            style = MaterialTheme.typography.labelMedium,
                            color = colors.inkPrimary,
                        )
                        pendingList.forEach { sug ->
                            val isRemoval = sug.action == "replace" && sug.text.isEmpty()
                            val sign = if (sug.action == "replace") if (isRemoval) "−" else "~" else "+"
                            Column(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(RoundedCornerShape(8.dp))
                                    .background(colors.surfaceInset)
                                    .padding(8.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp),
                            ) {
                                if (sug.action == "replace" && !sug.oldText.isNullOrEmpty()) {
                                    Text(
                                        text = sug.oldText,
                                        style = MaterialTheme.typography.bodySmall,
                                        color = colors.inkTertiary,
                                        textDecoration = TextDecoration.LineThrough,
                                    )
                                }
                                Text(
                                    text = "$sign ${if (isRemoval) L("建议移除", "Suggested removal") else sug.text}",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = colors.inkPrimary,
                                )
                                if (!sug.reason.isNullOrEmpty()) {
                                    Text(
                                        text = sug.reason,
                                        style = MaterialTheme.typography.labelSmall,
                                        color = colors.inkTertiary,
                                    )
                                }
                                if (canEdit) {
                                    Row(
                                        modifier = Modifier.fillMaxWidth(),
                                        horizontalArrangement = Arrangement.End,
                                    ) {
                                        TextButton(
                                            enabled = !memoryMutating,
                                            onClick = {
                                                scope.launch {
                                                    memoryMutating = true
                                                    store.resolveAgentMemorySuggestion(device.id, agent.id, sug.id, "dismiss")
                                                        .onSuccess { memoryPayload = it; memoryError = null }
                                                        .onFailure { memoryError = it.message }
                                                    memoryMutating = false
                                                }
                                            },
                                        ) {
                                            Text(L("忽略", "Dismiss"), color = colors.inkSecondary)
                                        }
                                        TextButton(
                                            enabled = !memoryMutating && memoryEnabled,
                                            onClick = {
                                                scope.launch {
                                                    memoryMutating = true
                                                    store.resolveAgentMemorySuggestion(device.id, agent.id, sug.id, "accept")
                                                        .onSuccess { memoryPayload = it; memoryError = null }
                                                        .onFailure { memoryError = it.message }
                                                    memoryMutating = false
                                                }
                                            },
                                        ) {
                                            Text(L("应用", "Apply"), color = colors.inkPrimary)
                                        }
                                    }
                                }
                            }
                        }
                    }
                    val autoUpdate = memoryPayload?.lastAutoUpdate
                    if (autoUpdate != null) {
                        val added = autoUpdate.addedLines.orEmpty()
                        val removed = autoUpdate.removedLines.orEmpty()
                        HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Row(
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(L("上次自动更新", "Last Auto-Update"), style = MaterialTheme.typography.labelMedium, color = colors.inkPrimary)
                                Text(
                                    "+${added.size} / -${removed.size}",
                                    fontFamily = MonoCodeFamily,
                                    fontSize = 11.5.sp,
                                    color = colors.inkTertiary,
                                )
                            }
                            if (canEdit) {
                                Row {
                                    TextButton(
                                        enabled = !memoryMutating,
                                        onClick = {
                                            scope.launch {
                                                memoryMutating = true
                                                store.actOnAgentMemoryAutoUpdate(device.id, agent.id, "undo")
                                                    .onSuccess { memoryPayload = it; memoryError = null }
                                                    .onFailure { memoryError = it.message }
                                                memoryMutating = false
                                            }
                                        },
                                    ) {
                                        Text(L("撤回", "Undo"), color = colors.inkSecondary)
                                    }
                                    TextButton(
                                        enabled = !memoryMutating,
                                        onClick = {
                                            scope.launch {
                                                memoryMutating = true
                                                store.actOnAgentMemoryAutoUpdate(device.id, agent.id, "dismiss")
                                                    .onSuccess { memoryPayload = it; memoryError = null }
                                                    .onFailure { memoryError = it.message }
                                                memoryMutating = false
                                            }
                                        },
                                    ) {
                                        Text(L("知道了", "Got it"), color = colors.inkTertiary)
                                    }
                                }
                            }
                        }
                        added.forEach { line ->
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.SpaceBetween,
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Text(
                                    text = "+ $line",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = colors.inkPrimary,
                                    modifier = Modifier.weight(1f),
                                )
                                if (canEdit) {
                                    TextButton(
                                        enabled = !memoryMutating,
                                        onClick = {
                                            scope.launch {
                                                memoryMutating = true
                                                store.actOnAgentMemoryAutoUpdate(device.id, agent.id, "remove_line", line = line, ignore = true)
                                                    .onSuccess { memoryPayload = it; memoryError = null }
                                                    .onFailure { memoryError = it.message }
                                                memoryMutating = false
                                            }
                                        },
                                    ) {
                                        Text(L("移除并屏蔽", "Remove & Block"), color = colors.inkSecondary)
                                    }
                                }
                            }
                        }
                        removed.forEach { line ->
                            Text(
                                text = "− $line",
                                style = MaterialTheme.typography.bodySmall,
                                color = colors.inkTertiary,
                                textDecoration = TextDecoration.LineThrough,
                            )
                        }
                    }
                    val ignoredList = memoryPayload?.ignored.orEmpty()
                    if (ignoredList.isNotEmpty()) {
                        HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)
                        Text(
                            text = "${if (showIgnoredMemory) "▾" else "▸"} ${L("已忽略建议（${ignoredList.size}）", "Ignored Suggestions (${ignoredList.size})")}",
                            style = MaterialTheme.typography.labelMedium,
                            color = colors.inkSecondary,
                            modifier = Modifier
                                .fillMaxWidth()
                                .clickable { showIgnoredMemory = !showIgnoredMemory }
                                .padding(vertical = 2.dp),
                        )
                        if (showIgnoredMemory) {
                            ignoredList.forEach { item ->
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Text(
                                        text = item,
                                        style = MaterialTheme.typography.bodySmall,
                                        color = colors.inkTertiary,
                                        modifier = Modifier.weight(1f),
                                    )
                                    if (canEdit) {
                                        TextButton(
                                            enabled = !memoryMutating,
                                            onClick = {
                                                scope.launch {
                                                    memoryMutating = true
                                                    store.removeAgentMemoryIgnored(device.id, agent.id, item)
                                                        .onSuccess { memoryPayload = it; memoryError = null }
                                                        .onFailure { memoryError = it.message }
                                                    memoryMutating = false
                                                }
                                            },
                                        ) {
                                            Text(L("解除", "Unblock"), color = colors.inkSecondary)
                                        }
                                    }
                                }
                            }
                        }
                    }
                    HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(modifier = Modifier.weight(1f).padding(end = 8.dp)) {
                            Text(L("外部消息渠道隔离", "Isolate External Channels"), style = MaterialTheme.typography.bodyMedium, color = colors.inkPrimary)
                            Text(
                                L("外部渠道、远程委托与团队共享会话不读写记忆。", "External channels, remote delegations, and shared sessions do not read or write memory."),
                                style = MaterialTheme.typography.bodySmall,
                                color = colors.inkTertiary,
                            )
                        }
                        Switch(
                            checked = memoryIsolateExternal,
                            onCheckedChange = { if (canEdit) memoryIsolateExternal = it },
                            enabled = canEdit && memoryEnabled,
                        )
                    }
                    HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(modifier = Modifier.weight(1f).padding(end = 8.dp)) {
                            Text(L("关闭运行时自带自动记忆", "Disable Runtime Native Memory"), style = MaterialTheme.typography.bodyMedium, color = colors.inkPrimary)
                            Text(
                                L("在 Claude Code / Codex 中禁用原生自动记忆，避免双份冲突。", "Disable built-in auto-memory in Claude Code / Codex to prevent conflicts."),
                                style = MaterialTheme.typography.bodySmall,
                                color = colors.inkTertiary,
                            )
                        }
                        Switch(
                            checked = disableNativeMemory,
                            onCheckedChange = { if (canEdit) disableNativeMemory = it },
                            enabled = canEdit,
                        )
                    }
                }
            }

            // Workspace Roots
            val roots = agent.workspaceRoots.orEmpty()
            if (roots.isNotEmpty()) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(12.dp))
                        .background(colors.surface)
                        .border(0.5.dp, colors.hairline, RoundedCornerShape(12.dp))
                        .padding(12.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Text(L("关联目录", "Workspace Roots"), style = MaterialTheme.typography.labelMedium, color = colors.inkSecondary)
                    roots.forEach { r ->
                        Text(r.path, fontFamily = MonoCodeFamily, fontSize = 12.sp, color = colors.inkPrimary)
                    }
                }
            }

            // Delegation switches
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(12.dp))
                    .background(colors.surface)
                    .border(0.5.dp, colors.hairline, RoundedCornerShape(12.dp))
                    .padding(horizontal = 12.dp, vertical = 6.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(L("接受其他 Agent 委派", "Accept Agent Delegations"), style = MaterialTheme.typography.bodyMedium, color = colors.inkPrimary)
                    Switch(checked = acceptDelegations, onCheckedChange = { if (canEdit) acceptDelegations = it }, enabled = canEdit)
                }
                HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(L("允许跨设备远程委派", "Allow Cross-Device Delegation"), style = MaterialTheme.typography.bodyMedium, color = colors.inkPrimary)
                    Switch(checked = allowRemoteDelegation, onCheckedChange = { if (canEdit) allowRemoteDelegation = it }, enabled = canEdit)
                }
            }
        }
    }

    if (showMemoryEditor) {
        val initial = memoryPayload?.content.orEmpty()
        val maxBytes = memoryPayload?.maxBytes ?: 8192
        var draft by remember(initial) { mutableStateOf(initial) }
        var savingMemory by remember { mutableStateOf(false) }
        var saveErr by remember { mutableStateOf<String?>(null) }
        val draftBytes = remember(draft) { draft.toByteArray(Charsets.UTF_8).size }
        val overLimit = draftBytes > maxBytes

        AlertDialog(
            onDismissRequest = { if (!savingMemory) showMemoryEditor = false },
            containerColor = colors.surface,
            title = {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text("MEMORY.md", fontFamily = MonoCodeFamily, fontSize = 15.sp, color = colors.inkPrimary)
                    Text(
                        "${formatMemoryBytes(draftBytes)} / ${formatMemoryBytes(maxBytes)}",
                        style = MaterialTheme.typography.bodySmall,
                        color = if (overLimit) MaterialTheme.colorScheme.error else colors.inkTertiary,
                    )
                }
            },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        text = if (canEdit) {
                            L("代码结构以仓库为准，仅记录偏好、决策与环境踩坑。", "Let the repo document code structure; keep only preferences, decisions, and gotchas here.")
                        } else {
                            L("设备离线或无管理权限，当前仅支持只读查看。", "Device is offline or lacks admin permission; viewing read-only.")
                        },
                        style = MaterialTheme.typography.bodySmall,
                        color = colors.inkTertiary,
                    )
                    if (saveErr != null) {
                        Text(saveErr!!, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                    }
                    OutlinedTextField(
                        value = draft,
                        onValueChange = { if (canEdit) draft = it },
                        readOnly = !canEdit,
                        minLines = 8,
                        maxLines = 14,
                        textStyle = MaterialTheme.typography.bodySmall.copy(fontFamily = MonoCodeFamily),
                        modifier = Modifier.fillMaxWidth(),
                        shape = RoundedCornerShape(10.dp),
                    )
                }
            },
            confirmButton = {
                if (canEdit) {
                    TextButton(
                        enabled = !savingMemory && !overLimit && draft != initial,
                        onClick = {
                            savingMemory = true
                            saveErr = null
                            scope.launch {
                                store.saveAgentMemory(device.id, agent.id, draft)
                                    .onSuccess {
                                        memoryPayload = it
                                        memoryError = null
                                        showMemoryEditor = false
                                    }
                                    .onFailure { saveErr = it.message ?: L("保存失败", "Failed to save") }
                                savingMemory = false
                            }
                        },
                    ) { Text(if (savingMemory) L("保存中…", "Saving…") else L("保存", "Save")) }
                }
            },
            dismissButton = {
                TextButton(enabled = !savingMemory, onClick = { showMemoryEditor = false }) {
                    Text(L("关闭", "Close"))
                }
            },
        )
    }
}

private fun formatMemoryBytes(bytes: Int): String {
    if (bytes < 1024) return "$bytes B"
    val kb = bytes / 1024.0
    return if (bytes % 1024 == 0) "${kb.toInt()} KB" else String.format(java.util.Locale.US, "%.1f KB", kb)
}
