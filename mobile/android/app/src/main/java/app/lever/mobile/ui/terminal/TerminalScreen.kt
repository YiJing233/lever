package app.lever.mobile.ui.terminal

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.lever.mobile.theme.LeverHaptics
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.MonoCodeFamily
import app.lever.mobile.theme.iosPressClickable

/**
 * Fullscreen native remote PTY terminal mirroring iOS TerminalSheetView.swift:
 * - Monochrome dark terminal surface with adjustable monospace font size
 * - Sticky Ctrl toggle + Esc / Tab / Arrow keys / Paste / Hide Keyboard accessory bar
 * - Live command input & immediate single-character / control-sequence transmission
 */
@Composable
fun TerminalScreen(
    deviceId: String,
    deviceName: String,
    agentId: String,
    sessionId: String?,
    onClose: () -> Unit,
) {
    val colors = LeverTheme.colors
    val view = LocalView.current
    val clipboard = LocalClipboardManager.current
    val keyboard = LocalSoftwareKeyboardController.current

    val client = remember { RemoteTerminalClient() }
    val state by client.uiState.collectAsState()
    val listState = rememberLazyListState()

    var fontSizeSp by remember { mutableFloatStateOf(12.5f) }
    var ctrlSticky by remember { mutableStateOf(false) }
    var commandLine by remember { mutableStateOf("") }

    BackHandler { onClose() }

    DisposableEffect(deviceId, agentId, sessionId) {
        client.connect(deviceId, agentId, sessionId)
        onDispose { client.disconnect() }
    }

    LaunchedEffect(state.lines.size) {
        if (state.lines.isNotEmpty()) {
            listState.scrollToItem(state.lines.lastIndex)
        }
    }

    val termBg = if (colors.isDark) Color(0xFF0A0A0C) else Color(0xFF111114)
    val termFg = Color(0xFFF4F4F6)

    Column(
        modifier = Modifier
            .fillMaxSize()
            .background(termBg)
            .statusBarsPadding()
            .navigationBarsPadding()
            .imePadding(),
    ) {
        // Top Header Bar
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .background(Color(0xFF18181B))
                .padding(horizontal = 12.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                IconButton(onClick = onClose, modifier = Modifier.size(34.dp)) {
                    Icon(Icons.Outlined.Close, contentDescription = "关闭终端", tint = termFg)
                }
                Column {
                    Text("远程终端 · $deviceName", color = termFg, fontSize = 14.sp, fontWeight = FontWeight.SemiBold)
                    Text(
                        text = state.status,
                        color = if (state.connected) colors.runningEmerald else Color(0xFFA1A1AA),
                        fontSize = 11.5.sp,
                    )
                }
            }

            Row(horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                IconButton(onClick = { fontSizeSp = (fontSizeSp - 1f).coerceAtLeast(10f) }, modifier = Modifier.size(32.dp)) {
                    Text("A-", color = termFg, fontSize = 12.sp, fontFamily = MonoCodeFamily)
                }
                IconButton(onClick = { fontSizeSp = (fontSizeSp + 1f).coerceAtMost(18f) }, modifier = Modifier.size(32.dp)) {
                    Text("A+", color = termFg, fontSize = 12.sp, fontFamily = MonoCodeFamily)
                }
                if (state.finished) {
                    Text(
                        text = "重连",
                        color = termFg,
                        fontSize = 12.sp,
                        modifier = Modifier
                            .clip(RoundedCornerShape(8.dp))
                            .background(Color.White.copy(alpha = 0.14f))
                            .iosPressClickable { client.connect(deviceId, agentId, sessionId) }
                            .padding(horizontal = 10.dp, vertical = 5.dp),
                    )
                }
            }
        }

        // Terminal Output Viewport
        LazyColumn(
            state = listState,
            modifier = Modifier
                .weight(1f)
                .fillMaxWidth()
                .padding(horizontal = 10.dp, vertical = 8.dp),
        ) {
            items(state.lines) { line ->
                Text(
                    text = line.ifEmpty { " " },
                    fontFamily = MonoCodeFamily,
                    fontSize = fontSizeSp.sp,
                    lineHeight = (fontSizeSp * 1.38f).sp,
                    color = termFg,
                )
            }
        }

        // Quick Command Input Row
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .background(Color(0xFF18181B))
                .padding(horizontal = 10.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Box(
                modifier = Modifier
                    .weight(1f)
                    .clip(RoundedCornerShape(10.dp))
                    .background(Color(0xFF27272A))
                    .padding(horizontal = 10.dp, vertical = 8.dp),
            ) {
                if (commandLine.isEmpty()) {
                    Text(
                        text = if (ctrlSticky) "Ctrl 粘滞已开启：输入单个字母发送控制码…" else "输入命令并回车发送…",
                        color = Color(0xFF71717A),
                        fontFamily = MonoCodeFamily,
                        fontSize = 13.sp,
                    )
                }
                BasicTextField(
                    value = commandLine,
                    onValueChange = { next ->
                        if (ctrlSticky && next.length == 1) {
                            val ch = next[0].uppercaseChar()
                            if (ch in 'A'..'Z') {
                                client.sendInput(byteArrayOf((ch.code - 64).toByte()))
                                ctrlSticky = false
                                commandLine = ""
                                return@BasicTextField
                            }
                        }
                        commandLine = next
                    },
                    textStyle = TextStyle(color = termFg, fontFamily = MonoCodeFamily, fontSize = 13.5.sp),
                    cursorBrush = SolidColor(termFg),
                    singleLine = true,
                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Send),
                    keyboardActions = KeyboardActions(
                        onSend = {
                            client.sendText(commandLine + "\r")
                            commandLine = ""
                        },
                    ),
                    modifier = Modifier.fillMaxWidth(),
                )
            }

            Box(
                contentAlignment = Alignment.Center,
                modifier = Modifier
                    .clip(RoundedCornerShape(10.dp))
                    .background(Color.White)
                    .iosPressClickable {
                        LeverHaptics.light(view)
                        client.sendText(commandLine + "\r")
                        commandLine = ""
                    }
                    .padding(horizontal = 12.dp, vertical = 8.dp),
            ) {
                Text("↵", color = Color.Black, fontWeight = FontWeight.Bold, fontSize = 14.sp)
            }
        }

        // Mobile Extended Accessory Key Bar (Esc / Tab / Ctrl / Ctrl+C / Arrows / Paste / Hide KB)
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .background(Color(0xFF121215))
                .horizontalScroll(rememberScrollState())
                .padding(horizontal = 8.dp, vertical = 6.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            TermKeyPill("Esc") { client.sendInput(byteArrayOf(0x1B)) }
            TermKeyPill("Tab") { client.sendInput(byteArrayOf(0x09)) }
            TermKeyPill("Ctrl", highlighted = ctrlSticky) {
                LeverHaptics.light(view)
                ctrlSticky = !ctrlSticky
            }
            TermKeyPill("^C") {
                LeverHaptics.reject(view)
                client.sendInput(byteArrayOf(0x03))
            }
            TermKeyPill("^D") { client.sendInput(byteArrayOf(0x04)) }
            TermKeyPill("↑") { client.sendText("\u001B[A") }
            TermKeyPill("↓") { client.sendText("\u001B[B") }
            TermKeyPill("←") { client.sendText("\u001B[D") }
            TermKeyPill("→") { client.sendText("\u001B[C") }
            TermKeyPill("粘贴") {
                clipboard.getText()?.text?.let { client.sendText(it) }
            }
            TermKeyPill("收起") { keyboard?.hide() }
        }
    }
}

@Composable
private fun TermKeyPill(
    label: String,
    highlighted: Boolean = false,
    onClick: () -> Unit,
) {
    Text(
        text = label,
        fontFamily = MonoCodeFamily,
        fontSize = 12.sp,
        fontWeight = FontWeight.Medium,
        color = if (highlighted) Color.Black else Color(0xFFF4F4F6),
        modifier = Modifier
            .clip(RoundedCornerShape(8.dp))
            .background(if (highlighted) Color.White else Color(0xFF27272A))
            .border(0.5.dp, Color.White.copy(alpha = 0.14f), RoundedCornerShape(8.dp))
            .iosPressClickable { onClick() }
            .padding(horizontal = 11.dp, vertical = 6.dp),
    )
}
