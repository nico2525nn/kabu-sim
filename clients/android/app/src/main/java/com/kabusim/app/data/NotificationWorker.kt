package com.kabusim.app.data

import android.content.Context
import androidx.work.CoroutineWorker
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.NetworkType
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import androidx.work.Constraints
import java.util.concurrent.TimeUnit

/**
 * Concrete OS delivery while the app is not visible. WorkManager is not push:
 * periodic work is OS-scheduled with a 15-minute minimum and network/dose
 * deferral. The foreground SSE path delivers immediately while the process is
 * alive. No FCM credentials or external push service are required.
 */
class NotificationWorker(appContext: Context, params: WorkerParameters) : CoroutineWorker(appContext, params) {
    override suspend fun doWork(): Result {
        val store = SessionStore(applicationContext)
        val session = store.snapshot()
        val token = session.token ?: return Result.success()
        val base = session.baseUrl
        val api = ApiClient(base).apply { this.token = token }
        return runCatching {
            val identity = base + "|" + session.email
            fun changed(): Boolean = store.snapshot() != session
            fun postAll(list: List<AppNotification>) {
                for (notification in list.filter { it.readAt == null }) {
                    store.ifCurrent(session) { NotificationHelper.post(applicationContext, notification) }
                }
            }
            // Always check the newest head first, then resume the durable
            // backlog cursor. A burst larger than the page budget cannot
            // starve older unread items forever.
            val head = api.notifications(unread = true, limit = 100)
            if (changed()) return Result.success()
            postAll(head.notifications)
            var used = 1
            var cursor = NotificationCursor.load(applicationContext, identity)
            if (cursor != null) {
                var (before, beforeId) = cursor
                while (used < 10 && before.isNotBlank()) {
                    val page = api.notifications(unread = true, limit = 100, before = before, beforeId = beforeId)
                    if (changed()) return Result.success()
                    postAll(page.notifications)
                    used++
                    if (page.nextBefore.isBlank()) {
                        NotificationCursor.clear(applicationContext, identity)
                        break
                    }
                    before = page.nextBefore
                    beforeId = page.nextBeforeId
                    NotificationCursor.save(applicationContext, identity, before, beforeId)
                }
            } else {
                var before = head.nextBefore
                var beforeId = head.nextBeforeId
                while (used < 10 && before.isNotBlank()) {
                    val page = api.notifications(unread = true, limit = 100, before = before, beforeId = beforeId)
                    if (changed()) return Result.success()
                    postAll(page.notifications)
                    used++
                    if (page.nextBefore.isBlank()) {
                        NotificationCursor.clear(applicationContext, identity)
                        break
                    }
                    before = page.nextBefore
                    beforeId = page.nextBeforeId
                    NotificationCursor.save(applicationContext, identity, before, beforeId)
                }
            }
            Result.success()
        }.getOrElse { error ->
            if (error is ApiException && (error.status == 401 || error.status == 403)) {
                // Compare-and-clear: a late A response must not erase B.
                store.clearIfCurrent(token, base) {
                    NotificationHelper.cancelAll(applicationContext)
                    NotificationScheduler.cancel(applicationContext)
                    NotificationCursor.clearAll(applicationContext)
                }
                Result.success()
            } else {
                Result.retry()
            }
        }
    }
}

object NotificationScheduler {
    private const val NAME = "kabu-notification-poll"

    fun schedule(context: Context) {
        val request = PeriodicWorkRequestBuilder<NotificationWorker>(15, TimeUnit.MINUTES)
            .setConstraints(Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build())
            .build()
        WorkManager.getInstance(context).enqueueUniquePeriodicWork(NAME, ExistingPeriodicWorkPolicy.UPDATE, request)
    }

    fun cancel(context: Context) {
        WorkManager.getInstance(context).cancelUniqueWork(NAME)
    }
}
