package com.kabusim.app

import com.kabusim.app.data.ChartPrefs
import com.kabusim.app.ui.chartViewSettings
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ChartViewSettingsTest {
    @Test fun easyDefaultsToLineWithoutMa() {
        val s = chartViewSettings("EASY", ChartPrefs())
        assertEquals("line", s.display)
        assertTrue(s.ma.isEmpty())
        assertFalse(s.showVolume)
    }

    @Test fun fullDefaultsToCandlesVolumeAndMovingAverages() {
        val s = chartViewSettings("FULL", ChartPrefs())
        assertEquals("candles", s.display)
        assertEquals(listOf(5, 25, 75), s.ma)
        assertTrue(s.showVolume)
    }

    @Test fun savedPreferencesWinOverModeDefaults() {
        val s = chartViewSettings("EASY", ChartPrefs(display = "candles", ma = listOf(9), rsi = true))
        assertEquals("candles", s.display)
        assertEquals(listOf(9), s.ma)
        assertTrue(s.showVolume)
    }
}
