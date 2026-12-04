package app.lever.mobile.ui.settings

import android.Manifest
import android.content.Intent
import android.os.Build
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import app.lever.mobile.BuildConfig
import app.lever.mobile.core.push.LiveProgressNotifier
import app.lever.mobile.core.push.PushDisplayMode
import app.lever.mobile.model.*
import app.lever.mobile.store.LeverStore
import app.lever.mobile.store.LeverUiState
import app.lever.mobile.theme.LeverHaptics
import app.lever.mobile.theme.LeverTheme
import app.lever.mobile.theme.MonoCodeFamily
import app.lever.mobile.theme.TabularNumberStyle
import app.lever.mobile.theme.iosPressClickable
import kotlinx.coroutines.launch
import java.util.Locale

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SettingsScreen(
    store: LeverStore,
    state: LeverUiState,
) {
    val colors = LeverTheme.colors
    val context = LocalContext.current
    val view = LocalView.current
    val scope = rememberCoroutineScope()

    var showUsageSheet by remember { mutableStateOf(false) }
    var showUnpairDialog by remember { mutableStateOf(false) }
    var reconnectPeer by remember { mutableStateOf<DirectPeerEndpoint?>(null) }
    var pushBusy by remember { mutableStateOf(false) }

    val notifPermLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestPermission(),
    ) { granted ->
        if (granted) {
            scope.launch {
                pushBusy = true
                store.setPushEnabled(true).onFailure { store.showBanner(it.message ?: "开启推送失败") }
                pushBusy = false
            }
        } else {
            store.showBanner("请在系统设置中允许 Lever 发送通知")
        }
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .background(colors.canvas)
            .verticalScroll(rememberScrollState())
            .statusBarsPadding()
            .padding(horizontal = 16.dp, vertical = 10.dp),
        verticalArrangement = Arrangement.spacedBy(16.dp),
    ) {
        Text("设置", style = MaterialTheme.typography.headlineSmall, color = colors.inkPrimary)

        // 1. Paired Devices & Connection
        SettingsSection(title = "已连接设备") {
            state.hostDevices.forEachIndexed { idx, dev ->
                if (idx > 0) HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)
                val directEp = state.directPeers.firstOrNull { it.nodeId == dev.id }
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 14.dp, vertical = 11.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp), modifier = Modifier.weight(1f)) {
                        Box(
                            modifier = Modifier
                                .size(8.dp)
                                .clip(CircleShape)
                                .background(if (dev.online) colors.runningEmerald else colors.inkTertiary),
                        )
                        Column {
                            Text(dev.name.ifBlank { dev.id }, style = MaterialTheme.typography.titleSmall, color = colors.inkPrimary)
                            val level = dev.node?.accessLevel ?: "chat"
                            Text(
                                text = "${if (dev.online) "在线" else "离线"} · 权限：$level" + (dev.node?.leverVersion?.let { " · v$it" }.orEmpty()),
                                style = MaterialTheme.typography.bodySmall,
                                color = colors.inkTertiary,
                            )
                        }
                    }
                    if (directEp != null) {
                        Text(
                            text = "重连",
                            fontSize = 12.sp,
                            color = colors.inkPrimary,
                            modifier = Modifier
                                .clip(RoundedCornerShape(8.dp))
                                .background(colors.surfaceInset)
                                .iosPressClickable { reconnectPeer = directEp }
                                .padding(horizontal = 9.dp, vertical = 5.dp),
                        )
                    }
                }
            }
            if (state.hostDevices.isEmpty()) {
                Text(
                    text = if (state.isDirectMode) "当前为免 Hub 局域网直连模式" else "已连接到 ${state.coreStatus.origin ?: "Lever Hub"}",
                    style = MaterialTheme.typography.bodySmall,
                    color = colors.inkSecondary,
                    modifier = Modifier.padding(14.dp),
                )
            }
            HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .iosPressClickable {
                        LeverHaptics.light(view)
                        state.hostDevices.forEach { store.fetchUsageOverview(it.id) }
                        showUsageSheet = true
                    }
                    .padding(horizontal = 14.dp, vertical = 12.dp),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Icon(Icons.Outlined.DataUsage, contentDescription = null, tint = colors.inkSecondary, modifier = Modifier.size(18.dp))
                    Text("设备用量与订阅额度", style = MaterialTheme.typography.bodyMedium, color = colors.inkPrimary)
                }
                Icon(Icons.Outlined.ChevronRight, contentDescription = null, tint = colors.inkTertiary, modifier = Modifier.size(18.dp))
            }
        }

        // 2. Push Notifications & Lockscreen Live Progress
        SettingsSection(title = "通知与锁屏实时进度") {
            val pushEnabled = state.coreStatus.pushEnabled == true || state.pushSettings.enabled
            SettingsSwitchRow(
                title = "系统锁屏通知",
                subtitle = if (state.pushSettings.available || state.pushTargets.anyAvailable) "待审批、失败与完成结果即时推送" else "当前模式未配置 Hub/FCM 推送",
                checked = pushEnabled,
                enabled = !pushBusy,
                onCheckedChange = { want ->
                    LeverHaptics.light(view)
                    if (want && Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU && !LiveProgressNotifier.canPostNotifications(context)) {
                        notifPermLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
                    } else {
                        scope.launch {
                            pushBusy = true
                            store.setPushEnabled(want).onFailure { store.showBanner(it.message ?: "推送切换失败") }
                            pushBusy = false
                        }
                    }
                },
            )
            HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)

            // Push Display Privacy Mode
            Column(modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text("通知预览隐私", style = MaterialTheme.typography.bodyMedium, color = colors.inkPrimary)
                SegmentedOptionRow(
                    options = PushDisplayMode.entries.map { it to it.label },
                    selected = state.pushDisplayMode,
                    onSelect = { store.setPushDisplayMode(it) },
                )
            }
            HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)

            // Live Progress Mode (Android equivalent of iOS Live Activity)
            Column(modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text("锁屏实时进度卡片", style = MaterialTheme.typography.bodyMedium, color = colors.inkPrimary)
                SegmentedOptionRow(
                    options = LiveProgressMode.entries.map { it to it.label },
                    selected = state.liveProgressMode,
                    onSelect = { store.setLiveProgressMode(it) },
                )
                Text(state.liveProgressMode.descriptionText, style = MaterialTheme.typography.bodySmall, color = colors.inkTertiary)
            }
            HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)

            SettingsSwitchRow(
                title = "桌面端活跃时静默推送",
                subtitle = "正在电脑前操作时减少手机重复弹窗",
                checked = state.pushSettings.silenceWhenDesktopActive != false,
                onCheckedChange = { v ->
                    scope.launch { store.updatePushPreferences(PushPreferencesRequest(silenceWhenDesktopActive = v)) }
                },
            )
            HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)

            SettingsSwitchRow(
                title = "任务截止本地定时提醒",
                subtitle = "断网离线时依旧准点触发，支持推迟 15 分钟 / 1 小时",
                checked = state.deadlineRemindersEnabled,
                onCheckedChange = { store.setDeadlineRemindersEnabled(it) },
            )
            HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)

            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 14.dp, vertical = 10.dp),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = "系统通知渠道设置",
                    style = MaterialTheme.typography.bodyMedium,
                    color = colors.inkPrimary,
                    modifier = Modifier.iosPressClickable {
                        val intent = Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).apply {
                            putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName)
                        }
                        runCatching { context.startActivity(intent) }
                    },
                )
                if (pushEnabled) {
                    Text(
                        text = "发送测试推送",
                        fontSize = 12.5.sp,
                        fontWeight = FontWeight.Medium,
                        color = colors.inkPrimary,
                        modifier = Modifier
                            .clip(RoundedCornerShape(8.dp))
                            .background(colors.surfaceInset)
                            .iosPressClickable {
                                scope.launch {
                                    store.sendTestPush().onFailure { store.showBanner(it.message ?: "测试推送失败") }
                                }
                            }
                            .padding(horizontal = 10.dp, vertical = 5.dp),
                    )
                }
            }
        }

        // 3. Appearance & Sorting
        SettingsSection(title = "外观与排序") {
            Column(modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text("主题外观", style = MaterialTheme.typography.bodyMedium, color = colors.inkPrimary)
                SegmentedOptionRow(
                    options = AppThemePreference.entries.map { it to it.label },
                    selected = state.themePreference,
                    onSelect = { store.setThemePreference(it) },
                )
            }
            HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)
            Column(modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text("话题排序方式", style = MaterialTheme.typography.bodyMedium, color = colors.inkPrimary)
                SegmentedOptionRow(
                    options = TopicSortPreference.entries.map { it to it.label },
                    selected = state.topicSortPreference,
                    onSelect = { store.setTopicSortPreference(it) },
                )
            }
            HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)
            SettingsSwitchRow(
                title = "待审批优先置顶",
                subtitle = "有等待审批或提问的 Agent 自动排在列表靠前",
                checked = state.prioritizePendingApprovals,
                onCheckedChange = { store.setPrioritizePendingApprovals(it) },
            )
        }

        // 4. Storage & Danger Zone
        SettingsSection(title = "数据与账号") {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .iosPressClickable {
                        LeverHaptics.light(view)
                        store.clearMediaCache()
                    }
                    .padding(horizontal = 14.dp, vertical = 12.dp),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text("清理图片与媒体缓存", style = MaterialTheme.typography.bodyMedium, color = colors.inkPrimary)
                Icon(Icons.Outlined.CleaningServices, contentDescription = null, tint = colors.inkTertiary, modifier = Modifier.size(18.dp))
            }
            HorizontalDivider(color = colors.hairline, thickness = 0.5.dp)
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .iosPressClickable { showUnpairDialog = true }
                    .padding(horizontal = 14.dp, vertical = 12.dp),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text("解除设备配对并清空本地缓存", style = MaterialTheme.typography.bodyMedium, color = colors.unreadRed)
                Icon(Icons.Outlined.LinkOff, contentDescription = null, tint = colors.unreadRed, modifier = Modifier.size(18.dp))
            }
        }

        Text(
            text = "Lever Android v${BuildConfig.VERSION_NAME} · 原生 Jetpack Compose + 共享 Go Core",
            style = MaterialTheme.typography.bodySmall,
            color = colors.inkTertiary,
            modifier = Modifier.align(Alignment.CenterHorizontally).padding(bottom = 24.dp),
        )
    }

    if (showUnpairDialog) {
        AlertDialog(
            onDismissRequest = { showUnpairDialog = false },
            containerColor = colors.surface,
            title = { Text("解除配对？", color = colors.inkPrimary) },
            text = { Text("将撤销当前手机凭证，并清除本地 SQLite 缓存、媒体缓存与推送注册。", color = colors.inkSecondary) },
            confirmButton = {
                TextButton(
                    onClick = {
                        showUnpairDialog = false
                        scope.launch { store.unpair() }
                    },
                ) { Text("解除配对", color = colors.unreadRed, fontWeight = FontWeight.SemiBold) }
            },
            dismissButton = {
                TextButton(onClick = { showUnpairDialog = false }) { Text("取消", color = colors.inkPrimary) }
            },
        )
    }

    reconnectPeer?.let { peer ->
        var addrInput by remember(peer.nodeId) { mutableStateOf(peer.lanAddr.orEmpty()) }
        var busy by remember { mutableStateOf(false) }
        AlertDialog(
            onDismissRequest = { reconnectPeer = null },
            containerColor = colors.surface,
            title = { Text("重连 ${peer.hostName.ifBlank { peer.nodeId }}", color = colors.inkPrimary) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text("若电脑更换了局域网 IP，请输入新的 IP:Port 或粘贴直连地址链接：", style = MaterialTheme.typography.bodySmall, color = colors.inkSecondary)
                    OutlinedTextField(
                        value = addrInput,
                        onValueChange = { addrInput = it },
                        placeholder = { Text("192.168.x.x:4779") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                        shape = RoundedCornerShape(10.dp),
                    )
                }
            },
            confirmButton = {
                TextButton(
                    enabled = addrInput.isNotBlank() && !busy,
                    onClick = {
                        busy = true
                        scope.launch {
                            store.reconnectDirectPeer(peer.nodeId, addrInput)
                                .onSuccess { reconnectPeer = null }
                                .onFailure { store.showBanner(it.message ?: "重连失败") }
                            busy = false
                        }
                    },
                ) { Text(if (busy) "连接中…" else "重连", color = colors.inkPrimary, fontWeight = FontWeight.SemiBold) }
            },
            dismissButton = {
                TextButton(onClick = { reconnectPeer = null }) { Text("取消", color = colors.inkSecondary) }
            },
        )
    }

    if (showUsageSheet) {
        UsageOverviewSheet(state = state, onDismiss = { showUsageSheet = false })
    }
}

