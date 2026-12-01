package com.kabusim.app.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.unit.dp
import com.kabusim.app.data.Bar
import java.math.BigDecimal

private data class Candle(val t: String, val o: Double, val h: Double, val l: Double, val c: Double, val v: Double)

data class ChartTap(val time: String, val price: Double)

@Composable
fun PriceChart(
    bars: List<Bar>, display: String, maPeriods: List<Int>, showRsi: Boolean,
    drawings: List<Map<String, Any?>>, modifier: Modifier = Modifier, showVolume: Boolean = true, onTap: ((ChartTap) -> Unit)? = null,
) {
    val candles = remember(bars) {
        bars.mapNotNull {
            val o = it.o.toDoubleOrNull(); val h = it.h.toDoubleOrNull(); val l = it.l.toDoubleOrNull(); val c = it.c.toDoubleOrNull(); val v = it.v.toDoubleOrNull()
            if (o == null || h == null || l == null || c == null || v == null || c <= 0) null else Candle(it.t, o, h, l, c, v)
        }.takeLast(100)
    }
    if (candles.isEmpty()) { EmptyText("チャートなし"); return }
    val closes = candles.map { it.c }
    val high = candles.maxOf { it.h }
    val low = candles.minOf { it.l }
    val span = (high - low).coerceAtLeast(high * .01).coerceAtLeast(.01)
    val maxVol = candles.maxOf { it.v }.coerceAtLeast(1.0)
    val chartTimes = remember(candles) { candles.map { it.t } }
    val geometry = remember(candles) { ChartGeometry.fromTimes(chartTimes) }
    val maSeries = remember(candles, maPeriods) { maPeriods.associateWith { movingAverage(closes, it) } }
    val rsiSeries = remember(candles, showRsi) { if (showRsi) rsi(closes, 14) else emptyList() }
    var chartSize by remember { mutableStateOf(IntSize.Zero) }
        val upColor = MaterialTheme.colorScheme.error
    val downColor = MaterialTheme.colorScheme.primary
    val maColors = listOf(MaterialTheme.colorScheme.primary, MaterialTheme.colorScheme.secondary, MaterialTheme.colorScheme.tertiary)
Canvas(modifier.fillMaxWidth().height(300.dp).testTag("price-chart").onSizeChanged { chartSize = it }.then(
        if (onTap == null) Modifier else Modifier.pointerInput(candles, onTap) {
            detectTapGestures { offset ->
                val cw = chartSize.width.toFloat(); val ch = chartSize.height.toFloat()
                val left = 4f; val right = cw - 6f; val top = 10f
                val priceHeight = if (showRsi) ch * .62f else ch * .74f
                chartTapAt(chartTimes, offset.x, offset.y, left, right, top, priceHeight, high, low)?.let(onTap)
            }
        }
    )) {
        val left = 4f
        val right = size.width - 6f
        val top = 10f
        val priceHeight = if (showRsi) size.height * .62f else size.height * .74f
        val volTop = top + priceHeight + 16f
        val volHeight = size.height * .13f
        fun x(i: Int) = geometry.x(i, left, right)
        fun y(p: Double) = top + ((high - p) / span * priceHeight).toFloat()
        // grid
        for (i in 0..4) { val gy = top + priceHeight * i / 4f; drawLine(Color(0x22000000), Offset(left, gy), Offset(right, gy), 1f) }
        if (display == "candles") {
            val w = ((right - left) / candles.size * .55f).coerceAtLeast(1.6f)
            candles.forEachIndexed { i, c ->
                val color = if (c.c >= c.o) upColor else downColor
                drawLine(color, Offset(x(i), y(c.h)), Offset(x(i), y(c.l)), 1.2f)
                val topY = y(maxOf(c.o, c.c)); val botY = y(minOf(c.o, c.c))
                drawRect(color, Offset(x(i) - w / 2, topY), androidx.compose.ui.geometry.Size(w, (botY - topY).coerceAtLeast(1f)))
            }
        } else {
            val path = Path()
            candles.forEachIndexed { i, c -> if (i == 0) path.moveTo(x(i), y(c.c)) else path.lineTo(x(i), y(c.c)) }
            drawPath(path, downColor, style = Stroke(width = 2.2f))
        }
        val colors = maColors
        maSeries.entries.forEachIndexed { idx, (_, values) ->
            val path = Path(); var started = false
            values.forEachIndexed { i, v -> if (v != null) { if (!started) { path.moveTo(x(i), y(v)); started = true } else path.lineTo(x(i), y(v)) } }
            drawPath(path, colors[idx % colors.size], style = Stroke(width = 1.3f))
        }
        if (showVolume) candles.forEachIndexed { i, c -> drawRect(Color(0x554B4A44), Offset(x(i) - 1, volTop + volHeight - (c.v / maxVol * volHeight).toFloat()), androidx.compose.ui.geometry.Size(2.4f, (c.v / maxVol * volHeight).toFloat())) }
        drawings.forEach { d ->
            if (d["type"] == "horizontal") {
                val price = (d["price"] as? Number)?.toDouble() ?: (d["price"] as? String)?.toDoubleOrNull()
                if (price != null) drawLine(Color(0xFFC48B1D), Offset(left, y(price)), Offset(right, y(price)), 1.2f)
            } else if (d["type"] == "trend") {
                val points = d["points"] as? List<*>
                if (points != null && points.size >= 2) {
                    fun point(v: Any?): Pair<Int, Double>? {
                        val map = v as? Map<*, *> ?: return null
                        val t = map["t"] as? String ?: return null
                        val price = (map["price"] as? Number)?.toDouble() ?: (map["price"] as? String)?.toDoubleOrNull() ?: return null
                        val index = geometry.indexOfTime(t)
                        return if (index >= 0) index to price else null
                    }
                    val a = point(points[0]); val b = point(points[1])
                    if (a != null && b != null) drawLine(Color(0xFFC48B1D), Offset(x(a.first), y(a.second)), Offset(x(b.first), y(b.second)), 1.4f)
                }
            }
        }
        if (showRsi && rsiSeries.isNotEmpty()) {
            val rsiTop = volTop + volHeight + 16f
            val h = size.height - rsiTop - 8f
            val path = Path(); var started = false
            rsiSeries.forEachIndexed { i, v -> if (v != null) { val yy = rsiTop + ((100 - v) / 100 * h).toFloat(); if (!started) { path.moveTo(x(i), yy); started = true } else path.lineTo(x(i), yy) } }
            drawPath(path, Color(0xFF8B6C9E), style = Stroke(width = 1.3f))
        }
        drawLine(Color(0x44000000), Offset(left, top + priceHeight), Offset(right, top + priceHeight), 1f)
    }
}

private fun movingAverage(values: List<Double>, period: Int): List<Double?> {
    if (period <= 0) return values.map { null }
    var sum = 0.0; val out = mutableListOf<Double?>()
    for (i in values.indices) { sum += values[i]; if (i >= period) sum -= values[i - period]; out += if (i >= period - 1) sum / period else null }
    return out
}

private fun rsi(values: List<Double>, period: Int): List<Double?> {
    if (values.size <= period) return values.map { null }
    val out = MutableList<Double?>(values.size) { null }
    var gain = 0.0; var loss = 0.0
    for (i in 1..period) { val d = values[i] - values[i - 1]; if (d >= 0) gain += d else loss -= d }
    var ag = gain / period; var al = loss / period
    out[period] = if (al == 0.0) 100.0 else 100 - 100 / (1 + ag / al)
    for (i in period + 1 until values.size) {
        val d = values[i] - values[i - 1]; ag = (ag * (period - 1) + maxOf(d, 0.0)) / period; al = (al * (period - 1) + maxOf(-d, 0.0)) / period
        out[i] = if (al == 0.0) 100.0 else 100 - 100 / (1 + ag / al)
    }
    return out
}
