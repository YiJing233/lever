package app.lever.mobile.ui.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.OpenInNew
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.lever.mobile.model.SessionEvidence
import app.lever.mobile.model.SessionEvidenceInput
import app.lever.mobile.model.deriveSessionEvidenceLabel
import app.lever.mobile.model.sortSessionEvidences
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.TabularNumberStyle
import app.lever.mobile.theme.iosPressClickable
import kotlinx.coroutines.launch

private val EditableEvidenceStatuses = listOf(
    "info" to "信息",
    "running" to "进行中",
    "passed" to "通过",
    "failed" to "失败",
)

private data class EvidencePalette(
    val fg: Color,
    val topFill: Color,
    val bottomFill: Color,
    val border: Color,
    val base: Color,
)

@Composable
private fun evidencePalette(status: String): EvidencePalette {
    val colors = LeverTheme.colors
    val isDark = colors.isDark
    val neutralBase = if (isDark) Color(0xFF1C1C20) else Color.White
    return when (status) {
        "failed" -> EvidencePalette(
            fg = colors.unreadRed,
            topFill = colors.unreadRed.copy(alpha = if (isDark) 0.19f else 0.075f),
            bottomFill = colors.unreadRed.copy(alpha = if (isDark) 0.12f else 0.135f),
            border = colors.unreadRed.copy(alpha = if (isDark) 0.36f else 0.28f),
            base = neutralBase,
        )
        "running", "pending" -> EvidencePalette(
            fg = colors.approvalAmber,
            topFill = colors.approvalAmber.copy(alpha = if (isDark) 0.18f else 0.08f),
            bottomFill = colors.approvalAmber.copy(alpha = if (isDark) 0.11f else 0.14f),
            border = colors.approvalAmber.copy(alpha = if (isDark) 0.35f else 0.28f),
            base = neutralBase,
        )
        "passed" -> EvidencePalette(
            fg = colors.runningEmerald,
            topFill = colors.runningEmerald.copy(alpha = if (isDark) 0.18f else 0.075f),
            bottomFill = colors.runningEmerald.copy(alpha = if (isDark) 0.11f else 0.135f),
            border = colors.runningEmerald.copy(alpha = if (isDark) 0.35f else 0.27f),
            base = neutralBase,
        )
        else -> EvidencePalette(
            fg = colors.inkPrimary.copy(alpha = if (isDark) 0.86f else 0.78f),
            topFill = if (isDark) Color.White.copy(alpha = 0.09f) else Color.White,
            bottomFill = if (isDark) Color.White.copy(alpha = 0.05f) else Color.Black.copy(alpha = 0.03f),
            border = if (isDark) Color.White.copy(alpha = 0.14f) else Color.Black.copy(alpha = 0.10f),
            base = neutralBase,
        )
    }
}

private fun evidenceStatusLabel(status: String): String = when (status) {
    "failed" -> "失败"
    "running" -> "进行中"
    "pending" -> "等待中"
    "passed" -> "通过"
    else -> "信息"
}

@Composable
private fun EvidenceGlyph(
    item: SessionEvidence,
    tint: Color,
    compact: Boolean,
) {
    val iconSize = if (compact) 11.dp else 12.dp
    when (item.effectiveStatus) {
        "failed" -> Icon(Icons.Outlined.Close, contentDescription = null, tint = tint, modifier = Modifier.size(iconSize))
        "running" -> CircularProgressIndicator(
            color = tint,
            strokeWidth = 1.6.dp,
            modifier = Modifier.size(if (compact) 10.dp else 11.dp),
        )
        "pending" -> Icon(Icons.Outlined.Schedule, contentDescription = null, tint = tint, modifier = Modifier.size(iconSize))
        "passed" -> Icon(
            if (item.effectiveKind == "preview") Icons.AutoMirrored.Outlined.OpenInNew else Icons.Outlined.Check,
            contentDescription = null,
            tint = tint,
            modifier = Modifier.size(iconSize),
        )
        else -> {
            val hasUrl = !item.url.isNullOrBlank()
            when {
                item.effectiveKind == "artifact" || (hasUrl && !item.isHttpUrl) ->
                    Icon(Icons.Outlined.Description, contentDescription = null, tint = tint.copy(alpha = 0.85f), modifier = Modifier.size(iconSize))
                item.isHttpUrl || item.effectiveKind == "preview" ->
                    Icon(Icons.AutoMirrored.Outlined.OpenInNew, contentDescription = null, tint = tint.copy(alpha = 0.85f), modifier = Modifier.size(iconSize))
                else ->
                    Box(
                        modifier = Modifier
                            .size(if (compact) 5.dp else 5.5.dp)
                            .clip(CircleShape)
                            .background(tint.copy(alpha = 0.45f)),
                    )
            }
        }
    }
}

