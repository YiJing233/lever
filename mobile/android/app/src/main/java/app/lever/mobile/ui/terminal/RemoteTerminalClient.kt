package app.lever.mobile.ui.terminal

import app.lever.mobile.core.LeverBridge
import app.lever.mobile.model.LeverJson
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okio.ByteString
import okio.ByteString.Companion.toByteString
import java.net.URI
import java.nio.charset.StandardCharsets
import java.util.UUID
import java.util.concurrent.TimeUnit

/**
 * Pure Kotlin Apache 2.0 VT100/ANSI terminal screen buffer (no GPLv3 deps).
 * Supports cursor motion, SGR reset/colors, erase display/line, scrollback history,
 * and alternate screen buffer (?1049h / ?1049l) for interactive TUIs.
 */
class VtTerminalBuffer(
    initialCols: Int = 80,
    initialRows: Int = 24,
    private val maxScrollback: Int = 1200,
) {
    var cols: Int = initialCols.coerceIn(20, 300)
        private set
    var rows: Int = initialRows.coerceIn(6, 120)
        private set

    private var grid: MutableList<CharArray> = MutableList(rows) { CharArray(cols) { ' ' } }
    private val scrollback: ArrayDeque<String> = ArrayDeque()
    private var altSavedGrid: MutableList<CharArray>? = null
    private var altSavedCursor: Pair<Int, Int>? = null
    private var cursorRow = 0
    private var cursorCol = 0

    // Incremental ANSI parser state
    private enum class ParseState { GROUND, ESC, CSI, OSC }
    private var parseState = ParseState.GROUND
    private val csiBuf = StringBuilder()

    @Synchronized
    fun reset() {
        grid = MutableList(rows) { CharArray(cols) { ' ' } }
        scrollback.clear()
        altSavedGrid = null
        cursorRow = 0
        cursorCol = 0
        parseState = ParseState.GROUND
        csiBuf.clear()
    }

    @Synchronized
    fun resize(newCols: Int, newRows: Int) {
        val c = newCols.coerceIn(20, 300)
        val r = newRows.coerceIn(6, 120)
        if (c == cols && r == rows) return
        val next = MutableList(r) { rowIdx ->
            val arr = CharArray(c) { ' ' }
            if (rowIdx < grid.size) {
                val old = grid[rowIdx]
                System.arraycopy(old, 0, arr, 0, minOf(old.size, c))
            }
            arr
        }
        cols = c
        rows = r
        grid = next
        cursorRow = cursorRow.coerceIn(0, rows - 1)
        cursorCol = cursorCol.coerceIn(0, cols - 1)
    }

    @Synchronized
    fun feed(bytes: ByteArray) {
        val text = String(bytes, StandardCharsets.UTF_8)
        for (ch in text) {
            processChar(ch)
        }
    }

    @Synchronized
    fun snapshotLines(): List<String> {
        val out = ArrayList<String>(scrollback.size + grid.size)
        if (altSavedGrid == null) {
            out.addAll(scrollback)
        }
        for (row in grid) {
            out.add(String(row).trimEnd())
        }
        // Trim trailing empty lines past cursor
        while (out.size > cursorRow + 1 + (if (altSavedGrid == null) scrollback.size else 0) && out.last().isEmpty()) {
            out.removeAt(out.lastIndex)
        }
        return out
    }

    private fun processChar(ch: Char) {
        when (parseState) {
            ParseState.GROUND -> when (ch) {
                '\u001B' -> parseState = ParseState.ESC
                '\r' -> cursorCol = 0
                '\n' -> lineFeed()
                '\b' -> if (cursorCol > 0) cursorCol--
                '\t' -> {
                    val nextTab = ((cursorCol / 8) + 1) * 8
                    cursorCol = nextTab.coerceAtMost(cols - 1)
                }
                '\u0007' -> Unit // BEL
                else -> if (ch >= ' ') putChar(ch)
            }
            ParseState.ESC -> when (ch) {
                '[' -> {
                    csiBuf.clear()
                    parseState = ParseState.CSI
                }
                ']' -> parseState = ParseState.OSC
                'c' -> {
                    reset()
                    parseState = ParseState.GROUND
                }
                else -> parseState = ParseState.GROUND
            }
            ParseState.OSC -> {
                if (ch == '\u0007' || ch == '\\') parseState = ParseState.GROUND
            }
            ParseState.CSI -> {
                if (ch in '@'..'~') {
                    handleCsi(csiBuf.toString(), ch)
                    parseState = ParseState.GROUND
                } else {
                    csiBuf.append(ch)
                }
            }
        }
    }

    private fun putChar(ch: Char) {
        if (cursorCol >= cols) {
            cursorCol = 0
            lineFeed()
        }
        grid[cursorRow][cursorCol] = ch
        cursorCol++
    }

    private fun lineFeed() {
        if (cursorRow < rows - 1) {
            cursorRow++
        } else {
            val evicted = String(grid.removeAt(0)).trimEnd()
            if (altSavedGrid == null) {
                scrollback.addLast(evicted)
                while (scrollback.size > maxScrollback) scrollback.removeFirst()
            }
            grid.add(CharArray(cols) { ' ' })
        }
    }

    private fun handleCsi(params: String, cmd: Char) {
        val privateMode = params.startsWith("?")
        val clean = if (privateMode) params.drop(1) else params
        val nums = if (clean.isEmpty()) emptyList() else clean.split(';').map { it.toIntOrNull() ?: 0 }
        val p1 = nums.getOrElse(0) { 0 }
        val p2 = nums.getOrElse(1) { 0 }

        if (privateMode) {
            if (p1 == 1049 || p1 == 47) {
                if (cmd == 'h' && altSavedGrid == null) {
                    altSavedGrid = grid.map { it.clone() }.toMutableList()
                    altSavedCursor = cursorRow to cursorCol
                    grid = MutableList(rows) { CharArray(cols) { ' ' } }
                    cursorRow = 0; cursorCol = 0
                } else if (cmd == 'l' && altSavedGrid != null) {
                    grid = altSavedGrid!!
                    altSavedGrid = null
                    altSavedCursor?.let { cursorRow = it.first.coerceIn(0, rows - 1); cursorCol = it.second.coerceIn(0, cols - 1) }
                }
            }
            return
        }

        when (cmd) {
            'H', 'f' -> {
                cursorRow = ((if (p1 <= 0) 1 else p1) - 1).coerceIn(0, rows - 1)
                cursorCol = ((if (p2 <= 0) 1 else p2) - 1).coerceIn(0, cols - 1)
            }
            'A' -> cursorRow = (cursorRow - maxOf(1, p1)).coerceAtLeast(0)
            'B' -> cursorRow = (cursorRow + maxOf(1, p1)).coerceAtMost(rows - 1)
            'C' -> cursorCol = (cursorCol + maxOf(1, p1)).coerceAtMost(cols - 1)
            'D' -> cursorCol = (cursorCol - maxOf(1, p1)).coerceAtLeast(0)
            'G' -> cursorCol = ((if (p1 <= 0) 1 else p1) - 1).coerceIn(0, cols - 1)
            'J' -> when (p1) {
                2, 3 -> {
                    grid = MutableList(rows) { CharArray(cols) { ' ' } }
                    cursorRow = 0; cursorCol = 0
                }
                0 -> {
                    for (c in cursorCol until cols) grid[cursorRow][c] = ' '
                    for (r in cursorRow + 1 until rows) grid[r].fill(' ')
                }
            }
            'K' -> when (p1) {
                0 -> for (c in cursorCol until cols) grid[cursorRow][c] = ' '
                1 -> for (c in 0..cursorCol.coerceAtMost(cols - 1)) grid[cursorRow][c] = ' '
                2 -> grid[cursorRow].fill(' ')
            }
        }
    }
}

