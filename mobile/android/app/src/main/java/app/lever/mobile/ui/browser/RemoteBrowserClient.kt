package app.lever.mobile.ui.browser

import android.graphics.BitmapFactory
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import app.lever.mobile.core.LeverBridge
import app.lever.mobile.model.LeverJson
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.put
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okio.ByteString
import java.net.URI
import java.util.concurrent.TimeUnit

@Serializable
data class BrowserUseTab(
    val id: String = "",
    val url: String = "",
    val title: String = "",
    val owner: String? = null,
    val epoch: Long? = null,
)

@Serializable
data class BrowserUseStatus(
    val enabled: Boolean = false,
    val agentScope: String? = null,
    val available: Boolean = false,
    val browserPath: String? = null,
    val running: Boolean = false,
    val owner: String = "agent",
    val epoch: Long = 0,
    val tabs: List<BrowserUseTab> = emptyList(),
)

@Serializable
private data class BrowserStreamOpenRequest(
    val node: String,
    val tabId: String,
    val width: Int,
    val height: Int,
)

@Serializable
private data class BrowserOwnerRequest(
    val tabId: String? = null,
    val owner: String,
)

@Serializable
private data class BrowserCreateTabRequest(
    val url: String? = null,
)

data class BrowserUseUiState(
    val status: BrowserUseStatus? = null,
    val selectedTabId: String = "",
    val frame: ImageBitmap? = null,
    val currentUrl: String = "",
    val currentTitle: String = "",
    val viewportWidth: Int = 1280,
    val viewportHeight: Int = 800,
    val isMobileViewport: Boolean = false,
    val isLoadingStatus: Boolean = true,
    val isConnecting: Boolean = false,
    val isConnected: Boolean = false,
    val isBusy: Boolean = false,
    val statusError: String? = null,
    val streamError: String? = null,
) {
    val tabs: List<BrowserUseTab> get() = status?.tabs.orEmpty()

    val activeTabId: String
        get() {
            if (status?.running != true || tabs.isEmpty()) return ""
            if (selectedTabId.isNotEmpty() && tabs.any { it.id == selectedTabId }) return selectedTabId
            return tabs.first().id
        }

    val activeTab: BrowserUseTab?
        get() = tabs.firstOrNull { it.id == activeTabId }

    val isHumanControlled: Boolean
        get() {
            val tabOwner = activeTab?.owner
            if (!tabOwner.isNullOrEmpty()) return tabOwner == "human"
            return status?.owner == "human"
        }
}

class RemoteBrowserClient {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val okHttp = OkHttpClient.Builder()
        .readTimeout(0, TimeUnit.MILLISECONDS)
        .pingInterval(20, TimeUnit.SECONDS)
        .build()

    private val _uiState = MutableStateFlow(BrowserUseUiState())
    val uiState: StateFlow<BrowserUseUiState> = _uiState.asStateFlow()

    @Volatile private var webSocket: WebSocket? = null
    @Volatile private var activeProxyHost: String? = null
    private var connectJob: Job? = null

    fun refreshStatus(deviceId: String, silent: Boolean = false) {
        scope.launch {
            if (!silent) {
                _uiState.update { it.copy(isLoadingStatus = true, statusError = null) }
            }
            try {
                val fetched = LeverBridge.requestWithSource<BrowserUseStatus>(
                    "GET",
                    "/api/nodes/$deviceId/browser-use",
                ).value
                applyStatus(fetched)
            } catch (e: Exception) {
                _uiState.update {
                    it.copy(
                        isLoadingStatus = false,
                        statusError = e.message ?: "无法获取共享浏览器状态",
                    )
                }
            }
        }
    }

    fun startBrowser(deviceId: String) {
        scope.launch {
            _uiState.update { it.copy(isBusy = true, statusError = null, streamError = null) }
            try {
                val next = LeverBridge.requestWithSource<BrowserUseStatus>(
                    "POST",
                    "/api/nodes/$deviceId/browser-use/start",
                    "{}",
                ).value
                applyStatus(next)
            } catch (e: Exception) {
                _uiState.update { it.copy(statusError = e.message ?: "启动失败") }
            } finally {
                _uiState.update { it.copy(isBusy = false) }
            }
        }
    }

