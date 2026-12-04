package app.lever.mobile.core.push

import android.Manifest
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import app.lever.mobile.MainActivity
import app.lever.mobile.R
import app.lever.mobile.model.LiveProgressMode

/**
 * Android counterpart to iOS ActivityKit Live Activities:
 * maintains a single low-distraction ongoing status card on lock screen & notification shade
 * showing aggregate running/pending-approval status with one-tap deep link to the active session.
 * Strictly obeys Lever's zero-plaintext lockscreen privacy invariant.
 */
object LiveProgressNotifier {
    const val CHANNEL_LIVE_PROGRESS = "lever_live_progress"
    const val CHANNEL_APPROVALS = "lever_approvals"
    const val CHANNEL_RESULTS = "lever_results"
    const val CHANNEL_DEADLINES = "lever_deadlines"
    private const val LIVE_NOTIFICATION_ID = 77001

    fun ensureChannels(context: Context) {
        val nm = context.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        val channels = listOf(
            NotificationChannel(CHANNEL_APPROVALS, "待审批与提问", NotificationManager.IMPORTANCE_HIGH).apply {
                description = "Agent 等待确认审批、回答问题或执行失败时立即提醒"
                enableVibration(true)
            },
            NotificationChannel(CHANNEL_RESULTS, "执行结果", NotificationManager.IMPORTANCE_DEFAULT).apply {
                description = "Agent 完成任务后的结果摘要通知"
            },
            NotificationChannel(CHANNEL_DEADLINES, "任务截止提醒", NotificationManager.IMPORTANCE_HIGH).apply {
                description = "本地离线的任务截止时间定时提醒"
            },
            NotificationChannel(CHANNEL_LIVE_PROGRESS, "实时运行进度", NotificationManager.IMPORTANCE_LOW).apply {
                description = "锁屏与状态栏实时展示正在运行的 Agent 数量与待审批状态"
                setShowBadge(false)
            },
        )
        channels.forEach { nm.createNotificationChannel(it) }
    }

    fun update(
        context: Context,
        mode: LiveProgressMode,
        runningCount: Int,
        pendingApprovalCount: Int,
        primaryAgentName: String?,
        primaryTitle: String?,
        deepLinkUri: String?,
    ) {
        ensureChannels(context)
        val nm = NotificationManagerCompat.from(context)
        if (!canPostNotifications(context)) return

        val shouldShow = when (mode) {
            LiveProgressMode.OFF -> false
            LiveProgressMode.ATTENTION -> pendingApprovalCount > 0
            LiveProgressMode.ALWAYS -> runningCount > 0 || pendingApprovalCount > 0
        }

        if (!shouldShow) {
            nm.cancel(LIVE_NOTIFICATION_ID)
            return
        }

        val title = when {
            pendingApprovalCount > 0 -> "Lever · $pendingApprovalCount 项等你审批"
            runningCount == 1 && !primaryAgentName.isNullOrBlank() -> "$primaryAgentName · 运行中"
            else -> "Lever · $runningCount 个任务运行中"
        }
        val subtitle = when {
            pendingApprovalCount > 0 && runningCount > 0 ->
                "另有 $runningCount 个运行中 · 点击处理"
            !primaryTitle.isNullOrBlank() -> primaryTitle.take(40)
            else -> "点击返回 Lever 查看实时进度"
        }

        val tapIntent = Intent(context, MainActivity::class.java).apply {
            action = Intent.ACTION_VIEW
            data = Uri.parse(deepLinkUri ?: "leverdevice://open")
            flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
        }
        val pi = PendingIntent.getActivity(
            context,
            LIVE_NOTIFICATION_ID,
            tapIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )

        val builder = NotificationCompat.Builder(context, CHANNEL_LIVE_PROGRESS)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(title)
            .setContentText(subtitle)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setSilent(pendingApprovalCount == 0)
            .setCategory(NotificationCompat.CATEGORY_PROGRESS)
            .setVisibility(NotificationCompat.VISIBILITY_PUBLIC)
            .setContentIntent(pi)
            .setProgress(0, 0, runningCount > 0 && pendingApprovalCount == 0)

        runCatching { nm.notify(LIVE_NOTIFICATION_ID, builder.build()) }
    }

    fun dismiss(context: Context) {
        NotificationManagerCompat.from(context).cancel(LIVE_NOTIFICATION_ID)
    }

    fun canPostNotifications(context: Context): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) return true
        return ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) ==
            PackageManager.PERMISSION_GRANTED
    }
}
