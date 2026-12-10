package app.lever.mobile.ui.chat

import android.content.Context
import android.content.Intent
import android.net.Uri
import androidx.browser.customtabs.CustomTabsIntent
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.*
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.AnnotatedString
import app.lever.mobile.i18n.L
import app.lever.mobile.model.*
import app.lever.mobile.theme.LeverHaptics
import app.lever.mobile.theme.LeverTheme
import kotlinx.coroutines.launch
import java.io.ByteArrayOutputStream
import java.net.URI

// MARK: - Chat File & Web Link Resolution (Aligned with iOS ChatLinkHandling.swift & web chatFileLinks.ts)

@Immutable
data class ChatFileLinkTarget(
    val path: String,
    val line: Int? = null,
    val column: Int? = null,
    val fragment: String = "",
    val isExplicitDirectory: Boolean = false,
    val rawDisplayPath: String = path,
) {
    val isHtml: Boolean
        get() {
            val ext = path.substringAfterLast('.', "").lowercase()
            return ext == "html" || ext == "htm"
        }

    val isImage: Boolean
        get() {
            val ext = path.substringAfterLast('.', "").lowercase()
            return ext in IMAGE_EXTENSIONS
        }

    companion object {
        private val IMAGE_EXTENSIONS = setOf("png", "jpg", "jpeg", "gif", "webp", "bmp", "ico", "svg", "heic", "heif")
    }
}

sealed interface ChatLinkDestination {
    data class Web(val url: String) : ChatLinkDestination
    data class System(val url: String) : ChatLinkDestination
    data class Anchor(val name: String) : ChatLinkDestination
    data class File(val target: ChatFileLinkTarget) : ChatLinkDestination
    data object Unsupported : ChatLinkDestination
}

@Immutable
data class ResolvedWorkspaceTarget(
    val root: WorkspaceRoot,
    val path: String,
    val line: Int? = null,
    val isDirectory: Boolean = false,
)

/**
 * Pure Kotlin chat link & host path resolver (JVM-testable, no Android framework dependency).
 * Mirrors iOS `ChatLinkResolver` in `ChatLinkHandling.swift`.
 */
object ChatLinkResolver {
    private val lineFragmentRegex = Regex("^#?L(\\d+)(?:C(\\d+))?(?:-L?\\d+(?:C\\d+)?)?$", RegexOption.IGNORE_CASE)
    private val colonLineSuffixRegex = Regex(":(\\d+)(?::(\\d+))?(?:-\\d+(?::\\d+)?)?$")
    private val schemePrefixRegex = Regex("^([a-z][a-z\\d+.-]*):", RegexOption.IGNORE_CASE)
    private val windowsDriveRegex = Regex("^[a-z]:[\\\\/]", RegexOption.IGNORE_CASE)

    fun parseLineFragment(fragment: String): Pair<Int, Int?>? {
        val trimmed = fragment.trim()
        if (trimmed.isEmpty()) return null
        val match = lineFragmentRegex.matchEntire(trimmed) ?: return null
        val line = match.groupValues[1].toIntOrNull()?.takeIf { it > 0 } ?: return null
        val col = match.groupValues.getOrNull(2)?.takeIf { it.isNotEmpty() }?.toIntOrNull()
        return line to col
    }