/**
 * Remote PTY WebSocket client aligned with internal/terminal/socket.go and iOS RemoteTerminalClient.swift:
 * - Requests one-use loopback proxy URL via POST /native/terminal
 * - Sends JSON {"type":"ack"} after every binary frame (strict 8-credit flow control)
 * - Gates stdin & resize until {"type":"ready"} is received
 * - Releases loopback host via POST /native/terminal/close on dispose
 */
class RemoteTerminalClient {
    @Serializable
    private data class TerminalOpenRequest(
        val node: String,
        val agent: String,
        val sessionId: String,
        val terminalId: String,
        val cols: Int,
        val rows: Int,
    )

    @Serializable
    private data class ControlFrame(
        val type: String = "",
        val cols: Int? = null,
        val rows: Int? = null,
        val code: Int? = null,
        val message: String? = null,
    )

    data class UiState(
        val status: String = "正在连接…",
        val connected: Boolean = false,
        val finished: Boolean = false,
        val lines: List<String> = emptyList(),
    )

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val httpClient = OkHttpClient.Builder()
        .pingInterval(15, TimeUnit.SECONDS)
        .readTimeout(0, TimeUnit.MILLISECONDS)
        .build()

    private val terminalId = UUID.randomUUID().toString()
    private val buffer = VtTerminalBuffer(80, 24)
    private var socket: WebSocket? = null
    private var loopbackHost: String? = null
    @Volatile
    private var ready = false
    private var cols = 80
    private var rows = 24

