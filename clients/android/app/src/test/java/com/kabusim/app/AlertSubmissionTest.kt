package com.kabusim.app

import com.kabusim.app.data.AlertInput
import com.kabusim.app.data.AlertOutcome
import com.kabusim.app.data.AlertSubmission
import com.kabusim.app.data.ApiClient
import kotlinx.coroutines.test.runTest
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import java.util.Collections

class AlertSubmissionTest {
    // A server that keeps receipts: a repeated key gets the first answer, even if the alert is gone.
    private val server = MockWebServer()
    private val keys = Collections.synchronizedList(mutableListOf<String>())
    private val receipts = Collections.synchronizedMap(mutableMapOf<String, String>())
    private val alerts = Collections.synchronizedMap(linkedMapOf<String, String>())
    @Volatile private var lose = false
    @Volatile private var offline = false
    private lateinit var submission: AlertSubmission
    private val input = AlertInput("JP:7203", "ABOVE", "3000")

    @Before fun setUp() {
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                if (request.method == "GET") {
                    return if (offline) MockResponse().setResponseCode(503) else MockResponse().setBody("""{"alerts":[${alerts.values.joinToString(",")}]}""")
                }
                val key = request.getHeader("Idempotency-Key").orEmpty()
                keys += key
                val body = receipts.getOrPut(key) {
                    val id = "a${receipts.size + 1}"
                    """{"id":"$id","instrumentId":"JP:7203","condition":"ABOVE","price":"3000"}""".also { alerts[id] = it }
                }
                return if (lose) MockResponse().setResponseCode(503) else MockResponse().setResponseCode(201).setBody(body)
            }
        }
        server.start()
        submission = AlertSubmission(ApiClient(server.url("/api/v1").toString().trimEnd('/')))
    }

    @After fun tearDown() { runCatching { server.shutdown() } }

    @Test fun `a lost alert is retried with the same key and the next one is new`() = runTest {
        lose = true; offline = true
        assertTrue(submission.submit(input) is AlertOutcome.Failed)
        lose = false; offline = false
        assertTrue(submission.submit(input) is AlertOutcome.Saved)
        assertEquals(1, alerts.size)
        assertTrue(submission.submit(input) is AlertOutcome.Saved)
        assertEquals(2, alerts.size)
        assertEquals(keys[0], keys[1])
        assertNotEquals(keys[1], keys[2])
    }

    @Test fun `an alert whose response was lost is found in the list`() = runTest {
        lose = true
        val result = submission.submit(input.copy(price = "3000.0"))
        assertEquals("a1", (result as AlertOutcome.Saved).alert.id)
    }

    @Test fun `an alert deleted before the retry is not reported as saved`() = runTest {
        lose = true; offline = true
        submission.submit(input)
        lose = false; offline = false
        alerts.clear()
        assertTrue(submission.submit(input) is AlertOutcome.Gone)
        assertTrue(submission.submit(input) is AlertOutcome.Saved)
        assertEquals(1, alerts.size)
    }
}
