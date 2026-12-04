package com.kabusim.app.ui

import com.kabusim.app.data.AccountSummary
import com.kabusim.app.data.Cash
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Test

class HomeRefreshAndChartTest {
    @Test
    fun activitySlotsKeepHolidayGapsInsteadOfCompactingThem() {
        val slots = activitySlots(listOf(0L, 4L))
        assertEquals(0.1f, slots[0].centerFraction, 0.0001f)
        assertEquals(0.9f, slots[1].centerFraction, 0.0001f)
        assertEquals(0.12f, slots[0].widthFraction, 0.0001f)
    }

    @Test
    fun aSingleActivityDayIsCenteredAndNotDuplicated() {
        val slots = activitySlots(listOf(0L))
        assertEquals(1, slots.size)
        assertEquals(0.5f, slots[0].centerFraction, 0.0001f)
    }

    @Test
    fun aSingleRecordedDayUsesOneCenteredLabel() {
        val first = java.time.LocalDate.parse("2026-12-03").toEpochDay()
        assertEquals(listOf(0.5f to "12/03"), portfolioDateTicks(first, first, "1y"))
        assertEquals(listOf(0f to "12/03", 1f to "12/04"), portfolioDateTicks(first, first + 1, "1y"))
    }

    @Test
    fun portfolioPeriodEndsOnTokyoTodayBeforeUtcMidnight() {
        val data = com.kabusim.app.data.PortfolioAnalytics(
            asOf = "2026-12-02T15:12:00Z", lastCompleteDay = "2026-12-02",
        )
        val days = portfolioDays(data, "1m")
        assertEquals(java.time.LocalDate.parse("2026-12-03").toEpochDay(), days.last)
        assertEquals(30, days.count())
    }

    @Test
    fun shortHistoryStartsBothChartsAtTheRealRecordStart() {
        val data = com.kabusim.app.data.PortfolioAnalytics(
            asOf = "2026-12-03T00:00:00Z",
            lastCompleteDay = "2026-12-03",
            history = listOf(
                com.kabusim.app.data.PortfolioHistoryPoint(date = "2026-12-01", totalAssetsJpy = "100", fundingJpy = "100"),
                com.kabusim.app.data.PortfolioHistoryPoint(date = "2026-12-03", totalAssetsJpy = "110", fundingJpy = "100"),
            ),
            activity = listOf(com.kabusim.app.data.PortfolioActivity(date = "2026-12-03", buyFills = 1)),
        )
        val days = portfolioDays(data, "3m")
        assertEquals(java.time.LocalDate.parse("2026-12-01").toEpochDay(), days.first)
        assertEquals(java.time.LocalDate.parse("2026-12-03").toEpochDay(), days.last)
    }

    @Test
    fun activityUsesWeeklyAndMonthlyBucketsButKeepsDailyForOneMonth() {
        val domainStart = java.time.LocalDate.parse("2026-01-01").toEpochDay()
        val rows = listOf(
            com.kabusim.app.data.PortfolioActivity(date = "2026-01-01", buyFills = 1),
            com.kabusim.app.data.PortfolioActivity(date = "2026-01-02", sellFills = 2),
            com.kabusim.app.data.PortfolioActivity(date = "2026-01-08", buyFills = 3),
        )
        val weekly = activityBuckets(rows, "3m", domainStart, domainStart + 89)
        assertEquals(2, weekly.size)
        assertEquals(1, weekly[0].buy)
        assertEquals(2, weekly[0].sell)
        assertEquals(3, weekly[1].buy)

        val monthlyRows = rows + com.kabusim.app.data.PortfolioActivity(date = "2026-02-01", buyFills = 5)
        val monthly = activityBuckets(monthlyRows, "1y", domainStart, domainStart + 364)
        assertEquals(2, monthly.size)
        assertEquals(6, monthly[0].buy + monthly[0].sell)
        assertEquals(5, monthly[1].buy)
        assertEquals("週", activityUnit("3m"))
        assertEquals("月", activityUnit("1y"))
        assertEquals("日", activityUnit("1m"))

        val daily = activityBuckets(rows, "1m", domainStart, domainStart + 29)
        assertEquals(3, daily.size)
    }

    @Test
    fun customMarketRestoreWaitsForTheFilteredResult() {
        val before = marketRestoreSettled(
            query = "", tab = "rank", preset = "custom", minPrice = "100", minVolume = "",
            rankingArrived = false, rankingFailed = false,
            searchArrived = false, searchFailed = false, watchLoaded = false,
        )
        val after = marketRestoreSettled(
            query = "", tab = "rank", preset = "custom", minPrice = "100", minVolume = "",
            rankingArrived = true, rankingFailed = false,
            searchArrived = false, searchFailed = false, watchLoaded = false,
        )
        val emptyCustom = marketRestoreSettled(
            query = "", tab = "rank", preset = "custom", minPrice = "", minVolume = "",
            rankingArrived = false, rankingFailed = false,
            searchArrived = false, searchFailed = false, watchLoaded = false,
        )
        assertEquals(false, before)
        assertEquals(true, after)
        assertEquals(true, emptyCustom)
    }

    @Test
    fun summarySignatureChangesOnlyWithRealAccountValues() {
        val base = AccountSummary(
            id = "a", totalAssetsJpy = "2000000", fundingJpy = "1800000",
            holdingsValueJpy = "500000", investmentPnlJpy = "200000",
            cash = listOf(Cash(currency = "JPY", valueJpy = "1500000")),
        )
        assertEquals(homeSummarySignature(listOf(base)), homeSummarySignature(listOf(base.copy())))
        assertNotEquals(homeSummarySignature(listOf(base)), homeSummarySignature(listOf(base.copy(totalAssetsJpy = "2100000"))))
        assertNotEquals(
            homeSummarySignature(listOf(base)),
            homeSummarySignature(listOf(base.copy(cash = listOf(Cash(currency = "JPY", valueJpy = "1400000"))))),
        )
    }
}
