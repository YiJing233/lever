package app.lever.mobile.ui.chat

import android.net.Uri
import android.provider.OpenableColumns
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.lever.mobile.i18n.L
import app.lever.mobile.model.*
import app.lever.mobile.store.LeverStore
import app.lever.mobile.theme.LeverHaptics
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.iosPressClickable
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File
import java.io.FileOutputStream
import java.util.UUID
import kotlin.math.roundToInt

private data class PendingUploadItem(
    val id: String,
    val fileName: String,
    val isImage: Boolean,
    val isVideo: Boolean,
    val filePath: String? = null,
    val fileSize: Long = 0L,
    val progress: Float? = null,
    val error: String? = null,
)

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ComposerBar(
    deviceId: String,
    agentId: String,
    chatId: String?,
    draftKey: String,
    isChatComposer: Boolean,
    initialDraft: ComposerDraft?,
    externalPrompt: Pair<Long, String>? = null,
    providers: List<ProviderCatalog>,
    skills: List<MessageReference>,
    defaultProviderId: String?,
    defaultModelId: String?,
    defaultEffort: String?,
    defaultSpeed: String?,
    defaultPermission: String?,
    activeRun: ArchiveRecord?,
    store: LeverStore,
    onSend: (
        text: String,
        composeNewTopic: Boolean,
        attachments: List<AttachmentRef>,
        selection: ModelSelection?,
    ) -> Unit,
    onStopActiveRun: (() -> Unit)? = null,
) {
    val colors = LeverTheme.colors
    val context = LocalContext.current
    val view = LocalView.current
    val scope = rememberCoroutineScope()

    var text by remember(draftKey) { mutableStateOf(initialDraft?.text.orEmpty()) }
    LaunchedEffect(externalPrompt?.first) {
        val next = externalPrompt?.second ?: return@LaunchedEffect
        text = next
        store.saveDraft(
            draftKey,
            ComposerDraft(
                text = next,
                composeNewTopic = false,
            ),
        )
    }
    var composeNewTopic by remember(draftKey) { mutableStateOf(initialDraft?.composeNewTopic ?: true) }
    var attachments by remember(draftKey) {
        mutableStateOf(initialDraft?.attachments.orEmpty().map { it.uploaded })
    }
    var pendingUploads by remember(draftKey) { mutableStateOf<List<PendingUploadItem>>(emptyList()) }
    val uploadJobs = remember(draftKey) { mutableMapOf<String, Job>() }
    val hasActiveUpload = pendingUploads.any { it.error == null }

    DisposableEffect(draftKey) {
        onDispose {
            uploadJobs.values.forEach { it.cancel() }
            uploadJobs.clear()
            pendingUploads.forEach { item -> item.filePath?.let { runCatching { File(it).delete() } } }
        }
    }

    var selectedProviderId by remember(defaultProviderId, providers) {
        mutableStateOf(defaultProviderId ?: providers.firstOrNull()?.id)
    }
    var selectedModelId by remember(defaultModelId, selectedProviderId, providers) {
        mutableStateOf(
            defaultModelId ?: providers.firstOrNull { it.id == selectedProviderId }?.models?.firstOrNull()?.id,
        )
    }
    var selectedEffort by remember(defaultEffort) { mutableStateOf(defaultEffort) }
    var selectedSpeed by remember(defaultSpeed) { mutableStateOf(defaultSpeed) }
    var selectedPermission by remember(defaultPermission) { mutableStateOf(defaultPermission) }
    var showModelSheet by remember { mutableStateOf(false) }

    fun persistDraftNow(nextText: String = text, nextNewTopic: Boolean = composeNewTopic, nextAtts: List<AttachmentRef> = attachments) {
        store.saveDraft(
            draftKey,
            ComposerDraft(
                text = nextText,
                composeNewTopic = nextNewTopic,
                attachments = nextAtts.map { PersistedDraftAttachment(it.id, it.name, it.isImage, it) },
            ),
        )
    }

    fun checkAttachmentBudget(addingSize: Long, isImage: Boolean, excludingPendingId: String): String? {
        val activePending = pendingUploads.filter { it.id != excludingPendingId && it.error == null }
        val total = attachments.sumOf { it.size ?: 0L } + activePending.sumOf { it.fileSize }
        if (total + addingSize > AttachmentLimits.MAX_TOTAL_BYTES) {
            return L("附件总大小不能超过 400 MB", "Total attachments cannot exceed 400 MB")
        }
        if (isImage) {
            val imageTotal = attachments.filter { it.isImage }.sumOf { it.size ?: 0L } +
                activePending.filter { it.isImage }.sumOf { it.fileSize }
            if (imageTotal + addingSize > AttachmentLimits.MAX_IMAGE_TOTAL_BYTES) {
                return L("图片总大小不能超过 20 MB", "Total images cannot exceed 20 MB")
            }
        }
        return null
    }

    fun launchPendingUpload(item: PendingUploadItem) {
        val path = item.filePath ?: return
        uploadJobs.remove(item.id)?.cancel()
        pendingUploads = pendingUploads.map {
            if (it.id == item.id) it.copy(progress = 0f, error = null) else it
        }
        val job = scope.launch {
            try {
                val res = store.uploadAttachmentFile(
                    deviceId = deviceId,
                    chatId = chatId,
                    agentId = agentId,
                    fileName = item.fileName,
                    filePath = path,
                    fileSize = item.fileSize,
                    onProgress = { frac ->
                        pendingUploads = pendingUploads.map {
                            if (it.id == item.id) it.copy(progress = frac) else it
                        }
                    },
                )
                res.onSuccess { uploaded ->
                    runCatching { File(path).delete() }
                    pendingUploads = pendingUploads.filterNot { it.id == item.id }
                    val nextAtts = attachments + uploaded
                    attachments = nextAtts
                    persistDraftNow(nextAtts = nextAtts)
                    LeverHaptics.confirm(view)
                }.onFailure { err ->
                    val msg = err.message ?: L("上传失败", "Upload failed")
                    pendingUploads = pendingUploads.map {
                        if (it.id == item.id) it.copy(progress = null, error = msg) else it
                    }
                    store.showBanner(msg)
                }
            } catch (ce: CancellationException) {
                runCatching { File(path).delete() }
                throw ce
            } finally {
                uploadJobs.remove(item.id)
            }
        }
        uploadJobs[item.id] = job
    }

    fun cancelOrRemovePending(id: String) {
        uploadJobs.remove(id)?.cancel()
        val existing = pendingUploads.firstOrNull { it.id == id }
        existing?.filePath?.let { runCatching { File(it).delete() } }
        pendingUploads = pendingUploads.filterNot { it.id == id }
    }

    fun handlePickedUri(uri: Uri) {
        if (attachments.size + pendingUploads.size >= AttachmentLimits.MAX_COUNT) {
            store.showBanner(L("单条消息最多添加 ${AttachmentLimits.MAX_COUNT} 个附件", "Up to ${AttachmentLimits.MAX_COUNT} attachments per message"))
            return
        }
        val pendingId = UUID.randomUUID().toString()
        val resolver = context.contentResolver
        val mime = resolver.getType(uri)
        val initialName = resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c ->
            if (c.moveToFirst()) c.getString(0) else null
        }?.takeIf { it.isNotBlank() } ?: "attachment"
        val isImg = AttachmentLimits.isImage(mime, initialName)
        val isVid = !isImg && AttachmentLimits.isVideo(mime, initialName)
        val placeholder = PendingUploadItem(
            id = pendingId,
            fileName = initialName,
            isImage = isImg,
            isVideo = isVid,
            progress = 0f,
        )
        pendingUploads = pendingUploads + placeholder

        val copyJob = scope.launch {
            var tempFile: File? = null
            try {
                val copied = withContext(Dispatchers.IO) {
                    val maxBytes = if (isImg) AttachmentLimits.MAX_IMAGE_BYTES else AttachmentLimits.MAX_FILE_BYTES
                    val dir = File(context.cacheDir, "uploads").apply { mkdirs() }
                    val safeName = initialName.replace(Regex("[^a-zA-Z0-9._-]"), "_").ifBlank { "file" }
                    val dest = File(dir, "${pendingId}_$safeName")
                    tempFile = dest
                    var written = 0L
                    resolver.openInputStream(uri)?.use { input ->
                        FileOutputStream(dest).use { output ->
                            val buf = ByteArray(64 * 1024)
                            while (true) {
                                ensureActive()
                                val n = input.read(buf)
                                if (n <= 0) break
                                written += n
                                if (written > maxBytes) {
                                    error(if (isImg) L("图片超过 5 MB 限制", "Image exceeds 5 MB limit") else L("文件超过 200 MB 限制", "File exceeds 200 MB limit"))
                                }
                                output.write(buf, 0, n)
                            }
                        }
                    } ?: error(L("无法读取文件", "Unable to read file"))
                    if (written <= 0L) error(L("文件为空", "File is empty"))
                    dest to written
                }
                val (file, size) = copied
                val budgetErr = checkAttachmentBudget(size, isImg, pendingId)
                if (budgetErr != null) {
                    runCatching { file.delete() }
                    pendingUploads = pendingUploads.filterNot { it.id == pendingId }
                    store.showBanner(budgetErr)
                    return@launch
                }
                val ready = placeholder.copy(filePath = file.absolutePath, fileSize = size, progress = 0f)
                pendingUploads = pendingUploads.map { if (it.id == pendingId) ready else it }
                launchPendingUpload(ready)
            } catch (ce: CancellationException) {
                tempFile?.let { runCatching { it.delete() } }
                throw ce
            } catch (t: Throwable) {
                tempFile?.let { runCatching { it.delete() } }
                pendingUploads = pendingUploads.filterNot { it.id == pendingId }
                store.showBanner(t.message ?: L("读取文件失败", "Failed to read file"))
            }
        }
        uploadJobs[pendingId] = copyJob
    }

    val photoPicker = rememberLauncherForActivityResult(ActivityResultContracts.PickVisualMedia()) { uri ->
        if (uri != null) handlePickedUri(uri)
    }
    val filePicker = rememberLauncherForActivityResult(ActivityResultContracts.GetContent()) { uri ->
        if (uri != null) handlePickedUri(uri)
    }

    val activeProvider = providers.firstOrNull { it.id == selectedProviderId }
    val activeModel = activeProvider?.models.orEmpty().firstOrNull { it.id == selectedModelId }
    val modelLabel = activeModel?.compactDisplayName ?: selectedModelId?.let(::compactModelDisplayName) ?: L("默认模型", "Default Model")

    // Quick slash/skill autocomplete bar when typing `/` or `$`
    val lastWord = remember(text) { text.substringAfterLast(' ').substringAfterLast('\n') }
    val suggestions = remember(lastWord, activeProvider, skills) {
        when {
            lastWord.startsWith("/") -> activeProvider?.commands.orEmpty()
                .filter { it.name.contains(lastWord.drop(1), ignoreCase = true) }
                .take(6)
                .map { "/${it.name}" to it.description.orEmpty() }
            lastWord.startsWith("$") -> skills
                .filter { it.name.contains(lastWord.drop(1), ignoreCase = true) }
                .take(6)
                .map { "\$${it.name}" to it.description.orEmpty() }
            else -> emptyList()
        }
    }

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .background(colors.canvas)
            .navigationBarsPadding()
            .imePadding()
            .padding(horizontal = 12.dp, vertical = 8.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        // Slash / Skill suggestion strip
        if (suggestions.isNotEmpty()) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .horizontalScroll(rememberScrollState()),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                suggestions.forEach { (token, _) ->
                    Text(
                        text = token,
                        fontSize = 12.sp,
                        color = colors.inkPrimary,
                        modifier = Modifier
                            .clip(RoundedCornerShape(10.dp))
                            .background(colors.surface)
                            .border(0.5.dp, colors.hairlineStrong, RoundedCornerShape(10.dp))
                            .iosPressClickable {
                                val prefix = text.dropLast(lastWord.length)
                                text = "$prefix$token "
                                persistDraftNow(nextText = text)
                            }
                            .padding(horizontal = 10.dp, vertical = 5.dp),
                    )
                }
            }
        }

        // Uploaded & Pending Attachments Strip
        if (attachments.isNotEmpty() || pendingUploads.isNotEmpty()) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .horizontalScroll(rememberScrollState()),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                attachments.forEach { att ->
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                        modifier = Modifier
                            .clip(RoundedCornerShape(10.dp))
                            .background(colors.surface)
                            .border(0.5.dp, colors.hairline, RoundedCornerShape(10.dp))
                            .padding(horizontal = 8.dp, vertical = 5.dp),
                    ) {
                        Icon(
                            when {
                                att.isImage -> Icons.Outlined.Image
                                att.isVideo -> Icons.Outlined.Videocam
                                else -> Icons.Outlined.AttachFile
                            },
                            contentDescription = null,
                            tint = colors.inkSecondary,
                            modifier = Modifier.size(13.dp),
                        )
                        Text(
                            att.name,
                            fontSize = 12.sp,
                            color = colors.inkPrimary,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.widthIn(max = 120.dp),
                        )
                        Icon(
                            Icons.Outlined.Close,
                            contentDescription = L("移除", "Remove"),
                            tint = colors.inkTertiary,
                            modifier = Modifier
                                .size(14.dp)
                                .iosPressClickable {
                                    attachments = attachments.filterNot { it.id == att.id }
                                    persistDraftNow(nextAtts = attachments)
                                    store.deleteAttachment(deviceId, att.id)
                                },
                        )
                    }
                }
                pendingUploads.forEach { item ->
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(5.dp),
                        modifier = Modifier
                            .clip(RoundedCornerShape(10.dp))
                            .background(colors.surface)
                            .border(
                                0.5.dp,
                                if (item.error != null) colors.unreadRed.copy(alpha = 0.5f) else colors.hairline,
                                RoundedCornerShape(10.dp),
                            )
                            .padding(horizontal = 8.dp, vertical = 5.dp),
                    ) {
                        if (item.error == null) {
                            CircularProgressIndicator(
                                modifier = Modifier.size(13.dp),
                                strokeWidth = 1.6.dp,
                                color = colors.inkSecondary,
                            )
                        } else {
                            Icon(
                                when {
                                    item.isImage -> Icons.Outlined.Image
                                    item.isVideo -> Icons.Outlined.Videocam
                                    else -> Icons.Outlined.AttachFile
                                },
                                contentDescription = null,
                                tint = colors.unreadRed,
                                modifier = Modifier.size(13.dp),
                            )
                        }
                        Text(
                            text = item.fileName,
                            fontSize = 12.sp,
                            color = colors.inkPrimary,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.widthIn(max = 96.dp),
                        )
                        val statusText = when {
                            item.error != null -> L("失败", "Failed")
                            item.progress != null -> "${(item.progress * 100f).roundToInt()}%"
                            else -> "…"
                        }
                        Text(
                            text = statusText,
                            fontSize = 10.5.sp,
                            color = if (item.error != null) colors.unreadRed else colors.inkTertiary,
                        )
                        if (item.error != null && item.filePath != null) {
                            Icon(
                                Icons.Outlined.Refresh,
                                contentDescription = L("重试", "Retry"),
                                tint = colors.inkSecondary,
                                modifier = Modifier
                                    .size(14.dp)
                                    .iosPressClickable {
                                        val budgetErr = checkAttachmentBudget(item.fileSize, item.isImage, item.id)
                                        if (budgetErr != null) {
                                            store.showBanner(budgetErr)
                                        } else {
                                            launchPendingUpload(item)
                                        }
                                    },
                            )
                        }
                        Icon(
                            Icons.Outlined.Close,
                            contentDescription = if (item.error == null) L("取消上传", "Cancel upload") else L("移除", "Remove"),
                            tint = colors.inkTertiary,
                            modifier = Modifier
                                .size(14.dp)
                                .iosPressClickable { cancelOrRemovePending(item.id) },
                        )
                    }
                }
            }
        }

        // Main Composer Card
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(20.dp))
                .background(colors.surface)
                .border(0.5.dp, colors.hairlineStrong, RoundedCornerShape(20.dp))
                .padding(horizontal = 12.dp, vertical = 10.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Box(modifier = Modifier.fillMaxWidth().heightIn(min = 24.dp, max = 140.dp)) {
                if (text.isEmpty()) {
                    Text(
                        text = if (isChatComposer && composeNewTopic) L("发起新话题，或输入 / 命令…", "Start a new topic, or type / for commands…") else L("输入消息…", "Type a message…"),
                        color = colors.inkTertiary,
                        fontSize = 15.sp,
                    )
                }
                BasicTextField(
                    value = text,
                    onValueChange = {
                        text = it
                        persistDraftNow(nextText = it)
                    },
                    textStyle = TextStyle(color = colors.inkPrimary, fontSize = 15.sp, lineHeight = 21.sp),
                    cursorBrush = SolidColor(colors.inkPrimary),
                    maxLines = 6,
                    modifier = Modifier.fillMaxWidth(),
                )
            }

            // Bottom Action Toolbar
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    modifier = Modifier.weight(1f).horizontalScroll(rememberScrollState()),
                ) {
                    // Photo & File pickers
                    IconButton(
                        onClick = {
                            LeverHaptics.light(view)
                            photoPicker.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageAndVideo))
                        },
                        modifier = Modifier.size(30.dp),
                    ) {
                        Icon(Icons.Outlined.PhotoLibrary, contentDescription = L("相册", "Photos"), tint = colors.inkSecondary, modifier = Modifier.size(18.dp))
                    }
                    IconButton(
                        onClick = {
                            LeverHaptics.light(view)
                            filePicker.launch("*/*")
                        },
                        modifier = Modifier.size(30.dp),
                    ) {
                        Icon(Icons.Outlined.AttachFile, contentDescription = L("文件", "Files"), tint = colors.inkSecondary, modifier = Modifier.size(18.dp))
                    }

                    // New Topic vs Main Chat Toggle (only in ChatDetailScreen)
                    if (isChatComposer) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(3.dp),
                            modifier = Modifier
                                .clip(RoundedCornerShape(12.dp))
                                .background(if (composeNewTopic) colors.surfacePill else colors.surfaceInset)
                                .iosPressClickable {
                                    LeverHaptics.light(view)
                                    composeNewTopic = !composeNewTopic
                                    persistDraftNow(nextNewTopic = composeNewTopic)
                                }
                                .padding(horizontal = 8.dp, vertical = 4.dp),
                        ) {
                            Icon(
                                imageVector = if (composeNewTopic) Icons.Outlined.Forum else Icons.Outlined.ChatBubbleOutline,
                                contentDescription = null,
                                tint = colors.inkPrimary,
                                modifier = Modifier.size(13.dp),
                            )
                            Text(
                                text = if (composeNewTopic) L("新话题", "New Topic") else L("主对话", "Main Chat"),
                                fontSize = 11.5.sp,
                                fontWeight = FontWeight.Medium,
                                color = colors.inkPrimary,
                            )
                        }
                    }

                    // Model / Effort / Permission Pill
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(3.dp),
                        modifier = Modifier
                            .clip(RoundedCornerShape(12.dp))
                            .background(colors.surfaceInset)
                            .iosPressClickable {
                                LeverHaptics.light(view)
                                showModelSheet = true
                            }
                            .padding(horizontal = 8.dp, vertical = 4.dp),
                    ) {
                        Text(
                            text = modelLabel,
                            fontSize = 11.5.sp,
                            color = colors.inkSecondary,
                            maxLines = 1,
                        )
                        Icon(Icons.Outlined.KeyboardArrowDown, contentDescription = null, tint = colors.inkTertiary, modifier = Modifier.size(14.dp))
                    }
                }

                Spacer(Modifier.width(8.dp))

                val canSend = (text.trim().isNotEmpty() || attachments.isNotEmpty()) && !hasActiveUpload
                if (!canSend && !hasActiveUpload && activeRun != null && onStopActiveRun != null) {
                    Box(
                        contentAlignment = Alignment.Center,
                        modifier = Modifier
                            .size(34.dp)
                            .clip(CircleShape)
                            .background(colors.unreadRed)
                            .iosPressClickable {
                                LeverHaptics.reject(view)
                                onStopActiveRun()
                            },
                    ) {
                        Icon(Icons.Outlined.Stop, contentDescription = L("停止", "Stop"), tint = androidx.compose.ui.graphics.Color.White, modifier = Modifier.size(18.dp))
                    }
                } else {
                    Box(
                        contentAlignment = Alignment.Center,
                        modifier = Modifier
                            .size(34.dp)
                            .clip(CircleShape)
                            .background(if (canSend) colors.userBubbleBg else colors.surfaceInset)
                            .iosPressClickable(enabled = canSend) {
                                LeverHaptics.confirm(view)
                                val sel = ModelSelection(
                                    provider = selectedProviderId,
                                    model = selectedModelId,
                                    effort = selectedEffort,
                                    speed = selectedSpeed,
                                    permission = selectedPermission,
                                )
                                val payloadText = text
                                val payloadAtts = attachments
                                text = ""
                                attachments = emptyList()
                                store.saveDraft(draftKey, ComposerDraft(composeNewTopic = composeNewTopic))
                                onSend(payloadText, composeNewTopic, payloadAtts, sel)
                            },
                    ) {
                        Icon(
                            imageVector = Icons.Outlined.ArrowUpward,
                            contentDescription = L("发送", "Send"),
                            tint = if (canSend) colors.userBubbleInk else colors.inkTertiary,
                            modifier = Modifier.size(18.dp),
                        )
                    }
                }
            }
        }
    }

    if (showModelSheet) {
        ModalBottomSheet(
            onDismissRequest = { showModelSheet = false },
            containerColor = colors.surface,
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 16.dp)
                    .padding(bottom = 28.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Text(L("模型与推理设置", "Model & Reasoning"), style = MaterialTheme.typography.titleMedium, color = colors.inkPrimary)

                if (providers.size > 1) {
                    Row(
                        modifier = Modifier.horizontalScroll(rememberScrollState()),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        providers.forEach { p ->
                            val picked = p.id == selectedProviderId
                            Text(
                                text = p.name,
                                fontSize = 13.sp,
                                fontWeight = if (picked) FontWeight.SemiBold else FontWeight.Normal,
                                color = if (picked) colors.userBubbleInk else colors.inkPrimary,
                                modifier = Modifier
                                    .clip(RoundedCornerShape(10.dp))
                                    .background(if (picked) colors.userBubbleBg else colors.surfaceInset)
                                    .iosPressClickable {
                                        selectedProviderId = p.id
                                        selectedModelId = p.models?.firstOrNull()?.id
                                    }
                                    .padding(horizontal = 12.dp, vertical = 7.dp),
                            )
                        }
                    }
                }

                // Models list
                activeProvider?.models.orEmpty().take(12).forEach { m ->
                    val picked = m.id == selectedModelId
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(10.dp))
                            .background(if (picked) colors.surfacePill else colors.surfaceElevated)
                            .iosPressClickable {
                                selectedModelId = m.id
                                selectedEffort = m.defaultEffort
                                LeverHaptics.light(view)
                            }
                            .padding(horizontal = 12.dp, vertical = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            Text(m.displayName, style = MaterialTheme.typography.titleSmall, color = colors.inkPrimary)
                            m.subtitleText?.let { sub ->
                                Text(sub, style = MaterialTheme.typography.bodySmall, color = colors.inkTertiary, maxLines = 1)
                            }
                        }
                        if (picked) {
                            Icon(Icons.Outlined.Check, contentDescription = null, tint = colors.inkPrimary, modifier = Modifier.size(18.dp))
                        }
                    }
                }

                // Effort options
                val efforts = activeModel?.efforts.orEmpty()
                if (efforts.isNotEmpty()) {
                    Text(L("思考深度", "Reasoning Effort"), style = MaterialTheme.typography.labelMedium, color = colors.inkSecondary)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.horizontalScroll(rememberScrollState())) {
                        efforts.forEach { eff ->
                            val picked = eff == selectedEffort
                            Text(
                                text = formatEffortLabel(eff),
                                fontSize = 12.5.sp,
                                color = if (picked) colors.userBubbleInk else colors.inkPrimary,
                                modifier = Modifier
                                    .clip(RoundedCornerShape(9.dp))
                                    .background(if (picked) colors.userBubbleBg else colors.surfaceInset)
                                    .iosPressClickable { selectedEffort = eff }
                                    .padding(horizontal = 10.dp, vertical = 6.dp),
                            )
                        }
                    }
                }

                // Permission options
                val perms = activeProvider?.permissions.orEmpty()
                if (perms.isNotEmpty()) {
                    Text(L("审批模式", "Approval Mode"), style = MaterialTheme.typography.labelMedium, color = colors.inkSecondary)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.horizontalScroll(rememberScrollState())) {
                        perms.forEach { perm ->
                            val picked = perm.id == selectedPermission
                            Text(
                                text = perm.name ?: perm.id,
                                fontSize = 12.5.sp,
                                color = if (picked) colors.userBubbleInk else colors.inkPrimary,
                                modifier = Modifier
                                    .clip(RoundedCornerShape(9.dp))
                                    .background(if (picked) colors.userBubbleBg else colors.surfaceInset)
                                    .iosPressClickable { selectedPermission = perm.id }
                                    .padding(horizontal = 10.dp, vertical = 6.dp),
                            )
                        }
                    }
                }
            }
        }
    }
}