@Composable
fun SessionEvidencePill(
    item: SessionEvidence,
    compact: Boolean = true,
    onClick: (() -> Unit)? = null,
) {
    val palette = evidencePalette(item.effectiveStatus)
    val isDark = LeverTheme.colors.isDark
    val capsule = RoundedCornerShape(percent = 50)
    val elevation = when {
        isDark -> 0.dp
        compact -> 0.5.dp
        else -> 1.5.dp
    }
    val base = Modifier
        .height(if (compact) 22.dp else 27.dp)
        .shadow(
            elevation = elevation,
            shape = capsule,
            ambientColor = Color.Black.copy(alpha = 0.14f),
            spotColor = Color.Black.copy(alpha = 0.14f),
        )
        .clip(capsule)
        .background(palette.base)
        .background(Brush.verticalGradient(listOf(palette.topFill, palette.bottomFill)))
        .border(0.75.dp, palette.border, capsule)
        .let { if (onClick != null) it.iosPressClickable(onClick = onClick) else it }
        .padding(horizontal = if (compact) 8.5.dp else 10.5.dp)

    Row(
        modifier = base,
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(if (compact) 4.5.dp else 5.dp),
    ) {
        EvidenceGlyph(item = item, tint = palette.fg, compact = compact)
        Text(
            text = item.label,
            fontSize = if (compact) 11.sp else 12.sp,
            fontWeight = FontWeight.Medium,
            color = palette.fg,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.widthIn(max = if (compact) 132.dp else 168.dp),
        )
    }
}