    fun classify(raw: String): ChatLinkDestination {
        val trimmed = raw.trim()
        if (trimmed.isEmpty()) return ChatLinkDestination.Unsupported

        if (trimmed.startsWith("#")) {
            return ChatLinkDestination.Anchor(trimmed.drop(1))
        }
        if (trimmed.startsWith("//")) {
            val candidate = "https:$trimmed"
            return if (hasWebHost(candidate)) ChatLinkDestination.Web(candidate) else ChatLinkDestination.Unsupported
        }

        val lower = trimmed.lowercase()
        if (lower.startsWith("https://") || lower.startsWith("http://")) {
            return if (hasWebHost(trimmed)) ChatLinkDestination.Web(trimmed) else ChatLinkDestination.Unsupported
        }
        if (lower.startsWith("mailto:") || lower.startsWith("tel:") || lower.startsWith("sms:")) {
            return ChatLinkDestination.System(trimmed)
        }
        if (lower.startsWith("javascript:") || lower.startsWith("data:") || lower.startsWith("vbscript:") || lower.startsWith("blob:")) {
            return ChatLinkDestination.Unsupported
        }

        val target = parseFileTarget(trimmed)
        return if (target != null) ChatLinkDestination.File(target) else ChatLinkDestination.Unsupported
    }

    fun parseFileTarget(raw: String): ChatFileLinkTarget? {
        var value = raw.trim()
        if (value.isEmpty() || value.startsWith("?") || value.startsWith("#") || value.startsWith("//")) {
            return null
        }

        var fragment = ""
        val hashIdx = value.indexOf('#')
        if (hashIdx >= 0) {
            fragment = value.substring(hashIdx)
            value = value.substring(0, hashIdx)
        }
        val queryIdx = value.indexOf('?')
        if (queryIdx >= 0) {
            value = value.substring(0, queryIdx)
        }

        val scheme = extractScheme(value)
        var isUrl = false
        when (scheme) {
            "file" -> {
                isUrl = true
                val afterScheme = value.drop("file:".length)
                value = when {
                    afterScheme.startsWith("///") -> afterScheme.drop(2)
                    afterScheme.lowercase().startsWith("//localhost/") -> afterScheme.drop("//localhost".length)
                    afterScheme.startsWith("//") -> return null
                    afterScheme.startsWith("/") -> afterScheme
                    else -> return null
                }
            }
            "sandbox" -> {
                isUrl = true
                var stripped = value.drop("sandbox:".length)
                if (stripped.startsWith("//")) {
                    stripped = stripped.drop(2)
                }
                if (!stripped.startsWith("/")) return null
                value = stripped
            }
            "http", "https" -> return null
        }

        // Single percent-decoding matching iOS `removingPercentEncoding` (keeps %25 -> % once).
        value = decodePercentOnce(value) ?: value

        // Convert /C:/foo to C:/foo when coming from file:///C:/foo
        if (isUrl && value.startsWith("/") && value.length >= 4) {
            val dropped = value.drop(1)
            if (isWindowsDrivePath(dropped)) {
                value = dropped
            }
        }

        // Extract optional :line[:col][-end] suffix
        var suffixLine: Int? = null
        var suffixCol: Int? = null
        val lineMatch = colonLineSuffixRegex.find(value)
        if (lineMatch != null) {
            val parsedLine = lineMatch.groupValues[1].toIntOrNull()
            if (parsedLine != null && parsedLine > 0) {
                suffixLine = parsedLine
                suffixCol = lineMatch.groupValues.getOrNull(2)?.takeIf { it.isNotEmpty() }?.toIntOrNull()
                value = value.substring(0, lineMatch.range.first)
            }
        }

        if (value.isEmpty() || value.startsWith("//") || value.startsWith("\\\\") || hasControlChar(value)) {
            return null
        }

        val absolute = isAbsoluteHostPath(value)
        if (!absolute) {
            val remainingScheme = extractScheme(value)
            if (!remainingScheme.isNullOrEmpty()) return null
        }

        val normalizedSlashes = value.replace('\\', '/')
        val isExplicitDirectory = normalizedSlashes.endsWith("/") && normalizedSlashes.length > 1

        var finalLine = suffixLine
        var finalCol = suffixCol
        var finalFragment = fragment
        if (finalLine == null) {
            val hashLoc = parseLineFragment(fragment)
            if (hashLoc != null) {
                finalLine = hashLoc.first
                finalCol = hashLoc.second
                finalFragment = ""
            }
        }

        return ChatFileLinkTarget(
            path = normalizedSlashes,
            line = finalLine,
            column = finalCol,
            fragment = finalFragment,
            isExplicitDirectory = isExplicitDirectory,
            rawDisplayPath = normalizedSlashes,
        )
    }

