package com.kabusim.app.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.focusable
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.onKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.drawText
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.kabusim.app.data.Bar
import java.time.Duration
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter

private data class Candle(val t: String, val o: Double, val h: Double, val l: Double, val c: Double, val v: Double)

data class ChartTap(val time: String, val price: Double)

@Composable
fun PriceChart(
    bars: List<Bar>, display: String, maPeriods: List<Int>, showRsi: Boolean,
    drawings: List<Map<String, Any?>>, modifier: Modifier = Modifier, showVolume: Boolean = true,
    currency: String = "JPY", onTap: ((ChartTap) -> Unit)? = null,
) {
    val candles = remember(bars) {
        bars.mapNotNull {
            val o = it.o.toDoubleOrNull(); val h = it.h.toDoubleOrNull(); val l = it.l.toDoubleOrNull(); val c = it.c.toDoubleOrNull(); val v = it.v.toDoubleOrNull()
            if (o == null || h == null || l == null || c == null || v == null ||
                !o.isFinite() || !h.isFinite() || !l.isFinite() || !c.isFinite() || !v.isFinite() || c <= 0
            ) null else Candle(it.t, o, h, l, c, v.coerceAtLeast(0.0))
        }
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
    var selected by remember(chartTimes) { mutableStateOf<Int?>(null) }
    val currentTap by rememberUpdatedState(onTap)
    val upColor = MaterialTheme.colorScheme.error
    val downColor = MaterialTheme.colorScheme.primary
    val gridColor = MaterialTheme.colorScheme.outlineVariant
    val volumeColor = MaterialTheme.colorScheme.outline.copy(alpha = .35f)
    val textMeasurer = rememberTextMeasurer()
    val axisStyle = TextStyle(fontSize = 12.sp, color = MaterialTheme.colorScheme.onSurfaceVariant)
    val labels = (0..3).map { i ->
        val value = high - span * i / 3
        val digits = if (currency == "USD" || span < 3.0) 2 else 0
        textMeasurer.measure(number(value.toString(), digits), axisStyle)
    }
    val axisWidth = labels.maxOf { it.size.width }
    val axisHeight = labels.maxOf { it.size.height }
    val axisTimes = remember(chartTimes) {
        runCatching {
            val start = Instant.parse(chartTimes.first())
            val end = Instant.parse(chartTimes.last())
            val days = Duration.between(start, end).toDays()
            val pattern = when { days < 1 -> "HH:mm"; days < 180 -> "M/d"; else -> "yy/M" }
            val formatter = DateTimeFormatter.ofPattern(pattern).withZone(ZoneId.systemDefault())
            chartTimes.map { formatter.format(Instant.parse(it)) }
        }.getOrElse { chartTimes.map(::timeShort) }
    }
    val maColors = listOf(MaterialTheme.colorScheme.primary, MaterialTheme.colorScheme.secondary, MaterialTheme.colorScheme.tertiary)
    val priceFraction = if (showRsi) .58f else if (showVolume) .74f else .88f
    val pointer = Modifier.pointerInput(candles, axisWidth, axisHeight, priceFraction) {
        detectTapGestures { offset ->
            val left = 4.dp.toPx()
            val right = size.width - axisWidth - 12.dp.toPx()
            val top = axisHeight / 2f + 2.dp.toPx()
            val tap = chartTapAt(chartTimes, offset.x, offset.y, left, right, top, size.height * priceFraction, high, high - span)
            if (tap != null) {
                selected = chartTimes.indexOf(tap.time).takeIf { it >= 0 }
                currentTap?.invoke(tap)
            }
        }
    }
    fun moveSelection(delta: Int): Boolean {
        val current = selected ?: candles.lastIndex
        val next = (current + delta).coerceIn(0, candles.lastIndex)
        if (selected == next) return false
        selected = next
        return true
    }
    val accessibleCandle = candles[selected ?: candles.lastIndex]
    Canvas(modifier.fillMaxWidth().height(if (showRsi) 360.dp else 300.dp).testTag("price-chart").then(pointer)
        .onKeyEvent { event ->
            if (event.type != KeyEventType.KeyDown) false else when (event.key) {
                Key.DirectionLeft -> moveSelection(-1)
                Key.DirectionRight -> moveSelection(1)
                else -> false
            }
        }
        .focusable()
        .semantics {
            contentDescription = "価格チャート ${if (display == "candles") "ローソク" else "ライン"}"
            stateDescription = "${timeShort(accessibleCandle.t)} 終値 ${priceMoney(accessibleCandle.c.toString(), currency)}"
            customActions = listOf(
                CustomAccessibilityAction("前の足") { moveSelection(-1) },
                CustomAccessibilityAction("次の足") { moveSelection(1) },
            )
        }) {
        val left = 4.dp.toPx()
        val right = size.width - axisWidth - 12.dp.toPx()
        if (right <= left) return@Canvas
        val top = axisHeight / 2f + 2.dp.toPx()
        val timeBottom = size.height - 2.dp.toPx()
        val priceHeight = size.height * priceFraction
        val volTop = top + priceHeight + 4.dp.toPx()
        val volHeight = if (showVolume) size.height * .10f else 0f
        fun x(i: Int) = geometry.x(i, left, right)
        fun y(p: Double) = top + ((high - p) / span * priceHeight).toFloat()
        // Price grid and labels.
        for ((i, label) in labels.withIndex()) {
            val gy = top + priceHeight * i / 3f
            drawLine(gridColor.copy(alpha = .55f), Offset(left, gy), Offset(right, gy), 1f)
            drawText(label, topLeft = Offset(size.width - label.size.width - 4.dp.toPx(), gy - label.size.height / 2f))
        }
        // Time labels at first, middle and last observations.
        val ticks = listOf(0, candles.lastIndex / 2, candles.lastIndex).distinct()
        val tickBoxes = ticks.map { i -> textMeasurer.measure(axisTimes[i], axisStyle) }
        val tickLeft = ticks.mapIndexed { index, i ->
            (x(i) - tickBoxes[index].size.width / 2f).coerceIn(0f, (right - tickBoxes[index].size.width).coerceAtLeast(0f))
        }
        ticks.indices.forEach { i ->
            val label = tickBoxes[i]
            val overlapsEndpoint = i in 1 until ticks.lastIndex &&
                (tickLeft[i] < tickLeft[0] + tickBoxes[0].size.width + 4.dp.toPx() ||
                    tickLeft[i] + label.size.width > tickLeft.last() - 4.dp.toPx())
            if (!overlapsEndpoint) drawText(label, topLeft = Offset(tickLeft[i], timeBottom - label.size.height))
        }
        selected?.let { i -> drawLine(downColor.copy(alpha = .35f), Offset(x(i), top), Offset(x(i), volTop + volHeight), 1f) }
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
        if (showVolume) candles.forEachIndexed { i, c -> drawRect(volumeColor, Offset(x(i) - 1, volTop + volHeight - (c.v / maxVol * volHeight).toFloat()), androidx.compose.ui.geometry.Size(2.4f, (c.v / maxVol * volHeight).toFloat())) }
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
            val rsiTop = volTop + volHeight + 4.dp.toPx()
            val h = (timeBottom - axisHeight - 4.dp.toPx() - rsiTop).coerceAtLeast(0f)
            val path = Path(); var started = false
            rsiSeries.forEachIndexed { i, v -> if (v != null) { val yy = rsiTop + ((100 - v) / 100 * h).toFloat(); if (!started) { path.moveTo(x(i), yy); started = true } else path.lineTo(x(i), yy) } }
            drawPath(path, Color(0xFF8B6C9E), style = Stroke(width = 1.3f))
        }
        drawLine(gridColor, Offset(left, top + priceHeight), Offset(right, top + priceHeight), 1f)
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
