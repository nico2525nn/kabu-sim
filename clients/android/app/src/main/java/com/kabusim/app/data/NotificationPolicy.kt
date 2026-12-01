package com.kabusim.app.data

/** Only asynchronous account outcomes, user-created alerts and optional
 * scheduled events are eligible for OS delivery. Market open/close is never
 * produced or delivered. */
object NotificationPolicy {
    private val allowed = setOf(
        "EXECUTION", "ORDER_EXPIRED", "PRICE_ALERT", "MARGIN_CALL", "FORCED_LIQUIDATION",
        "DAILY_SUMMARY", "EARNINGS_SCHEDULE", "DIVIDEND_SCHEDULE", "TRANSFER",
    )
    fun shouldDeliver(kind: String): Boolean = kind in allowed
}