    fun resolveWorkspaceTarget(
        target: ChatFileLinkTarget,
        roots: List<WorkspaceRoot>,
        primaryRootId: String?,
    ): ResolvedWorkspaceTarget? {
        if (roots.isEmpty()) return null
        val primaryRoot = roots.firstOrNull { it.id == primaryRootId } ?: roots.first()
        var candidatePath = target.path

        if (candidatePath == "~" || candidatePath.startsWith("~/")) {
            val homePrefix = inferHomePrefix(roots)
            if (homePrefix != null) {
                val tail = if (candidatePath == "~") "" else candidatePath.drop(2)
                candidatePath = if (tail.isEmpty()) homePrefix else "$homePrefix/$tail"
            }
        }

        val normalized = normalizeWorkspacePath(candidatePath, primaryRoot.path) ?: return null
        val isWin = isWindowsDrivePath(normalized)
        val comparable = if (isWin) normalized.lowercase() else normalized

        val sortedRoots = roots.mapNotNull { root ->
            val nr = normalizeWorkspacePath(root.path, null) ?: return@mapNotNull null
            val trimmed = if (nr.length > 1) nr.trimEnd('/') else nr
            val restored = if (nr.startsWith("/") && !trimmed.startsWith("/")) "/$trimmed" else trimmed
            root to restored
        }.sortedByDescending { it.second.length }

        for ((root, normPath) in sortedRoots) {
            val compRoot = if (isWin) normPath.lowercase() else normPath
            if (comparable == compRoot) {
                return ResolvedWorkspaceTarget(root = root, path = ".", line = null, isDirectory = true)
            }
            val prefix = if (compRoot.endsWith("/")) compRoot else "$compRoot/"
            if (comparable.startsWith(prefix) && normalized.length > prefix.length) {
                val rel = normalized.drop(prefix.length)
                return ResolvedWorkspaceTarget(
                    root = root,
                    path = rel,
                    line = if (target.isExplicitDirectory) null else target.line,
                    isDirectory = target.isExplicitDirectory,
                )
            }
        }
        return null
    }

    fun isHostPath(value: String): Boolean =
        value == "~" || value.startsWith("~/") || value.startsWith("~\\") || isAbsoluteHostPath(value)

    fun isHostRootDirectory(hostPath: String): Boolean =
        hostPath == "/" || hostPath == "~" || (hostPath.length == 3 && isWindowsDrivePath(hostPath))

    fun normalizeHostPath(raw: String): String? {
        val trimmed = raw.trim()
        if (trimmed.isEmpty() || trimmed.startsWith("//") || trimmed.startsWith("\\\\") || hasControlChar(trimmed)) {
            return null
        }
        val clean = trimmed.replace('\\', '/')
        if (clean == "~") return "~"
        if (clean.startsWith("~/")) {
            val parts = mutableListOf<String>()
            for (seg in clean.drop(2).split('/')) {
                if (seg.isEmpty() || seg == ".") continue
                if (seg == "..") {
                    if (parts.isEmpty()) return null
                    parts.removeAt(parts.lastIndex)
                } else {
                    parts.add(seg)
                }
            }
            return if (parts.isEmpty()) "~" else "~/${parts.joinToString("/")}"
        }
        if (!isAbsoluteHostPath(clean)) return null
        return normalizeWorkspacePath(clean, null)
    }

    fun resolveHostTarget(target: ChatFileLinkTarget): String? = normalizeHostPath(target.path)

