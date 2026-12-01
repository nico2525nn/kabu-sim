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
}
