package com.kabusim.app

import android.app.Application
import android.content.Context
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextReplacement
import androidx.navigation.compose.rememberNavController
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import com.google.gson.JsonParser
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
import org.junit.Assert.assertNotEquals
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import java.util.concurrent.atomic.AtomicInteger

@RunWith(AndroidJUnit4::class)
class AccountConversionScreenTest {
    @get:org.junit.Rule val compose = createComposeRule()
    private lateinit var context: Context
    private lateinit var server: MockWebServer
    private lateinit var vm: AppViewModel
    private val accountJson = """{"id":"acc1","name":"A","mode":"EASY","version":1,"cash":[],"holdings":[],"marginPositions":[],"valuation":{}}"""
    private val remainderAccount = """{"id":"acc1","name":"A","mode":"EASY","version":1,"cash":[],"holdings":[{"id":"h1","accountId":"acc1","instrumentId":"JP:7203","symbol":"7203","name":"Toyota","market":"JP","currency":"JPY","quantity":"10.2","avgCost":"100","costBasisNative":"1020","price":"100","marketValueJpy":"1020","unrealizedJpy":"0","fractionalRemainder":"0.2","sellableQuantity":"10.2"}],"marginPositions":[],"valuation":{}}"""

    @Before fun setUp() {
        context = ApplicationProvider.getApplicationContext()
        context.getSharedPreferences("kabu-operation-journal", Context.MODE_PRIVATE).edit().clear().apply()
        server = MockWebServer(); server.start()
        val store = SessionStore(context)
        store.clear(); store.setBaseUrl(server.url("/api/v1").toString().trimEnd('/'))
        AppGraph.api.baseUrl = store.baseUrl(); AppGraph.api.token = null
        vm = AppViewModel(context as Application)
    }

    @After fun tearDown() {
        context.getSharedPreferences("kabu-operation-journal", Context.MODE_PRIVATE).edit().clear().apply()
        SessionStore(context).clear()
        if (::server.isInitialized) server.shutdown()
    }

    private fun render() = compose.setContent { KabuSimTheme { AccountScreen(vm, "acc1", rememberNavController()) } }
    private fun last(text: String) { val n = compose.onAllNodesWithText(text).fetchSemanticsNodes(); compose.onAllNodesWithText(text)[n.size - 1].performClick() }
    private fun openConvert() {
        compose.waitUntil(6_000) { compose.onAllNodesWithText("総資産").fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithTag("account-content").performScrollToNode(hasText("両替"))
        compose.onAllNodesWithText("両替")[0].performClick()
        compose.waitUntil(2_000) { compose.onAllNodesWithText("確認").fetchSemanticsNodes().isNotEmpty() }
    }
    private fun firstRequest(suffix: String): RecordedRequest = generateSequence { server.takeRequest() }.first { it.path?.endsWith(suffix) == true }
    private fun amount(req: RecordedRequest): String = JsonParser.parseString(req.body.readUtf8()).asJsonObject.get("amount").asString

    @Test fun conversionUnknownThenNewIntentAndOldExactRetry() {
        val posts = AtomicInteger()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse = when {
                request.path?.contains("/conversions/quote") == true -> MockResponse().setBody("""{"toAmount":"66.55","toCurrency":"USD","rate":"150.25","spreadJpy":"16.64"}""")
                request.path?.endsWith("/conversions") == true -> if (posts.incrementAndGet() == 1)
                    MockResponse().setResponseCode(500).setBody("""{"error":{"code":"UPSTREAM","message":"lost"}}""")
                else MockResponse().setBody("""{"fromAmount":"10000","toAmount":"66.55","rate":"150.25"}""")
                request.path?.contains("/accounts/acc1") == true -> MockResponse().setBody(accountJson)
                else -> MockResponse().setBody("{}")
            }
        }
        render(); openConvert(); last("確認")
        compose.waitUntil(4_000) { compose.onAllNodesWithText("両替する").fetchSemanticsNodes().isNotEmpty() }
        compose.onAllNodesWithText("両替する")[0].performClick()
        compose.waitUntil(4_000) { posts.get() >= 1 }
        val first = firstRequest("/conversions"); val firstKey = first.getHeader("Idempotency-Key")
        // Keep the failed dialog open and start a new 20k intent.
        compose.waitUntil(2_000) { compose.onAllNodes(hasSetTextAction()).fetchSemanticsNodes().isNotEmpty() }
        compose.onAllNodes(hasSetTextAction())[0].performTextReplacement("20000")
        last("確認")
        compose.waitUntil(4_000) { compose.onAllNodesWithText("両替する").fetchSemanticsNodes().isNotEmpty() }
        compose.onAllNodesWithText("両替する")[0].performClick()
        compose.waitUntil(4_000) { posts.get() >= 2 }
        val second = firstRequest("/conversions")
        assertNotEquals(firstKey, second.getHeader("Idempotency-Key")); assertEquals("20000", amount(second))
        compose.waitUntil(4_000) { compose.onAllNodesWithText("再試行").fetchSemanticsNodes().isNotEmpty() }
        compose.onAllNodesWithText("再試行")[0].performClick()
        compose.waitUntil(4_000) { posts.get() >= 3 }
        val retry = firstRequest("/conversions")
        assertEquals(firstKey, retry.getHeader("Idempotency-Key")); assertEquals("10000", amount(retry))
    }

