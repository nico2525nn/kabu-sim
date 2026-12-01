package com.kabusim.app.ui

import com.kabusim.app.data.Bar
import java.time.Instant

/**
 * Time-aware x geometry for the chart. Bars are placed by their provider
 * timestamp, so weekends, halts and overnight gaps occupy real space instead
 * of being compressed into an index step. If a provider supplies unusable
 * timestamps the chart falls back to even spacing (never invents timestamps).
 */
class ChartGeometry private constructor(
    val times: List<Long?>,
    private val minTime: Long,
    private val maxTime: Long,
    val usesTime: Boolean,
) {
    val size: Int get() = times.size

    fun x(index: Int, left: Float, right: Float): Float {
        if (size <= 1) return left
        val ratio = if (usesTime) {
            val t = times[index] ?: return indexRatio(index)
            ((t - minTime).toDouble() / (maxTime - minTime)).toFloat().coerceIn(0f, 1f)
        } else {
            indexRatio(index)
        }
        return left + ratio * (right - left)
    }

    private fun indexRatio(index: Int): Float = index.toFloat() / (size - 1)

    /** Nearest candle to a tap, using the same time geometry as drawing. */
    fun nearestIndex(tapX: Float, left: Float, right: Float): Int {
        if (size <= 1 || right <= left) return 0
        val ratio = ((tapX - left) / (right - left)).coerceIn(0f, 1f)
        if (!usesTime) return (ratio * (size - 1)).toInt().coerceIn(0, size - 1)
        val target = minTime + (ratio * (maxTime - minTime)).toLong()
        var best = 0
        var bestDelta = Long.MAX_VALUE
        times.forEachIndexed { index, t ->
            if (t != null) {
                val delta = kotlin.math.abs(t - target)
                if (delta < bestDelta) {
                    best = index
                    bestDelta = delta
                }
            }
        }
        return best
    }

    fun indexOfTime(time: String): Int {
        val parsed = parse(time) ?: return -1
        return times.indexOfFirst { it == parsed }
    }

    companion object {
        fun from(bars: List<Bar>): ChartGeometry = fromTimes(bars.map { it.t })

        fun fromTimes(rawTimes: List<String>): ChartGeometry {
            val times = rawTimes.map { parse(it) }
            val valid = times.filterNotNull()
            val useTime = valid.size == rawTimes.size && valid.size >= 2 && valid.max() > valid.min()
            return ChartGeometry(times, if (useTime) valid.min() else 0L, if (useTime) valid.max() else 0L, useTime)
        }

        private fun parse(value: String): Long? =
            runCatching { Instant.parse(value).toEpochMilli() }.getOrNull()
    }
}

/** A two-tap trend drawing stores provider times, not screen indices. */
fun trendDrawing(start: ChartTap, end: ChartTap): Map<String, Any?> = mapOf(
    "type" to "trend",
    "points" to listOf(
        mapOf("t" to start.time, "price" to start.price),
        mapOf("t" to end.time, "price" to end.price),
    ),
)

/** Maps a tap inside the price pane to a real candle time and a clamped price. */
fun chartTapAt(
    times: List<String>, tapX: Float, tapY: Float, left: Float, right: Float, top: Float,
    priceHeight: Float, high: Double, low: Double,
): ChartTap? {
    if (times.isEmpty() || right <= left || priceHeight <= 0f) return null
    if (tapX < left || tapX > right || tapY < top || tapY > top + priceHeight) return null
    val geometry = ChartGeometry.fromTimes(times)
    val index = geometry.nearestIndex(tapX, left, right)
    val span = (high - low).coerceAtLeast(high * .01).coerceAtLeast(.01)
    val raw = high - ((tapY - top) / priceHeight).toDouble() * span
    val price = raw.coerceIn(low, high)
    return ChartTap(times[index], price)
}