@Composable
private fun SettingsSection(
    title: String,
    content: @Composable ColumnScope.() -> Unit,
) {
    val colors = LeverTheme.colors
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(title, style = MaterialTheme.typography.labelMedium, color = colors.inkTertiary, modifier = Modifier.padding(start = 4.dp))
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(14.dp))
                .background(colors.surface)
                .border(0.5.dp, colors.hairline, RoundedCornerShape(14.dp)),
            content = content,
        )
    }
}

@Composable
private fun SettingsSwitchRow(
    title: String,
    subtitle: String,
    checked: Boolean,
    enabled: Boolean = true,
    onCheckedChange: (Boolean) -> Unit,
) {
    val colors = LeverTheme.colors
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 14.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Column(modifier = Modifier.weight(1f).padding(end = 12.dp)) {
            Text(title, style = MaterialTheme.typography.bodyMedium, color = colors.inkPrimary)
            Text(subtitle, style = MaterialTheme.typography.bodySmall, color = colors.inkTertiary)
        }
        Switch(checked = checked, onCheckedChange = onCheckedChange, enabled = enabled)
    }
}

@Composable
private fun <T> SegmentedOptionRow(
    options: List<Pair<T, String>>,
    selected: T,
    onSelect: (T) -> Unit,
) {
    val colors = LeverTheme.colors
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(11.dp))
            .background(colors.surfaceInset)
            .padding(3.dp),
    ) {
        options.forEach { (value, label) ->
            val picked = value == selected
            Box(
                contentAlignment = Alignment.Center,
                modifier = Modifier
                    .weight(1f)
                    .clip(RoundedCornerShape(8.dp))
                    .background(if (picked) colors.segmentedThumb else Color.Transparent)
                    .iosPressClickable { onSelect(value) }
                    .padding(vertical = 6.dp),
            ) {
                Text(
                    text = label,
                    fontSize = 12.5.sp,
                    fontWeight = if (picked) FontWeight.SemiBold else FontWeight.Normal,
                    color = if (picked) colors.inkPrimary else colors.inkSecondary,
                )
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun UsageOverviewSheet(
    state: LeverUiState,
    onDismiss: () -> Unit,
) {
    val colors = LeverTheme.colors
    ModalBottomSheet(onDismissRequest = onDismiss, containerColor = colors.canvas) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 16.dp)
                .padding(bottom = 32.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text("用量与订阅额度", style = MaterialTheme.typography.titleMedium, color = colors.inkPrimary)
            state.hostDevices.forEach { dev ->
                val overview = state.usageByDevice[dev.id]
                val loading = dev.id in state.usageLoadingDevices
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(14.dp))
                        .background(colors.surface)
                        .border(0.5.dp, colors.hairline, RoundedCornerShape(14.dp))
                        .padding(14.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Text(dev.name.ifBlank { dev.id }, style = MaterialTheme.typography.titleSmall, color = colors.inkPrimary)
                    when {
                        loading && overview == null -> CircularProgressIndicator(modifier = Modifier.size(18.dp), strokeWidth = 2.dp, color = colors.inkSecondary)
                        overview == null -> Text(state.usageErrorByDevice[dev.id] ?: "暂无用量数据", style = MaterialTheme.typography.bodySmall, color = colors.inkTertiary)
                        else -> {
                            overview.local?.let { loc ->
                                Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                                    UsageMetricTile("今日 Tokens", formatTokens(loc.today.tokens))
                                    UsageMetricTile("7日 Tokens", formatTokens(loc.last7d.tokens))
                                    UsageMetricTile("7日费用", String.format(Locale.US, "$%.2f", loc.last7d.costUsd))
                                }
                            }
                            overview.subscriptions.forEach { sub ->
                                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                    Text(sub.name, style = MaterialTheme.typography.labelMedium, color = colors.inkPrimary)
                                    sub.windows.forEach { win ->
                                        val pct = (win.usedPercent / 100.0).toFloat().coerceIn(0f, 1f)
                                        Row(
                                            modifier = Modifier.fillMaxWidth(),
                                            horizontalArrangement = Arrangement.SpaceBetween,
                                        ) {
                                            Text(win.group ?: win.id, fontSize = 11.5.sp, color = colors.inkSecondary)
                                            Text("${win.usedPercent.toInt()}%", fontSize = 11.5.sp, fontFamily = MonoCodeFamily, color = colors.inkPrimary, style = TabularNumberStyle)
                                        }
                                        LinearProgressIndicator(
                                            progress = { pct },
                                            modifier = Modifier.fillMaxWidth().height(5.dp).clip(RoundedCornerShape(3.dp)),
                                            color = if (pct > 0.85f) colors.approvalAmber else colors.inkPrimary,
                                            trackColor = colors.surfaceInset,
                                        )
                                    }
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
private fun UsageMetricTile(label: String, value: String) {
    val colors = LeverTheme.colors
    Column {
        Text(label, fontSize = 11.sp, color = colors.inkTertiary)
        Text(value, fontSize = 15.sp, fontWeight = FontWeight.SemiBold, color = colors.inkPrimary, style = TabularNumberStyle)
    }
}

private fun formatTokens(count: Long): String = when {
    count >= 1_000_000L -> String.format(Locale.US, "%.1fM", count / 1_000_000.0)
    count >= 1_000L -> String.format(Locale.US, "%.1fK", count / 1_000.0)
    else -> count.toString()
}
