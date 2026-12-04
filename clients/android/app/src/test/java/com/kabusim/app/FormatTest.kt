package com.kabusim.app

import com.kabusim.app.ui.*
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class FormatTest {
    @Test fun moneyAndSignedValues() {
        assertTrue(money("2000000").contains("2,000,000"))
        assertTrue(money("-1500").startsWith("-"))
        assertEquals("+6.67%", percent("6.666"))
        assertEquals("29.550827", quantity("29.550827"))
        assertEquals("かんたん", modeLabel("EASY"))
    }

    @Test fun usdPricesKeepSubPennyPrecision() {
        assertEquals("$0.4321", priceMoney("0.4321", "USD"))
        assertEquals("$3,409.00", priceMoney("3409", "USD"))
        assertEquals("¥3,409", priceMoney("3409", "JPY"))
    }
    @org.junit.Test
    fun easySaleShowsUsdProceedsInsteadOfYenEquivalent() {
        val estimate = com.kabusim.app.data.OrderEstimate(
            product = "CASH", side = "SELL", settlementCurrency = "USD",
            totalNative = "12.3456", totalJpy = "1800", requiredCash = "0",
        )
        org.junit.Assert.assertEquals("受取概算" to "$12.3456", com.kabusim.app.ui.estimatedOrderAmount(estimate))
        org.junit.Assert.assertEquals("受取概算" to "¥1,800", com.kabusim.app.ui.estimatedOrderAmount(estimate.copy(settlementCurrency = "JPY")))
    }
}
