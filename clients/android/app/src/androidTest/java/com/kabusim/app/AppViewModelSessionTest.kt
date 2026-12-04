package com.kabusim.app

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.ViewModelStore
import com.kabusim.app.data.ApiClient
import com.kabusim.app.data.SessionStore
import com.kabusim.app.ui.AppViewModel
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger

@RunWith(AndroidJUnit4::class)
class AppViewModelSessionTest {
    private lateinit var context: Context
    private lateinit var server: MockWebServer
    private lateinit var vm: AppViewModel
    private val viewModels = ViewModelStore()
    private val logins = AtomicInteger()
    private val accounts = AtomicInteger()

    @Before fun setUp() {
        context = ApplicationProvider.getApplicationContext()
        server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.path.orEmpty()
                return when {
                    path.contains("/auth/login") -> {
                        val n = logins.incrementAndGet()
                        val email = if (n == 1) "a@test.invalid" else "b@test.invalid"
                        val token = if (n == 1) "token-a" else "token-b"
                        MockResponse().setBody("""{"user":{"id":"$email","email":"$email"},"token":"$token","session":{}}""")
                    }
                    path.contains("/accounts") -> {
                        val isA = request.getHeader("Authorization") == "Bearer token-a"
                        if (isA) accounts.incrementAndGet()
                        val id = if (isA) "A" else "B"
                        val response = MockResponse().setBody("""{"accounts":[{"id":"$id","name":"$id","mode":"EASY","version":1}]}""")
                        if (isA) response.setBodyDelay(1200, TimeUnit.MILLISECONDS)
                        response
                    }
                    path.contains("/notifications") -> MockResponse().setBody("""{"notifications":[]}""")
                    path.contains("/settings") -> MockResponse().setBody("""{"density":"BEGINNER","notifications":{},"dailySummary":false,"timezone":"Asia/Tokyo"}""")
                    path.contains("/capabilities") -> MockResponse().setBody("""{"ruleSet":{},"markets":["JP"],"modes":["EASY"],"orderTypes":[],"chartIntervals":[],"chartRanges":[],"provider":{},"replay":false}""")
                    path.contains("/auth/logout") -> MockResponse().setBody("""{"ok":true}""")
                    path.contains("/auth/me") -> MockResponse().setBody("""{"user":{"id":"unknown","email":"unknown"},"settings":{}}""")
                    else -> MockResponse().setBody("{}")
                }
            }
        }
        server.start()
        val store = SessionStore(context)
        store.clear()
        store.setBaseUrl(server.url("/api/v1").toString().trimEnd('/'))
        AppGraph.api.baseUrl = store.baseUrl()
        AppGraph.api.token = null
        InstrumentationRegistry.getInstrumentation().runOnMainSync {
            val factory = ViewModelProvider.AndroidViewModelFactory.getInstance(ApplicationProvider.getApplicationContext())
            vm = ViewModelProvider.create(viewModels, factory)[AppViewModel::class]
        }
    }

    @After fun tearDown() {
        InstrumentationRegistry.getInstrumentation().runOnMainSync { viewModels.clear() }
        SessionStore(context).clear()
        AppGraph.api.token = null
        server.shutdown()
    }

    private fun waitFor(timeoutMs: Long = 5_000, condition: () -> Boolean) {
        val deadline = System.currentTimeMillis() + timeoutMs
        while (System.currentTimeMillis() < deadline) {
            if (condition()) return
            Thread.sleep(25)
        }
        throw AssertionError("condition not met in ${timeoutMs}ms")
    }

    @Test fun oldAccountRefreshCannotOverwriteNextLogin() {
        vm.login("a@test.invalid", "pw")
        waitFor { vm.state.value.email == "a@test.invalid" && accounts.get() > 0 }
        vm.logout()
        waitFor { !vm.state.value.loggedIn }
        vm.login("b@test.invalid", "pw")
        waitFor { vm.state.value.email == "b@test.invalid" && vm.state.value.accounts.any { it.id == "B" } }
        // The delayed A /accounts response arrives now and must be discarded.
        Thread.sleep(1500)
        assertEquals("b@test.invalid", vm.state.value.email)
        assertEquals(listOf("B"), vm.state.value.accounts.map { it.id })
        assertFalse(vm.state.value.accounts.any { it.id == "A" })
    }
}
