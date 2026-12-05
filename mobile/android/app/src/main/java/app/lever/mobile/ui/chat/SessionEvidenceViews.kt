package app.lever.mobile.ui.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.OpenInNew
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.lever.mobile.model.SessionEvidence
import app.lever.mobile.model.SessionEvidenceInput
import app.lever.mobile.model.sortSessionEvidences
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.TabularNumberStyle
import app.lever.mobile.theme.iosPressClickable
import kotlinx.coroutines.launch

private data class EvidencePalette(val fg: Color, val bg: Color, val border: Color)

@Composable
private fun evidencePalette(status: String): EvidencePalette {
    val colors = LeverTheme.colors
    return when (status) {
        "failed" -> EvidencePalette(
            fg = colors.unreadRed,
            bg = colors.unreadRed.copy(alpha = 0.10f),
            border = colors.unreadRed.copy(alpha = 0.28f),
        )
        "running", "pending" -> EvidencePalette(
            fg = colors.approvalAmber,
            bg = colors.approvalAmber.copy(alpha = 0.11f),
            border = colors.approvalAmber.copy(alpha = 0.28f),
        )
        "passed" -> EvidencePalette(
            fg = colors.runningEmerald,
            bg = colors.runningEmerald.copy(alpha = 0.11f),
            border = colors.runningEmerald.copy(alpha = 0.28f),
        )
        else -> EvidencePalette(
            fg = colors.inkSecondary,
            bg = colors.surfaceInset,
            border = colors.hairline,
        )
    }
}