@Composable
fun SessionEvidenceCompactRow(
    evidences: List<SessionEvidence>,
    maxVisible: Int = 3,
) {
    val sorted = remember(evidences) { sortSessionEvidences(evidences) }
    if (sorted.isEmpty()) return
    val visible = sorted.take(maxVisible)
    val overflow = (sorted.size - visible.size).coerceAtLeast(0)
    val colors = LeverTheme.colors
    val capsule = RoundedCornerShape(percent = 50)

    Row(
        modifier = Modifier
            .fillMaxWidth()
            .horizontalScroll(rememberScrollState()),
        horizontalArrangement = Arrangement.spacedBy(5.5.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        visible.forEach { item ->
            SessionEvidencePill(item = item, compact = true)
        }
        if (overflow > 0) {
            Box(
                contentAlignment = Alignment.Center,
                modifier = Modifier
                    .height(22.dp)
                    .clip(capsule)
                    .background(if (colors.isDark) Color.White.copy(alpha = 0.08f) else colors.surfaceInset)
                    .border(0.7.dp, colors.hairline, capsule)
                    .padding(horizontal = 7.5.dp),
            ) {
                Text(
                    text = "+$overflow",
                    fontSize = 10.5.sp,
                    fontWeight = FontWeight.Medium,
                    color = colors.inkSecondary,
                    style = TabularNumberStyle,
                )
            }
        }
    }
}

@Composable
fun SessionEvidenceBar(
    evidences: List<SessionEvidence>,
    canEdit: Boolean,
    onSelect: (SessionEvidence) -> Unit,
    onAdd: () -> Unit,
) {
    val sorted = remember(evidences) { sortSessionEvidences(evidences) }
    val colors = LeverTheme.colors
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .horizontalScroll(rememberScrollState())
            .padding(horizontal = 12.dp, vertical = 5.dp),
        horizontalArrangement = Arrangement.spacedBy(6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        sorted.forEach { item ->
            SessionEvidencePill(item = item, compact = false, onClick = { onSelect(item) })
        }
        if (canEdit) {
            Box(
                contentAlignment = Alignment.Center,
                modifier = Modifier
                    .size(27.dp)
                    .clip(CircleShape)
                    .background(if (colors.isDark) Color.White.copy(alpha = 0.08f) else Color.White)
                    .border(
                        0.75.dp,
                        if (colors.isDark) Color.White.copy(alpha = 0.14f) else Color.Black.copy(alpha = 0.10f),
                        CircleShape,
                    )
                    .iosPressClickable { onAdd() },
            ) {
                Icon(
                    Icons.Outlined.Add,
                    contentDescription = "钉选状态或链接",
                    tint = colors.inkSecondary,
                    modifier = Modifier.size(14.dp),
                )
            }
        }
    }
}

@Composable
fun SessionEvidenceDetailDialog(
    item: SessionEvidence,
    canEdit: Boolean,
    onDismiss: () -> Unit,
    onFillPrompt: (String) -> Unit,
    onUpdateStatus: (suspend (String) -> Result<List<SessionEvidence>>)? = null,
    onRemove: suspend () -> Result<List<SessionEvidence>>,
) {
    val colors = LeverTheme.colors
    val uriHandler = LocalUriHandler.current
    val scope = rememberCoroutineScope()
    var currentStatus by remember(item.key, item.status) { mutableStateOf(item.effectiveStatus) }
    var updatingStatus by remember { mutableStateOf(false) }
    var removing by remember { mutableStateOf(false) }
    var errorText by remember { mutableStateOf<String?>(null) }
    val displayItem = remember(item, currentStatus) { item.copy(status = currentStatus) }

    AlertDialog(
        onDismissRequest = onDismiss,
        title = {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                SessionEvidencePill(item = displayItem, compact = false)
                Text(
                    text = evidenceStatusLabel(currentStatus),
                    fontSize = 12.sp,
                    color = colors.inkSecondary,
                )
            }
        },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                item.summary?.takeIf { it.isNotBlank() }?.let { summary ->
                    Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(8.dp))
                            .background(colors.surfaceInset)
                            .border(0.5.dp, colors.hairline, RoundedCornerShape(8.dp))
                            .padding(10.dp),
                    ) {
                        Text(summary, fontSize = 12.5.sp, color = colors.inkPrimary, lineHeight = 18.sp)
                    }
                }
                if (item.isLocalhostUrl) {
                    Text(
                        text = "该地址仅监听执行设备本机，手机端可能无法直接访问。",
                        fontSize = 11.5.sp,
                        color = colors.approvalAmber,
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(8.dp))
                            .background(colors.approvalAmber.copy(alpha = 0.11f))
                            .padding(8.dp),
                    )
                }
                item.url?.takeIf { it.isNotBlank() }?.let { raw ->
                    Text(
                        text = raw,
                        fontSize = 11.sp,
                        fontFamily = FontFamily.Monospace,
                        color = colors.inkSecondary,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                if (canEdit && onUpdateStatus != null) {
                    val activeTag = if (currentStatus == "pending") "running" else currentStatus
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.fillMaxWidth()) {
                        EditableEvidenceStatuses.forEach { (id, text) ->
                            FilterChip(
                                selected = activeTag == id,
                                enabled = !updatingStatus && !removing,
                                onClick = {
                                    if (id == currentStatus || updatingStatus) return@FilterChip
                                    val previous = currentStatus
                                    currentStatus = id
                                    updatingStatus = true
                                    errorText = null
                                    scope.launch {
                                        val res = onUpdateStatus(id)
                                        updatingStatus = false
                                        res.onFailure {
                                            currentStatus = previous
                                            errorText = it.message ?: "更新状态失败"
                                        }
                                    }
                                },
                                label = { Text(text, fontSize = 11.sp, maxLines = 1) },
                                modifier = Modifier.weight(1f),
                            )
                        }
                    }
                }
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    item.source?.takeIf { it.isNotBlank() }?.let { src ->
                        Text(
                            text = src,
                            fontSize = 10.5.sp,
                            fontFamily = FontFamily.Monospace,
                            color = colors.inkSecondary,
                            modifier = Modifier
                                .clip(RoundedCornerShape(percent = 50))
                                .background(colors.surfaceInset)
                                .padding(horizontal = 6.dp, vertical = 1.dp),
                        )
                    }
                    Text(
                        text = "key: ${item.key}",
                        fontSize = 10.5.sp,
                        fontFamily = FontFamily.Monospace,
                        color = colors.inkTertiary,
                    )
                }
                errorText?.let { err ->
                    Text(err, fontSize = 11.5.sp, color = colors.unreadRed)
                }
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (canEdit && currentStatus == "failed") {
                        Button(
                            onClick = {
                                val lines = buildList {
                                    add("外部检查「${item.label}」失败，请排查修复并更新状态：")
                                    item.summary?.takeIf { it.isNotBlank() }?.let { add("- $it") }
                                    item.url?.takeIf { it.isNotBlank() }?.let { add("- $it") }
                                }
                                onFillPrompt(lines.joinToString("\n"))
                                onDismiss()
                            },
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text("带摘要发回修复")
                        }
                    }
                    val chatLinkHandler = LocalChatLinkHandler.current
                    if (!item.url.isNullOrBlank() && (item.isHttpUrl || chatLinkHandler != null)) {
                        OutlinedButton(
                            onClick = {
                                val target = item.url.trim()
                                if (chatLinkHandler != null) {
                                    chatLinkHandler(target)
                                } else {
                                    runCatching { uriHandler.openUri(target) }
                                }
                                onDismiss()
                            },
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(if (item.isHttpUrl) "打开链接" else "查看文件")
                        }
                    }
                    if (canEdit) {
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.fillMaxWidth()) {
                            OutlinedButton(
                                onClick = {
                                    val lines = buildList {
                                        add("请复查「${item.label}」（key: ${item.key}）的最新状态，并用 lever evidence set 更新。")
                                        item.url?.takeIf { it.isNotBlank() }?.let { add("- $it") }
                                    }
                                    onFillPrompt(lines.joinToString("\n"))
                                    onDismiss()
                                },
                                modifier = Modifier.weight(1f),
                            ) {
                                Text("让 Agent 复查", maxLines = 1)
                            }
                            TextButton(
                                enabled = !removing && !updatingStatus,
                                onClick = {
                                    removing = true
                                    errorText = null
                                    scope.launch {
                                        val res = onRemove()
                                        removing = false
                                        res.onSuccess { onDismiss() }
                                            .onFailure { errorText = it.message ?: "移除失败" }
                                    }
                                },
                            ) {
                                Text("取消钉选", color = colors.unreadRed)
                            }
                        }
                    }
                }
            }
        },
        confirmButton = {
            TextButton(onClick = onDismiss) { Text("关闭") }
        },
    )
}