    @Test fun delayedQuoteDoesNotStickBusyOrReviveAfterEdit() {
        val quoteCalls = AtomicInteger()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse = when {
                request.path?.contains("/conversions/quote") == true -> if (quoteCalls.incrementAndGet() == 1) {
                    Thread.sleep(800); MockResponse().setBody("""{"toAmount":"66.55","toCurrency":"USD","rate":"150.25","spreadJpy":"16.64"}""")
                } else MockResponse().setBody("""{"toAmount":"133.11","toCurrency":"USD","rate":"150.25","spreadJpy":"33.28"}""")
                request.path?.contains("/accounts/acc1") == true -> MockResponse().setBody(accountJson)
                else -> MockResponse().setBody("{}")
            }
        }
        render(); openConvert(); compose.onAllNodesWithText("確認")[0].performClick()
        Thread.sleep(80)
        compose.onAllNodes(hasSetTextAction())[0].performTextReplacement("20000")
        compose.onAllNodesWithText("確認")[0].performClick()
        compose.waitUntil(4_000) { compose.onAllNodesWithText("両替する").fetchSemanticsNodes().isNotEmpty() }
        Thread.sleep(900)
        compose.onAllNodesWithText("両替する")[0].performClick()
        assertEquals("20000", amount(firstRequest("/conversions")))
    }

    @Test fun remainderFrozenSnapshotRetriesExactAfterServerReject() {
        val posts = AtomicInteger()
        server.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse = when {
                request.path?.contains("/sell-remainder/estimate") == true -> MockResponse().setBody("""{"accountId":"acc1","instrumentId":"JP:7203","symbol":"7203","currency":"JPY","quantity":"0.2","price":"100","priceTime":"2026-11-30T01:00:00Z","priceSource":"test","amountJpy":"20","feesNative":"0","feesJpy":"0","proceedsJpy":"20","expectedVersion":1,"canSubmit":true,"reasons":[]}""")
                request.path?.endsWith("/sell-remainder") == true -> if (posts.incrementAndGet() == 1)
                    MockResponse().setResponseCode(409).setBody("""{"error":{"code":"VERSION_CONFLICT","message":"changed"}}""")
                else MockResponse().setBody("""{"order":{"id":"o","status":"FILLED"},"fill":{}}""")
                request.path?.contains("/accounts/acc1") == true -> MockResponse().setBody(remainderAccount)
                else -> MockResponse().setBody("{}")
            }
        }
        render()
        compose.waitUntil(6_000) { compose.onAllNodesWithText("端株を売却").fetchSemanticsNodes().isNotEmpty() }
        compose.onAllNodesWithText("端株を売却")[0].performClick()
        compose.waitUntil(4_000) { compose.onAllNodesWithText("売却").fetchSemanticsNodes().isNotEmpty() }
        last("売却")
        compose.waitUntil(4_000) { posts.get() >= 1 }
        val first = firstRequest("/sell-remainder")
        last("閉じる")
        compose.waitUntil(4_000) { compose.onAllNodesWithText("再試行").fetchSemanticsNodes().isNotEmpty() }
        compose.onAllNodesWithText("再試行")[0].performClick()
        compose.waitUntil(4_000) { posts.get() >= 2 }
        val second = firstRequest("/sell-remainder")
        val fb = JsonParser.parseString(first.body.readUtf8()).asJsonObject
        val sb = JsonParser.parseString(second.body.readUtf8()).asJsonObject
        assertEquals(first.getHeader("Idempotency-Key"), second.getHeader("Idempotency-Key"))
        assertEquals("0.2", sb.get("quantity").asString); assertEquals("100", sb.get("price").asString)
        assertEquals(1, sb.get("expectedVersion").asInt); assertEquals(fb, sb)
    }
}