private fun evidenceIcon(status: String, kind: String): ImageVector = when (status) {
    "failed" -> Icons.Outlined.Close
    "running" -> Icons.Outlined.Sync
    "pending" -> Icons.Outlined.Schedule
    "passed" -> if (kind == "preview") Icons.AutoMirrored.Outlined.OpenInNew else Icons.Outlined.Check
    else -> when (kind) {
        "artifact" -> Icons.Outlined.Description
        "preview", "link" -> Icons.AutoMirrored.Outlined.OpenInNew
        else -> Icons.Outlined.Link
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
fun SessionEvidencePill(
    item: SessionEvidence,
    compact: Boolean = true,
    onClick: (() -> Unit)? = null,
) {
    val palette = evidencePalette(item.effectiveStatus)
    val shape = RoundedCornerShape(6.dp)
    val base = Modifier
        .height(if (compact) 21.dp else 25.dp)
        .clip(shape)
        .background(palette.bg)
        .border(0.6.dp, palette.border, shape)
        .let { if (onClick != null) it.iosPressClickable(onClick = onClick) else it }
        .padding(horizontal = if (compact) 6.5.dp else 8.dp)

    Row(
        modifier = base,
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        Icon(
            imageVector = evidenceIcon(item.effectiveStatus, item.effectiveKind),
            contentDescription = null,
            tint = palette.fg,
            modifier = Modifier.size(if (compact) 11.dp else 12.dp),
        )
        Text(
            text = item.label,
            fontSize = if (compact) 11.sp else 11.5.sp,
            fontWeight = FontWeight.Medium,
            color = palette.fg,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.widthIn(max = 132.dp),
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

    Row(
        modifier = Modifier
            .fillMaxWidth()
            .horizontalScroll(rememberScrollState()),
        horizontalArrangement = Arrangement.spacedBy(5.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        visible.forEach { item ->
            SessionEvidencePill(item = item, compact = true)
        }
        if (overflow > 0) {
            Box(
                contentAlignment = Alignment.Center,
                modifier = Modifier
                    .height(21.dp)
                    .clip(RoundedCornerShape(6.dp))
                    .background(colors.surfaceInset)
                    .border(0.6.dp, colors.hairline, RoundedCornerShape(6.dp))
                    .padding(horizontal = 6.dp),
            ) {
                Text(
                    text = "+$overflow",
                    fontSize = 11.sp,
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
            .padding(horizontal = 12.dp, vertical = 4.dp),
        horizontalArrangement = Arrangement.spacedBy(6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        sorted.forEach { item ->
            SessionEvidencePill(item = item, compact = false, onClick = { onSelect(item) })
        }
        if (canEdit) {
            Row(
                modifier = Modifier
                    .height(25.dp)
                    .clip(RoundedCornerShape(6.dp))
                    .background(colors.surfaceInset)
                    .border(0.6.dp, colors.hairline, RoundedCornerShape(6.dp))
                    .iosPressClickable { onAdd() }
                    .padding(horizontal = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(3.dp),
            ) {
                Icon(Icons.Outlined.Add, contentDescription = null, tint = colors.inkSecondary, modifier = Modifier.size(12.dp))
                Text("钉选", fontSize = 11.5.sp, fontWeight = FontWeight.Medium, color = colors.inkSecondary)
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
    onRemove: suspend () -> Result<List<SessionEvidence>>,
) {
    val colors = LeverTheme.colors
    val uriHandler = LocalUriHandler.current
    val scope = rememberCoroutineScope()
    var removing by remember { mutableStateOf(false) }
    var errorText by remember { mutableStateOf<String?>(null) }

    AlertDialog(
        onDismissRequest = onDismiss,
        title = {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                SessionEvidencePill(item = item, compact = false)
                Text(
                    text = evidenceStatusLabel(item.effectiveStatus),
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
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    item.source?.takeIf { it.isNotBlank() }?.let { src ->
                        Text(
                            text = src,
                            fontSize = 10.5.sp,
                            fontFamily = FontFamily.Monospace,
                            color = colors.inkSecondary,
                            modifier = Modifier
                                .clip(RoundedCornerShape(4.dp))
                                .background(colors.surfaceInset)
                                .padding(horizontal = 5.dp, vertical = 1.dp),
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
                    if (canEdit && item.effectiveStatus == "failed") {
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
                    if (item.isHttpUrl && !item.url.isNullOrBlank()) {
                        OutlinedButton(
                            onClick = {
                                runCatching { uriHandler.openUri(item.url.trim()) }
                                onDismiss()
                            },
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text("打开链接")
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
                                enabled = !removing,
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
    var label by remember { mutableStateOf("") }
    var url by remember { mutableStateOf("") }
    var status by remember { mutableStateOf("info") }
    var kind by remember { mutableStateOf("link") }
    var summary by remember { mutableStateOf("") }
    var saving by remember { mutableStateOf(false) }
    var errorText by remember { mutableStateOf<String?>(null) }

    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("钉选状态或链接", fontSize = 16.sp, fontWeight = FontWeight.SemiBold) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                OutlinedTextField(
                    value = label,
                    onValueChange = { label = it },
                    label = { Text("标签（如 PR #412、PPE 就绪）") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    value = url,
                    onValueChange = { url = it },
                    label = { Text("链接或工作区相对路径（可选）") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                Text("状态", fontSize = 11.5.sp, color = colors.inkSecondary)
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.fillMaxWidth()) {
                    listOf("info" to "信息", "running" to "进行中", "passed" to "通过", "failed" to "失败").forEach { (id, text) ->
                        FilterChip(
                            selected = status == id,
                            onClick = { status = id },
                            label = { Text(text, fontSize = 11.sp, maxLines = 1) },
                            modifier = Modifier.weight(1f),
                        )
                    }
                }
                Text("类型", fontSize = 11.5.sp, color = colors.inkSecondary)
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.fillMaxWidth()) {
                    listOf("link" to "链接", "preview" to "预览", "check" to "检查", "artifact" to "产物").forEach { (id, text) ->
                        FilterChip(
                            selected = kind == id,
                            onClick = { kind = id },
                            label = { Text(text, fontSize = 11.sp, maxLines = 1) },
                            modifier = Modifier.weight(1f),
                        )
                    }
                }
                OutlinedTextField(
                    value = summary,
                    onValueChange = { summary = it },
                    label = { Text("摘要（可选）") },
                    maxLines = 3,
                    modifier = Modifier.fillMaxWidth(),
                )
                errorText?.let { Text(it, fontSize = 11.5.sp, color = colors.unreadRed) }
            }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) { Text("取消") }
        },
        confirmButton = {
            Button(
                enabled = !saving && label.trim().isNotEmpty(),
                onClick = {
                    val trimmedLabel = label.trim()
                    if (trimmedLabel.isEmpty()) return@Button
                    saving = true
                    errorText = null
                    val input = SessionEvidenceInput(
                        kind = kind,
                        label = trimmedLabel,
                        status = status,
                        summary = summary.trim().takeIf { it.isNotEmpty() },
                        url = url.trim().takeIf { it.isNotEmpty() },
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
