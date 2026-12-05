package app.lever.mobile.ui.chat

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.lever.mobile.model.*
import app.lever.mobile.store.LeverStore
import app.lever.mobile.store.LeverUiState
import app.lever.mobile.theme.LeverTheme
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun TopicDetailScreen(
    route: TopicRoute,
    store: LeverStore,
    state: LeverUiState,
    onOpenWorkspace: (device: DeviceInfo, agentId: String, roots: List<WorkspaceRoot>) -> Unit,
    onOpenTerminal: (device: DeviceInfo, agentId: String, sessionId: String?) -> Unit,
) {
    val colors = LeverTheme.colors
    val scope = rememberCoroutineScope()
    val device = store.deviceById(route.deviceId)
    val agent = store.agentRecord(route.deviceId, route.agentId)
    val topic = state.activeTimeline.topics.firstOrNull { it.id == route.topicId }
    val cKey = LeverStore.chatKey(route.deviceId, route.chatId, route.isPrivate)
    val tKey = "$cKey|${route.topicId}"
    val isLoading = tKey in state.loadingChatKeys
    val hasMore = state.hasMoreTopicByKey[tKey] == true
    val isLoadingOlder = tKey in state.loadingOlderKeys

    val listState = rememberLazyListState()
    val anchor = remember(listState) { TimelineScrollAnchorState(listState) }
    var changesRun by remember { mutableStateOf<ArchiveRecord?>(null) }
    var inspectingEvidence by remember { mutableStateOf<SessionEvidence?>(null) }
    var showPinEvidence by remember { mutableStateOf(false) }
    var externalPrompt by remember { mutableStateOf<Pair<Long, String>?>(null) }
    val evidences = topic?.evidences.orEmpty()
    val canEditEvidences = agent?.archived != true

    BackHandler { store.closeTopic() }

    LaunchedEffect(listState.firstVisibleItemIndex, listState.firstVisibleItemScrollOffset, listState.isScrollInProgress) {
        anchor.updateFromScrollPosition()
    }

    val runs = topic?.runs.orEmpty()
    val lastSig = remember(runs) {
        val last = runs.lastOrNull()
        "${runs.size}:${last?.id}:${last?.items.orEmpty().sumOf { it.text?.length ?: 0 }}"
    }
    LaunchedEffect(lastSig) {
        if (anchor.isPinnedToBottom && runs.isNotEmpty()) {
            delay(65L)
            if (anchor.isPinnedToBottom) anchor.scrollToBottom(animated = false)
        }
    }

    val draftKey = "${route.deviceId}|topic|${route.topicId}"

    Column(
        modifier = Modifier
            .fillMaxSize()
            .background(colors.canvas),
    ) {
        ConversationTopBar(
            title = topic?.title ?: "话题详情",
            isSyncing = isLoading,
            device = device,
            showDrawerUnreadDot = false,
            isPinned = topic?.isPinned ?: false,
            onTogglePin = {
                if (topic != null) {
                    store.togglePinTopic(route.deviceId, topic.id, topic.isPinned, topic.pinnedAt)
                }
            },
            onPinEvidence = if (canEditEvidences && evidences.isEmpty()) {
                { showPinEvidence = true }
            } else {
                null
            },
            onBack = { store.closeTopic() },
            onOpenDrawer = { store.closeTopic() },
            onOpenWorkspace = {
                val reason = NodeAction.WORKSPACE.unavailableReason(device)
                if (reason != null || device == null) store.showBanner(reason ?: "无法打开工作区")
                else onOpenWorkspace(device, route.agentId, agent?.workspaceRoots.orEmpty())
            },
            onOpenTerminal = {
                val reason = NodeAction.TERMINAL.unavailableReason(device)
                if (reason != null || device == null) store.showBanner(reason ?: "无法打开终端")
                else onOpenTerminal(device, route.agentId, route.topicId)
            },
        )

        if (evidences.isNotEmpty()) {
            SessionEvidenceBar(
                evidences = evidences,
                canEdit = canEditEvidences,
                onSelect = { inspectingEvidence = it },
                onAdd = { showPinEvidence = true },
            )
        }

        Box(modifier = Modifier.weight(1f).fillMaxWidth()) {
            LazyColumn(
                state = listState,
                modifier = Modifier
                    .fillMaxSize()
                    .nestedScroll(anchor.nestedScrollConnection)
                    .imeNestedScroll(),
                contentPadding = PaddingValues(horizontal = 14.dp, vertical = 10.dp),
                verticalArrangement = Arrangement.spacedBy(14.dp),
            ) {
                if (hasMore) {
                    item(key = "load-older-topic") {
                        Box(modifier = Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                            TextButton(
                                enabled = !isLoadingOlder,
                                onClick = { store.loadOlderTopic(route.deviceId, route.chatId, route.isPrivate, route.topicId) },
                            ) {
                                if (isLoadingOlder) {
                                    CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 1.8.dp, color = colors.inkSecondary)
                                    Spacer(Modifier.width(6.dp))
                                }
                                Text("加载更早回复", color = colors.inkSecondary, fontSize = 13.sp)
                            }
                        }
                    }
                }

                items(runs, key = { it.id }) { run ->
                    val stepKey = "${route.deviceId}:${run.id}"
                    RunTurnView(
                        run = run,
                        requests = topic?.requestsByRun?.get(run.id).orEmpty(),
                        device = device,
                        agentId = route.agentId,
                        spaceId = state.spaceId,
                        loadedSteps = state.runStepsByKey[stepKey],
                        isLoadingSteps = stepKey in state.loadingRunStepsKeys,
                        store = store,
                        onOpenChanges = { changesRun = it },
                    )
                }
                item(key = "topic-bottom") { Spacer(Modifier.height(8.dp)) }
            }

            ScrollToBottomPill(
                visible = anchor.showJumpButton,
                isStreaming = topic?.activeRun != null,
                onClick = { scope.launch { anchor.scrollToBottom(animated = true) } },
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .padding(end = 14.dp, bottom = 12.dp),
            )
        }

        val queued = topic?.queuedRuns.orEmpty()
        if (queued.isNotEmpty()) {
            QueuedRunsBanner(
                queuedRuns = queued,
                queuePaused = topic?.queuePaused == true,
                onSteer = { runId ->
                    store.sendQueueAction("steer", route.deviceId, route.chatId, route.isPrivate, runId)
                },
                onCancel = { runId ->
                    store.sendQueueAction("cancel", route.deviceId, route.chatId, route.isPrivate, runId)
                },
                onResumeQueue = { store.resumeSessionQueue(route.deviceId, route.chatId, route.isPrivate, route.topicId) },
            )
        }

        ComposerBar(
            deviceId = route.deviceId,
            agentId = route.agentId,
            chatId = route.chatId,
            draftKey = draftKey,
            isChatComposer = false,
            initialDraft = state.composerDrafts[draftKey],
            externalPrompt = externalPrompt,
            providers = state.providersByDevice[route.deviceId].orEmpty(),
            skills = state.skillsByDevice[route.deviceId].orEmpty(),
            defaultProviderId = topic?.provider ?: agent?.provider,
            defaultModelId = topic?.model ?: agent?.model,
            defaultEffort = topic?.effort ?: agent?.effort,
            defaultSpeed = topic?.speed ?: agent?.resolvedSpeed,
            defaultPermission = topic?.permission ?: agent?.permission,
            activeRun = topic?.activeRun,
            store = store,
            onSend = { text, _, attachments, selection ->
                anchor.pinToBottom()
                store.sendMessage(
                    deviceId = route.deviceId,
                    agentId = route.agentId,
                    chatId = route.chatId,
                    isPrivate = route.isPrivate,
                    mode = SendTargetMode.TopicReply(route.topicId),
                    text = text,
                    attachments = attachments,
                    selection = selection,
                )
            },
            onStopActiveRun = topic?.activeRun?.let { active ->
                { store.sendRunAction("stop", route.deviceId, route.chatId, route.isPrivate, active.id) }
            },
        )
    }

    inspectingEvidence?.let { item ->
        SessionEvidenceDetailDialog(
            item = item,
            canEdit = canEditEvidences,
            onDismiss = { inspectingEvidence = null },
            onFillPrompt = { prompt ->
                externalPrompt = System.currentTimeMillis() to prompt
            },
            onRemove = {
                store.removeSessionEvidence(
                    deviceId = route.deviceId,
                    chatId = route.chatId,
                    isPrivate = route.isPrivate,
                    sessionId = route.topicId,
                    evidenceKey = item.key,
                )
            },
        )
    }

    if (showPinEvidence) {
        PinSessionEvidenceDialog(
            onDismiss = { showPinEvidence = false },
            onSave = { input ->
                store.upsertSessionEvidence(
                    deviceId = route.deviceId,
                    chatId = route.chatId,
                    isPrivate = route.isPrivate,
                    sessionId = route.topicId,
                    input = input,
                )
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
                if (device != null) onOpenWorkspace(device, route.agentId, agent?.workspaceRoots.orEmpty())
            },
        )
    }
}
