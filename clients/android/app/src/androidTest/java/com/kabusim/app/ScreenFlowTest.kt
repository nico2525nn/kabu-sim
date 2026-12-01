@file:Suppress("INVISIBLE_MEMBER", "INVISIBLE_REFERENCE")
package com.kabusim.app

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.geometry.Offset
import androidx.compose.material3.LocalUsingExpressiveTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextReplacement
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.test.click
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertIsEnabled
import androidx.test.ext.junit.runners.AndroidJUnit4
import com.kabusim.app.data.AccountDetail
import com.kabusim.app.data.AccountSummary
import com.kabusim.app.data.Bar
import com.kabusim.app.data.Instrument
import com.kabusim.app.data.MarginPosition
import com.kabusim.app.data.Quote
import com.kabusim.app.ui.ChartTap
import com.kabusim.app.ui.KabuSimTheme
import com.kabusim.app.ui.OrderSheet
import com.kabusim.app.ui.PriceChart
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class ScreenFlowTest {
    @get:Rule val compose = createComposeRule()
    private lateinit var server: MockWebServer

    private val estimateJson = """
        {"accountId":"acc","instrumentId":"US:TEST","symbol":"TEST","name":"Test","market":"US","currency":"USD",
         "mode":"EASY","side":"BUY","product":"CASH","effect":"OPEN","type":"easy","quantity":"10","amountJpy":"10000",
         "price":"100","grossNative":"1000","feesNative":"0","feesJpy":"0","totalNative":"1000","totalJpy":"150000",
         "requiredCash":"1000","reservationCurrency":"USD","availableCash":"2000","availableQuantity":"0",
         "settlementCurrency":"JPY","canSubmit":true,"reasons":[],"marketOpen":true}
    """.trimIndent()

    @Before fun setUp() {
        server = MockWebServer()
        server.start()
        AppGraph.api.baseUrl = server.url("/api/v1").toString().trimEnd('/')
        AppGraph.api.token = "test-token"
    }

    @After fun tearDown() {
        server.shutdown()
    }

    private fun enqueueEstimate() {
        server.enqueue(MockResponse().setResponseCode(200).setBody(estimateJson).addHeader("Content-Type", "application/json"))
    }

    @Test fun themeUsesOfficialExpressiveCompositionAndNeutralRoles() {
        var expressive = false
        var primary = androidx.compose.ui.graphics.Color.Unspecified
        var surface = androidx.compose.ui.graphics.Color.Unspecified
        compose.setContent { KabuSimTheme { expressive = LocalUsingExpressiveTheme.current; primary = MaterialTheme.colorScheme.primary; surface = MaterialTheme.colorScheme.surface } }
        compose.waitForIdle()
        assertTrue("KabuSimTheme must use MaterialExpressiveTheme", expressive)
        assertTrue("primary and neutral surface must be distinct role colors", primary != surface)
    }

    @Test fun priceChartTapUsesTimeGeometryAndSnapsToCandle() {
        val bars = listOf(
            Bar(t = "2026-11-27T00:00:00Z", o = "100", h = "110", l = "90", c = "105", v = "1000"),
            Bar(t = "2026-11-30T00:00:00Z", o = "105", h = "115", l = "95", c = "110", v = "1000"),
            Bar(t = "2026-12-01T00:00:00Z", o = "110", h = "120", l = "100", c = "115", v = "1000"),
        )
        var tap: ChartTap? = null
        compose.setContent { KabuSimTheme { PriceChart(bars, "line", emptyList(), showRsi = false, drawings = emptyList(), onTap = { tap = it }) } }
        compose.onNodeWithTag("price-chart", useUnmergedTree = true).performTouchInput {
            click(Offset(width * 0.75f, height * 0.10f))
        }
        compose.waitForIdle()
        assertNotNull(tap)
        assertEquals("2026-11-30T00:00:00Z", tap!!.time)
        assertTrue(tap!!.price in 90.0..120.0)
    }

    @Test fun shortRepaySheetFreezesMarginCloseIntent() {
        val account = AccountSummary(id = "acc", name = "main", mode = "FULL")
        val position = MarginPosition(id = "pos1", accountId = "acc", instrumentId = "US:TEST", symbol = "TEST",
            side = "SHORT", quantity = "100", entryPrice = "100", sellableQuantity = "100", status = "OPEN")
        val detail = AccountDetail(id = "acc", name = "main", mode = "FULL", marginPositions = listOf(position))
        val instrument = Instrument(id = "US:TEST", market = "US", localSymbol = "TEST", name = "Test", currency = "USD")
        enqueueEstimate()
        compose.setContent {
            KabuSimTheme {
                OrderSheet(account, detail, instrument, Quote(price = "100", currency = "USD"), initialSide = "BUY",
                    initialPositionId = "pos1", onDismiss = {}, onDone = {})
            }
        }
        compose.waitUntil(6_000) { server.requestCount >= 1 }
        val request = server.takeRequest()
        val body = request.body.readUtf8()
        assertTrue(body, body.contains("\"side\":\"BUY\""))
        assertTrue(body, body.contains("\"product\":\"MARGIN\""))
        assertTrue(body, body.contains("\"effect\":\"CLOSE\""))
        assertTrue(body, body.contains("\"marginPositionId\":\"pos1\""))
    }

    @Test fun fullOrderDisplaysFilledArrayResponse() {
        server.dispatcher = object : okhttp3.mockwebserver.Dispatcher() {
            override fun dispatch(request: okhttp3.mockwebserver.RecordedRequest): MockResponse =
                if (request.path?.endsWith("/orders/estimate") == true) {
                    MockResponse().setBody(estimateJson.replace("\"mode\":\"EASY\"", "\"mode\":\"FULL\"")
                        .replace("\"type\":\"easy\"", "\"type\":\"MARKET\"").replace("\"quantity\":\"10\"", "\"quantity\":\"100\""))
                } else {
                    MockResponse().setResponseCode(201).setBody("""{"orders":[{"id":"full1","symbol":"TEST","status":"FILLED","quantity":"100","filledQuantity":"100"}],"fills":[{"id":"fill1","orderId":"full1","quantity":"100"}]}""")
                }
        }
        compose.setContent {
            KabuSimTheme {
                OrderSheet(AccountSummary(id = "acc", name = "main", mode = "FULL"),
                    AccountDetail(id = "acc", name = "main", mode = "FULL"),
                    Instrument(id = "US:TEST", market = "US", localSymbol = "TEST", name = "Test", currency = "USD"),
                    Quote(price = "100", currency = "USD"), initialSide = "BUY", initialPositionId = null,
                    onDismiss = {}, onDone = {})
            }
        }
        compose.onNodeWithText("数量（可能 0）").performTextReplacement("100")
        compose.onNodeWithContentDescription("出口を予約").performScrollTo().performClick()
        compose.waitUntil(6_000) { compose.onAllNodesWithText("利益確定").fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText("利益確定").performScrollTo().performTextReplacement("120")
        compose.onNodeWithText("損切り").performScrollTo().performTextReplacement("90")
        compose.waitUntil(6_000) { compose.onAllNodesWithText("約定概算").fetchSemanticsNodes().isNotEmpty() }
        compose.waitUntil(6_000) { runCatching { compose.onNodeWithText("確認へ").assertIsEnabled() }.isSuccess }
        compose.onNodeWithText("確認へ").performScrollTo().performClick()
        compose.onNodeWithText("利益確定 120.00 USD").assertExists()
        compose.onNodeWithText("損切り 90.00 USD").assertExists()
        compose.onNodeWithText("確定").performScrollTo().performClick()
        compose.waitUntil(6_000) { compose.onAllNodesWithText("約定 TEST").fetchSemanticsNodes().isNotEmpty() }
    }

    @Test fun confirmationFreezesCommandAndRetryReusesIdempotencyKey() {
        val account = AccountSummary(id = "acc", name = "main", mode = "EASY")
        val detail = AccountDetail(id = "acc", name = "main", mode = "EASY")
        val instrument = Instrument(id = "US:TEST", market = "US", localSymbol = "TEST", name = "Test", currency = "USD")
        enqueueEstimate()
        server.enqueue(MockResponse().setResponseCode(500).setBody("""{"error":{"code":"PROVIDER_UNAVAILABLE","message":"retry"}}""").setBodyDelay(3, java.util.concurrent.TimeUnit.SECONDS))
        server.enqueue(MockResponse().setResponseCode(201).setBody("""{"order":{"id":"ord1","status":"FILLED"}}"""))
        compose.setContent {
            KabuSimTheme {
                OrderSheet(account, detail, instrument, Quote(price = "100", currency = "USD"), initialSide = "BUY",
                    initialPositionId = null, onDismiss = {}, onDone = {})
            }
        }
        compose.waitUntil(6_000) { server.requestCount >= 1 }
        server.takeRequest() // estimate
        compose.waitUntil(2_000) { compose.onAllNodesWithText("必要資金").fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText("確認へ").performClick()
        compose.waitUntil(2_000) { compose.onAllNodesWithText("確定").fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText("確定").performClick()
        compose.waitUntil(6_000) { server.requestCount >= 2 }
        compose.onNodeWithText("戻る").assertIsNotEnabled()
        // First attempt returned 500; the retry button must reuse the same
        // frozen command and idempotency key.
        compose.waitUntil(6_000) { compose.onAllNodesWithText("確定").fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText("確定").performClick()
        compose.waitUntil(6_000) { server.requestCount >= 3 }
        val first = server.takeRequest()
        val second = server.takeRequest()
        assertEquals(first.getHeader("Idempotency-Key"), second.getHeader("Idempotency-Key"))
        assertEquals(first.body.readUtf8(), second.body.readUtf8())
    }

    @Test fun easyUsdSettlementSelectorChangesEstimateCommand() {
        val account = AccountSummary(id = "acc", name = "main", mode = "EASY")
        val detail = AccountDetail(id = "acc", name = "main", mode = "EASY")
        val instrument = Instrument(id = "US:TEST", market = "US", localSymbol = "TEST", name = "Test", currency = "USD")
        enqueueEstimate()
        enqueueEstimate()
        compose.setContent {
            KabuSimTheme {
                OrderSheet(account, detail, instrument, Quote(price = "100", currency = "USD"), initialSide = "BUY",
                    initialPositionId = null, onDismiss = {}, onDone = {})
            }
        }
        compose.waitUntil(6_000) { server.requestCount >= 1 }
        server.takeRequest()
        compose.onNodeWithText("USD", useUnmergedTree = true).performClick()
        compose.waitUntil(6_000) { server.requestCount >= 2 }
        val second = server.takeRequest().body.readUtf8()
        assertTrue(second, second.contains("\"settlementCurrency\":\"USD\""))
        assertTrue(second, second.contains("\"type\":\"easy\""))
    }
}