    fun stopBrowser(deviceId: String) {
        scope.launch {
            _uiState.update { it.copy(isBusy = true, statusError = null) }
            try {
                disconnectStream()
                val next = LeverBridge.requestWithSource<BrowserUseStatus>(
                    "POST",
                    "/api/nodes/$deviceId/browser-use/stop",
                    "{}",
                ).value
                applyStatus(next)
                _uiState.update {
                    it.copy(
                        frame = null,
                        currentUrl = "",
                        currentTitle = "",
                        selectedTabId = "",
                        streamError = null,
                    )
                }
            } catch (e: Exception) {
                _uiState.update { it.copy(statusError = e.message ?: "停止失败") }
            } finally {
                _uiState.update { it.copy(isBusy = false) }
            }
        }
    }

    fun setOwner(deviceId: String, human: Boolean) {
        scope.launch {
            _uiState.update { it.copy(isBusy = true, streamError = null) }
            try {
                val tabId = _uiState.value.activeTabId.ifEmpty { null }
                val next = LeverBridge.requestTyped<BrowserOwnerRequest, BrowserUseStatus>(
                    "POST",
                    "/api/nodes/$deviceId/browser-use/control",
                    BrowserOwnerRequest(tabId = tabId, owner = if (human) "human" else "agent"),
                )
                applyStatus(next)
            } catch (e: Exception) {
                _uiState.update { it.copy(streamError = e.message ?: "切换控制权失败") }
            } finally {
                _uiState.update { it.copy(isBusy = false) }
            }
        }
    }

    fun createTab(deviceId: String, url: String? = null) {
        scope.launch {
            _uiState.update { it.copy(isBusy = true, streamError = null) }
            try {
                val tab = LeverBridge.requestTyped<BrowserCreateTabRequest, BrowserUseTab>(
                    "POST",
                    "/api/nodes/$deviceId/browser-use/tabs",
                    BrowserCreateTabRequest(url = url),
                )
                _uiState.update {
                    it.copy(
                        selectedTabId = tab.id,
                        currentUrl = tab.url,
                        currentTitle = tab.title,
                    )
                }
                refreshStatus(deviceId, silent = true)
            } catch (e: Exception) {
                _uiState.update { it.copy(streamError = e.message ?: "新建标签页失败") }
            } finally {
                _uiState.update { it.copy(isBusy = false) }
            }
        }
    }

    fun closeTab(deviceId: String, tabId: String) {
        scope.launch {
            _uiState.update { it.copy(isBusy = true, streamError = null) }
            try {
                LeverBridge.requestVoid("DELETE", "/api/nodes/$deviceId/browser-use/tabs/$tabId")
                _uiState.update {
                    if (it.selectedTabId == tabId) it.copy(selectedTabId = "") else it
                }
                refreshStatus(deviceId, silent = true)
            } catch (e: Exception) {
                _uiState.update { it.copy(streamError = e.message ?: "关闭标签页失败") }
            } finally {
                _uiState.update { it.copy(isBusy = false) }
            }
        }
    }

    fun selectTab(tabId: String) {
        _uiState.update { state ->
            val target = state.tabs.firstOrNull { it.id == tabId }
            state.copy(
                selectedTabId = tabId,
                currentUrl = target?.url ?: state.currentUrl,
                currentTitle = target?.title ?: state.currentTitle,
                streamError = null,
            )
        }
    }

    fun clearStreamError() {
        _uiState.update { it.copy(streamError = null) }
    }

