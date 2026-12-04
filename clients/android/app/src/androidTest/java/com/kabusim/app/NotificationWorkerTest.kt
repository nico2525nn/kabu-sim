package com.kabusim.app

import android.Manifest
import android.app.NotificationManager
import android.content.Context
import android.content.pm.PackageManager
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.work.ListenableWorker
import androidx.work.testing.TestListenableWorkerBuilder
import com.kabusim.app.data.NotificationCursor
import com.kabusim.app.data.NotificationHelper
import com.kabusim.app.data.NotificationWorker
import com.kabusim.app.data.SessionStore
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import java.util.concurrent.TimeUnit
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class NotificationWorkerTest {
    private lateinit var context: Context
    private lateinit var server: MockWebServer
    private lateinit var store: SessionStore

    @Before fun setUp() {
        context = ApplicationProvider.getApplicationContext()
        if (context.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            val pfd = androidx.test.platform.app.InstrumentationRegistry.getInstrumentation().uiAutomation
                .executeShellCommand("pm grant --user 0 ${context.packageName} android.permission.POST_NOTIFICATIONS")
            val output = java.io.FileInputStream(pfd.fileDescriptor).use { it.readBytes().toString(Charsets.UTF_8) }
            pfd.close()
            Thread.sleep(300)
            if (context.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                throw AssertionError("grant output: $output")
            }
        }
        assertTrue(
            "POST_NOTIFICATIONS must be granted for the worker test",
            context.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED,
        )
        NotificationHelper.ensureChannel(context)
        NotificationHelper.cancelAll(context)
        NotificationCursor.clearAll(context)
        server = MockWebServer()
        server.start()
        store = SessionStore(context)
        store.setBaseUrl(server.url("/api/v1").toString().trimEnd('/'))
        store.save("user-a-token", "a@example.com")
        AppGraph.api.baseUrl = store.baseUrl()
        AppGraph.api.token = "user-a-token"
    }

    @After fun tearDown() {
        if (::context.isInitialized) {
            NotificationHelper.cancelAll(context)
            NotificationCursor.clearAll(context)
        }
        if (::store.isInitialized) {
            store.clear()
            store.setBaseUrl(SessionStore.DEFAULT_BASE)
        }
        AppGraph.api.baseUrl = SessionStore.DEFAULT_BASE
        AppGraph.api.token = null
        if (::server.isInitialized) server.shutdown()
    }

    private fun page(id: String, kind: String = "EXECUTION", next: String = "", nextId: String = ""): String =
        """{"notifications":[{"id":"$id","kind":"$kind","title":"t-$id","body":"b-$id","data":{},"createdAt":"2026-11-30T00:00:00Z"}],"nextBefore":"$next","nextBeforeId":"$nextId"}"""

    private fun activeIds(): List<String> {
        val manager = context.getSystemService(NotificationManager::class.java)
        return manager.activeNotifications.map { it.id.toString() }
    }

    private suspend fun awaitPosted(vararg ids: String) {
        val expected = ids.map { it.hashCode().toString() }
        kotlinx.coroutines.withTimeout(6_000) {
            while (!activeIds().containsAll(expected)) delay(20)
        }
    }

    @Test fun workerFollowsPagesAndPostsWithDurableDedupe() {
        server.enqueue(MockResponse().setBody(page("ntf_1", next = "2026-11-30T00:00:00Z", nextId = "ntf_1")))
        server.enqueue(MockResponse().setBody(page("ntf_2")))
        val first = runBlocking { TestListenableWorkerBuilder<NotificationWorker>(context).build().doWork() }
        assertTrue(first is ListenableWorker.Result.Success)
        assertEquals(2, server.requestCount)
        runBlocking { awaitPosted("ntf_1", "ntf_2") }

        // A later worker run sees the same unread payload but the persisted
        // per-notification watermark suppresses duplicate OS posts.
        server.enqueue(MockResponse().setBody(page("ntf_1")))
        val second = runBlocking { TestListenableWorkerBuilder<NotificationWorker>(context).build().doWork() }
        assertTrue(second is ListenableWorker.Result.Success)
        server.enqueue(MockResponse().setBody(page("ntf_1")))
        val third = runBlocking { TestListenableWorkerBuilder<NotificationWorker>(context).build().doWork() }
        assertTrue(third is ListenableWorker.Result.Success)
        assertEquals(2, activeIds().size)
    }

    @Test fun revokedSessionClearsPrivateWorkerState() {
        server.enqueue(MockResponse().setResponseCode(401).setBody("""{"error":{"code":"UNAUTHENTICATED","message":"revoked"}}"""))
        val result = runBlocking { TestListenableWorkerBuilder<NotificationWorker>(context).build().doWork() }
        assertTrue(result is ListenableWorker.Result.Success)
        assertNull(store.token())
        assertEquals(0, activeIds().size)
    }

    private fun many(prefix: String, count: Int, next: String = "", nextId: String = ""): String {
        val items = (0 until count).joinToString(",") {
            """{"id":"$prefix$it","kind":"MARKET_OPEN","title":"market","body":"never-deliver","data":{},"createdAt":"2026-11-30T00:00:00Z"}"""
        }
        return """{"notifications":[$items],"nextBefore":"$next","nextBeforeId":"$nextId"}"""
    }

    @Test fun workerPagesPastOneHundredButMarketOpenIsNeverDelivered() {
        server.enqueue(MockResponse().setBody(many("old", 100, next = "2026-11-30T00:00:00Z", nextId = "old99")))
        server.enqueue(MockResponse().setBody(many("tail", 1)))
        val result = runBlocking { TestListenableWorkerBuilder<NotificationWorker>(context).build().doWork() }
        assertTrue(result is ListenableWorker.Result.Success)
        assertEquals(2, server.requestCount)
        assertTrue(activeIds().isEmpty())
    }

    @Test fun transientFailureReturnsRetryAndNextRunCanDeliver() {
        server.enqueue(MockResponse().setResponseCode(503).setBody("""{"error":{"code":"UPSTREAM","message":"retry"}}"""))
        val first = runBlocking { TestListenableWorkerBuilder<NotificationWorker>(context).build().doWork() }
        assertTrue(first is ListenableWorker.Result.Retry)
        server.enqueue(MockResponse().setBody(page("ntf_retry")))
        val second = runBlocking { TestListenableWorkerBuilder<NotificationWorker>(context).build().doWork() }
        assertTrue(second is ListenableWorker.Result.Success)
        runBlocking { awaitPosted("ntf_retry") }
    }

    @Test fun delayed401FromPreviousSessionCannotClearNewLogin() = runBlocking {
        server.enqueue(MockResponse().setResponseCode(401).setBody("""{"error":{"code":"UNAUTHENTICATED","message":"old"}}""")
            .setBodyDelay(700, TimeUnit.MILLISECONDS))
        val work = async(Dispatchers.IO) { TestListenableWorkerBuilder<NotificationWorker>(context).build().doWork() }
        val request = kotlinx.coroutines.withContext(Dispatchers.IO) { server.takeRequest(3, TimeUnit.SECONDS) }
        assertEquals("Bearer user-a-token", request?.getHeader("Authorization"))
        store.save("user-b-token", "b@example.com")
        AppGraph.api.token = "user-b-token"
        val result = work.await()
        assertTrue(result is ListenableWorker.Result.Success)
        assertEquals("user-b-token", store.token())
        assertEquals("b@example.com", store.email())
        server.enqueue(MockResponse().setBody(page("ntf_b_after_401")))
        val next = TestListenableWorkerBuilder<NotificationWorker>(context).build().doWork()
        assertTrue(next is ListenableWorker.Result.Success)
        // NotificationManager publishes through the system service; await its
        // observable result rather than assuming notify() is synchronously visible.
        awaitPosted("ntf_b_after_401")
    }

    @Test fun thousandAndOneUnreadResumesCursorWithoutStarvation() = runBlocking {
        val total = 1001
        server.dispatcher = object : okhttp3.mockwebserver.Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val beforeId = request.requestUrl?.queryParameter("beforeId").orEmpty()
                val start = if (beforeId.isBlank()) 0 else beforeId.removePrefix("n").toInt() + 1
                val count = minOf(100, total - start)
                val items = (start until start + count).joinToString(",") {
                    """{"id":"n$it","kind":"MARKET_OPEN","title":"m","body":"never","data":{},"createdAt":"2026-11-30T00:00:00Z"}"""
                }
                val hasNext = start + count < total
                val next = if (hasNext) "2026-11-30T00:00:00Z" else ""
                val nextId = if (hasNext) "n${start + count - 1}" else ""
                return MockResponse().setBody("""{"notifications":[$items],"nextBefore":"$next","nextBeforeId":"$nextId"}""")
            }
        }
        val first = TestListenableWorkerBuilder<NotificationWorker>(context).build().doWork()
        assertTrue(first is ListenableWorker.Result.Success)
        val afterFirst = server.requestCount
        assertTrue("first run should stop at the page budget: $afterFirst", afterFirst in 1..10)
        val second = TestListenableWorkerBuilder<NotificationWorker>(context).build().doWork()
        assertTrue(second is ListenableWorker.Result.Success)
        assertTrue("cursor did not resume the tail: ${server.requestCount}", server.requestCount > afterFirst)
        assertTrue(activeIds().isEmpty())
    }

    @Test fun inFlightResultFromPreviousSessionIsDiscarded() = runBlocking {
        server.enqueue(MockResponse().setBody(page("ntf_old")).setBodyDelay(800, TimeUnit.MILLISECONDS))
        val work = async(Dispatchers.IO) {
            TestListenableWorkerBuilder<NotificationWorker>(context).build().doWork()
        }
        delay(150)
        // Re-login to another user while the first request is in flight.
        store.save("user-b-token", "b@example.com")
        AppGraph.api.token = "user-b-token"
        val result = work.await()
        assertTrue(result is ListenableWorker.Result.Success)
        assertEquals(1, server.requestCount)
        assertTrue("previous user's notification must be discarded", activeIds().isEmpty())
    }

    @Test fun loggedOutWorkerDoesNotCallServerOrPost() {
        server.enqueue(MockResponse().setBody(page("ntf_3")))
        store.clear()
        AppGraph.api.token = null
        val result = runBlocking { TestListenableWorkerBuilder<NotificationWorker>(context).build().doWork() }
        assertTrue(result is ListenableWorker.Result.Success)
        assertEquals(0, server.requestCount)
        assertTrue(activeIds().isEmpty())
    }
}
