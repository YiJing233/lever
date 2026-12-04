package app.lever.mobile.ui.chat

import android.content.Intent
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.content.FileProvider
import app.lever.mobile.core.LeverBridge
import app.lever.mobile.core.media.LeverMedia
import app.lever.mobile.model.AttachmentRef
import app.lever.mobile.model.DeviceInfo
import app.lever.mobile.model.NodeAction
import app.lever.mobile.model.formatByteSize
import app.lever.mobile.store.LeverStore
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.iosPressClickable
import coil3.compose.AsyncImage
import kotlinx.coroutines.launch
import java.io.File

@Composable
fun MessageAttachmentsView(
    attachments: List<AttachmentRef>,
    device: DeviceInfo?,
    spaceId: String?,
    store: LeverStore,
    inverted: Boolean = false,
) {
    if (attachments.isEmpty()) return
    val colors = LeverTheme.colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val canFetch = NodeAction.ATTACHMENT.unavailableReason(device) == null
    var lightboxMedia by remember { mutableStateOf<Pair<AttachmentRef, LeverMedia>?>(null) }
    var downloadingId by remember { mutableStateOf<String?>(null) }

    val images = attachments.filter { it.isImage }
    val files = attachments.filter { !it.isImage }

    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        if (images.isNotEmpty() && canFetch && device != null) {
            if (images.size == 1) {
                val img = images[0]
                val media = remember(spaceId, device.id, img.id) { LeverMedia.attachment(spaceId, device.id, img.id) }
                if (media != null) {
                    AsyncImage(
                        model = media,
                        imageLoader = store.imagePipeline.imageLoader,
                        contentDescription = img.name,
                        contentScale = ContentScale.Crop,
                        modifier = Modifier
                            .widthIn(max = 240.dp)
                            .heightIn(min = 120.dp, max = 220.dp)
                            .clip(RoundedCornerShape(12.dp))
                            .background(colors.surfaceInset)
                            .iosPressClickable { lightboxMedia = img to media },
                    )
                }
            } else {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    images.take(3).forEach { img ->
                        val media = remember(spaceId, device.id, img.id) { LeverMedia.attachment(spaceId, device.id, img.id) }
                        if (media != null) {
                            AsyncImage(
                                model = media,
                                imageLoader = store.imagePipeline.imageLoader,
                                contentDescription = img.name,
                                contentScale = ContentScale.Crop,
                                modifier = Modifier
                                    .size(92.dp)
                                    .clip(RoundedCornerShape(10.dp))
                                    .background(colors.surfaceInset)
                                    .iosPressClickable { lightboxMedia = img to media },
                            )
                        }
                    }
                }
            }
        }

        val pillFiles = if (canFetch && device != null) files else attachments
        pillFiles.forEach { att ->
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                modifier = Modifier
                    .clip(RoundedCornerShape(10.dp))
                    .background(if (inverted) colors.userBubbleCodeBg else colors.surfaceInset)
                    .border(0.5.dp, colors.hairline, RoundedCornerShape(10.dp))
                    .iosPressClickable {
                        val reason = NodeAction.ATTACHMENT.unavailableReason(device)
                        if (reason != null || device == null || spaceId == null) {
                            store.showBanner(reason ?: "无法打开附件")
                            return@iosPressClickable
                        }
                        val media = LeverMedia.attachment(spaceId, device.id, att.id) ?: return@iosPressClickable
                        if (att.isImage) {
                            lightboxMedia = att to media
                            return@iosPressClickable
                        }
                        downloadingId = att.id
                        scope.launch {
                            runCatching {
                                val payload = LeverBridge.fetchBinary(media.path)
                                val dir = File(context.cacheDir, "attachments").apply { mkdirs() }
                                val safeName = att.name.replace(Regex("[^a-zA-Z0-9._-]"), "_").ifBlank { att.id }
                                val target = File(dir, "${att.id}_$safeName")
                                target.writeBytes(payload.data)
                                val uri = FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", target)
                                val intent = Intent(Intent.ACTION_VIEW).apply {
                                    setDataAndType(uri, att.mediaType ?: payload.contentType)
                                    addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                                }
                                context.startActivity(Intent.createChooser(intent, att.name))
                            }.onFailure {
                                store.showBanner(it.message ?: "无法预览该附件")
                            }
                            downloadingId = null
                        }
                    }
                    .padding(horizontal = 10.dp, vertical = 6.dp),
            ) {
                if (downloadingId == att.id) {
                    CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 1.6.dp, color = colors.inkPrimary)
                } else {
                    Icon(
                        imageVector = if (att.isImage) Icons.Outlined.Image else Icons.Outlined.Description,
                        contentDescription = null,
                        tint = if (inverted) colors.userBubbleInk else colors.inkSecondary,
                        modifier = Modifier.size(15.dp),
                    )
                }
                Text(
                    text = att.name,
                    fontSize = 12.5.sp,
                    color = if (inverted) colors.userBubbleInk else colors.inkPrimary,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                val sizeLabel = formatByteSize(att.size)
                if (sizeLabel.isNotEmpty()) {
                    Text(
                        text = sizeLabel,
                        fontSize = 11.sp,
                        color = if (inverted) colors.userBubbleInk.copy(alpha = 0.7f) else colors.inkTertiary,
                    )
                }
            }
        }
    }

    lightboxMedia?.let { (att, media) ->
        AttachmentLightboxDialog(
            attachment = att,
            media = media,
            store = store,
            onDismiss = { lightboxMedia = null },
        )
    }
}

