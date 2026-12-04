package app.lever.mobile.ui.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.lever.mobile.model.*
import app.lever.mobile.store.LeverStore
import app.lever.mobile.theme.LeverHaptics
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.iosPressClickable

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AgentDrawerSheet(
    device: DeviceInfo?,
    agentId: String,
    agentName: String,
    currentChatId: String?,
    currentTopicId: String?,
    drawer: AgentDrawerData,
    store: LeverStore,
    onDismiss: () -> Unit,
    onSelectChat: (String?) -> Unit,
    onSelectTopic: (AgentDrawerTopicItem) -> Unit,
    onOpenAgentProfile: () -> Unit,
) {
    val colors = LeverTheme.colors
    val view = LocalView.current
    var showHistory by remember { mutableStateOf(false) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = colors.canvas,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .fillMaxHeight(0.85f)
                .padding(horizontal = 16.dp),
        ) {
            // Header
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Column(modifier = Modifier.weight(1f)) {
                    Text(agentName, style = MaterialTheme.typography.titleMedium, color = colors.inkPrimary)
                    device?.let {
                        Text(
                            text = "${it.name} · ${if (it.online) "在线" else "离线"}",
                            style = MaterialTheme.typography.bodySmall,
                            color = colors.inkTertiary,
                        )
                    }
                }
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    IconButton(onClick = {
                        LeverHaptics.light(view)
                        onDismiss()
                        onOpenAgentProfile()
                    }) {
                        Icon(Icons.Outlined.Tune, contentDescription = "Agent 配置", tint = colors.inkPrimary)
                    }
                    TextButton(onClick = {
                        LeverHaptics.light(view)
                        onDismiss()
                        onSelectChat(null)
                    }) {
                        Icon(Icons.Outlined.Add, contentDescription = null, tint = colors.inkPrimary, modifier = Modifier.size(16.dp))
                        Spacer(Modifier.width(3.dp))
                        Text("新对话", color = colors.inkPrimary, fontWeight = FontWeight.Medium)
                    }
                }
            }

            Spacer(Modifier.height(10.dp))

            // Segmented Toggle: Active vs History
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(12.dp))
                    .background(colors.surfaceInset)
                    .padding(3.dp),
            ) {
                listOf(
                    false to "活跃 (${drawer.activeTopics.size + drawer.activeChats.size})",
                    true to "历史 (${drawer.clearedTopics.size + drawer.historyChats.size})",
                ).forEach { (isHist, label) ->
                    val selected = showHistory == isHist
                    Box(
                        contentAlignment = Alignment.Center,
                        modifier = Modifier
                            .weight(1f)
                            .clip(RoundedCornerShape(9.dp))
                            .background(if (selected) colors.segmentedThumb else androidx.compose.ui.graphics.Color.Transparent)
                            .iosPressClickable { showHistory = isHist }
                            .padding(vertical = 7.dp),
                    ) {
                        Text(
                            text = label,
                            fontSize = 13.sp,
                            fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
                            color = if (selected) colors.inkPrimary else colors.inkSecondary,
                        )
                    }
                }
            }

            if (!showHistory && drawer.clearableMarks.isNotEmpty() && device != null) {
                Spacer(Modifier.height(8.dp))
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.End,
                ) {
                    Text(
                        text = "清理全部已读 (${drawer.clearableMarks.size})",
                        fontSize = 12.sp,
                        color = colors.inkSecondary,
                        modifier = Modifier
                            .clip(RoundedCornerShape(8.dp))
                            .background(colors.surfaceInset)
                            .iosPressClickable {
                                LeverHaptics.light(view)
                                store.clearSessions(device.id, drawer.clearableMarks, drawer.clearableReadMarks)
                            }
                            .padding(horizontal = 10.dp, vertical = 5.dp),
                    )
                }
            }

            Spacer(Modifier.height(10.dp))

            LazyColumn(
                modifier = Modifier.weight(1f),
                verticalArrangement = Arrangement.spacedBy(8.dp),
                contentPadding = PaddingValues(bottom = 28.dp),
            ) {
                val topics = if (showHistory) drawer.clearedTopics else drawer.activeTopics
                val chats = if (showHistory) drawer.historyChats else drawer.activeChats

                if (topics.isNotEmpty()) {
                    item {
                        Text(
                            text = if (showHistory) "已清理话题" else "独立话题",
                            style = MaterialTheme.typography.labelMedium,
                            color = colors.inkTertiary,
                            modifier = Modifier.padding(top = 4.dp, bottom = 2.dp),
                        )
                    }
                    items(topics, key = { "t:${it.id}" }) { topic ->
                        val active = topic.id == currentTopicId
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(RoundedCornerShape(12.dp))
                                .background(if (active) colors.surfacePill else colors.surface)
                                .border(0.5.dp, colors.hairline, RoundedCornerShape(12.dp))
                                .iosPressClickable {
                                    onDismiss()
                                    onSelectTopic(topic)
                                }
                                .padding(horizontal = 12.dp, vertical = 10.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            val dot = when (topic.status) {
                                "approval" -> colors.approvalAmber
                                "running" -> colors.runningEmerald
                                "unread" -> colors.unreadRed
                                else -> colors.inkTertiary
                            }
                            Box(modifier = Modifier.size(7.dp).clip(CircleShape).background(dot))
                            Column(modifier = Modifier.weight(1f)) {
                                Text(topic.title, style = MaterialTheme.typography.titleSmall, color = colors.inkPrimary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                if (topic.preview.isNotBlank()) {
                                    Text(topic.preview, style = MaterialTheme.typography.bodySmall, color = colors.inkSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                }
                            }
                            if (device != null) {
                                IconButton(
                                    onClick = {
                                        LeverHaptics.light(view)
                                        if (showHistory) {
                                            store.restoreClearedSession(device.id, topic.id, topic.unreadSequence)
                                        } else {
                                            store.togglePinTopic(device.id, topic.id, topic.isPinned, topic.pinnedAt)
                                        }
                                    },
                                    modifier = Modifier.size(30.dp),
                                ) {
                                    Icon(
                                        imageVector = if (showHistory) Icons.Outlined.Restore else Icons.Outlined.PushPin,
                                        contentDescription = null,
                                        tint = if (topic.isPinned) colors.inkPrimary else colors.inkTertiary,
                                        modifier = Modifier.size(16.dp),
                                    )
                                }
                            }
                        }
                    }
                }

                if (chats.isNotEmpty()) {
                    item {
                        Text(
                            text = if (showHistory) "历史对话" else "主对话列表",
                            style = MaterialTheme.typography.labelMedium,
                            color = colors.inkTertiary,
                            modifier = Modifier.padding(top = 8.dp, bottom = 2.dp),
                        )
                    }
                    items(chats, key = { "c:${it.id}" }) { chat ->
                        val active = chat.id == currentChatId && currentTopicId == null
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(RoundedCornerShape(12.dp))
                                .background(if (active) colors.surfacePill else colors.surface)
                                .border(0.5.dp, colors.hairline, RoundedCornerShape(12.dp))
                                .iosPressClickable {
                                    onDismiss()
                                    onSelectChat(chat.id)
                                }
                                .padding(horizontal = 12.dp, vertical = 10.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Column(modifier = Modifier.weight(1f)) {
                                Text(chat.title, style = MaterialTheme.typography.titleSmall, color = colors.inkPrimary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                Text(
                                    text = chat.preview.ifBlank { "${chat.topicCount} 个话题" },
                                    style = MaterialTheme.typography.bodySmall,
                                    color = colors.inkSecondary,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            if (chat.timeText.isNotEmpty()) {
                                Text(chat.timeText, fontSize = 11.sp, color = colors.inkTertiary)
                            }
                        }
                    }
                }
            }
        }
    }
}
