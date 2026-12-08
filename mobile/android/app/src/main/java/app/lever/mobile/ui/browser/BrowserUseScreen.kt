package app.lever.mobile.ui.browser

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.ArrowForward
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.lever.mobile.model.DeviceInfo
import app.lever.mobile.model.NodeAction
import app.lever.mobile.theme.LeverHaptics
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.MonoCodeFamily
import app.lever.mobile.theme.iosPressClickable
import kotlinx.coroutines.delay
import java.net.URI
import kotlin.math.abs
import kotlin.math.hypot
import kotlin.math.roundToInt

/**
 * Fullscreen native Android Shared Host Browser live view & takeover screen,
 * mirroring iOS BrowserUseSheetView.swift.
 */
@Composable
fun BrowserUseScreen(
    device: DeviceInfo,
    onClose: () -> Unit,
) {
    val colors = LeverTheme.colors
    val view = LocalView.current
    val clipboard = LocalClipboardManager.current
    val client = remember { RemoteBrowserClient() }
    val state by client.uiState.collectAsState()

    var urlDraft by remember { mutableStateOf("") }
    var editingUrl by remember { mutableStateOf(false) }
    var inputText by remember { mutableStateOf("") }
    var showKeyboardBar by remember { mutableStateOf(false) }
    var reconnectToken by remember { mutableIntStateOf(0) }

    BackHandler { onClose() }

    LaunchedEffect(device.id) {
        client.refreshStatus(device.id)
        while (true) {
            delay(4_000)
            client.refreshStatus(device.id, silent = true)
        }
    }

    LaunchedEffect(state.currentUrl) {
        if (!editingUrl) {
            urlDraft = state.currentUrl
        }
    }

    LaunchedEffect(state.isHumanControlled) {
        if (!state.isHumanControlled) {
            showKeyboardBar = false
        }
    }

    val activeTabId = state.activeTabId
    val streamEnabled = state.status?.enabled == true && state.status?.running == true && activeTabId.isNotEmpty()
    DisposableEffect(device.id, activeTabId, streamEnabled, reconnectToken) {
        if (streamEnabled) {
            client.connectStream(device.id, activeTabId)
        }
        onDispose {
            client.disconnectStream()
        }
    }

    val unavailableReason = NodeAction.BROWSER.unavailableReason(device)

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
                .background(colors.surface)
                .padding(horizontal = 10.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            IconButton(onClick = onClose, modifier = Modifier.size(34.dp)) {
                Icon(Icons.Outlined.Close, contentDescription = "关闭共享浏览器", tint = colors.inkPrimary)
            }
            Column(modifier = Modifier.weight(1f)) {
                Text(
                    text = "共享浏览器 · ${device.name.ifBlank { device.id }}",
                    color = colors.inkPrimary,
                    fontSize = 14.sp,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (state.status?.running == true) {
                    Text(
                        text = if (state.isHumanControlled) "人工接管中" else "Agent 控制中",
                        color = if (state.isHumanControlled) Color(0xFFD97706) else colors.runningEmerald,
                        fontSize = 11.sp,
                    )
                }
            }

            if (state.status?.running == true) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                    modifier = Modifier
                        .clip(RoundedCornerShape(18.dp))
                        .background(if (state.isHumanControlled) colors.inkPrimary else colors.surfaceInset)
                        .border(0.5.dp, colors.hairline, RoundedCornerShape(18.dp))
                        .iosPressClickable(enabled = !state.isBusy) {
                            LeverHaptics.light(view)
                            client.setOwner(device.id, !state.isHumanControlled)
                        }
                        .padding(horizontal = 11.dp, vertical = 6.dp),
                ) {
                    Icon(
                        imageVector = if (state.isHumanControlled) Icons.Outlined.SmartToy else Icons.Outlined.PanTool,
                        contentDescription = null,
                        tint = if (state.isHumanControlled) colors.canvas else colors.inkPrimary,
                        modifier = Modifier.size(14.dp),
                    )
                    Text(
                        text = if (state.isHumanControlled) "交还 Agent" else "接管操作",
                        color = if (state.isHumanControlled) colors.canvas else colors.inkPrimary,
                        fontSize = 12.sp,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            } else {
                IconButton(
                    onClick = { client.refreshStatus(device.id) },
                    enabled = !state.isLoadingStatus && !state.isBusy,
                    modifier = Modifier.size(34.dp),
                ) {
                    Icon(Icons.Outlined.Refresh, contentDescription = "刷新", tint = colors.inkPrimary, modifier = Modifier.size(18.dp))
                }
            }
        }
        HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)

        when {
            unavailableReason != null -> {
                BrowserEmptyState(
                    title = "当前不可用",
                    detail = unavailableReason,
                )
            }
            state.isLoadingStatus && state.status == null -> {
                Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                    Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        CircularProgressIndicator(modifier = Modifier.size(22.dp), strokeWidth = 2.dp, color = colors.inkSecondary)
                        Text("正在连接共享浏览器…", color = colors.inkTertiary, fontSize = 13.sp)
                    }
                }
            }
            state.statusError != null && state.status == null -> {
                BrowserEmptyState(
                    title = "无法获取状态",
                    detail = state.statusError!!,
                    actionLabel = "重试",
                    onAction = { client.refreshStatus(device.id) },
                )
            }
            state.status?.available == false -> {
                BrowserEmptyState(
                    title = "宿主未检测到 Chrome",
                    detail = "请先在「${device.name}」安装 Google Chrome 或 Chromium 后再启用共享浏览器。",
                    actionLabel = "重新检测",
                    onAction = { client.refreshStatus(device.id) },
                )
            }
            state.status?.enabled == false -> {
                BrowserEmptyState(
                    title = "内置共享浏览器未开启",
                    detail = "请先在「${device.name}」的「设置 → 浏览器与桌面」中开启内置共享浏览器。",
                    actionLabel = "重新检测",
                    onAction = { client.refreshStatus(device.id) },
                )
            }
            state.status?.running == false -> {
                BrowserEmptyState(
                    title = "共享浏览器待命中",
                    detail = "现在启动即可提前登录网站，或等待 Agent 首次调用时自动拉起。",
                    actionLabel = if (state.isBusy) "正在启动…" else "启动浏览器",
                    actionEnabled = !state.isBusy,
                    onAction = { client.startBrowser(device.id) },
                )
            }
            else -> {
                // Navigation + Address Bar
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .background(colors.surface)
                        .padding(horizontal = 8.dp, vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    IconButton(
                        onClick = { client.sendBack() },
                        enabled = state.isConnected && state.isHumanControlled,
                        modifier = Modifier.size(30.dp),
                    ) {
                        Icon(
                            Icons.AutoMirrored.Outlined.ArrowBack,
                            contentDescription = "后退",
                            tint = if (state.isConnected && state.isHumanControlled) colors.inkPrimary else colors.inkTertiary,
                            modifier = Modifier.size(16.dp),
                        )
                    }
                    IconButton(
                        onClick = { client.sendForward() },
                        enabled = state.isConnected && state.isHumanControlled,
                        modifier = Modifier.size(30.dp),
                    ) {
                        Icon(
                            Icons.AutoMirrored.Outlined.ArrowForward,
                            contentDescription = "前进",
                            tint = if (state.isConnected && state.isHumanControlled) colors.inkPrimary else colors.inkTertiary,
                            modifier = Modifier.size(16.dp),
                        )
                    }
                    IconButton(
                        onClick = {
                            if (state.isConnected) client.sendReload() else reconnectToken++
                        },
                        modifier = Modifier.size(30.dp),
                    ) {
                        Icon(Icons.Outlined.Refresh, contentDescription = "刷新", tint = colors.inkPrimary, modifier = Modifier.size(16.dp))
                    }

                    Box(
                        modifier = Modifier
                            .weight(1f)
                            .clip(RoundedCornerShape(8.dp))
                            .background(colors.surfaceInset)
                            .padding(horizontal = 8.dp, vertical = 6.dp),
                    ) {
                        if (urlDraft.isEmpty()) {
                            Text(
                                text = if (state.isHumanControlled) "输入网址并前往" else "只读模式（点右上角接管）",
                                color = colors.inkTertiary,
                                fontSize = 12.sp,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        BasicTextField(
                            value = urlDraft,
                            onValueChange = {
                                if (state.isHumanControlled) {
                                    editingUrl = true
                                    urlDraft = it
                                }
                            },
                            readOnly = !state.isHumanControlled,
                            singleLine = true,
                            textStyle = TextStyle(
                                color = colors.inkPrimary,
                                fontSize = 12.sp,
                                fontFamily = MonoCodeFamily,
                            ),
                            cursorBrush = SolidColor(colors.inkPrimary),
                            keyboardOptions = KeyboardOptions(imeAction = ImeAction.Go),
                            keyboardActions = KeyboardActions(onGo = {
                                editingUrl = false
                                if (state.isHumanControlled) {
                                    client.sendNavigate(urlDraft)
                                }
                            }),
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }

                    IconButton(
                        onClick = {
                            LeverHaptics.light(view)
                            client.sendResize(!state.isMobileViewport)
                        },
                        enabled = state.isConnected && state.isHumanControlled,
                        modifier = Modifier.size(30.dp),
                    ) {
                        Icon(
                            imageVector = if (state.isMobileViewport) Icons.Outlined.Smartphone else Icons.Outlined.DesktopMac,
                            contentDescription = "切换视口",
                            tint = if (state.isConnected && state.isHumanControlled) colors.inkPrimary else colors.inkTertiary,
                            modifier = Modifier.size(16.dp),
                        )
                    }

                    if (state.isHumanControlled) {
                        IconButton(
                            onClick = {
                                LeverHaptics.light(view)
                                showKeyboardBar = !showKeyboardBar
                            },
                            enabled = state.isConnected,
                            modifier = Modifier.size(30.dp),
                        ) {
                            Icon(
                                imageVector = Icons.Outlined.Keyboard,
                                contentDescription = "键盘输入",
                                tint = if (showKeyboardBar) colors.inkPrimary else colors.inkSecondary,
                                modifier = Modifier.size(17.dp),
                            )
                        }
                    }
                }
                HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)

                // Tab Strip
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .background(colors.surfaceInset)
                        .horizontalScroll(rememberScrollState())
                        .padding(horizontal = 8.dp, vertical = 5.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    state.tabs.forEach { tab ->
                        val active = tab.id == activeTabId
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(5.dp),
                            modifier = Modifier
                                .clip(RoundedCornerShape(7.dp))
                                .background(if (active) colors.canvas else Color.Transparent)
                                .border(0.5.dp, if (active) colors.hairline else Color.Transparent, RoundedCornerShape(7.dp))
                                .iosPressClickable {
                                    LeverHaptics.light(view)
                                    client.selectTab(tab.id)
                                }
                                .padding(horizontal = 8.dp, vertical = 4.dp),
                        ) {
                            if (tab.owner == "human") {
                                Box(
                                    modifier = Modifier
                                        .size(6.dp)
                                        .clip(CircleShape)
                                        .background(Color(0xFFD97706)),
                                )
                            }
                            Text(
                                text = browserTabTitle(tab),
                                color = if (active) colors.inkPrimary else colors.inkSecondary,
                                fontSize = 11.5.sp,
                                fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.widthIn(max = 140.dp),
                            )
                            Icon(
                                imageVector = Icons.Outlined.Close,
                                contentDescription = "关闭标签页",
                                tint = colors.inkTertiary,
                                modifier = Modifier
                                    .size(12.dp)
                                    .iosPressClickable {
                                        LeverHaptics.light(view)
                                        client.closeTab(device.id, tab.id)
                                    },
                            )
                        }
                    }
                    IconButton(
                        onClick = {
                            LeverHaptics.light(view)
                            client.createTab(device.id)
                        },
                        enabled = !state.isBusy,
                        modifier = Modifier.size(26.dp),
                    ) {
                        Icon(Icons.Outlined.Add, contentDescription = "新标签页", tint = colors.inkSecondary, modifier = Modifier.size(15.dp))
                    }
                }

                // Error / Status Banner
                if (state.streamError != null) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .background(colors.surface)
                            .padding(horizontal = 12.dp, vertical = 5.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        Text(
                            text = state.streamError!!,
                            color = colors.unreadRed,
                            fontSize = 11.5.sp,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        Icon(
                            Icons.Outlined.Close,
                            contentDescription = "关闭提示",
                            tint = colors.inkTertiary,
                            modifier = Modifier
                                .size(14.dp)
                                .iosPressClickable { client.clearStreamError() },
                        )
                    }
                }
                HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)

                // Live Interactive Viewport Canvas
                var boxSize by remember { mutableStateOf(IntSize.Zero) }
                val latestState by rememberUpdatedState(state)
                var lastTapAt by remember { mutableLongStateOf(0L) }
                var lastTapX by remember { mutableIntStateOf(0) }
                var lastTapY by remember { mutableIntStateOf(0) }

                Box(
                    modifier = Modifier
                        .weight(1f)
                        .fillMaxWidth()
                        .background(Color(0xFF0A0A0C))
                        .padding(6.dp),
                    contentAlignment = Alignment.Center,
                ) {
                    val frame = state.frame
                    if (frame != null) {
                        val aspect = state.viewportWidth.toFloat() / state.viewportHeight.coerceAtLeast(1).toFloat()
                        Image(
                            bitmap = frame,
                            contentDescription = "共享浏览器画面",
                            contentScale = ContentScale.Fit,
                            modifier = Modifier
                                .aspectRatio(aspect, matchHeightConstraintsFirst = false)
                                .fillMaxSize()
                                .clip(RoundedCornerShape(6.dp))
                                .onSizeChanged { boxSize = it }
                                .pointerInput(Unit) {
                                    awaitEachGesture {
                                        val down = awaitFirstDown(requireUnconsumed = false)
                                        val start = down.position
                                        var prev = start
                                        var scrolled = false
                                        while (true) {
                                            val event = awaitPointerEvent()
                                            val change = event.changes.firstOrNull() ?: break
                                            val cur = change.position
                                            val curState = latestState
                                            if (!change.pressed) {
                                                if (!scrolled && curState.isHumanControlled && curState.isConnected && boxSize.width > 0 && boxSize.height > 0) {
                                                    val vx = ((cur.x / boxSize.width) * curState.viewportWidth).roundToInt().coerceIn(0, curState.viewportWidth)
                                                    val vy = ((cur.y / boxSize.height) * curState.viewportHeight).roundToInt().coerceIn(0, curState.viewportHeight)
                                                    val now = System.currentTimeMillis()
                                                    val isDouble = (now - lastTapAt) < 320L && hypot((vx - lastTapX).toDouble(), (vy - lastTapY).toDouble()) < 28.0
                                                    lastTapAt = now
                                                    lastTapX = vx
                                                    lastTapY = vy
                                                    LeverHaptics.light(view)
                                                    client.sendTap(vx, vy, if (isDouble) 2 else 1)
                                                }
                                                break
                                            }
                                            if (curState.isHumanControlled && curState.isConnected && boxSize.width > 0 && boxSize.height > 0) {
                                                val dist = hypot((cur.x - start.x).toDouble(), (cur.y - start.y).toDouble())
                                                if (dist >= 12.0) scrolled = true
                                                if (scrolled) {
                                                    val scaleX = curState.viewportWidth.toFloat() / boxSize.width
                                                    val scaleY = curState.viewportHeight.toFloat() / boxSize.height
                                                    val dx = ((prev.x - cur.x) * scaleX * 1.4f).roundToInt()
                                                    val dy = ((prev.y - cur.y) * scaleY * 1.4f).roundToInt()
                                                    if (abs(dx) >= 1 || abs(dy) >= 1) {
                                                        val vx = (cur.x * scaleX).roundToInt().coerceIn(0, curState.viewportWidth)
                                                        val vy = (cur.y * scaleY).roundToInt().coerceIn(0, curState.viewportHeight)
                                                        client.sendWheel(vx, vy, dx, dy)
                                                    }
                                                }
                                            }
                                            prev = cur
                                        }
                                    }
                                },
                        )
                    } else {
                        Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            CircularProgressIndicator(modifier = Modifier.size(22.dp), strokeWidth = 2.dp, color = Color.White.copy(alpha = 0.75f))
                            Text(
                                text = if (state.isConnecting) "正在加载实时画面…" else "等待画面帧…",
                                color = Color.White.copy(alpha = 0.75f),
                                fontSize = 12.5.sp,
                            )
                        }
                    }

                    if (!state.isConnected && !state.isConnecting) {
                        Text(
                            text = "重新连接画面",
                            color = colors.inkPrimary,
                            fontSize = 13.sp,
                            fontWeight = FontWeight.Medium,
                            modifier = Modifier
                                .clip(RoundedCornerShape(20.dp))
                                .background(colors.surface)
                                .border(0.5.dp, colors.hairline, RoundedCornerShape(20.dp))
                                .iosPressClickable { reconnectToken++ }
                                .padding(horizontal = 14.dp, vertical = 8.dp),
                        )
                    }
                }

                // Bottom Keyboard Input Bar (Human Takeover)
                if (state.isHumanControlled && showKeyboardBar) {
                    HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .background(colors.surface)
                            .padding(horizontal = 10.dp, vertical = 8.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Box(
                                modifier = Modifier
                                    .weight(1f)
                                    .clip(RoundedCornerShape(9.dp))
                                    .background(colors.surfaceInset)
                                    .padding(horizontal = 10.dp, vertical = 8.dp),
                            ) {
                                if (inputText.isEmpty()) {
                                    Text("输入文字、密码或验证码并发送…", color = colors.inkTertiary, fontSize = 13.sp)
                                }
                                BasicTextField(
                                    value = inputText,
                                    onValueChange = { inputText = it },
                                    singleLine = true,
                                    textStyle = TextStyle(color = colors.inkPrimary, fontSize = 13.sp),
                                    cursorBrush = SolidColor(colors.inkPrimary),
                                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Send),
                                    keyboardActions = KeyboardActions(onSend = {
                                        if (inputText.isNotEmpty() && state.isConnected) {
                                            client.sendText(inputText)
                                            inputText = ""
                                        }
                                    }),
                                    modifier = Modifier.fillMaxWidth(),
                                )
                            }
                            Text(
                                text = "发送",
                                color = colors.canvas,
                                fontSize = 12.5.sp,
                                fontWeight = FontWeight.SemiBold,
                                modifier = Modifier
                                    .clip(RoundedCornerShape(9.dp))
                                    .background(if (inputText.isNotEmpty() && state.isConnected) colors.inkPrimary else colors.inkTertiary)
                                    .iosPressClickable(enabled = inputText.isNotEmpty() && state.isConnected) {
                                        client.sendText(inputText)
                                        inputText = ""
                                    }
                                    .padding(horizontal = 12.dp, vertical = 8.dp),
                            )
                        }

                        Row(horizontalArrangement = Arrangement.spacedBy(6.dp), modifier = Modifier.fillMaxWidth()) {
                            QuickBrowserKey("Enter", Modifier.weight(1f), state.isConnected) {
                                client.sendKey("Enter", "Enter", 13, "\r")
                            }
                            QuickBrowserKey("⌫", Modifier.weight(1f), state.isConnected) {
                                client.sendKey("Backspace", "Backspace", 8)
                            }
                            QuickBrowserKey("Tab", Modifier.weight(1f), state.isConnected) {
                                client.sendKey("Tab", "Tab", 9)
                            }
                            QuickBrowserKey("Esc", Modifier.weight(1f), state.isConnected) {
                                client.sendKey("Escape", "Escape", 27)
                            }
                            QuickBrowserKey("粘贴", Modifier.weight(1f), state.isConnected) {
                                val clip = clipboard.getText()?.text
                                if (!clip.isNullOrEmpty()) client.sendText(clip)
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun QuickBrowserKey(
    label: String,
    modifier: Modifier,
    enabled: Boolean,
    onClick: () -> Unit,
) {
    val colors = LeverTheme.colors
    Box(
        contentAlignment = Alignment.Center,
        modifier = modifier
            .clip(RoundedCornerShape(7.dp))
            .background(colors.surfaceInset)
            .iosPressClickable(enabled = enabled, onClick = onClick)
            .padding(vertical = 6.dp),
    ) {
        Text(
            text = label,
            color = if (enabled) colors.inkPrimary else colors.inkTertiary,
            fontSize = 12.sp,
            fontWeight = FontWeight.Medium,
        )
    }
}

@Composable
private fun BrowserEmptyState(
    title: String,
    detail: String,
    actionLabel: String? = null,
    actionEnabled: Boolean = true,
    onAction: (() -> Unit)? = null,
) {
    val colors = LeverTheme.colors
    Box(modifier = Modifier.fillMaxSize().padding(24.dp), contentAlignment = Alignment.Center) {
        Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Icon(Icons.Outlined.Language, contentDescription = null, tint = colors.inkSecondary, modifier = Modifier.size(30.dp))
            Text(title, color = colors.inkPrimary, fontSize = 16.sp, fontWeight = FontWeight.SemiBold)
            Text(detail, color = colors.inkSecondary, fontSize = 13.sp, textAlign = TextAlign.Center)
            if (actionLabel != null && onAction != null) {
                Spacer(Modifier.height(4.dp))
                Text(
                    text = actionLabel,
                    color = colors.canvas,
                    fontSize = 13.5.sp,
                    fontWeight = FontWeight.Medium,
                    modifier = Modifier
                        .clip(RoundedCornerShape(10.dp))
                        .background(if (actionEnabled) colors.inkPrimary else colors.inkTertiary)
                        .iosPressClickable(enabled = actionEnabled, onClick = onAction)
                        .padding(horizontal = 20.dp, vertical = 10.dp),
                )
            }
        }
    }
}

private fun browserTabTitle(tab: BrowserUseTab): String {
    val trimmed = tab.title.trim()
    if (trimmed.isNotEmpty()) return trimmed
    if (tab.url.isNotEmpty() && tab.url != "about:blank") {
        val host = runCatching { URI(tab.url).host }.getOrNull()
        if (!host.isNullOrEmpty()) return host
    }
    return "新标签页"
}
