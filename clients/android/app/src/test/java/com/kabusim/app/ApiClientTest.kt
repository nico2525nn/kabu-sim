package com.kabusim.app

import com.kabusim.app.data.ApiClient
import com.kabusim.app.data.ApiException
import kotlinx.coroutines.test.runTest
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class ApiClientTest {
    private val server = MockWebServer()
    private lateinit var api: ApiClient

    private fun start() {
        server.start()
        api = ApiClient(server.url("/api/v1").toString().trimEnd('/'))
    }

    @After fun tearDown() { runCatching { server.shutdown() } }

    @Test fun `login sends json and returns token`() = runTest {
        start()
        server.enqueue(MockResponse().setResponseCode(200).setBody("""{"user":{"id":"u","email":"a@example.com"},"token":"tok","session":{"id":"s"}}"""))
        val res = api.login("a@example.com", "password")
        assertEquals("tok", res.token)
        val request = server.takeRequest()
        assertEquals("/api/v1/auth/login", request.path)
        assertEquals("POST", request.method)
        assertTrue(request.body.readUtf8().contains("a@example.com"))
    }

    @Test fun `money command carries bearer and idempotency key`() = runTest {
        start()
        api.token = "tok"
        server.enqueue(MockResponse().setResponseCode(200).setBody("""{"account":{"id":"a"}}"""))
        api.deposit("a", "JPY", "1000", "key-1")
        val request = server.takeRequest()
        assertEquals("Bearer tok", request.getHeader("Authorization"))
        assertEquals("key-1", request.getHeader("Idempotency-Key"))
        assertEquals("application/json; charset=utf-8", request.getHeader("Content-Type"))
    }

    @Test fun `endpoint change with cleared token never sends old bearer`() = runTest {
        start()
        api.token = "server-a-token"
        server.enqueue(MockResponse().setResponseCode(200).setBody("{\"account\":{\"id\":\"a\"}}"))
        api.deposit("a", "JPY", "1000", "k1")
        val a = server.takeRequest()
        assertEquals("Bearer server-a-token", a.getHeader("Authorization"))
        // AppViewModel clears token and generation on endpoint change.
        api.token = null
        api.baseUrl = server.url("/other-api/v1").toString().trimEnd('/')
        server.enqueue(MockResponse().setResponseCode(200).setBody("{\"account\":{\"id\":\"b\"}}"))
        api.deposit("b", "JPY", "1000", "k2")
        val b = server.takeRequest()
        assertEquals(null, b.getHeader("Authorization"))
        assertTrue(b.path!!.startsWith("/other-api/v1/"))
    }

    @Test fun `api error preserves machine code`() = runTest {
        start()
        server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":{"code":"MODE_BLOCKED","message":"blocked"}}"""))
        try { api.account("x") } catch (e: ApiException) { assertEquals(409, e.status); assertEquals("MODE_BLOCKED", e.code); return@runTest }
        throw AssertionError("expected ApiException")
    }
}
