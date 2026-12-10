package app.lever.mobile.ui.chat

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.ViewSidebar
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.lever.mobile.i18n.L
import app.lever.mobile.model.*
import app.lever.mobile.store.LeverStore
import app.lever.mobile.store.LeverUiState
import app.lever.mobile.theme.LeverHaptics
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.iosPressClickable
import kotlinx.coroutines.launch

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ChatDetailScreen(
    route: ChatRoute,
    store: LeverStore,
    state: LeverUiState,
    onOpenWorkspace: (
        device: DeviceInfo,
        agentId: String,
        roots: List<WorkspaceRoot>,
        primaryRootId: String?,
        destination: InitialWorkspaceDestination?,
    ) -> Unit,
    onOpenTerminal: (device: DeviceInfo, agentId: String, sessionId: String?) -> Unit,
    onOpenAgentProfile: (device: DeviceInfo, agent: ArchiveRecord) -> Unit,
) {
    val colors = LeverTheme.colors
    val view = LocalView.current
    val scope = rememberCoroutineScope()

    val device = store.deviceById(route.deviceId)
    val agent = store.agentRecord(route.deviceId, route.agentId)
    val agentName = agent?.title?.takeIf { it.isNotBlank() } ?: route.agentId
    val timeline = state.activeTimeline
    val chatKey = route.chatId?.let { LeverStore.chatKey(route.deviceId, it, route.isPrivate) }
    val isLoading = chatKey != null && chatKey in state.loadingChatKeys
    val hasMore = chatKey != null && state.hasMoreMainByKey[chatKey] == true
    val isLoadingOlder = chatKey != null && chatKey in state.loadingOlderKeys

    val listState = rememberLazyListState()
    val anchor = rememberTimelineScrollAnchorState(listState)

    var showDrawer by remember { mutableStateOf(false) }
    var changesRun by remember { mutableStateOf<ArchiveRecord?>(null) }

    BackHandler { store.closeChat() }

    ObserveTimelineScrollAnchor(anchor)

    val draftKey = route.chatId?.let { "${route.deviceId}|chat|$it" } ?: "${route.deviceId}|draft|${route.agentId}"

    val linkContext = remember(device, route.agentId, agent?.workspaceRoots, agent?.primaryRootId) {
        ChatLinkContext(
            device = device,
            agentId = route.agentId,
            agentRoots = agent?.workspaceRoots.orEmpty(),
            primaryRootId = agent?.primaryRootId,
        )
    }

    ProvideChatLinkHandling(
        linkContext = linkContext,
        onOpenWorkspace = { dev, aid, roots, primaryRootId, dest ->
            onOpenWorkspace(dev, aid, roots, primaryRootId, dest)
        },
    ) {
    Column(
        modifier = Modifier
            .fillMaxSize()
            .background(colors.canvas),
    ) {
        ConversationTopBar(
            title = timeline.mainSession?.title?.takeIf { it.isNotBlank() } ?: agentName,
            isSyncing = isLoading || state.isSyncing,
            device = device,
            showDrawerUnreadDot = state.activeDrawer.activeTopics.any { it.isUnread },
            isPinned = null,
            onBack = { store.closeChat() },
            onOpenDrawer = {
                LeverHaptics.light(view)
                showDrawer = true
            },
            onOpenWorkspace = {
                val reason = NodeAction.WORKSPACE.unavailableReason(device)
                if (reason != null || device == null) store.showBanner(reason ?: L("无法打开工作区", "Unable to open workspace"))
                else onOpenWorkspace(device, route.agentId, agent?.workspaceRoots.orEmpty(), agent?.primaryRootId, null)
            },
            onOpenTerminal = {
                val reason = NodeAction.TERMINAL.unavailableReason(device)
                if (reason != null || device == null) store.showBanner(reason ?: L("无法打开终端", "Unable to open terminal"))
                else onOpenTerminal(device, route.agentId, timeline.mainSession?.id)
            },
        )

        Box(modifier = Modifier.weight(1f).fillMaxWidth()) {
            if (timeline.entries.isEmpty() && !isLoading) {
                Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                    Column(horizontalAlignment = Alignment.CenterHorizontally, modifier = Modifier.padding(32.dp)) {
                        Text(agentName, style = MaterialTheme.typography.titleMedium, color = colors.inkPrimary)
                        Spacer(Modifier.height(6.dp))
                        Text(
                            text = agent?.description?.takeIf { it.isNotBlank() } ?: L("在下方输入消息即可发起对话或独立话题", "Type a message below to start a chat or new topic"),
                            style = MaterialTheme.typography.bodySmall,
                            color = colors.inkTertiary,
                        )
                    }
                }
            } else {
                LazyColumn(
                    state = listState,
                    modifier = Modifier
                        .fillMaxSize()
                        .nestedScroll(anchor.nestedScrollConnection)
                        .imeNestedScroll(),
                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 10.dp),
                    verticalArrangement = Arrangement.spacedBy(14.dp),
                ) {
                    val loadOlderChatId = if (hasMore) route.chatId else null
                    if (loadOlderChatId != null) {
                        item(key = "load-older") {
                            Box(modifier = Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                                TextButton(
                                    enabled = !isLoadingOlder,
                                    onClick = { store.loadOlderMain(route.deviceId, loadOlderChatId, route.isPrivate) },
                                ) {
                                    if (isLoadingOlder) {
                                        CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 1.8.dp, color = colors.inkSecondary)
                                        Spacer(Modifier.width(6.dp))
                                    }
                                    Text(L("加载更早历史", "Load older messages"), color = colors.inkSecondary, fontSize = 13.sp)
                                }
                            }
                        }
                    }

                    items(timeline.entries, key = { it.id }) { entry ->
                        when (entry) {
                            is TimelineEntry.MainRun -> {
                                val stepKey = "${route.deviceId}:${entry.run.id}"
                                RunTurnView(
                                    run = entry.run,
                                    requests = entry.requests,
                                    device = device,
                                    agentId = route.agentId,
                                    spaceId = state.spaceId,
                                    loadedSteps = state.runStepsByKey[stepKey],
                                    isLoadingSteps = stepKey in state.loadingRunStepsKeys,
                                    store = store,
                                    onOpenChanges = { changesRun = it },
                                    onOpenCreatedTopic = { ref ->
                                        val targetCid = ref.chatId.ifBlank { route.chatId.orEmpty() }
                                        if (targetCid.isNotEmpty()) {
                                            if (targetCid == route.chatId) {
                                                store.openTopic(
                                                    TopicRoute(
                                                        deviceId = route.deviceId,
                                                        agentId = route.agentId,
                                                        chatId = targetCid,
                                                        isPrivate = route.isPrivate,
                                                        topicId = ref.sessionId,
                                                    ),
                                                )
                                            } else {
                                                store.openChat(
                                                    ChatRoute(
                                                        deviceId = route.deviceId,
                                                        agentId = route.agentId,
                                                        chatId = targetCid,
                                                        isPrivate = route.isPrivate,
                                                        initialTopicId = ref.sessionId,
                                                    ),
                                                )
                                            }
                                        }
                                    },
                                    onFork = if (device?.online != false && agent?.archived != true) {
                                        { targetRun ->
                                            val cid = route.chatId.orEmpty()
                                            val sid = targetRun.sessionId.orEmpty()
                                            if (cid.isNotEmpty() && sid.isNotEmpty()) {
                                                scope.launch {
                                                    store.forkSession(
                                                        deviceId = route.deviceId,
                                                        chatId = cid,
                                                        isPrivate = route.isPrivate,
                                                        sessionId = sid,
                                                        upToRunId = targetRun.id,
                                                    ).onSuccess { forked ->
                                                        store.openTopic(
                                                            TopicRoute(
                                                                deviceId = route.deviceId,
                                                                agentId = route.agentId,
                                                                chatId = cid,
                                                                isPrivate = route.isPrivate,
                                                                topicId = forked.id,
                                                            ),
                                                        )
                                                    }.onFailure { err ->
                                                        store.showBanner(err.message ?: L("分叉话题失败", "Failed to fork topic"))
                                                    }
                                                }
                                            }
                                        }
                                    } else {
                                        null
                                    },
                                )
                            }
                            is TimelineEntry.TopicCard -> {
                                TopicTimelineCard(
                                    topic = entry.topic,
                                    onClick = {
                                        val cid = entry.topic.chatId.ifEmpty { route.chatId.orEmpty() }
                                        if (cid.isNotEmpty() && entry.topic.status != "sending") {
                                            LeverHaptics.light(view)
                                            store.openTopic(
                                                TopicRoute(
                                                    deviceId = route.deviceId,
                                                    agentId = route.agentId,
                                                    chatId = cid,
                                                    isPrivate = route.isPrivate,
                                                    topicId = entry.topic.id,
                                                ),
                                            )
                                        }
                                    },
                                )
                            }
                            is TimelineEntry.ComparisonCard -> {
                                Column(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(RoundedCornerShape(14.dp))
                                        .background(colors.surface)
                                        .border(0.5.dp, colors.hairline, RoundedCornerShape(14.dp))
                                        .padding(12.dp),
                                ) {
                                    Text(L("多模型对比 (${entry.comparison.sessionIds.size})", "Multi-Model Comparison (${entry.comparison.sessionIds.size})"), style = MaterialTheme.typography.labelMedium, color = colors.inkSecondary)
                                    Spacer(Modifier.height(4.dp))
                                    Text(entry.comparison.message.input, style = MaterialTheme.typography.bodyMedium, color = colors.inkPrimary, maxLines = 3)
                                }
                            }
                        }
                    }
                    item(key = "bottom-spacer") { Spacer(Modifier.height(8.dp)) }
                }
            }

            ScrollToBottomPill(
                visible = anchor.showJumpButton,
                isStreaming = timeline.mainActiveRun != null,
                onClick = { scope.launch { anchor.scrollToBottom(animated = true) } },
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .padding(end = 14.dp, bottom = 12.dp),
            )
        }

        if (timeline.mainQueuedRuns.isNotEmpty() && route.chatId != null) {
            QueuedRunsBanner(
                queuedRuns = timeline.mainQueuedRuns,
                queuePaused = timeline.mainSession?.queuePaused == true,
                onSteer = { runId ->
                    store.sendQueueAction("steer", route.deviceId, route.chatId, route.isPrivate, runId)
                },
                onCancel = { runId ->
                    store.sendQueueAction("cancel", route.deviceId, route.chatId, route.isPrivate, runId)
                },
                onResumeQueue = timeline.mainSession?.id?.let { sid ->
                    { store.resumeSessionQueue(route.deviceId, route.chatId, route.isPrivate, sid) }
                },
            )
        }

        ComposerBar(
            deviceId = route.deviceId,
            agentId = route.agentId,
            chatId = route.chatId,
            draftKey = draftKey,
            isChatComposer = true,
            initialDraft = state.composerDrafts[draftKey],
            providers = state.providersByDevice[route.deviceId].orEmpty(),
            skills = state.skillsByDevice[route.deviceId].orEmpty(),
            defaultProviderId = timeline.mainProvider ?: agent?.provider,
            defaultModelId = timeline.mainModel ?: agent?.model,
            defaultEffort = timeline.mainEffort ?: agent?.effort,
            defaultSpeed = timeline.mainSpeed.ifEmpty { agent?.resolvedSpeed.orEmpty() },
            defaultPermission = timeline.mainPermission ?: agent?.permission,
            activeRun = timeline.mainActiveRun,
            store = store,
            onSend = { text, newTopic, attachments, selection ->
                scope.launch { anchor.scrollToBottom(animated = true) }
                store.sendMessage(
                    deviceId = route.deviceId,
                    agentId = route.agentId,
                    chatId = route.chatId,
                    isPrivate = route.isPrivate,
                    mode = if (newTopic) SendTargetMode.NewTopic else SendTargetMode.Main,
                    text = text,
                    attachments = attachments,
                    selection = selection,
                )
            },
            onStopActiveRun = timeline.mainActiveRun?.let { active ->
                {
                    route.chatId?.let { cid ->
                        store.sendRunAction("stop", route.deviceId, cid, route.isPrivate, active.id)
                    }
                }
            },
        )
    }

    if (showDrawer) {
        AgentDrawerSheet(
            device = device,
            agentId = route.agentId,
            agentName = agentName,
            currentChatId = route.chatId,
            currentTopicId = null,
            drawer = state.activeDrawer,
            store = store,
            onDismiss = { showDrawer = false },
            onSelectChat = { newChatId ->
                store.openChat(ChatRoute(route.deviceId, route.agentId, newChatId, route.isPrivate))
            },
            onSelectTopic = { topicItem ->
                store.openChat(
                    ChatRoute(
                        deviceId = route.deviceId,
                        agentId = route.agentId,
                        chatId = topicItem.chatId.ifEmpty { route.chatId },
                        isPrivate = topicItem.isPrivate,
                        initialTopicId = topicItem.id,
                    ),
                )
            },
            onOpenAgentProfile = {
                if (device != null && agent != null) onOpenAgentProfile(device, agent)
            },
        )
    }

    changesRun?.let { run ->
        RunChangesSheet(
            device = device,
            agentId = route.agentId,
            agentRoots = agent?.workspaceRoots.orEmpty(),
            run = run,
            onDismiss = { changesRun = null },
            onOpenWorkspace = {
                changesRun = null
                if (device != null) {
                    onOpenWorkspace(device, route.agentId, agent?.workspaceRoots.orEmpty(), agent?.primaryRootId, null)
                }
            },
        )
    }
    }
}