    fun connectStream(deviceId: String, tabId: String) {
        disconnectStream()
        if (tabId.isEmpty()) return
        connectJob = scope.launch {
            _uiState.update { it.copy(isConnecting = true, isConnected = false, streamError = null) }
            try {
                val snap = _uiState.value
                val wsUrl = LeverBridge.requestTyped<BrowserStreamOpenRequest, String>(
                    "POST",
                    "/native/browser-use",
                    BrowserStreamOpenRequest(
                        node = deviceId,
                        tabId = tabId,
                        width = snap.viewportWidth,
                        height = snap.viewportHeight,
                    ),
                )
                val uri = URI(wsUrl)
                if (uri.scheme != "ws" || uri.host != "127.0.0.1" || uri.port <= 0) {
                    throw IllegalStateException("无效的共享浏览器代理地址")
                }
                val host = "127.0.0.1:${uri.port}"
                activeProxyHost = host
                val req = Request.Builder().url(wsUrl).build()
                webSocket = okHttp.newWebSocket(req, object : WebSocketListener() {
                    override fun onOpen(webSocket: WebSocket, response: Response) {
                        _uiState.update { it.copy(isConnected = true, isConnecting = false, streamError = null) }
                    }

                    override fun onMessage(webSocket: WebSocket, bytes: ByteString) {
                        val raw = bytes.toByteArray()
                        if (raw.size > 1 && raw[0] == 0x01.toByte()) {
                            val bmp = BitmapFactory.decodeByteArray(raw, 1, raw.size - 1)
                            if (bmp != null) {
                                _uiState.update { it.copy(frame = bmp.asImageBitmap()) }
                            }
                        }
                    }

                    override fun onMessage(webSocket: WebSocket, text: String) {
                        handleControlJson(text)
                    }

                    override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                        _uiState.update {
                            it.copy(
                                isConnected = false,
                                isConnecting = false,
                                streamError = t.message ?: "共享浏览器画面已断开",
                            )
                        }
                        releaseProxy(host)
                    }

                    override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                        _uiState.update { it.copy(isConnected = false, isConnecting = false) }
                        releaseProxy(host)
                    }
                })
            } catch (e: Exception) {
                _uiState.update {
                    it.copy(
                        isConnected = false,
                        isConnecting = false,
                        streamError = e.message ?: "无法连接共享浏览器画面",
                    )
                }
            }
        }
    }

    fun disconnectStream() {
        connectJob?.cancel()
        connectJob = null
        val ws = webSocket
        webSocket = null
        ws?.close(1000, "closed")
        val host = activeProxyHost
        activeProxyHost = null
        if (host != null) {
            releaseProxy(host)
        }
        _uiState.update { it.copy(isConnected = false, isConnecting = false) }
    }

    fun sendNavigate(rawUrl: String) {
        val trimmed = rawUrl.trim()
        if (trimmed.isEmpty()) return
        val normalized = when {
            trimmed.startsWith("http://") || trimmed.startsWith("https://") -> trimmed
            trimmed.startsWith("localhost") || trimmed.startsWith("127.0.0.1") -> "http://$trimmed"
            else -> "https://$trimmed"
        }
        _uiState.update { it.copy(currentUrl = normalized, streamError = null) }
        sendJson(buildJsonObject {
            put("type", "navigate")
            put("url", normalized)
        })
    }

    fun sendBack() = sendJson(buildJsonObject { put("type", "back") })
    fun sendForward() = sendJson(buildJsonObject { put("type", "forward") })
    fun sendReload() = sendJson(
        buildJsonObject { put("type", if (_uiState.value.isHumanControlled) "reload" else "refresh") },
    )

    fun sendResize(mobile: Boolean) {
        val w = if (mobile) 390 else 1280
        val h = if (mobile) 844 else 800
        _uiState.update { it.copy(viewportWidth = w, viewportHeight = h, isMobileViewport = mobile) }
        sendJson(buildJsonObject {
            put("type", "resize")
            put("width", w)
            put("height", h)
            put("mobile", mobile)
        })
    }

    fun sendTap(x: Int, y: Int, clickCount: Int = 1) {
        sendJson(buildJsonObject {
            put("type", "mouse"); put("action", "move"); put("x", x); put("y", y)
        })
        sendJson(buildJsonObject {
            put("type", "mouse"); put("action", "down"); put("x", x); put("y", y)
            put("button", "left"); put("clickCount", clickCount)
        })
        sendJson(buildJsonObject {
            put("type", "mouse"); put("action", "up"); put("x", x); put("y", y)
            put("button", "left"); put("clickCount", clickCount)
        })
    }

    fun sendWheel(x: Int, y: Int, deltaX: Int, deltaY: Int) {
        sendJson(buildJsonObject {
            put("type", "wheel"); put("x", x); put("y", y)
            put("deltaX", deltaX); put("deltaY", deltaY)
        })
    }

    fun sendText(text: String) {
        if (text.isEmpty()) return
        sendJson(buildJsonObject {
            put("type", "key"); put("action", "char"); put("text", text)
        })
    }

    fun sendKey(key: String, code: String, keyCode: Int, text: String = "") {
        sendJson(buildJsonObject {
            put("type", "key"); put("action", "down")
            put("key", key); put("code", code); put("keyCode", keyCode)
            if (text.isNotEmpty()) put("text", text)
        })
        sendJson(buildJsonObject {
            put("type", "key"); put("action", "up")
            put("key", key); put("code", code); put("keyCode", keyCode)
        })
    }

    private fun applyStatus(next: BrowserUseStatus) {
        _uiState.update { prev ->
            val nextSelected = when {
                prev.selectedTabId.isNotEmpty() && next.tabs.any { it.id == prev.selectedTabId } -> prev.selectedTabId
                else -> next.tabs.firstOrNull()?.id.orEmpty()
            }
            val active = next.tabs.firstOrNull { it.id == nextSelected }
            prev.copy(
                status = next,
                selectedTabId = nextSelected,
                currentUrl = active?.url?.ifEmpty { prev.currentUrl } ?: prev.currentUrl,
                currentTitle = active?.title?.ifEmpty { prev.currentTitle } ?: prev.currentTitle,
                isLoadingStatus = false,
                statusError = null,
            )
        }
    }

    private fun handleControlJson(raw: String) {
        try {
            val obj = LeverJson.parseToJsonElement(raw).jsonObject
            val type = (obj["type"] as? JsonPrimitive)?.contentOrNull ?: return
            when (type) {
                "ready", "location" -> {
                    val w = (obj["width"] as? JsonPrimitive)?.intOrNull
                    val h = (obj["height"] as? JsonPrimitive)?.intOrNull
                    val mob = (obj["mobile"] as? JsonPrimitive)?.booleanOrNull
                    val u = (obj["url"] as? JsonPrimitive)?.contentOrNull
                    val title = (obj["title"] as? JsonPrimitive)?.contentOrNull
                    _uiState.update { prev ->
                        prev.copy(
                            viewportWidth = if (w != null && w > 0) w else prev.viewportWidth,
                            viewportHeight = if (h != null && h > 0) h else prev.viewportHeight,
                            isMobileViewport = mob ?: if (w != null && w > 0) w <= 600 else prev.isMobileViewport,
                            currentUrl = if (!u.isNullOrEmpty()) u else prev.currentUrl,
                            currentTitle = if (!title.isNullOrEmpty()) title else prev.currentTitle,
                        )
                    }
                }
                "error" -> {
                    val err = (obj["error"] as? JsonPrimitive)?.contentOrNull
                    if (!err.isNullOrEmpty()) {
                        _uiState.update { it.copy(streamError = err) }
                    }
                }
            }
        } catch (_: Exception) {
            // Ignore malformed server control messages.
        }
    }

    private fun sendJson(obj: JsonObject) {
        webSocket?.send(LeverJson.encodeToString(JsonObject.serializer(), obj))
    }

    private fun releaseProxy(host: String) {
        if (activeProxyHost == host) {
            activeProxyHost = null
        }
        scope.launch {
            try {
                val body = buildJsonObject { put("host", host) }
                LeverBridge.requestVoid("POST", "/native/browser-use/close", LeverJson.encodeToString(JsonObject.serializer(), body))
            } catch (_: Exception) {
                // Ignore cleanup error.
            }
        }
    }
}
