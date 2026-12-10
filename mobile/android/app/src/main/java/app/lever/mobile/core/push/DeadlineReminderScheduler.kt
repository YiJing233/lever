package app.lever.mobile.core.push

import android.app.AlarmManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import app.lever.mobile.MainActivity
import app.lever.mobile.R
import app.lever.mobile.i18n.AppLocale
import app.lever.mobile.i18n.L
import app.lever.mobile.model.UnifiedTaskItem
import kotlin.math.abs

/**
 * Schedules local offline task deadline reminders using AlarmManager,
 * mirroring iOS UNUserNotificationCenter deadline alerts + 15m / 1h snooze actions.
 */
object DeadlineReminderScheduler {
    const val ACTION_DEADLINE_FIRE = "app.lever.mobile.ACTION_DEADLINE_FIRE"
    const val EXTRA_DEVICE_ID = "deviceId"
    const val EXTRA_TASK_ID = "taskId"
    const val EXTRA_TITLE = "title"
    private const val PREFS_NAME = "lever_deadline_alarms"
    private const val KEY_ACTIVE_CODES = "active_request_codes"

    fun syncReminders(context: Context, enabled: Boolean, tasks: List<UnifiedTaskItem>) {
        val am = context.getSystemService(Context.ALARM_SERVICE) as AlarmManager
        val prefs = context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        val previousCodes = prefs.getStringSet(KEY_ACTIVE_CODES, emptySet()).orEmpty()
            .mapNotNull { it.toIntOrNull() }
            .toSet()

        val nowMs = System.currentTimeMillis()
        val eligible = if (!enabled) emptyList() else tasks.filter {
            !it.isCompletedOrClosed && !it.isSnoozed(nowMs) && (it.dueAt ?: 0L) > nowMs
        }.sortedBy { it.dueAt }.take(40)

        val nextCodes = mutableSetOf<Int>()
        for (task in eligible) {
            val triggerAt = task.dueAt ?: continue
            val reqCode = abs("deadline:${task.deviceId}:${task.taskId}".hashCode())
            nextCodes.add(reqCode)
            val intent = Intent(context, DeadlineAlarmReceiver::class.java).apply {
                action = ACTION_DEADLINE_FIRE
                putExtra(EXTRA_DEVICE_ID, task.deviceId)
                putExtra(EXTRA_TASK_ID, task.taskId)
                putExtra(EXTRA_TITLE, task.title)
            }
            val pi = PendingIntent.getBroadcast(
                context,
                reqCode,
                intent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
            runCatching {
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S && !am.canScheduleExactAlarms()) {
                    am.setAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, triggerAt, pi)
                } else {
                    am.setExactAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, triggerAt, pi)
                }
            }
        }

        // Cancel stale alarms for disabled reminders or completed/archived/deleted/snoozed tasks.
        for (staleCode in previousCodes - nextCodes) {
            val cancelIntent = Intent(context, DeadlineAlarmReceiver::class.java).apply {
                action = ACTION_DEADLINE_FIRE
            }
            val existing = PendingIntent.getBroadcast(
                context,
                staleCode,
                cancelIntent,
                PendingIntent.FLAG_NO_CREATE or PendingIntent.FLAG_IMMUTABLE,
            )
            if (existing != null) {
                runCatching { am.cancel(existing) }
                existing.cancel()
            }
        }
        prefs.edit().putStringSet(KEY_ACTIVE_CODES, nextCodes.map { it.toString() }.toSet()).apply()
    }

    fun scheduleSnooze(context: Context, deviceId: String, taskId: String, title: String, minutes: Int) {
        val am = context.getSystemService(Context.ALARM_SERVICE) as AlarmManager
        val triggerAt = System.currentTimeMillis() + minutes * 60_000L
        val reqCode = abs("snooze:$deviceId:$taskId".hashCode())
        val intent = Intent(context, DeadlineAlarmReceiver::class.java).apply {
            action = ACTION_DEADLINE_FIRE
            putExtra(EXTRA_DEVICE_ID, deviceId)
            putExtra(EXTRA_TASK_ID, taskId)
            putExtra(EXTRA_TITLE, title)
        }
        val pi = PendingIntent.getBroadcast(
            context,
            reqCode,
            intent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        runCatching { am.setAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, triggerAt, pi) }
    }
}

class DeadlineAlarmReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        AppLocale.init(context)
        val deviceId = intent.getStringExtra(DeadlineReminderScheduler.EXTRA_DEVICE_ID).orEmpty()
        val taskId = intent.getStringExtra(DeadlineReminderScheduler.EXTRA_TASK_ID).orEmpty()
        val title = intent.getStringExtra(DeadlineReminderScheduler.EXTRA_TITLE).orEmpty().ifBlank { L("待办任务已到期", "Task deadline reached") }
        if (!LiveProgressNotifier.canPostNotifications(context)) return

        LiveProgressNotifier.ensureChannels(context)
        val notifId = abs("deadline_notif:$deviceId:$taskId".hashCode())

        val openIntent = Intent(context, MainActivity::class.java).apply {
            action = Intent.ACTION_VIEW
            data = Uri.parse("leverdevice://works?device=${Uri.encode(deviceId)}&task=${Uri.encode(taskId)}")
            flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
        }
        val openPi = PendingIntent.getActivity(
            context,
            notifId,
            openIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )

        val snooze15Pi = buildSnoozePendingIntent(context, notifId + 1, deviceId, taskId, title, 15, notifId)
        val snooze60Pi = buildSnoozePendingIntent(context, notifId + 2, deviceId, taskId, title, 60, notifId)

        val notification = NotificationCompat.Builder(context, LiveProgressNotifier.CHANNEL_DEADLINES)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(L("任务截止提醒", "Task deadline reminder"))
            .setContentText(title)
            .setAutoCancel(true)
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setContentIntent(openPi)
            .addAction(0, L("推迟 15 分钟", "Snooze 15m"), snooze15Pi)
            .addAction(0, L("推迟 1 小时", "Snooze 1h"), snooze60Pi)
            .build()

        runCatching { NotificationManagerCompat.from(context).notify(notifId, notification) }
    }

    private fun buildSnoozePendingIntent(
        context: Context,
        reqCode: Int,
        deviceId: String,
        taskId: String,
        title: String,
        minutes: Int,
        notifId: Int,
    ): PendingIntent {
        val i = Intent(context, NotificationActionReceiver::class.java).apply {
            action = NotificationActionReceiver.ACTION_SNOOZE_DEADLINE
            putExtra(DeadlineReminderScheduler.EXTRA_DEVICE_ID, deviceId)
            putExtra(DeadlineReminderScheduler.EXTRA_TASK_ID, taskId)
            putExtra(DeadlineReminderScheduler.EXTRA_TITLE, title)
            putExtra(NotificationActionReceiver.EXTRA_SNOOZE_MINUTES, minutes)
            putExtra(NotificationActionReceiver.EXTRA_NOTIFICATION_ID, notifId)
        }
        return PendingIntent.getBroadcast(
            context,
            reqCode,
            i,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
    }
}
