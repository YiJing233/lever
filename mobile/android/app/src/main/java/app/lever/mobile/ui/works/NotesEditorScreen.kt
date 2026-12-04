package app.lever.mobile.ui.works

import android.annotation.SuppressLint
import android.util.Base64
import android.webkit.JavascriptInterface
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.Redo
import androidx.compose.material.icons.automirrored.outlined.Undo
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.webkit.WebViewAssetLoader
import app.lever.mobile.model.LeverJson
import app.lever.mobile.model.TaskNote
import app.lever.mobile.store.LeverStore
import app.lever.mobile.store.WorksStore
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.MonoCodeFamily
import app.lever.mobile.theme.iosPressClickable
import app.lever.mobile.ui.chat.MarkdownContentView
import kotlinx.coroutines.launch
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put

/**
 * Dual-mode Notes Editor mirroring iOS NotesViews.swift:
 * - `.xml` notes load the EXACT offline TipTap bundle (`assets/NoteEditor/mobile-note.html`)
 *   via WebViewAssetLoader + `@JavascriptInterface("leverNoteAndroid")` + native Compose toolbar,
 *   guaranteeing 100% lossless Schema compatibility with Desktop & iOS three-way merge.
 * - `.md` notes provide native Compose source editing + live Markdown preview.
 * - Handles 409 conflicts with Save Copy / Overwrite / Discard resolution dialog.
 */