@Composable
fun AttachmentLightboxDialog(
    attachment: AttachmentRef,
    media: LeverMedia,
    store: LeverStore,
    onDismiss: () -> Unit,
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var scale by remember { mutableFloatStateOf(1f) }
    var offset by remember { mutableStateOf(Offset.Zero) }

    Dialog(
        onDismissRequest = onDismiss,
        properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false),
    ) {
        Box(
            modifier = Modifier
                .fillMaxSize()
                .background(Color.Black),
        ) {
            AsyncImage(
                model = media,
                imageLoader = store.imagePipeline.imageLoader,
                contentDescription = attachment.name,
                contentScale = ContentScale.Fit,
                modifier = Modifier
                    .fillMaxSize()
                    .pointerInput(Unit) {
                        detectTapGestures(
                            onDoubleTap = {
                                if (scale > 1.2f) {
                                    scale = 1f
                                    offset = Offset.Zero
                                } else {
                                    scale = 2.5f
                                }
                            },
                        )
                    }
                    .pointerInput(Unit) {
                        detectTransformGestures { _, pan, zoom, _ ->
                            val nextScale = (scale * zoom).coerceIn(1f, 5f)
                            scale = nextScale
                            offset = if (nextScale > 1f) offset + pan else Offset.Zero
                        }
                    }
                    .graphicsLayer {
                        scaleX = scale
                        scaleY = scale
                        translationX = offset.x
                        translationY = offset.y
                    },
            )

            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .statusBarsPadding()
                    .padding(horizontal = 16.dp, vertical = 12.dp),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Box(
                    contentAlignment = Alignment.Center,
                    modifier = Modifier
                        .size(38.dp)
                        .clip(CircleShape)
                        .background(Color.Black.copy(alpha = 0.6f))
                        .iosPressClickable { onDismiss() },
                ) {
                    Icon(Icons.Outlined.Close, contentDescription = "关闭", tint = Color.White)
                }

                Text(
                    text = attachment.name,
                    color = Color.White,
                    style = MaterialTheme.typography.titleSmall,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f).padding(horizontal = 12.dp),
                )

                Box(
                    contentAlignment = Alignment.Center,
                    modifier = Modifier
                        .size(38.dp)
                        .clip(CircleShape)
                        .background(Color.Black.copy(alpha = 0.6f))
                        .iosPressClickable {
                            scope.launch {
                                runCatching {
                                    val payload = LeverBridge.fetchBinary(media.path)
                                    val dir = File(context.cacheDir, "attachments").apply { mkdirs() }
                                    val target = File(dir, attachment.name.ifBlank { "${attachment.id}.png" })
                                    target.writeBytes(payload.data)
                                    val uri = FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", target)
                                    val share = Intent(Intent.ACTION_SEND).apply {
                                        type = attachment.mediaType ?: payload.contentType
                                        putExtra(Intent.EXTRA_STREAM, uri)
                                        addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                                    }
                                    context.startActivity(Intent.createChooser(share, "分享图片"))
                                }
                            }
                        },
                ) {
                    Icon(Icons.Outlined.Share, contentDescription = "分享", tint = Color.White, modifier = Modifier.size(18.dp))
                }
            }
        }
    }
}
