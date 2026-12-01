package com.kabusim.app.ui

import com.kabusim.app.data.Quote
import java.math.BigDecimal
import java.math.RoundingMode
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter

fun mergeStreamQuote(stored: Quote?, event: Quote): Quote {
    if (stored == null) return event
    val eventTime = runCatching { Instant.parse(event.marketTime) }.getOrNull() ?: return stored
    val storedTime = runCatching { Instant.parse(stored.marketTime) }.getOrNull()
    if (storedTime != null && eventTime < storedTime) return stored
    if (eventTime == storedTime) {
        val received = runCatching { Instant.parse(event.receivedAt) }.getOrDefault(Instant.MIN)
        val prior = runCatching { Instant.parse(stored.receivedAt) }.getOrDefault(Instant.MIN)
        if (received <= prior) return stored
    }
    return event.copy(
        previousClose = event.previousClose.takeIf { it.toBigDecimalOrNull()?.signum() == 1 } ?: stored.previousClose,
        dayHigh = stored.dayHigh, dayLow = stored.dayLow, volume = stored.volume,
    )
}

private val jpy = java.text.NumberFormat.getNumberInstance(java.util.Locale.JAPAN).apply { maximumFractionDigits = 0 }
private val usd = java.text.NumberFormat.getNumberInstance(java.util.Locale.US).apply { minimumFractionDigits = 2; maximumFractionDigits = 2 }

fun money(value: String?, currency: String = "JPY"): String {
    val d = value?.toBigDecimalOrNull() ?: return "—"
    val sign = if (d < BigDecimal.ZERO) "-" else ""
    val abs = d.abs()
    return sign + (if (currency == "JPY") "¥" else "$") + if (currency == "JPY") jpy.format(abs) else usd.format(abs)
}

fun number(value: String?, scale: Int = 2): String {
    val d = value?.toBigDecimalOrNull() ?: return "—"
    return d.setScale(scale, RoundingMode.HALF_UP).toPlainString()
}

fun quantity(value: String?): String {
    val d = value?.toBigDecimalOrNull() ?: return "—"
    return d.stripTrailingZeros().toPlainString()
}

fun percent(value: String?): String {
    val d = value?.toBigDecimalOrNull() ?: return "—"
    val sign = if (d > BigDecimal.ZERO) "+" else ""
    return "$sign${d.setScale(2, RoundingMode.HALF_UP)}%"
}

fun signedMoney(value: String?, currency: String = "JPY"): String {
    val d = value?.toBigDecimalOrNull() ?: return "—"
    return if (d > BigDecimal.ZERO) "+" + money(value, currency) else money(value, currency)
}

fun numeric(value: String?): BigDecimal = value?.toBigDecimalOrNull() ?: BigDecimal.ZERO

fun modeLabel(mode: String) = if (mode == "EASY") "かんたん" else "本格"
fun sideLabel(side: String) = if (side == "BUY") "買" else "売"
fun statusLabel(status: String) = when (status) {
    "PENDING" -> "予約"; "ACTIVE" -> "有効"; "FILLED" -> "約定"; "CANCELLED" -> "取消"; "EXPIRED" -> "失効"; "REJECTED" -> "不可"; else -> status
}
fun productLabel(product: String) = if (product == "MARGIN") "信用" else "現物"
fun effectLabel(effect: String?) = if (effect == "CLOSE") "返済" else "新規"
fun tifLabel(tif: String?) = when (tif) { "GTC" -> "無期限"; "GTD" -> "日時指定"; else -> "当日" }
fun typeLabel(type: String) = when (type) { "MARKET" -> "成行"; "LIMIT" -> "指値"; "STOP" -> "逆指値"; "OCO" -> "OCO"; else -> type }

fun timeShort(iso: String?): String {
    if (iso.isNullOrBlank()) return "—"
    return runCatching {
        DateTimeFormatter.ofPattern("M/d HH:mm").withZone(ZoneId.systemDefault()).format(Instant.parse(iso))
    }.getOrDefault("—")
}
fun timeLong(iso: String?): String {
    if (iso.isNullOrBlank()) return "—"
    return runCatching {
        DateTimeFormatter.ofPattern("yyyy/M/d HH:mm").withZone(ZoneId.systemDefault()).format(Instant.parse(iso))
    }.getOrDefault("—")
}


fun marketStateLabel(value: String?): String = when (value) {
    "PREPRE", "PRE", "PREOPEN" -> "取引前"
    "OPEN", "REGULAR" -> "取引中"
    "POSTPOST", "POST" -> "取引後"
    "CLOSED" -> "取引時間外"
    else -> "—"
}

fun priceBasisLabel(value: String?): String = when (value) {
    "SPLIT_ADJUSTED" -> "分割調整済"
    "TOTAL_RETURN_ADJUSTED" -> "配当込調整"
    "TRADED" -> ""
    "UNKNOWN" -> "基準不明"
    else -> value.orEmpty()
}

fun notificationKindLabel(kind: String): String = when (kind) {
    "EXECUTION" -> "約定"; "ORDER_EXPIRED" -> "失効"; "PRICE_ALERT" -> "価格"; "MARGIN_CALL" -> "追証"
    "FORCED_LIQUIDATION" -> "強制返済"; "TRANSFER" -> "移行"; "DAILY_SUMMARY" -> "日次"
    "EARNINGS_SCHEDULE" -> "決算"; "DIVIDEND_SCHEDULE" -> "配当"; else -> kind
}
