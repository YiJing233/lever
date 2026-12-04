package app.lever.mobile.ui.workspace

import android.content.Intent
import android.net.Uri
import androidx.browser.customtabs.CustomTabsIntent
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.OpenInNew
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.lever.mobile.core.LeverBridge
import app.lever.mobile.core.media.LeverMedia
import app.lever.mobile.model.*
import app.lever.mobile.store.LeverStore
import app.lever.mobile.theme.LeverHaptics
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.MonoCodeFamily
import app.lever.mobile.theme.iosPressClickable
import app.lever.mobile.ui.chat.DiffFileRowCard
import app.lever.mobile.ui.chat.MarkdownContentView
import app.lever.mobile.ui.chat.UnifiedDiffLinesView
import coil3.compose.AsyncImage
import kotlinx.coroutines.launch
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

private enum class WorkspaceTab(val label: String) {
    FILES("文件"),
    CHANGES("变更"),
    COMMITS("提交"),
    SEARCH("搜索"),
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun WorkspaceSheet(
    device: DeviceInfo,
    agentId: String,
    initialRoots: List<WorkspaceRoot>,
    store: LeverStore,
    onDismiss: () -> Unit,
) {
    val colors = LeverTheme.colors
    val context = LocalContext.current
    val view = LocalView.current
    val scope = rememberCoroutineScope()

    var roots by remember { mutableStateOf(initialRoots) }
    var selectedRoot by remember { mutableStateOf(initialRoots.firstOrNull()) }
    var activeTab by remember { mutableStateOf(WorkspaceTab.FILES) }

    // File Browser state
    var currentDir by remember { mutableStateOf("") }
    var entries by remember { mutableStateOf<List<WorkspaceFileEntry>>(emptyList()) }
    var loadingEntries by remember { mutableStateOf(false) }
    var openedFile by remember { mutableStateOf<Pair<WorkspaceRoot, WorkspaceFileEntry>?>(null) }

    // Git Changes & Commits state
    var gitDiff by remember { mutableStateOf<WorkspaceDiffResult?>(null) }
    var commits by remember { mutableStateOf<List<WorkspaceGitCommit>>(emptyList()) }
    var loadingCommits by remember { mutableStateOf(false) }
    var selectedCommit by remember { mutableStateOf<WorkspaceGitCommit?>(null) }
    var commitDiffFiles by remember { mutableStateOf<List<WorkspaceDiffFile>>(emptyList()) }
    var selectedDiffFile by remember { mutableStateOf<WorkspaceDiffFile?>(null) }
    var selectedDiffPatch by remember { mutableStateOf<String?>(null) }
    var openingWebWorkspace by remember { mutableStateOf(false) }

    // Search state
    var searchQuery by remember { mutableStateOf("") }
    var searchMatches by remember { mutableStateOf<List<WorkspaceFileMatch>>(emptyList()) }
    var searching by remember { mutableStateOf(false) }

    LaunchedEffect(device.id, agentId) {
        if (roots.isEmpty()) {
            runCatching {
                val idx = LeverBridge.request<PeerIndex>("GET", "/api/nodes/${LeverStore.enc(device.id)}/overview")
                idx.agents.orEmpty().firstOrNull { it.id == agentId }?.profile?.roots.orEmpty()
            }.getOrNull()?.let { fetched ->
                roots = fetched
                selectedRoot = fetched.firstOrNull()
            }
        }
    }

    LaunchedEffect(selectedRoot?.id, currentDir, activeTab) {
        val root = selectedRoot ?: return@LaunchedEffect
        if (activeTab == WorkspaceTab.FILES) {
            loadingEntries = true
            runCatching {
                val q = buildList {
                    add("root" to root.id)
                    if (currentDir.isNotEmpty()) add("path" to currentDir)
                }
                LeverBridge.request<List<WorkspaceFileEntry>>("GET", WorkspaceAPI.agentPath(device.id, agentId, "files", q))
            }.onSuccess { list ->
                entries = list.sortedWith(compareByDescending<WorkspaceFileEntry> { it.directory }.thenBy { it.name.lowercase() })
            }
            loadingEntries = false
        } else if (activeTab == WorkspaceTab.CHANGES) {
            runCatching {
                val path = WorkspaceAPI.agentPath(device.id, agentId, "diff", listOf("root" to root.id, "mode" to "working"))
                LeverBridge.request<WorkspaceDiffResult>("GET", path)
            }.onSuccess { gitDiff = it }
        } else if (activeTab == WorkspaceTab.COMMITS) {
            loadingCommits = true
            selectedCommit = null
            commitDiffFiles = emptyList()
            runCatching {
                val path = WorkspaceAPI.agentPath(device.id, agentId, "commits", listOf("root" to root.id))
                LeverBridge.request<List<WorkspaceGitCommit>>("GET", path)
            }.onSuccess { commits = it }
            loadingCommits = false
        }
    }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = colors.canvas,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .fillMaxHeight(0.92f)
                .padding(horizontal = 16.dp),
        ) {
            val filePair = openedFile
            if (filePair != null) {
                WorkspaceFileReaderPane(
                    device = device,
                    agentId = agentId,
                    root = filePair.first,
                    entry = filePair.second,
                    store = store,
                    onBack = { openedFile = null },
                )
            } else if (selectedDiffFile != null && selectedRoot != null) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    IconButton(onClick = { selectedDiffFile = null; selectedDiffPatch = null }) {
                        Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回", tint = colors.inkPrimary)
                    }
                    Text(selectedDiffFile!!.path, style = MaterialTheme.typography.titleSmall, color = colors.inkPrimary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
                Spacer(Modifier.height(6.dp))
                val patch = selectedDiffPatch
                if (patch == null) {
                    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                        CircularProgressIndicator(modifier = Modifier.size(22.dp), strokeWidth = 2.dp, color = colors.inkSecondary)
                    }
                } else {
                    UnifiedDiffLinesView(patch = patch, modifier = Modifier.weight(1f))
                }
            } else {
                // Header + Root Switcher
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Text("远程工作区", style = MaterialTheme.typography.titleMedium, color = colors.inkPrimary)
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(2.dp)) {
                        TextButton(
                            enabled = !openingWebWorkspace,
                            onClick = {
                                openingWebWorkspace = true
                                scope.launch {
                                    runCatching {
                                        val body = LeverJson.encodeToString(
                                            buildJsonObject {
                                                put("node", device.id)
                                                put("agent", agentId)
                                                put("chat", "")
                                            },
                                        )
                                        LeverBridge.request<String>("POST", "/native/workspace", body)
                                    }.onSuccess { url ->
                                        val uri = Uri.parse(url)
                                        runCatching {
                                            CustomTabsIntent.Builder().build().launchUrl(context, uri)
                                        }.onFailure {
                                            runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, uri)) }
                                        }
                                    }.onFailure {
                                        store.showBanner("打开完整工作台失败：${it.message ?: "请稍后重试"}")
                                    }
                                    openingWebWorkspace = false
                                }
                            },
                        ) {
                            Icon(Icons.AutoMirrored.Outlined.OpenInNew, contentDescription = null, tint = colors.inkSecondary, modifier = Modifier.size(15.dp))
                            Spacer(Modifier.width(4.dp))
                            Text("Web 工作台", color = colors.inkSecondary, fontSize = 12.5.sp)
                        }
                        TextButton(onClick = onDismiss) { Text("完成", color = colors.inkPrimary) }
                    }
                }

                if (roots.size > 1) {
                    Row(
                        modifier = Modifier.horizontalScroll(rememberScrollState()).padding(vertical = 4.dp),
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        roots.forEach { r ->
                            val picked = r.id == selectedRoot?.id
                            Text(
                                text = r.displayName,
                                fontSize = 12.sp,
                                color = if (picked) colors.userBubbleInk else colors.inkSecondary,
                                modifier = Modifier
                                    .clip(RoundedCornerShape(10.dp))
                                    .background(if (picked) colors.userBubbleBg else colors.surfaceInset)
                                    .iosPressClickable {
                                        selectedRoot = r
                                        currentDir = ""
                                    }
                                    .padding(horizontal = 10.dp, vertical = 5.dp),
                            )
                        }
                    }
                }

                // Segmented Tabs
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(vertical = 6.dp)
                        .clip(RoundedCornerShape(12.dp))
                        .background(colors.surfaceInset)
                        .padding(3.dp),
                ) {
                    WorkspaceTab.entries.forEach { tab ->
                        val picked = activeTab == tab
                        Box(
                            contentAlignment = Alignment.Center,
                            modifier = Modifier
                                .weight(1f)
                                .clip(RoundedCornerShape(9.dp))
                                .background(if (picked) colors.segmentedThumb else androidx.compose.ui.graphics.Color.Transparent)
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

                when (activeTab) {
                    WorkspaceTab.FILES -> {
                        if (currentDir.isNotEmpty()) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .iosPressClickable {
                                        currentDir = currentDir.substringBeforeLast('/', "")
                                    }
                                    .padding(vertical = 6.dp),
                            ) {
                                Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = null, tint = colors.inkSecondary, modifier = Modifier.size(16.dp))
                                Text(currentDir, fontFamily = MonoCodeFamily, fontSize = 12.sp, color = colors.inkSecondary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                        }
                        if (loadingEntries) {
                            Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                                CircularProgressIndicator(modifier = Modifier.size(22.dp), strokeWidth = 2.dp, color = colors.inkSecondary)
                            }
                        } else {
                            LazyColumn(
                                verticalArrangement = Arrangement.spacedBy(6.dp),
                                contentPadding = PaddingValues(bottom = 28.dp),
                                modifier = Modifier.weight(1f),
                            ) {
                                items(entries, key = { it.path }) { entry ->
                                    Row(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .clip(RoundedCornerShape(11.dp))
                                            .background(colors.surface)
                                            .border(0.5.dp, colors.hairline, RoundedCornerShape(11.dp))
                                            .iosPressClickable {
                                                LeverHaptics.light(view)
                                                if (entry.directory) currentDir = entry.path
                                                else selectedRoot?.let { openedFile = it to entry }
                                            }
                                            .padding(horizontal = 12.dp, vertical = 10.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                                    ) {
                                        Icon(
                                            imageVector = if (entry.directory) Icons.Outlined.Folder else Icons.Outlined.Description,
                                            contentDescription = null,
                                            tint = if (entry.isIgnored) colors.inkTertiary else colors.inkSecondary,
                                            modifier = Modifier.size(18.dp),
                                        )
                                        Text(
                                            text = entry.name,
                                            style = MaterialTheme.typography.bodyMedium,
                                            color = if (entry.isIgnored) colors.inkTertiary else colors.inkPrimary,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.weight(1f),
                                        )
                                        if (!entry.directory) {
                                            Text(formatByteSize(entry.size), fontSize = 11.sp, color = colors.inkTertiary)
                                        } else {
                                            Icon(Icons.Outlined.ChevronRight, contentDescription = null, tint = colors.inkTertiary, modifier = Modifier.size(16.dp))
                                        }
                                    }
                                }
                            }
                        }
                    }

                    WorkspaceTab.CHANGES -> {
                        val tracked = gitDiff?.files.orEmpty()
                        val known = tracked.mapTo(HashSet()) { it.path }
                        val untracked = gitDiff?.untracked.orEmpty()
                            .filter { it !in known }
                            .map { WorkspaceDiffFile(path = it, status = "A") }
                        val files = tracked + untracked
                        if (files.isEmpty()) {
                            Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                                Text("工作区干净，暂无未提交改动", color = colors.inkTertiary)
                            }
                        } else {
                            LazyColumn(
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                                contentPadding = PaddingValues(bottom = 28.dp),
                                modifier = Modifier.weight(1f),
                            ) {
                                items(files, key = { it.path }) { file ->
                                    DiffFileRowCard(file = file) {
                                        val root = selectedRoot ?: return@DiffFileRowCard
                                        selectedDiffFile = file
                                        selectedDiffPatch = null
                                        scope.launch {
                                            runCatching {
                                                val p = WorkspaceAPI.agentPath(
                                                    device.id,
                                                    agentId,
                                                    "diff",
                                                    listOf("root" to root.id, "mode" to "working", "path" to file.path),
                                                )
                                                LeverBridge.request<WorkspaceDiffResult>("GET", p)
                                            }.onSuccess { selectedDiffPatch = it.patch }
                                                .onFailure { selectedDiffPatch = "" }
                                        }
                                    }
                                }
                            }
                        }
                    }

                    WorkspaceTab.COMMITS -> {
                        val activeCommit = selectedCommit
                        if (activeCommit != null) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .iosPressClickable {
                                        selectedCommit = null
                                        commitDiffFiles = emptyList()
                                    }
                                    .padding(vertical = 6.dp),
                            ) {
                                Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = null, tint = colors.inkSecondary, modifier = Modifier.size(16.dp))
                                Text(
                                    "${activeCommit.shortHash}  ${activeCommit.subject}",
                                    style = MaterialTheme.typography.labelLarge,
                                    color = colors.inkPrimary,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            if (commitDiffFiles.isEmpty()) {
                                Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                                    Text("该提交暂无文本文件改动", color = colors.inkTertiary)
                                }
                            } else {
                                LazyColumn(
                                    verticalArrangement = Arrangement.spacedBy(8.dp),
                                    contentPadding = PaddingValues(bottom = 28.dp),
                                    modifier = Modifier.weight(1f),
                                ) {
                                    items(commitDiffFiles, key = { it.path }) { file ->
                                        DiffFileRowCard(file = file) {
                                            val root = selectedRoot ?: return@DiffFileRowCard
                                            selectedDiffFile = file
                                            selectedDiffPatch = null
                                            scope.launch {
                                                runCatching {
                                                    val p = WorkspaceAPI.agentPath(
                                                        device.id,
                                                        agentId,
                                                        "diff",
                                                        listOf(
                                                            "root" to root.id,
                                                            "mode" to "committed",
                                                            "head" to activeCommit.hash,
                                                            "path" to file.path,
                                                        ),
                                                    )
                                                    LeverBridge.request<WorkspaceDiffResult>("GET", p)
                                                }.onSuccess { selectedDiffPatch = it.patch }
                                                    .onFailure { selectedDiffPatch = "" }
                                            }
                                        }
                                    }
                                }
                            }
                        } else if (loadingCommits) {
                            Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                                CircularProgressIndicator(modifier = Modifier.size(22.dp), strokeWidth = 2.dp, color = colors.inkSecondary)
                            }
                        } else if (commits.isEmpty()) {
                            Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                                Text("暂无提交记录", color = colors.inkTertiary)
                            }
                        } else {
                            LazyColumn(
                                verticalArrangement = Arrangement.spacedBy(6.dp),
                                contentPadding = PaddingValues(bottom = 28.dp),
                                modifier = Modifier.weight(1f),
                            ) {
                                items(commits.take(30), key = { it.hash }) { commit ->
                                    Row(
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .clip(RoundedCornerShape(11.dp))
                                            .background(colors.surface)
                                            .border(0.5.dp, colors.hairline, RoundedCornerShape(11.dp))
                                            .iosPressClickable {
                                                val root = selectedRoot ?: return@iosPressClickable
                                                LeverHaptics.light(view)
                                                selectedCommit = commit
                                                commitDiffFiles = emptyList()
                                                scope.launch {
                                                    runCatching {
                                                        val p = WorkspaceAPI.agentPath(
                                                            device.id,
                                                            agentId,
                                                            "diff",
                                                            listOf("root" to root.id, "mode" to "committed", "head" to commit.hash),
                                                        )
                                                        LeverBridge.request<WorkspaceDiffResult>("GET", p)
                                                    }.onSuccess { commitDiffFiles = it.files.orEmpty() }
                                                }
                                            }
                                            .padding(horizontal = 12.dp, vertical = 10.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                                    ) {
                                        Text(
                                            text = commit.shortHash,
                                            fontFamily = MonoCodeFamily,
                                            fontSize = 11.5.sp,
                                            color = colors.inkSecondary,
                                            modifier = Modifier
                                                .clip(RoundedCornerShape(6.dp))
                                                .background(colors.surfaceInset)
                                                .padding(horizontal = 6.dp, vertical = 2.dp),
                                        )
                                        Text(
                                            text = commit.subject.ifBlank { "(无提交说明)" },
                                            style = MaterialTheme.typography.bodyMedium,
                                            color = colors.inkPrimary,
                                            maxLines = 2,
                                            overflow = TextOverflow.Ellipsis,
                                            modifier = Modifier.weight(1f),
                                        )
                                        Icon(Icons.Outlined.ChevronRight, contentDescription = null, tint = colors.inkTertiary, modifier = Modifier.size(16.dp))
                                    }
                                }
                            }
                        }
                    }

                    WorkspaceTab.SEARCH -> {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            modifier = Modifier.fillMaxWidth().padding(vertical = 4.dp),
                        ) {
                            OutlinedTextField(
                                value = searchQuery,
                                onValueChange = { searchQuery = it },
                                placeholder = { Text("在工作区搜索代码…", color = colors.inkTertiary) },
                                singleLine = true,
                                shape = RoundedCornerShape(12.dp),
                                modifier = Modifier.weight(1f),
                            )
                            TextButton(
                                enabled = searchQuery.isNotBlank() && !searching,
                                onClick = {
                                    val root = selectedRoot ?: return@TextButton
                                    searching = true
                                    scope.launch {
                                        runCatching {
                                            val p = WorkspaceAPI.agentPath(
                                                device.id,
                                                agentId,
                                                "search",
                                                listOf("root" to root.id, "q" to searchQuery.trim()),
                                            )
                                            LeverBridge.request<WorkspaceFileSearch>("GET", p)
                                        }.onSuccess { searchMatches = it.matches.orEmpty() }
                                        searching = false
                                    }
                                },
                            ) {
                                Text("搜索", color = colors.inkPrimary)
                            }
                        }

                        LazyColumn(
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                            contentPadding = PaddingValues(bottom = 28.dp),
                            modifier = Modifier.weight(1f),
                        ) {
                            items(searchMatches) { m ->
                                Column(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clip(RoundedCornerShape(10.dp))
                                        .background(colors.surface)
                                        .border(0.5.dp, colors.hairline, RoundedCornerShape(10.dp))
                                        .iosPressClickable {
                                            selectedRoot?.let { r ->
                                                openedFile = r to WorkspaceFileEntry(
                                                    name = m.path.substringAfterLast('/'),
                                                    path = m.path,
                                                )
                                            }
                                        }
                                        .padding(10.dp),
                                ) {
                                    Text("${m.path}:${m.line}", fontFamily = MonoCodeFamily, fontSize = 11.5.sp, color = colors.inkSecondary)
                                    Text(m.text.trim(), fontFamily = MonoCodeFamily, fontSize = 12.sp, color = colors.inkPrimary, maxLines = 2)
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun WorkspaceFileReaderPane(
    device: DeviceInfo,
    agentId: String,
    root: WorkspaceRoot,
    entry: WorkspaceFileEntry,
    store: LeverStore,
    onBack: () -> Unit,
) {
    val colors = LeverTheme.colors
    val scope = rememberCoroutineScope()
    val kind = remember(entry.path) { WorkspaceFileKind.classify(entry.path) }
    var fileContent by remember { mutableStateOf<WorkspaceFileContent?>(null) }
    var editing by remember { mutableStateOf(false) }
    var editBuffer by remember { mutableStateOf("") }
    var saving by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }

    LaunchedEffect(entry.path) {
        if (kind == WorkspaceFileKind.IMAGE) return@LaunchedEffect
        runCatching {
            val p = WorkspaceAPI.agentPath(device.id, agentId, "file", listOf("root" to root.id, "path" to entry.path))
            LeverBridge.request<WorkspaceFileContent>("GET", p)
        }.onSuccess { fc ->
            fileContent = fc
            editBuffer = fc.content
        }.onFailure { error = it.message }
    }

    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.weight(1f)) {
            IconButton(onClick = onBack, modifier = Modifier.size(34.dp)) {
                Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回", tint = colors.inkPrimary)
            }
            Text(entry.name, style = MaterialTheme.typography.titleSmall, color = colors.inkPrimary, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        if (kind == WorkspaceFileKind.TEXT || kind == WorkspaceFileKind.MARKDOWN) {
            if (editing) {
                TextButton(
                    enabled = !saving,
                    onClick = {
                        val fc = fileContent ?: return@TextButton
                        saving = true
                        scope.launch {
                            runCatching {
                                val p = WorkspaceAPI.agentPath(device.id, agentId, "file", listOf("root" to root.id, "path" to entry.path))
                                LeverBridge.requestVoidTyped("PUT", p, WorkspaceFileWriteRequest(editBuffer, fc.version, root.path))
                            }.onSuccess {
                                fileContent = fc.copy(content = editBuffer)
                                editing = false
                                store.showBanner("文件已保存")
                            }.onFailure { store.showBanner(it.message ?: "保存失败") }
                            saving = false
                        }
                    },
                ) { Text("保存", color = colors.inkPrimary, fontWeight = FontWeight.SemiBold) }
            } else if (device.node?.readOnlyFs != true) {
                TextButton(onClick = { editing = true }) { Text("编辑", color = colors.inkPrimary) }
            }
        }
    }

    Spacer(Modifier.height(6.dp))

    when {
        kind == WorkspaceFileKind.IMAGE -> {
            val rawPath = WorkspaceAPI.rawFileBinaryPath(device.id, agentId, root.id, entry.path)
            val media = remember(rawPath) { LeverMedia.rawPath(rawPath) }
            Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                if (media != null) {
                    AsyncImage(
                        model = media,
                        imageLoader = store.imagePipeline.imageLoader,
                        contentDescription = entry.name,
                        contentScale = ContentScale.Fit,
                        modifier = Modifier.fillMaxSize(),
                    )
                }
            }
        }
        error != null -> Text(error!!, color = colors.unreadRed)
        fileContent == null -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            CircularProgressIndicator(modifier = Modifier.size(22.dp), strokeWidth = 2.dp, color = colors.inkSecondary)
        }
        editing -> {
            OutlinedTextField(
                value = editBuffer,
                onValueChange = { editBuffer = it },
                textStyle = MaterialTheme.typography.bodySmall.copy(fontFamily = MonoCodeFamily, color = colors.inkPrimary),
                modifier = Modifier.fillMaxSize().padding(bottom = 16.dp),
                shape = RoundedCornerShape(12.dp),
            )
        }
        kind == WorkspaceFileKind.MARKDOWN -> {
            Column(modifier = Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(bottom = 24.dp)) {
                MarkdownContentView(text = fileContent!!.content)
            }
        }
        else -> {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .clip(RoundedCornerShape(12.dp))
                    .background(colors.surface)
                    .border(0.5.dp, colors.hairline, RoundedCornerShape(12.dp))
                    .verticalScroll(rememberScrollState())
                    .horizontalScroll(rememberScrollState())
                    .padding(12.dp),
            ) {
                Text(
                    text = fileContent!!.content,
                    fontFamily = MonoCodeFamily,
                    fontSize = 12.sp,
                    lineHeight = 17.5.sp,
                    color = colors.inkPrimary,
                )
            }
        }
    }
}
