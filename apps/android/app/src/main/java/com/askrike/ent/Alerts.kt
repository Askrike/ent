package com.askrike.ent

import android.Manifest
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.NetworkType
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import com.askrike.ent.kit.APIClient
import com.askrike.ent.kit.ClaudeSession
import com.askrike.ent.kit.EntJson
import com.askrike.ent.kit.KeystoreCredentialStore
import com.askrike.ent.kit.MarkdownText
import com.askrike.ent.kit.OkHttpTransport
import com.askrike.ent.kit.SessionActivity
import com.askrike.ent.kit.SessionKey
import com.askrike.ent.kit.ToolInput
import com.askrike.ent.kit.activity
import com.askrike.ent.kit.displayTitle
import com.askrike.ent.kit.preview
import kotlinx.serialization.Serializable
import java.util.concurrent.TimeUnit

data class SessionAlert(val key: SessionKey, val reason: Reason, val title: String, val body: String, val sandboxName: String) {
    enum class Reason(val text: String) { NeedsYou("needs you"), Finished("finished") }

    val threadId: String get() = key.sandboxId + "/" + key.sessionId
}

/** What each session was doing when the app last looked, to tell when one that was working needs you or finished. */
@Serializable
data class SessionWatch(val activities: Map<String, String> = emptyMap()) {
    companion object {
        fun of(sessions: List<ClaudeSession>) = SessionWatch(sessions.associate { id(it) to it.activity.name })
        private fun id(session: ClaudeSession) = session.sandboxId + "/" + session.id
    }

    fun alerts(sessions: List<ClaudeSession>): List<SessionAlert> = sessions.mapNotNull { session ->
        val before = activities[id(session)] ?: return@mapNotNull null
        if (before != SessionActivity.Working.name || session.attached) return@mapNotNull null
        val reason = when (session.activity) {
            SessionActivity.NeedsYou -> SessionAlert.Reason.NeedsYou
            SessionActivity.Idle, SessionActivity.Stopped -> SessionAlert.Reason.Finished
            else -> return@mapNotNull null
        }
        val detail = when (reason) {
            SessionAlert.Reason.NeedsYou -> session.preview
            SessionAlert.Reason.Finished -> ToolInput.oneLine(MarkdownText.plainText(session.lastMessage), 180)
        }
        val lead = "Claude ${reason.text} · ${session.sandboxName}"
        SessionAlert(session.key, reason, session.displayTitle, if (detail.isEmpty()) lead else lead + "\n" + detail, session.sandboxName)
    }
}

/**
 * Optional local notifications when a session that was working needs you or finishes, checked in the
 * background by WorkManager: the counterpart of the iOS app's Background App Refresh.
 */
object Alerts {
    const val CHANNEL = "sessions"
    const val EXTRA_SANDBOX = "sandboxId"
    const val EXTRA_SESSION = "sessionId"
    private const val WORK = "ent.refresh"

    fun createChannel(context: Context) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
        val channel = NotificationChannel(CHANNEL, "Sessions", NotificationManager.IMPORTANCE_DEFAULT).apply {
            description = "When a session that was working needs you or finishes"
        }
        context.getSystemService(NotificationManager::class.java).createNotificationChannel(channel)
    }

    fun permitted(context: Context): Boolean =
        Build.VERSION.SDK_INT < 33 || ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED

    fun remember(context: Context, sessions: List<ClaudeSession>) {
        if (Launch.isDemo) return
        (context.applicationContext as EntApplication).preferences.alertWatch = EntJson.encodeToString(SessionWatch.serializer(), SessionWatch.of(sessions))
    }

    fun schedule(context: Context) {
        val prefs = (context.applicationContext as EntApplication).preferences
        val work = WorkManager.getInstance(context)
        if (!prefs.alertsEnabled || Launch.isDemo) {
            work.cancelUniqueWork(WORK)
            return
        }
        val request = PeriodicWorkRequestBuilder<RefreshWorker>(15, TimeUnit.MINUTES)
            .setConstraints(Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build())
            .build()
        work.enqueueUniquePeriodicWork(WORK, ExistingPeriodicWorkPolicy.KEEP, request)
    }

    fun forget(context: Context) {
        (context.applicationContext as EntApplication).preferences.alertWatch = null
        NotificationManagerCompat.from(context).cancelAll()
        WorkManager.getInstance(context).cancelUniqueWork(WORK)
    }

    suspend fun check(context: Context) {
        val app = context.applicationContext as EntApplication
        if (!app.preferences.alertsEnabled) return
        val credentials = KeystoreCredentialStore(context).load() ?: return
        val client = APIClient(credentials.server, credentials.token, OkHttpTransport(requestTimeoutSeconds = 15))
        val sessions = runCatching { client.allSessions() }.getOrNull() ?: return
        val previous = app.preferences.alertWatch?.let { runCatching { EntJson.decodeFromString<SessionWatch>(it) }.getOrNull() } ?: SessionWatch()
        val alerts = previous.alerts(sessions)
        remember(context, sessions)
        alerts.forEach { post(context, it) }
    }

    private fun post(context: Context, alert: SessionAlert) {
        if (!permitted(context)) return
        val open = Intent(context, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP
            putExtra(EXTRA_SANDBOX, alert.key.sandboxId)
            putExtra(EXTRA_SESSION, alert.key.sessionId)
        }
        val pending = PendingIntent.getActivity(context, alert.threadId.hashCode(), open, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val notification = NotificationCompat.Builder(context, CHANNEL)
            .setSmallIcon(R.drawable.ent_mark)
            .setContentTitle(alert.title)
            .setContentText(alert.body.substringBefore("\n"))
            .setStyle(NotificationCompat.BigTextStyle().bigText(alert.body))
            .setContentIntent(pending)
            .setAutoCancel(true)
            .setGroup(alert.threadId)
            .build()
        try {
            NotificationManagerCompat.from(context).notify(alert.threadId + "/" + alert.reason.name, 1, notification)
        } catch (_: SecurityException) {
        }
    }
}

class RefreshWorker(context: Context, params: WorkerParameters) : CoroutineWorker(context, params) {
    override suspend fun doWork(): Result {
        Alerts.check(applicationContext)
        return Result.success()
    }
}