    fun hostParentDirectory(hostPath: String): String {
        val clean = hostPath.replace('\\', '/')
        if (clean == "/" || clean == "~") return clean
        val trimmed = if (clean.length > 1) clean.trimEnd('/') else clean
        val restored = if (clean.startsWith("/") && !trimmed.startsWith("/")) "/$trimmed" else trimmed
        if (isWindowsDrivePath(restored) && restored.length <= 3) {
            return "${restored.take(2)}/"
        }
        val slash = restored.lastIndexOf('/')
        if (slash < 0) return restored
        if (slash == 0) return "/"
        val prefix = restored.substring(0, slash)
        return if (prefix.length == 2 && prefix[1] == ':') "$prefix/" else prefix
    }

    fun joinHostPath(directory: String, child: String): String {
        val cleanDir = directory.replace('\\', '/')
        val cleanChild = child.replace('\\', '/')
        if (isHostPath(cleanChild)) {
            return normalizeHostPath(cleanChild) ?: cleanChild
        }
        val joined = if (cleanDir.endsWith("/")) "$cleanDir$cleanChild" else "$cleanDir/$cleanChild"
        return normalizeHostPath(joined) ?: joined
    }

    /**
     * Resolves a relative link/image inside a Markdown file located at `docPath` within `docRoot`.
     * - For host documents, allows `../` traversal (up to root) and returns a normalized host path.
     * - For workspace documents, keeps relative traversal bounded inside the workspace root and
     *   resolves leading `/` against the workspace root (GitHub Markdown convention).
     */
    fun resolveDocumentRelativePath(docRoot: WorkspaceRoot, docPath: String, rawTarget: String): String? {
        val target = parseFileTarget(rawTarget) ?: return null
        val path = target.path
        if (docRoot.isHost) {
            if (isHostPath(path)) return normalizeHostPath(path)
            val baseDir = hostParentDirectory(docPath)
            return joinHostPath(baseDir, path)
        }
        if (isHostPath(path)) {
            // Check if an explicit absolute link points inside docRoot; otherwise return host path as-is.
            val matched = resolveWorkspaceTarget(target, listOf(docRoot), docRoot.id)
            if (matched != null) return matched.path
            // Leading `/` without file:// scheme in a workspace doc is workspace-root-relative unless it's a ~/ or drive path or file:// URL.
            val trimmedRaw = rawTarget.trim().lowercase()
            val explicitHost = trimmedRaw.startsWith("file:") || trimmedRaw.startsWith("sandbox:") ||
                path == "~" || path.startsWith("~/") || isWindowsDrivePath(path)
            if (explicitHost) return normalizeHostPath(path)
        }
        val parts = mutableListOf<String>()
        if (!path.startsWith("/")) {
            val cleanDoc = docPath.replace('\\', '/').trimStart('/')
            val slash = cleanDoc.lastIndexOf('/')
            if (slash > 0) {
                for (seg in cleanDoc.substring(0, slash).split('/')) {
                    if (seg.isNotEmpty() && seg != ".") parts.add(seg)
                }
            }
        }
        for (seg in path.split('/')) {
            if (seg.isEmpty() || seg == ".") continue
            if (seg == "..") {
                if (parts.isEmpty()) return null
                parts.removeAt(parts.lastIndex)
            } else {
                parts.add(seg)
            }
        }
        return if (parts.isEmpty()) null else parts.joinToString("/")
    }

    fun hostBreadcrumbs(directory: String): List<Pair<String, String>> {
        val clean = directory.replace('\\', '/')
        if (clean == "~" || clean.startsWith("~/")) {
            val crumbs = mutableListOf("~" to "~")
            var acc = "~"
            val tail = if (clean == "~") "" else clean.drop(2)
            for (seg in tail.split('/').filter { it.isNotEmpty() }) {
                acc = "$acc/$seg"
                crumbs.add(seg to acc)
            }
            return crumbs
        }
        if (clean.length >= 2 && clean[1] == ':') {
            val drive = "${clean.take(2)}/"
            val crumbs = mutableListOf(drive to drive)
            var acc = clean.take(2)
            for (seg in clean.drop(2).split('/').filter { it.isNotEmpty() }) {
                acc = "$acc/$seg"
                crumbs.add(seg to acc)
            }
            return crumbs
        }
        val crumbs = mutableListOf("/" to "/")
        var acc = ""
        for (seg in clean.split('/').filter { it.isNotEmpty() }) {
            acc = "$acc/$seg"
            crumbs.add(seg to acc)
        }
        return crumbs
    }