@SuppressLint("SetJavaScriptEnabled")
@Composable
fun NotesEditorScreen(
    deviceId: String,
    noteId: String,
    store: LeverStore,
    worksStore: WorksStore,
    onClose: () -> Unit,
) {
    val colors = LeverTheme.colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val worksState by worksStore.state.collectAsState()

    var note by remember { mutableStateOf<TaskNote?>(null) }
    var loading by remember { mutableStateOf(true) }
    var saving by remember { mutableStateOf(false) }

    // Markdown note states
    var mdTitle by remember { mutableStateOf("") }
    var mdSource by remember { mutableStateOf("") }
    var mdPreview by remember { mutableStateOf(false) }

    // WebView reference for TipTap .xml note commands
    var webViewRef by remember { mutableStateOf<WebView?>(null) }
    var latestXmlTitle by remember { mutableStateOf("") }
    var latestXmlContent by remember { mutableStateOf<JsonElement?>(null) }

    BackHandler { onClose() }

    LaunchedEffect(deviceId, noteId) {
        loading = true
        val loaded = worksStore.loadNote(deviceId, noteId)
        note = loaded
        if (loaded != null) {
            mdTitle = loaded.title
            mdSource = loaded.markdownSource
            latestXmlTitle = loaded.title
            latestXmlContent = loaded.content
        }
        loading = false
    }

    fun saveMarkdownNote(force: Boolean = false) {
        val current = note ?: return
        saving = true
        scope.launch {
            val res = worksStore.saveNote(
                deviceId = deviceId,
                baseNote = current,
                title = mdTitle.trim().ifEmpty { "未命名笔记" },
                project = current.project,
                content = TaskNote.markdownContent(mdSource),
                forceOverwrite = force,
            )
            saving = false
            res.onSuccess { updated ->
                note = updated
                store.showBanner("笔记已保存")
            }
        }
    }

    fun sendTipTapCommand(cmdJson: String) {
        webViewRef?.evaluateJavascript("window.leverNote && window.leverNote.command($cmdJson);", null)
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .background(colors.canvas)
            .statusBarsPadding()
            .navigationBarsPadding()
            .imePadding(),
    ) {
        // Top Header Bar
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 10.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.weight(1f)) {
                IconButton(onClick = onClose) {
                    Icon(Icons.AutoMirrored.Outlined.ArrowBack, contentDescription = "返回", tint = colors.inkPrimary)
                }
                Text(
                    text = note?.title?.ifBlank { "未命名笔记" } ?: "加载笔记…",
                    style = MaterialTheme.typography.titleMedium,
                    color = colors.inkPrimary,
                    maxLines = 1,
                )
            }
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                if (note?.isMarkdown == true) {
                    TextButton(onClick = { mdPreview = !mdPreview }) {
                        Text(if (mdPreview) "编辑" else "预览", color = colors.inkSecondary)
                    }
                    TextButton(enabled = !saving, onClick = { saveMarkdownNote(false) }) {
                        Text(if (saving) "保存中…" else "保存", color = colors.inkPrimary, fontWeight = FontWeight.SemiBold)
                    }
                } else if (note != null) {
                    TextButton(
                        enabled = !saving,
                        onClick = {
                            webViewRef?.evaluateJavascript("window.leverNote && window.leverNote.flush();", null)
                        },
                    ) {
                        Text(if (saving) "同步中…" else "保存", color = colors.inkPrimary, fontWeight = FontWeight.SemiBold)
                    }
                }
            }
        }

        if (loading) {
            Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                CircularProgressIndicator(modifier = Modifier.size(22.dp), strokeWidth = 2.dp, color = colors.inkSecondary)
            }
            return@Column
        }

        val currentNote = note
        if (currentNote == null) {
            Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                Text("无法加载该笔记（设备可能离线且本地无缓存）", color = colors.inkTertiary)
            }
            return@Column
        }

        if (currentNote.isMarkdown) {
            // Native Markdown Note Editor + Live Preview
            Column(modifier = Modifier.weight(1f).fillMaxWidth().padding(horizontal = 16.dp)) {
                OutlinedTextField(
                    value = mdTitle,
                    onValueChange = { mdTitle = it },
                    label = { Text("标题") },
                    singleLine = true,
                    shape = RoundedCornerShape(12.dp),
                    modifier = Modifier.fillMaxWidth(),
                )
                Spacer(Modifier.height(10.dp))
                if (mdPreview) {
                    Column(modifier = Modifier.weight(1f).verticalScroll(rememberScrollState())) {
                        MarkdownContentView(text = mdSource)
                    }
                } else {
                    OutlinedTextField(
                        value = mdSource,
                        onValueChange = { mdSource = it },
                        placeholder = { Text("编写 Markdown 内容…", color = colors.inkTertiary) },
                        textStyle = MaterialTheme.typography.bodyMedium.copy(fontFamily = MonoCodeFamily, color = colors.inkPrimary),
                        shape = RoundedCornerShape(12.dp),
                        modifier = Modifier.weight(1f).fillMaxWidth().padding(bottom = 12.dp),
                    )
                }
            }
        } else {
            // Offline TipTap Rich-Text Editor (.xml) + Native Compose Formatting Bar
            val assetLoader = remember(context) {
                WebViewAssetLoader.Builder()
                    .addPathHandler("/assets/", WebViewAssetLoader.AssetsPathHandler(context))
                    .build()
            }
            val isDark = colors.isDark

            AndroidView(
                modifier = Modifier.weight(1f).fillMaxWidth(),
                factory = { ctx ->
                    WebView(ctx).apply {
                        webViewRef = this
                        settings.javaScriptEnabled = true
                        settings.domStorageEnabled = true
                        settings.allowFileAccess = false
                        settings.allowContentAccess = false
                        settings.cacheMode = WebSettings.LOAD_NO_CACHE
                        setBackgroundColor(if (isDark) 0xFF0C0C0E.toInt() else 0xFFF5F5F7.toInt())

                        addJavascriptInterface(
                            object {
                                @JavascriptInterface
                                fun postMessage(rawJson: String) {
                                    val msg = runCatching { LeverJson.parseToJsonElement(rawJson).jsonObject }.getOrNull() ?: return
                                    val type = msg["type"]?.jsonPrimitive?.contentOrNull ?: return
                                    when (type) {
                                        "ready" -> {
                                            post {
                                                val initPayload = buildJsonObject {
                                                    put("title", currentNote.title)
                                                    currentNote.project?.let { put("project", it) }
                                                    put("content", currentNote.content)
                                                    put("dark", isDark)
                                                    put("readOnly", false)
                                                }
                                                val json = LeverJson.encodeToString(initPayload)
                                                evaluateJavascript("window.leverNote && window.leverNote.load($json);", null)
                                            }
                                        }
                                        "save", "change" -> {
                                            val newTitle = msg["title"]?.jsonPrimitive?.contentOrNull ?: latestXmlTitle
                                            val newContent = msg["content"] ?: return
                                            latestXmlTitle = newTitle
                                            latestXmlContent = newContent
                                            if (type == "save") {
                                                scope.launch {
                                                    saving = true
                                                    val base = note ?: currentNote
                                                    val res = worksStore.saveNote(
                                                        deviceId = deviceId,
                                                        baseNote = base,
                                                        title = newTitle,
                                                        project = msg["project"]?.jsonPrimitive?.contentOrNull ?: base.project,
                                                        content = newContent,
                                                    )
                                                    saving = false
                                                    res.onSuccess { updated ->
                                                        note = updated
                                                        val ack = LeverJson.encodeToString(
                                                            buildJsonObject {
                                                                put("version", updated.version)
                                                                put("merged", updated.merged == true)
                                                            },
                                                        )
                                                        post { evaluateJavascript("window.leverNote && window.leverNote.ackSave($ack);", null) }
                                                    }
                                                }
                                            }
                                        }
                                        "storeAsset" -> {
                                            val reqId = msg["requestId"]?.jsonPrimitive?.contentOrNull ?: return
                                            val b64 = msg["data"]?.jsonPrimitive?.contentOrNull ?: return
                                            val bytes = runCatching { Base64.decode(b64, Base64.DEFAULT) }.getOrNull() ?: return
                                            val hash = worksStore.storeLocalNoteAsset(bytes)
                                            val assetJson = LeverJson.encodeToString(
                                                buildJsonObject {
                                                    put("hash", hash)
                                                    put("path", ".assets/$hash")
                                                },
                                            )
                                            post {
                                                evaluateJavascript(
                                                    "window.leverNote && window.leverNote.resolveAsset(${LeverJson.encodeToString(reqId)}, $assetJson);",
                                                    null,
                                                )
                                            }
                                        }
                                    }
                                }
                            },
                            "leverNoteAndroid",
                        )

                        webViewClient = object : WebViewClient() {
                            override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse? =
                                assetLoader.shouldInterceptRequest(request.url)

                            override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean =
                                request.url.host != "appassets.androidplatform.net"
                        }

                        loadUrl("https://appassets.androidplatform.net/assets/NoteEditor/mobile-note.html")
                    }
                },
                update = { wv ->
                    wv.evaluateJavascript("window.leverNote && window.leverNote.setDark($isDark);", null)
                },
            )

            // Native Compose TipTap Formatting Accessory Bar
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .background(colors.surface)
                    .border(0.5.dp, colors.hairline)
                    .horizontalScroll(rememberScrollState())
                    .padding(horizontal = 10.dp, vertical = 6.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                NoteToolIcon(Icons.AutoMirrored.Outlined.Undo, "撤销") { sendTipTapCommand("""{"name":"undo"}""") }
                NoteToolIcon(Icons.AutoMirrored.Outlined.Redo, "重做") { sendTipTapCommand("""{"name":"redo"}""") }
                NoteToolPill("H1") { sendTipTapCommand("""{"name":"block","block":"heading1"}""") }
                NoteToolPill("H2") { sendTipTapCommand("""{"name":"block","block":"heading2"}""") }
                NoteToolPill("待办") { sendTipTapCommand("""{"name":"block","block":"task"}""") }
                NoteToolPill("列表") { sendTipTapCommand("""{"name":"block","block":"bulletList"}""") }
                NoteToolPill("引用") { sendTipTapCommand("""{"name":"block","block":"blockquote"}""") }
                NoteToolPill("代码") { sendTipTapCommand("""{"name":"block","block":"codeBlock"}""") }
            }
        }
    }

    // 409 Conflict Resolution Dialog (Save Copy / Force Overwrite / Discard)
    worksState.noteConflict?.takeIf { it.deviceId == deviceId && it.noteId == noteId }?.let { conflict ->
        AlertDialog(
            onDismissRequest = { worksStore.dismissNoteConflict() },
            containerColor = colors.surface,
            title = { Text("检测到并发编辑冲突", color = colors.inkPrimary) },
            text = { Text("该笔记在桌面端有较新修改且与本地修改重叠，请选择处理方式：", color = colors.inkSecondary) },
            confirmButton = {
                TextButton(
                    onClick = {
                        worksStore.dismissNoteConflict()
                        scope.launch {
                            worksStore.saveNote(
                                deviceId = deviceId,
                                baseNote = conflict.serverNote,
                                title = conflict.localTitle,
                                project = conflict.localProject,
                                content = conflict.localContent,
                                forceOverwrite = true,
                            ).onSuccess {
                                note = it
                                store.showBanner("已以本机版本覆盖保存")
                            }
                        }
                    },
                ) { Text("用本机版本", color = colors.inkPrimary, fontWeight = FontWeight.SemiBold) }
            },
            dismissButton = {
                Row {
                    TextButton(
                        onClick = {
                            worksStore.dismissNoteConflict()
                            scope.launch {
                                worksStore.createNote(
                                    deviceId = deviceId,
                                    title = "${conflict.localTitle} (copy)",
                                    project = conflict.localProject,
                                    markdown = conflict.serverNote.isMarkdown,
                                ).onSuccess { copyNote ->
                                    worksStore.saveNote(
                                        deviceId = deviceId,
                                        baseNote = copyNote,
                                        title = copyNote.title,
                                        project = copyNote.project,
                                        content = conflict.localContent,
                                        forceOverwrite = true,
                                    )
                                    store.showBanner("已另存为副本")
                                }
                            }
                        },
                    ) { Text("另存一份", color = colors.inkPrimary) }
                    TextButton(
                        onClick = {
                            worksStore.dismissNoteConflict()
                            note = conflict.serverNote
                            mdTitle = conflict.serverNote.title
                            mdSource = conflict.serverNote.markdownSource
                        },
                    ) { Text("放弃修改", color = colors.unreadRed) }
                }
            },
        )
    }
}

@Composable
private fun NoteToolIcon(icon: androidx.compose.ui.graphics.vector.ImageVector, desc: String, onClick: () -> Unit) {
    val colors = LeverTheme.colors
    Box(
        contentAlignment = Alignment.Center,
        modifier = Modifier
            .size(32.dp)
            .clip(RoundedCornerShape(8.dp))
            .background(colors.surfaceInset)
            .iosPressClickable { onClick() },
    ) {
        Icon(icon, contentDescription = desc, tint = colors.inkPrimary, modifier = Modifier.size(17.dp))
    }
}

@Composable
private fun NoteToolPill(label: String, onClick: () -> Unit) {
    val colors = LeverTheme.colors
    Text(
        text = label,
        fontSize = 12.sp,
        fontWeight = FontWeight.Medium,
        color = colors.inkPrimary,
        modifier = Modifier
            .clip(RoundedCornerShape(8.dp))
            .background(colors.surfaceInset)
            .iosPressClickable { onClick() }
            .padding(horizontal = 10.dp, vertical = 6.dp),
    )
}
