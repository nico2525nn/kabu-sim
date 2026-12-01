package com.kabusim.app.ui

import com.kabusim.app.data.ChartPrefs

data class ChartViewSettings(val display: String, val ma: List<Int>, val showVolume: Boolean)

/** Saved per account/instrument preferences win; otherwise the account mode's
 * documented standard chart applies. Density never changes these defaults. */
fun chartViewSettings(mode: String, prefs: ChartPrefs): ChartViewSettings {
    val defaultDisplay = if (mode == "EASY") "line" else "candles"
    val display = prefs.display ?: defaultDisplay
    val ma = prefs.ma ?: if (mode == "FULL") listOf(5, 25, 75) else emptyList()
    return ChartViewSettings(display, ma, display == "candles" || mode == "FULL")
}