    private fun hasWebHost(url: String): Boolean =
        runCatching { !URI(url).host.isNullOrBlank() }.getOrDefault(false)

    private fun extractScheme(value: String): String? =
        schemePrefixRegex.find(value)?.groupValues?.getOrNull(1)?.lowercase()

    private fun isWindowsDrivePath(value: String): Boolean =
        windowsDriveRegex.containsMatchIn(value)

    private fun isAbsoluteHostPath(value: String): Boolean =
        value.startsWith("/") || value.startsWith("\\") || isWindowsDrivePath(value)

    private fun hasControlChar(value: String): Boolean =
        value.any { it.code < 0x20 || it.code == 0x7F }

    private fun inferHomePrefix(roots: List<WorkspaceRoot>): String? {
        for (root in roots) {
            val norm = root.path.replace('\\', '/')
            if (norm.startsWith("/Users/") || norm.startsWith("/home/")) {
                val parts = norm.split('/').filter { it.isNotEmpty() }
                if (parts.size >= 2) return "/${parts[0]}/${parts[1]}"
            }
        }
        return null
    }

    private fun normalizeWorkspacePath(target: String, cwd: String?): String? {
        val cleanTarget = target.replace('\\', '/')
        val abs = isAbsoluteHostPath(cleanTarget)
        if (!abs && cwd.isNullOrEmpty()) return null
        val combined = if (abs) cleanTarget else "${cwd!!.replace('\\', '/')}/$cleanTarget"

        var drive = ""
        var body = combined
        if (isWindowsDrivePath(combined)) {
            drive = combined.take(2)
            body = combined.drop(2)
        }

        val parts = mutableListOf<String>()
        for (seg in body.split('/')) {
            if (seg.isEmpty() || seg == ".") continue
            if (seg == "..") {
                if (parts.isEmpty()) return null
                parts.removeAt(parts.lastIndex)
            } else {
                parts.add(seg)
            }
        }
        if (drive.isNotEmpty()) {
            return "$drive/${parts.joinToString("/")}"
        }
        return "${if (combined.startsWith("/")) "/" else ""}${parts.joinToString("/")}"
    }

    private fun decodePercentOnce(input: String): String? {
        if ('%' !in input) return input
        val out = ByteArrayOutputStream(input.length)
        var i = 0
        while (i < input.length) {
            val c = input[i]
            if (c == '%' && i + 2 < input.length) {
                val hi = input[i + 1].digitToIntOrNull(16)
                val lo = input[i + 2].digitToIntOrNull(16)
                if (hi != null && lo != null) {
                    out.write((hi shl 4) or lo)
                    i += 3
                    continue
                }
                return null
            }
            val bytes = c.toString().toByteArray(Charsets.UTF_8)
            out.write(bytes)
            i++
        }
        return out.toString(Charsets.UTF_8.name())
    }
}

// MARK: - Compose Ambient Link & Media Contexts

@Immutable
data class ChatLinkContext(
    val device: DeviceInfo?,
    val agentId: String,
    val agentRoots: List<WorkspaceRoot>,
    val primaryRootId: String?,
)

@Immutable
data class ChatMediaContext(
    val device: DeviceInfo? = null,
    val agentId: String? = null,
    val roots: List<WorkspaceRoot> = emptyList(),
    val primaryRootId: String? = null,
    val runId: String? = null,
    val docRoot: WorkspaceRoot? = null,
    val docPath: String? = null,
) {
    val canAccessWorkspace: Boolean
        get() = device != null && NodeAction.WORKSPACE.unavailableReason(device) == null
}

