package com.kabusim.app

import com.google.gson.Gson
import com.google.gson.JsonParser
import com.kabusim.app.data.ApiClient
import com.kabusim.app.data.OrderInput
import kotlinx.coroutines.test.runTest
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Test

class OrderSerializationTest {
    @Test fun frozenOrderRoundTripUsesActualGsonAndHttpSerializer() = runTest {
        val server = MockWebServer()
        server.start()
        try {
            val api = ApiClient(server.url("/api/v1").toString().trimEnd('/'))
            val frozen = OrderInput(accountId = "A", instrumentId = "US:AAPL", side = "BUY",
                type = "LIMIT", quantity = "3", limitPrice = "100.13", settlementCurrency = "USD",
                takeProfitPrice = "110", stopLossPrice = "90", memo = "same frozen command", expectedVersion = 4)
            val gson = Gson()
            val journalJson = gson.toJson(frozen)
            val restored = gson.fromJson(journalJson, OrderInput::class.java)
            for (command in listOf(frozen, restored)) {
                server.enqueue(MockResponse().setResponseCode(201).setBody("""{"orders":[{"id":"order1","status":"FILLED"}],"fills":[],"estimate":{}}"""))
                val result = api.place(command, "frozen-key")
                assertEquals("FILLED", result.orders[0].status)
                val request = server.takeRequest()
                assertEquals("/api/v1/orders", request.path)
                assertEquals("frozen-key", request.getHeader("Idempotency-Key"))
                assertEquals(journalJson, request.body.readUtf8())
            }
            val payload = JsonParser.parseString(journalJson).asJsonObject
            assertEquals(4, payload.get("expectedVersion").asInt)
            assertEquals("A", payload.get("accountId").asString)
            assertFalse(payload.has("sellAll"))
        } finally { server.shutdown() }
    }

    @Test fun easyCommandCarriesConfirmedPriceAndFxThroughJournalAndWire() = runTest {
        val server = MockWebServer()
        server.start()
        try {
            val api = ApiClient(server.url("/api/v1").toString().trimEnd('/'))
            val frozen = OrderInput(accountId = "A", instrumentId = "US:AAPL", side = "BUY", type = "easy",
                amountJpy = "10000", settlementCurrency = "JPY", expectedVersion = 4,
                expectedPrice = "100.12", expectedFxRate = "150.25")
            val journalJson = Gson().toJson(frozen)
            val restored = Gson().fromJson(journalJson, OrderInput::class.java)
            server.enqueue(MockResponse().setResponseCode(201).setBody("""{"order":{"id":"o1","status":"FILLED"},"estimate":{}}"""))
            api.easy(restored, "easy-key")
            val body = JsonParser.parseString(server.takeRequest().body.readUtf8()).asJsonObject
            assertEquals("100.12", body.get("expectedPrice").asString)
            assertEquals("150.25", body.get("expectedFxRate").asString)
        } finally { server.shutdown() }
    }
}