    private val _uiState = MutableStateFlow(UiState())
    val uiState: StateFlow<UiState> = _uiState.asStateFlow()

    fun connect(deviceId: String, agentId: String, sessionId: String?) {
        disconnect()
        _uiState.value = UiState(status = "正在连接…")
        scope.launch {
            try {
                val req = TerminalOpenRequest(
                    node = deviceId,
                    agent = agentId,
                    sessionId = sessionId.orEmpty(),
                    terminalId = terminalId,
                    cols = cols,
                    rows = rows,
                )
                val wsUrl = LeverBridge.requestTyped<TerminalOpenRequest, String>("POST", "/native/terminal", req)
                val uri = URI(wsUrl)
                require(uri.scheme == "ws" && uri.host == "127.0.0.1" && uri.port > 0) { "无效的终端回环地址" }
                loopbackHost = "127.0.0.1:${uri.port}"

                val wsReq = Request.Builder().url(wsUrl).build()
                socket = httpClient.newWebSocket(
                    wsReq,
                    object : WebSocketListener() {
                        override fun onMessage(webSocket: WebSocket, bytes: ByteString) {
                            buffer.feed(bytes.toByteArray())
                            webSocket.send("""{"type":"ack"}""")
                            _uiState.value = _uiState.value.copy(lines = buffer.snapshotLines())
                        }

                        override fun onMessage(webSocket: WebSocket, text: String) {
                            val ctrl = runCatching { LeverJson.decodeFromString(ControlFrame.serializer(), text) }.getOrNull() ?: return
                            when (ctrl.type) {
                                "replay", "size" -> {
                                    if (ctrl.type == "replay") buffer.reset()
                                    if (ctrl.cols != null && ctrl.rows != null) buffer.resize(ctrl.cols, ctrl.rows)
                                    _uiState.value = _uiState.value.copy(lines = buffer.snapshotLines())
                                }
                                "ready" -> {
                                    ready = true
                                    buffer.resize(cols, rows)
                                    resize(cols, rows)
                                    _uiState.value = _uiState.value.copy(status = "已连接", connected = true)
                                }
                                "exit" -> {
                                    ready = false
                                    _uiState.value = _uiState.value.copy(
                                        status = "终端已退出（${ctrl.code ?: 0}）",
                                        connected = false,
                                        finished = true,
                                    )
                                }
                                "ended", "busy", "error" -> {
                                    ready = false
                                    _uiState.value = _uiState.value.copy(
                                        status = ctrl.message ?: if (ctrl.type == "busy") "终端已被占用" else "终端已关闭",
                                        connected = false,
                                        finished = true,
                                    )
                                }
                            }
                        }

                        override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                            ready = false
                            _uiState.value = _uiState.value.copy(
                                status = t.message ?: "连接中断",
                                connected = false,
                                finished = true,
                            )
                        }

                        override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                            ready = false
                            if (!_uiState.value.finished) {
                                _uiState.value = _uiState.value.copy(status = "终端已断开", connected = false, finished = true)
                            }
                        }
                    },
                )
            } catch (t: Throwable) {
                _uiState.value = UiState(status = t.message ?: "连接失败", connected = false, finished = true)
            }
        }
    }

    fun sendInput(bytes: ByteArray) {
        if (!ready) return
        socket?.send(bytes.toByteString())
    }

    fun sendText(text: String) {
        sendInput(text.toByteArray(StandardCharsets.UTF_8))
    }

    fun resize(newCols: Int, newRows: Int) {
        if (newCols !in 2..500 || newRows !in 1..300) return
        cols = newCols
        rows = newRows
        buffer.resize(newCols, newRows)
        if (ready) {
            socket?.send("""{"type":"resize","cols":$newCols,"rows":$newRows}""")
        }
    }

    fun disconnect() {
        ready = false
        socket?.close(1000, "closed")
        socket = null
        val host = loopbackHost
        loopbackHost = null
        if (host != null) {
            scope.launch {
                runCatching {
                    val body = LeverJson.encodeToString(buildJsonObject { put("host", host) })
                    LeverBridge.requestVoid("POST", "/native/terminal/close", body)
                }
            }
        }
    }
}