val LocalChatLinkHandler = staticCompositionLocalOf<((String) -> Unit)?> { null }
val LocalChatMediaContext = staticCompositionLocalOf<ChatMediaContext?> { null }

internal fun openExternalWebUrl(context: Context, url: String) {
    val uri = runCatching { Uri.parse(url) }.getOrNull() ?: return
    val scheme = uri.scheme?.lowercase()
    if (scheme != "http" && scheme != "https") return
    runCatching {
        CustomTabsIntent.Builder().build().launchUrl(context, uri)
    }.onFailure {
        runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, uri)) }
    }
}

internal fun openSystemUrl(context: Context, url: String) {
    val uri = runCatching { Uri.parse(url) }.getOrNull() ?: return
    runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, uri)) }
}

private data class UnopenableLinkNotice(
    val title: String,
    val message: String,
    val copyablePath: String? = null,
)

@Composable
fun ProvideChatLinkHandling(
    linkContext: ChatLinkContext,
    onOpenWorkspace: (
        device: DeviceInfo,
        agentId: String,
        roots: List<WorkspaceRoot>,
        primaryRootId: String?,
        destination: InitialWorkspaceDestination,
    ) -> Unit,
    content: @Composable () -> Unit,
) {
    val androidContext = LocalContext.current
    val clipboard = LocalClipboardManager.current
    val view = LocalView.current
    val colors = LeverTheme.colors
    val scope = rememberCoroutineScope()
    val latestLinkContext by rememberUpdatedState(linkContext)
    val latestOpenWorkspace by rememberUpdatedState(onOpenWorkspace)
    var notice by remember { mutableStateOf<UnopenableLinkNotice?>(null) }

    val mediaContext = remember(
        linkContext.device,
        linkContext.agentId,
        linkContext.agentRoots,
        linkContext.primaryRootId,
    ) {
        ChatMediaContext(
            device = linkContext.device,
            agentId = linkContext.agentId,
            roots = linkContext.agentRoots,
            primaryRootId = linkContext.primaryRootId,
        )
    }

    val handler: (String) -> Unit = remember(androidContext, view, scope) {
        { rawUrl ->
            when (val dest = ChatLinkResolver.classify(rawUrl)) {
                is ChatLinkDestination.Web -> {
                    LeverHaptics.light(view)
                    openExternalWebUrl(androidContext, dest.url)
                }
                is ChatLinkDestination.System -> {
                    openSystemUrl(androidContext, dest.url)
                }
                is ChatLinkDestination.Anchor, ChatLinkDestination.Unsupported -> Unit
                is ChatLinkDestination.File -> {
                    LeverHaptics.light(view)
                    val ctx = latestLinkContext
                    val target = dest.target
                    val reason = NodeAction.WORKSPACE.unavailableReason(ctx.device)
                    if (reason != null || ctx.device == null) {
                        notice = UnopenableLinkNotice(
                            title = L("无法打开文件", "Unable to Open File"),
                            message = "${reason ?: L("目标设备不可用", "Target device is unavailable")}\n\n${target.rawDisplayPath}",
                            copyablePath = target.rawDisplayPath,
                        )
                    } else {
                        val device = ctx.device
                        val direct = ChatLinkResolver.resolveWorkspaceTarget(
                            target = target,
                            roots = ctx.agentRoots,
                            primaryRootId = ctx.primaryRootId,
                        )
                        if (direct != null) {
                            latestOpenWorkspace(
                                device,
                                ctx.agentId,
                                ctx.agentRoots,
                                ctx.primaryRootId,
                                direct.toInitialDestination(target),
                            )
                        } else {
                            scope.launch {
                                runCatching {
                                    WorkspaceAPI.fetchRoots(device.id, ctx.agentId)
                                }.onSuccess { (freshRoots, freshPrimary) ->
                                    val matched = ChatLinkResolver.resolveWorkspaceTarget(
                                        target = target,
                                        roots = freshRoots,
                                        primaryRootId = freshPrimary,
                                    )
                                    val hostPath = ChatLinkResolver.resolveHostTarget(target)
                                    when {
                                        matched != null -> latestOpenWorkspace(
                                            device,
                                            ctx.agentId,
                                            freshRoots,
                                            freshPrimary,
                                            matched.toInitialDestination(target),
                                        )
                                        hostPath != null && device.supportsHostFiles -> {
                                            val wsDest = if (target.isExplicitDirectory || ChatLinkResolver.isHostRootDirectory(hostPath)) {
                                                InitialWorkspaceDestination.HostDirectory(path = hostPath)
                                            } else {
                                                InitialWorkspaceDestination.HostFile(
                                                    path = hostPath,
                                                    highlightLine = target.line,
                                                    preferHtmlPreview = target.isHtml,
                                                )
                                            }
                                            latestOpenWorkspace(device, ctx.agentId, freshRoots, freshPrimary, wsDest)
                                        }
                                        hostPath != null -> {
                                            notice = UnopenableLinkNotice(
                                                title = L("需要升级电脑端", "Desktop Update Required"),
                                                message = "${L("该文件位于当前 Agent 的允许工作区之外，请先将电脑端 Lever 升级到最新版本后即可只读预览。", "This file is outside the agent's workspace. Update Lever Desktop to the latest version to preview it read-only.")}\n\n${target.rawDisplayPath}",
                                                copyablePath = target.rawDisplayPath,
                                            )
                                        }
                                        else -> {
                                            notice = UnopenableLinkNotice(
                                                title = L("路径不在工作区内", "Path Outside Workspace"),
                                                message = "${L("该文件位于当前 Agent 的允许工作区之外，手机端暂不支持直接读取。", "This file is outside the agent's allowed workspace and cannot be read from mobile.")}\n\n${target.rawDisplayPath}",
                                                copyablePath = target.rawDisplayPath,
                                            )
                                        }
                                    }
                                }.onFailure { err ->
                                    notice = UnopenableLinkNotice(
                                        title = L("无法打开文件", "Unable to Open File"),
                                        message = "${err.message ?: L("请稍后重试", "Please try again later")}\n\n${target.rawDisplayPath}",
                                        copyablePath = target.rawDisplayPath,
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    CompositionLocalProvider(
        LocalChatLinkHandler provides handler,
        LocalChatMediaContext provides mediaContext,
    ) {
        content()
    }

    notice?.let { current ->
        AlertDialog(
            onDismissRequest = { notice = null },
            containerColor = colors.surface,
            titleContentColor = colors.inkPrimary,
            textContentColor = colors.inkSecondary,
            title = { Text(current.title) },
            text = { Text(current.message) },
            dismissButton = {
                val path = current.copyablePath
                if (!path.isNullOrEmpty()) {
                    TextButton(
                        onClick = {
                            clipboard.setText(AnnotatedString(path))
                            LeverHaptics.light(view)
                            notice = null
                        },
                    ) {
                        Text(L("复制路径", "Copy Path"), color = colors.inkSecondary)
                    }
                }
            },
            confirmButton = {
                TextButton(onClick = { notice = null }) {
                    Text(L("好", "OK"), color = colors.inkPrimary)
                }
            },
        )
    }
}

private fun ResolvedWorkspaceTarget.toInitialDestination(target: ChatFileLinkTarget): InitialWorkspaceDestination =
    if (isDirectory) {
        InitialWorkspaceDestination.Directory(root = root, path = path)
    } else {
        InitialWorkspaceDestination.File(
            root = root,
            path = path,
            highlightLine = line,
            preferHtmlPreview = target.isHtml,
        )
    }
