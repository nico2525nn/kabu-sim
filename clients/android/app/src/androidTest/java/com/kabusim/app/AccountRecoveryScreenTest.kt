package com.kabusim.app

import android.app.Application
import android.content.Context
import androidx.compose.runtime.getValue
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.navigation.compose.rememberNavController
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import com.kabusim.app.data.ApiClient
import com.kabusim.app.data.OperationJournal
import com.kabusim.app.data.SessionStore
import com.kabusim.app.ui.AccountScreen
import com.kabusim.app.ui.AppViewModel
import com.kabusim.app.ui.KabuSimTheme
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import java.util.concurrent.TimeUnit

@RunWith(AndroidJUnit4::class)
class AccountRecoveryScreenTest {
    @get:org.junit.Rule val compose = createComposeRule()
    private lateinit var context: Context
    private lateinit var server: MockWebServer
    private lateinit var vm: AppViewModel
    private var depositCalls = 0

    @Before fun setUp() {
        context = ApplicationProvider.getApplicationContext()
        context.getSharedPreferences("kabu-operation-journal", Context.MODE_PRIVATE).edit().clear().apply()
        server = MockWebServer()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                return when {
                    request.path?.contains("/deposits") == true -> {
                        depositCalls++
                        if (depositCalls == 1) MockResponse().setResponseCode(500).setBody("""{"error":{"code":"UPSTREAM","message":"lost"}}""")
                        else MockResponse().setBody("""{"account":{"id":"acc1","name":"A","mode":"EASY","version":2}}""")
                    }
                    request.path?.contains("/accounts/acc1") == true -> MockResponse().setBody(
                        """{"id":"acc1","name":"A","mode":"EASY","version":1,"cash":[],"holdings":[],"marginPositions":[],"valuation":{}}"""
                    )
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
        vm = AppViewModel(context as Application)
    }

    @After fun tearDown() {
        context.getSharedPreferences("kabu-operation-journal", Context.MODE_PRIVATE).edit().clear().apply()
        SessionStore(context).clear()
        server.shutdown()
    }

    @Test fun lostDepositIsRecoveredFromUnresolvedListWithSameKey() {
        compose.setContent {
            KabuSimTheme {
                val nav = rememberNavController()
                AccountScreen(vm, "acc1", nav)
            }
        }
        compose.waitUntil(6_000) { compose.onAllNodesWithText("入金").fetchSemanticsNodes().isNotEmpty() }
        compose.onAllNodesWithText("入金")[0].performClick()
        compose.waitUntil(2_000) { compose.onAllNodesWithText("入金").fetchSemanticsNodes().size >= 2 }
        val nodes = compose.onAllNodesWithText("入金").fetchSemanticsNodes()
        compose.onAllNodesWithText("入金")[nodes.size - 1].performClick()
        compose.waitUntil(6_000) { depositCalls >= 1 }
        var first = server.takeRequest()
        while (!(first.path?.contains("/deposits") == true)) first = server.takeRequest()
        // Dismiss the failed dialog; the lost response left a retryable record.
        val close = compose.onAllNodesWithText("閉じる").fetchSemanticsNodes()
        compose.onAllNodesWithText("閉じる")[close.size - 1].performClick()
        compose.waitUntil(6_000) { compose.onAllNodesWithText("再試行").fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText("再試行").performClick()
        compose.waitUntil(6_000) { depositCalls >= 2 }
        var second = server.takeRequest()
        while (!(second.path?.contains("/deposits") == true)) second = server.takeRequest()
        assertEquals(first.getHeader("Idempotency-Key"), second.getHeader("Idempotency-Key"))
        assertEquals(first.body.readUtf8(), second.body.readUtf8())
    }
}