@Composable
fun ConversationTopBar(
    title: String,
    isSyncing: Boolean,
    device: DeviceInfo?,
    showDrawerUnreadDot: Boolean,
    isPinned: Boolean?,
    onTogglePin: (() -> Unit)? = null,
    onPinEvidence: (() -> Unit)? = null,
    onBack: () -> Unit,
    onOpenDrawer: () -> Unit,
    onOpenWorkspace: () -> Unit,
    onOpenTerminal: () -> Unit,
) {
    val colors = LeverTheme.colors
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .statusBarsPadding()
            .padding(horizontal = 12.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Box(
            contentAlignment = Alignment.Center,
            modifier = Modifier
                .size(38.dp)
                .clip(CircleShape)
                .background(colors.surface)
                .border(0.5.dp, colors.hairline, CircleShape)
                .iosPressClickable { onBack() },
        ) {
            Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = L("返回", "Back"), tint = colors.inkPrimary, modifier = Modifier.size(19.dp))
        }

        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            modifier = Modifier
                .weight(1f)
                .clip(RoundedCornerShape(18.dp))
                .iosPressClickable { onOpenDrawer() }
                .padding(horizontal = 4.dp, vertical = 6.dp),
        ) {
            Text(
                text = title,
                style = MaterialTheme.typography.titleMedium,
                color = colors.inkPrimary,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f, fill = false),
            )
            if (isSyncing) {
                CircularProgressIndicator(modifier = Modifier.size(13.dp), strokeWidth = 1.6.dp, color = colors.inkTertiary)
            }
        }

        // Grouped Workspace + Terminal Capsule matching iOS WorkspaceActions
        Row(
            modifier = Modifier
                .clip(RoundedCornerShape(20.dp))
                .background(colors.surface)
                .border(0.5.dp, colors.hairline, RoundedCornerShape(20.dp))
                .padding(horizontal = 3.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(
                contentAlignment = Alignment.Center,
                modifier = Modifier
                    .size(36.dp)
                    .iosPressClickable { onOpenWorkspace() },
            ) {
                Icon(
                    Icons.Outlined.Folder,
                    contentDescription = L("工作区", "Workspace"),
                    tint = if (NodeAction.WORKSPACE.unavailableReason(device) == null) colors.inkPrimary else colors.inkTertiary,
                    modifier = Modifier.size(18.dp),
                )
            }
            Box(
                contentAlignment = Alignment.Center,
                modifier = Modifier
                    .size(36.dp)
                    .iosPressClickable { onOpenTerminal() },
            ) {
                Icon(
                    Icons.Outlined.Terminal,
                    contentDescription = L("远程终端", "Terminal"),
                    tint = if (NodeAction.TERMINAL.unavailableReason(device) == null) colors.inkPrimary else colors.inkTertiary,
                    modifier = Modifier.size(18.dp),
                )
            }
        }

        if (onPinEvidence != null) {
            Box(
                contentAlignment = Alignment.Center,
                modifier = Modifier
                    .size(38.dp)
                    .clip(CircleShape)
                    .background(colors.surface)
                    .border(0.5.dp, colors.hairline, CircleShape)
                    .iosPressClickable { onPinEvidence() },
            ) {
                Icon(
                    Icons.Outlined.BookmarkBorder,
                    contentDescription = L("钉选状态或链接", "Pin status or link"),
                    tint = colors.inkSecondary,
                    modifier = Modifier.size(17.dp),
                )
            }
        }

        if (isPinned != null && onTogglePin != null) {
            Box(
                contentAlignment = Alignment.Center,
                modifier = Modifier
                    .size(38.dp)
                    .clip(CircleShape)
                    .background(colors.surface)
                    .border(0.5.dp, colors.hairline, CircleShape)
                    .iosPressClickable { onTogglePin() },
            ) {
                Icon(
                    Icons.Outlined.PushPin,
                    contentDescription = L("置顶话题", "Pin topic"),
                    tint = if (isPinned) colors.inkPrimary else colors.inkTertiary,
                    modifier = Modifier.size(17.dp),
                )
            }
        } else {
            Box(
                contentAlignment = Alignment.Center,
                modifier = Modifier
                    .size(38.dp)
                    .clip(CircleShape)
                    .background(colors.surface)
                    .border(0.5.dp, colors.hairline, CircleShape)
                    .iosPressClickable { onOpenDrawer() },
            ) {
                Icon(Icons.AutoMirrored.Outlined.ViewSidebar, contentDescription = L("话题侧栏", "Topics drawer"), tint = colors.inkPrimary, modifier = Modifier.size(18.dp))
                if (showDrawerUnreadDot) {
                    Box(
                        modifier = Modifier
                            .align(Alignment.TopEnd)
                            .padding(top = 6.dp, end = 6.dp)
                            .size(7.dp)
                            .clip(CircleShape)
                            .background(colors.unreadRed),
                    )
                }
            }
        }
    }
}
