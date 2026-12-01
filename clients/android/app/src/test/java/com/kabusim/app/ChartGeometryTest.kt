package com.kabusim.app

import com.kabusim.app.data.Bar
import com.kabusim.app.ui.ChartGeometry
import com.kabusim.app.ui.ChartTap
import com.kabusim.app.ui.chartTapAt
import com.kabusim.app.ui.trendDrawing
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ChartGeometryTest {
    private fun bar(t: String) = Bar(t = t, o = "100", h = "110", l = "90", c = "105", v = "1000")

    @Test fun weekendGapUsesRealTimeNotEqualIndexSpacing() {
        val bars = listOf(bar("2026-11-27T00:00:00Z"), bar("2026-11-30T00:00:00Z"), bar("2026-12-01T00:00:00Z"))
        val g = ChartGeometry.from(bars)
        assertTrue(g.usesTime)
        val left = 0f
        val right = 100f
        val first = g.x(1, left, right) - g.x(0, left, right)
        val second = g.x(2, left, right) - g.x(1, left, right)
        assertTrue("weekend gap must be wider: $first vs $second", first > second * 2.5f)
    }

    @Test fun nearestIndexUsesTimePosition() {
        val bars = listOf(bar("2026-11-27T00:00:00Z"), bar("2026-11-30T00:00:00Z"), bar("2026-12-01T00:00:00Z"))
        val g = ChartGeometry.from(bars)
        assertEquals(0, g.nearestIndex(1f, 0f, 100f))
        assertEquals(1, g.nearestIndex(75f, 0f, 100f))
        assertEquals(2, g.nearestIndex(99f, 0f, 100f))
    }

    @Test fun invalidTimestampsFallBackToEvenSpacing() {
        val g = ChartGeometry.from(listOf(bar(""), bar("not-a-time"), bar("x")))
        assertTrue(!g.usesTime)
        assertEquals(50f, g.x(1, 0f, 100f), 0.01f)
    }

    @Test fun tapSnapsToCandleAndClampsPriceInsidePane() {
        val bars = listOf(bar("2026-11-27T00:00:00Z"), bar("2026-11-30T00:00:00Z"), bar("2026-12-01T00:00:00Z"))
        val hit = chartTapAt(bars.map { it.t }, 50f, 10f, 0f, 100f, 10f, 100f, 110.0, 90.0)
        assertNotNull(hit)
        assertEquals("2026-11-30T00:00:00Z", hit!!.time)
        assertEquals(110.0, hit.price, 0.001)
        val low = chartTapAt(bars.map { it.t }, 50f, 110f, 0f, 100f, 10f, 100f, 110.0, 90.0)!!
        assertEquals(90.0, low.price, 0.001)
        assertNull(chartTapAt(bars.map { it.t }, 50f, 2f, 0f, 100f, 10f, 100f, 110.0, 90.0))
    }

    @Test fun trendDrawingKeepsBothProviderTimes() {
        val drawing = trendDrawing(ChartTap("2026-11-27T00:00:00Z", 100.0), ChartTap("2026-11-30T00:00:00Z", 110.0))
        assertEquals("trend", drawing["type"])
        @Suppress("UNCHECKED_CAST")
        val points = drawing["points"] as List<Map<String, Any?>>
        assertEquals("2026-11-27T00:00:00Z", points[0]["t"])
        assertEquals("2026-11-30T00:00:00Z", points[1]["t"])
        assertEquals(110.0, points[1]["price"])
    }

    @Test fun trendTimeLookupFindsExactCandle() {
        val bars = listOf(bar("2026-11-27T00:00:00Z"), bar("2026-11-30T00:00:00Z"))
        val g = ChartGeometry.from(bars)
        assertEquals(1, g.indexOfTime("2026-11-30T00:00:00Z"))
        assertEquals(-1, g.indexOfTime("2026-12-31T00:00:00Z"))
    }
}