@Composable
fun PinSessionEvidenceDialog(
    onDismiss: () -> Unit,
    onSave: suspend (SessionEvidenceInput) -> Result<List<SessionEvidence>>,
) {
    val colors = LeverTheme.colors
    val scope = rememberCoroutineScope()
    var url by remember { mutableStateOf("") }
    var label by remember { mutableStateOf("") }
    var status by remember { mutableStateOf("info") }
    var summary by remember { mutableStateOf("") }
    var showSummary by remember { mutableStateOf(false) }
    var saving by remember { mutableStateOf(false) }
    var errorText by remember { mutableStateOf<String?>(null) }

    val derivedLabel = remember(url) { deriveSessionEvidenceLabel(url) }
    val summaryVisible = showSummary || status == "failed" || summary.isNotBlank()
    val canSubmit = label.trim().isNotEmpty() || url.trim().isNotEmpty()

    AlertDialog(
        onDismissRequest = onDismiss,
        title = {
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text("钉选状态或链接", fontSize = 16.sp, fontWeight = FontWeight.SemiBold)
                Text("链接或标签填一项即可", fontSize = 11.5.sp, color = colors.inkSecondary)
            }
        },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                OutlinedTextField(
                    value = url,
                    onValueChange = { url = it },
                    label = { Text("粘贴链接或工作区路径（可选）") },
                    singleLine = true,
                    textStyle = LocalTextStyle.current.copy(fontFamily = FontFamily.Monospace, fontSize = 13.sp),
                    modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    value = label,
                    onValueChange = { label = it },
                    label = {
                        Text(
                            if (derivedLabel.isNotEmpty()) {
                                "标签（留空自动显示「$derivedLabel」）"
                            } else {
                                "标签（如 PPE 就绪、待 QA 回归）"
                            },
                        )
                    },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.fillMaxWidth()) {
                    EditableEvidenceStatuses.forEach { (id, text) ->
                        FilterChip(
                            selected = status == id,
                            onClick = { status = id },
                            label = { Text(text, fontSize = 11.sp, maxLines = 1) },
                            modifier = Modifier.weight(1f),
                        )
                    }
                }
                if (summaryVisible) {
                    OutlinedTextField(
                        value = summary,
                        onValueChange = { summary = it },
                        label = {
                            Text(if (status == "failed") "报错摘要（可选，便于发回修复）" else "补充备注（可选）")
                        },
                        maxLines = 3,
                        modifier = Modifier.fillMaxWidth(),
                    )
                } else {
                    TextButton(
                        onClick = { showSummary = true },
                        contentPadding = PaddingValues(horizontal = 4.dp, vertical = 0.dp),
                    ) {
                        Icon(Icons.Outlined.Add, contentDescription = null, modifier = Modifier.size(14.dp))
                        Spacer(Modifier.width(4.dp))
                        Text("添加备注或报错", fontSize = 12.sp, color = colors.inkSecondary)
                    }
                }
                errorText?.let { Text(it, fontSize = 11.5.sp, color = colors.unreadRed) }
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) { Text("取消") }
        },
        confirmButton = {
            Button(
                enabled = !saving && canSubmit,
                onClick = {
                    val trimmedLabel = label.trim()
                    val trimmedUrl = url.trim()
                    if (trimmedLabel.isEmpty() && trimmedUrl.isEmpty()) return@Button
                    saving = true
                    errorText = null
                    val input = SessionEvidenceInput(
                        kind = null,
                        label = trimmedLabel,
                        status = status,
                        summary = summary.trim().takeIf { it.isNotEmpty() },
                        url = trimmedUrl.takeIf { it.isNotEmpty() },
                    )
                    scope.launch {
                        val res = onSave(input)
                        saving = false
                        res.onSuccess { onDismiss() }
                            .onFailure { errorText = it.message ?: "保存失败" }
                    }
                },
            ) {
                Text(if (saving) "保存中…" else "钉选")
            }
        },
    )
}
