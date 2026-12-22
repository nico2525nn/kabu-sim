package com.kabusim.app.ui

import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.MaterialShapes
import androidx.compose.material3.Surface
import androidx.compose.material3.toShape
import com.kabusim.app.data.WatchRow
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.KeyboardArrowRight
import androidx.compose.material.icons.filled.ArrowDropDown
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.Check
import androidx.compose.material.icons.outlined.MoreVert
import androidx.compose.material.icons.outlined.Notifications
import androidx.compose.material.icons.outlined.Settings
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.SecondaryTabRow
import androidx.compose.material3.Tab
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.clipRect
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.navigation.NavController
import com.kabusim.app.AppGraph
import com.kabusim.app.data.AccountSummary
import com.kabusim.app.data.ApiClient
import com.kabusim.app.data.PortfolioActivity
import com.kabusim.app.data.PortfolioAllocation
import com.kabusim.app.data.PortfolioAnalytics
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.math.BigDecimal
import java.time.Instant
import java.time.ZoneId
import kotlin.math.abs
import kotlin.math.max
import kotlin.math.roundToInt

private val analysisTabs = listOf("history" to "推移", "allocation" to "構成", "activity" to "取引")
private val analysisRanges = listOf("1m" to "1か月", "3m" to "3か月", "1y" to "1年")

internal data class ActivitySlot(val centerFraction: Float, val widthFraction: Float)

internal fun activitySlots(
    days: List<Long>,
    domainStart: Long? = null,
    domainEnd: Long? = null,
): List<ActivitySlot> {
    if (days.isEmpty()) return emptyList()
    val start = domainStart ?: days.first()
    val end = domainEnd ?: days.last()
    val span = (end - start).coerceAtLeast(0)
    val dayCount = (span + 1).coerceAtLeast(1L)
    val slotFraction = 1f / dayCount
    val width = minOf(slotFraction * 0.7f, 0.12f)
    return days.map { day ->
        val fraction = if (span == 0L) 0.5f else ((day - start).toFloat() / span).coerceIn(0f, 1f)
        val center = if (span == 0L) 0.5f else slotFraction / 2f + fraction * (1f - slotFraction)
        ActivitySlot(center, width)
    }
}

internal data class ActivityBucket(val startDay: Long, val endDay: Long, val buy: Int, val sell: Int)

internal fun activityUnit(range: String): String = when (range) {
    "3m" -> "週"
    "1y" -> "月"
    else -> "日"
}

internal fun activityBuckets(
    activity: List<PortfolioActivity>,
    range: String,
    domainStart: Long,
    domainEnd: Long,
): List<ActivityBucket> {
    val days = activity.map { dayEpoch(it.date) to it }.filter { (day, _) -> day in domainStart..domainEnd }
    if (days.isEmpty()) return emptyList()
    return when (range) {
        "3m" -> days.groupBy { (day, _) -> (day - domainStart) / 7 }.toSortedMap().map { (week, rows) ->
            val start = domainStart + week * 7
            ActivityBucket(maxOf(domainStart, start), minOf(domainEnd, start + 6), rows.sumOf { it.second.buyFills }, rows.sumOf { it.second.sellFills })
        }
        "1y" -> days.groupBy { (day, _) ->
            val date = java.time.LocalDate.ofEpochDay(day)
            date.year * 12 + date.monthValue
        }.toSortedMap().map { (_, rows) ->
            val date = java.time.LocalDate.ofEpochDay(rows.first().first)
            val monthStart = date.withDayOfMonth(1).toEpochDay()
            val monthEnd = date.withDayOfMonth(date.lengthOfMonth()).toEpochDay()
            ActivityBucket(maxOf(domainStart, monthStart), minOf(domainEnd, monthEnd), rows.sumOf { it.second.buyFills }, rows.sumOf { it.second.sellFills })
        }
        else -> days.sortedBy { it.first }.map { (day, row) -> ActivityBucket(day, day, row.buyFills, row.sellFills) }
    }
}

internal fun activityBucketSlots(buckets: List<ActivityBucket>, domainStart: Long, domainEnd: Long): List<ActivitySlot> {
    if (buckets.isEmpty()) return emptyList()
    val dayCount = (domainEnd - domainStart + 1).coerceAtLeast(1L)
    return buckets.map { bucket ->
        val bucketDays = (bucket.endDay - bucket.startDay + 1).coerceAtLeast(1L)
        val width = minOf(bucketDays.toFloat() / dayCount * 0.7f, 0.12f)
        val center = ((bucket.startDay - domainStart) + bucketDays / 2f) / dayCount
        ActivitySlot(center, width)
    }
}

internal fun homeSummarySignature(accounts: List<AccountSummary>): String = accounts.joinToString("|") { account ->
    buildString {
        append(account.id).append(':').append(account.totalAssetsJpy).append(':')
        append(account.fundingJpy).append(':').append(account.holdingsValueJpy).append(':')
        append(account.investmentPnlJpy)
        account.cash.forEach { append(':').append(it.currency).append(':').append(it.valueJpy) }
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun HomeScreen(vm: AppViewModel, state: AppUiState, nav: NavController) {
    val store = AppGraph.store
    val owner = state.email
    var createOpen by remember { mutableStateOf(false) }
    var menuOpen by remember { mutableStateOf(false) }
    var tab by remember(owner) { mutableStateOf(store.viewValue("home-analysis", "tab") ?: "history") }
    var range by remember(owner) { mutableStateOf(store.viewValue("home-analysis", "range") ?: "3m") }
    var analyticsByRange by remember(owner) { mutableStateOf<Map<String, PortfolioAnalytics>>(emptyMap()) }
    var errorByRange by remember(owner) { mutableStateOf<Map<String, String>>(emptyMap()) }
    var loadingRange by remember(owner) { mutableStateOf<String?>(null) }
    var retry by remember(owner) { mutableIntStateOf(0) }
    var refreshTick by remember(owner) { mutableIntStateOf(0) }
    var prefsError by remember(owner) { mutableStateOf<String?>(null) }
    var lastSignature by remember(owner) { mutableStateOf<String?>(null) }
    var lastRevision by remember(owner) { mutableStateOf(state.ordersRevision) }
    val scope = rememberCoroutineScope()
    val hasAccounts = state.accounts.isNotEmpty()
    val total = state.accounts.fold(BigDecimal.ZERO) { acc, a -> acc + numeric(a.totalAssetsJpy) }
    val funding = state.accounts.fold(BigDecimal.ZERO) { acc, a -> acc + numeric(a.fundingJpy) }
    val pnl = total - funding
    val summarySignature = homeSummarySignature(state.accounts)
    val analytics = analyticsByRange[range]
    val analyticsLoading = loadingRange == range && analytics == null
    val analyticsError = if (analytics == null) errorByRange[range] else null

    LaunchedEffect(owner, tab, range) {
        store.writeViewValue(tab, "home-analysis", "tab")
        store.writeViewValue(range, "home-analysis", "range")
        val persisted = store.viewValue("home-analysis", "tab") == tab &&
            store.viewValue("home-analysis", "range") == range
        prefsError = if (persisted) null else "表示設定を保存できません"
    }
    LaunchedEffect(owner, range, retry, refreshTick, hasAccounts) {
        if (!hasAccounts) {
            analyticsByRange = emptyMap(); errorByRange = emptyMap(); loadingRange = null
            return@LaunchedEffect
        }
        val requested = range
        loadingRange = requested
        errorByRange = errorByRange - requested
        try {
            val result = AppGraph.api.portfolioAnalytics(requested)
            if (requested == range) {
                analyticsByRange = analyticsByRange + (requested to result)
                loadingRange = null
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (requested == range) {
                errorByRange = errorByRange + (requested to (e.message ?: "分析を取得できません"))
                loadingRange = null
            }
        }
    }
    // One refresh per real account-summary or order-revision change. The
    // initial load and route re-entry are not refreshes, and there is no poll.
    LaunchedEffect(hasAccounts, summarySignature) {
        if (!hasAccounts) { lastSignature = null; return@LaunchedEffect }
        if (lastSignature == null) { lastSignature = summarySignature; return@LaunchedEffect }
        if (lastSignature != summarySignature) {
            lastSignature = summarySignature
            refreshTick++
        }
    }
    LaunchedEffect(state.ordersRevision, hasAccounts) {
        if (lastRevision == state.ordersRevision) return@LaunchedEffect
        lastRevision = state.ordersRevision
        if (hasAccounts) refreshTick++
    }
    val visibleAnalytics = analytics

    if (!hasAccounts && state.accountsLoad != AccountsLoad.Ready) {
        Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            if (state.accountsLoad == AccountsLoad.Loading) Loading("口座を読み込み中")
            else Column(horizontalAlignment = Alignment.CenterHorizontally) {
                Text("口座を取得できません")
                QuietButton("再試行") { vm.refreshAll() }
            }
        }
        return
    }

    var watch by remember(owner) { mutableStateOf<List<WatchRow>?>(null) }
    LaunchedEffect(owner, refreshTick) {
        runCatching { AppGraph.api.watchlist() }.onSuccess { watch = it.items }
    }
    val holdingsValue = state.accounts.fold(BigDecimal.ZERO) { acc, a -> acc + numeric(a.holdingsValueJpy) }
    val cashValue = state.accounts.fold(BigDecimal.ZERO) { acc, a -> acc + a.cash.fold(BigDecimal.ZERO) { c, x -> c + numeric(x.valueJpy) } }
    val pnlPercent = if (funding.signum() > 0) pnl.multiply(BigDecimal(100)).divide(funding, 2, java.math.RoundingMode.HALF_UP) else null

    LazyColumn(
        Modifier.fillMaxSize(),
        contentPadding = PaddingValues(start = Spacing.lg, end = Spacing.lg, top = Spacing.sm, bottom = Spacing.xl),
        verticalArrangement = Arrangement.spacedBy(Spacing.md),
    ) {
        item {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text("kabu-sim", style = MaterialTheme.typography.titleLargeEmphasized, modifier = Modifier.weight(1f))
                BadgedBox(badge = { if (state.unread > 0) Badge { Text(if (state.unread > 9) "9+" else state.unread.toString()) } }) {
                    IconButton(onClick = { nav.navigate("notifications") }) { Icon(Icons.Outlined.Notifications, contentDescription = "通知") }
                }
                Box {
                    IconButton(onClick = { menuOpen = true }) { Icon(Icons.Outlined.MoreVert, contentDescription = "メニュー") }
                    DropdownMenu(expanded = menuOpen, onDismissRequest = { menuOpen = false }) {
                        DropdownMenuItem(text = { Text("設定") }, leadingIcon = { Icon(Icons.Outlined.Settings, null) }, onClick = { menuOpen = false; nav.navigate("settings") })
                    }
                }
            }
        }
        item {
            // Hero: the one number that matters, in the primary container.
            Surface(color = MaterialTheme.colorScheme.primaryContainer, contentColor = MaterialTheme.colorScheme.onPrimaryContainer, shape = MaterialTheme.shapes.extraLarge) {
                Column(Modifier.fillMaxWidth().padding(Spacing.xl), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text("総資産", style = MaterialTheme.typography.labelLarge)
                        Text(if (hasAccounts) money(total.toPlainString()) else "—", style = MaterialTheme.typography.displaySmallEmphasized, maxLines = 1)
                        if (hasAccounts) Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalAlignment = Alignment.CenterVertically) {
                            Surface(color = MaterialTheme.colorScheme.surfaceContainerLowest, shape = CircleShape) {
                                GainText(pnl.toPlainString(), Modifier.padding(horizontal = 10.dp, vertical = 4.dp),
                                    text = "運用損益 ${signedMoney(pnl.toPlainString())}${pnlPercent?.let { "（${percent(it.toPlainString())}）" } ?: ""}",
                                    style = MaterialTheme.typography.labelLarge)
                            }
                        }
                    }
                    if (hasAccounts) Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.lg)) {
                        Figure("株式", money(holdingsValue.toPlainString()), Modifier.weight(1f))
                        Figure("現金", money(cashValue.toPlainString()), Modifier.weight(1f))
                        Figure("元本", money(funding.toPlainString()), Modifier.weight(1f))
                    }
                }
            }
        }
        if (hasAccounts) {
            item {
                Row(Modifier.fillMaxWidth().padding(top = Spacing.sm), verticalAlignment = Alignment.CenterVertically) {
                    Text("口座", style = MaterialTheme.typography.titleMediumEmphasized, modifier = Modifier.weight(1f))
                    TextButton({ createOpen = true }) {
                        Icon(Icons.Outlined.Add, contentDescription = null, modifier = Modifier.size(18.dp))
                        Spacer(Modifier.width(Spacing.xs))
                        Text("口座を追加")
                    }
                }
            }
            item {
                GroupedList(
                    state.accounts,
                    onClick = { account -> vm.select(account.id); nav.navigate("account/${account.id}") },
                    leading = { account -> InitialBadge(account.name, account.mode == "FULL") },
                    supporting = { account ->
                        Text("${modeLabel(account.mode)} · ${account.holdingsCount}銘柄${if (state.selected?.id == account.id) " · 選択中" else ""}",
                            maxLines = 1, overflow = TextOverflow.Ellipsis)
                    },
                    trailing = { account ->
                        Column(horizontalAlignment = Alignment.End) {
                            Text(money(account.totalAssetsJpy), style = MaterialTheme.typography.titleSmallEmphasized, color = MaterialTheme.colorScheme.onSurface)
                            GainText(account.investmentPnlJpy, text = "${signedMoney(account.investmentPnlJpy)}${account.returnPercent?.let { "（${percent(it)}）" } ?: ""}", style = MaterialTheme.typography.labelMedium)
                            if (account.marginCall.callStatus == "CALL") Text("追証", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.error)
                        }
                    },
                ) { account -> Text(account.name, maxLines = 1, overflow = TextOverflow.Ellipsis) }
            }
            item {
                HomeAnalysisCard(
                    tab = tab,
                    onTab = { tab = it },
                    range = range,
                    onRange = { range = it },
                    hasAccounts = hasAccounts,
                    analytics = visibleAnalytics,
                    loading = analyticsLoading,
                    error = analyticsError,
                    onRetry = { retry++ },
                )
            }
            if (prefsError != null) item {
                Text(prefsError!!, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.error)
            }
            val rows = watch
            if (!rows.isNullOrEmpty()) {
                item {
                    Row(Modifier.fillMaxWidth().padding(top = Spacing.sm), verticalAlignment = Alignment.CenterVertically) {
                        Text("お気に入り", style = MaterialTheme.typography.titleMediumEmphasized, modifier = Modifier.weight(1f))
                        TextButton({ nav.navigate("market") }) { Text("マーケット") }
                    }
                }
                item {
                    GroupedList(
                        rows.take(8),
                        onClick = { row -> nav.navigate("instrument/${row.instrument.id}") },
                        supporting = { row -> Text("${row.instrument.localSymbol} · ${if (row.instrument.market == "JP") "日本" else "米国"}") },
                        trailing = { row ->
                            val q = row.quote
                            Column(horizontalAlignment = Alignment.End) {
                                Text(q?.let { priceMoney(it.price, row.instrument.currency) } ?: "—", style = MaterialTheme.typography.titleSmallEmphasized, color = MaterialTheme.colorScheme.onSurface)
                                val change = q?.let { changePercent(it.price, it.previousClose) }
                                GainText(change?.toPlainString(), text = change?.let { percent(it.toPlainString()) } ?: "—", style = MaterialTheme.typography.labelMedium)
                            }
                        },
                    ) { row -> Text(row.instrument.name, maxLines = 1, overflow = TextOverflow.Ellipsis) }
                }
            }
        } else {
            item {
                Column(verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    Text("口座がありません", style = MaterialTheme.typography.titleMedium)
                    AppButton("口座を追加", { createOpen = true }, Modifier.fillMaxWidth())
                }
            }
        }
        if (state.error != null) item { ErrorBox(state.error) }
    }
    // Kept outside the dialog: the same input after a lost response reuses its key.
    var createAttempt by remember { mutableStateOf<Pair<List<String>, String>?>(null) }
    if (createOpen) {
        var name by remember { mutableStateOf("") }
        var mode by remember { mutableStateOf("EASY") }
        var funds by remember { mutableStateOf("2000000") }
        var busy by remember { mutableStateOf(false) }
        var error by remember { mutableStateOf<String?>(null) }
        AlertDialog(
            onDismissRequest = { if (!busy) createOpen = false },
            title = { Text("口座を追加") },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState()).imePadding(), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
                    OutlinedTextField(name, { name = it }, label = { Text("名前") }, singleLine = true)
                    SingleChoiceSegments(mode, listOf("EASY" to "かんたん", "FULL" to "本格")) { mode = it }
                    OutlinedTextField(funds, { funds = it }, label = { Text("初期資金") }, singleLine = true)
                    if (error != null) ErrorBox(error!!)
                }
            },
            confirmButton = {
                TextButton(enabled = !busy, onClick = {
                    busy = true; error = null
                    val input = listOf(name.ifBlank { "口座" }, mode, funds)
                    val attempt = createAttempt?.takeIf { it.first == input } ?: (input to ApiClient.idem())
                    createAttempt = attempt
                    scope.launch {
                        runCatching { AppGraph.api.createAccount(input[0], input[1], input[2], key = attempt.second) }
                            .onSuccess { created -> createAttempt = null; createOpen = false; vm.select(created.account.id); vm.refreshAll(); nav.navigate("account/${created.account.id}") }
                            .onFailure { error = it.message ?: "作成できません" }
                        busy = false
                    }
                }) { Text(if (busy) "作成中…" else "作成") }
            },
            dismissButton = { TextButton(onClick = { createOpen = false }) { Text("閉じる") } },
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun HomeAnalysisCard(
    tab: String,
    onTab: (String) -> Unit,
    range: String,
    onRange: (String) -> Unit,
    hasAccounts: Boolean,
    analytics: PortfolioAnalytics?,
    loading: Boolean,
    error: String?,
    onRetry: () -> Unit,
) {
    AppCard(padding = Spacing.lg, spacing = Spacing.sm) {
        val largeText = LocalDensity.current.fontScale >= 1.5f
        if (largeText) {
            AnalysisTabs(tab, onTab)
            if (tab != "allocation") Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.CenterEnd) {
                AnalysisRangeMenu(range, onRange)
            }
        } else {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                AnalysisTabs(tab, onTab, Modifier.weight(1f))
                // Keep the row height when the range does not apply.
                if (tab != "allocation") AnalysisRangeMenu(range, onRange) else Spacer(Modifier.heightIn(min = 48.dp))
            }
        }
        Box(Modifier.fillMaxWidth().height(164.dp)) {
            when {
                !hasAccounts -> EmptyText("口座を作成すると分析が表示されます")
                loading -> CircularProgressIndicator(Modifier.align(Alignment.Center).size(24.dp))
                error != null -> Column(Modifier.align(Alignment.Center), horizontalAlignment = Alignment.CenterHorizontally) {
                    Text(error, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error, textAlign = TextAlign.Center)
                    TextButton(onClick = onRetry) { Text("再試行") }
                }
                analytics == null -> EmptyText("分析データがありません")
                tab == "history" -> HistoryPanel(analytics, range, Modifier.fillMaxSize())
                tab == "allocation" -> AllocationPanel(analytics.allocation, Modifier.fillMaxSize())
                else -> ActivityPanel(analytics, range, Modifier.fillMaxSize())
            }
        }
    }
}

@Composable
private fun AnalysisTabs(tab: String, onTab: (String) -> Unit, modifier: Modifier = Modifier) {
    SingleChoiceSegments(tab, analysisTabs, modifier) { onTab(it) }
}

@Composable
private fun AnalysisRangeMenu(selected: String, onSelect: (String) -> Unit) {
    var open by remember { mutableStateOf(false) }
    Box {
        TextButton(
            onClick = { open = true },
            modifier = Modifier.heightIn(min = 48.dp),
            contentPadding = PaddingValues(start = Spacing.sm, end = Spacing.xs),
        ) {
            Text(analysisRanges.firstOrNull { it.first == selected }?.second ?: selected, style = MaterialTheme.typography.labelLarge)
            Icon(Icons.Filled.ArrowDropDown, contentDescription = null, modifier = Modifier.size(24.dp))
        }
        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
            analysisRanges.forEach { (value, label) ->
                DropdownMenuItem(
                    text = { Text(label) },
                    onClick = { open = false; onSelect(value) },
                    trailingIcon = if (value == selected) ({ Icon(Icons.Outlined.Check, contentDescription = "選択中") }) else null,
                )
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun HistoryPanel(data: PortfolioAnalytics, range: String, modifier: Modifier = Modifier) {
    val domain = portfolioDays(data, range)
    val points = data.history.filter { dayEpoch(it.date) in domain.first..domain.last }
    if (points.isEmpty()) { EmptyText("記録がありません"); return }
    val assetsSeries = points.map { numeric(it.totalAssetsJpy) }
    val fundingSeries = points.map { numeric(it.fundingJpy) }
    val hasEstimate = points.any { it.quality == "ESTIMATE" }
    val all = assetsSeries + fundingSeries
    var low = all.minOrNull() ?: BigDecimal.ZERO
    var high = all.maxOrNull() ?: BigDecimal.ZERO
    if (low == high) {
        val pad = (if (high.signum() == 0) BigDecimal.ONE else high.abs().multiply(BigDecimal("0.05")))
        low -= pad; high += pad
    }
    val span = (high - low).toFloat().takeIf { it > 0f } ?: 1f
    val assetsColor = MaterialTheme.colorScheme.primary
    val fundingColor = MaterialTheme.colorScheme.tertiary
    val gridColor = MaterialTheme.colorScheme.outlineVariant
    val days = points.map { dayEpoch(it.date) }
    val firstDay = domain.first
    val lastDay = domain.last
    val daySpan = lastDay - firstDay

    Column(modifier) {
        Row(Modifier.fillMaxWidth().weight(1f)) {
            // Close values ("580万" twice) get one more digit so the axis still reads as a range.
            val axisDigits = (0..2).firstOrNull { compactMoney(high, it) != compactMoney(low, it) } ?: 2
            Column(Modifier.width(64.dp).fillMaxHeight(), verticalArrangement = Arrangement.SpaceBetween) {
                Text(compactMoney(high, axisDigits), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                Text(compactMoney(low, axisDigits), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            val chartDescription = "資産推移と元本 ${points.size}件 ${dateLabel(points.first().date)}から${dateLabel(points.last().date)}"
            Canvas(Modifier.weight(1f).fillMaxHeight().padding(start = 4.dp).semantics { contentDescription = chartDescription }) {
                val w = size.width
                val h = size.height
                repeat(3) { index ->
                    val y = h * index / 2f
                    drawLine(gridColor, Offset(0f, y), Offset(w, y), strokeWidth = 1f)
                }
                fun x(index: Int): Float = if (daySpan == 0L) w / 2 else w * ((days[index] - firstDay).toFloat() / daySpan)
                fun y(value: BigDecimal): Float = h - ((value - low).toFloat() / span) * h
                fun draw(values: List<BigDecimal>, color: Color, dashed: Boolean, showPoints: Boolean) {
                    val lineEffect = if (dashed) PathEffect.dashPathEffect(floatArrayOf(7.dp.toPx(), 5.dp.toPx())) else null
                    for (index in 1 until points.size) {
                        // No observation means no line; the points on both ends
                        // remain visible instead of inventing a holiday value.
                        if (days[index] - days[index - 1] > 1) continue
                        drawLine(
                            color,
                            Offset(x(index - 1), y(values[index - 1])),
                            Offset(x(index), y(values[index])),
                            strokeWidth = 2.dp.toPx(),
                            pathEffect = lineEffect,
                        )
                    }
                    if (showPoints) points.forEachIndexed { index, point ->
                        val center = Offset(x(index), y(values[index]))
                        if (point.quality == "ESTIMATE") {
                            drawCircle(color, radius = 4.dp.toPx(), center = center, style = Stroke(1.5.dp.toPx()))
                        } else {
                            drawCircle(color, radius = 3.dp.toPx(), center = center)
                        }
                    }
                }
                draw(fundingSeries, fundingColor, true, false)
                draw(assetsSeries, assetsColor, false, true)
            }
        }
        ChartDates(68.dp, portfolioDateTicks(firstDay, lastDay, range))
        if (points.size == 1) {
            Text("推移は記録が増えると表示", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        } else if (fundingSeries != assetsSeries || hasEstimate) {
            val legend = listOfNotNull("━ 資産 / ┄ 元本".takeIf { fundingSeries != assetsSeries }, "○ 推定評価".takeIf { hasEstimate })
            Text(legend.joinToString(" · "), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}

@Composable
private fun AllocationPanel(items: List<PortfolioAllocation>, modifier: Modifier = Modifier) {
    val visible = items.filter { it.valueJpy.isNotBlank() }
    if (visible.isEmpty()) { EmptyText("構成データがありません"); return }
    val minValue = visible.minOf { numeric(it.valueJpy).toDouble() }
    val maxValue = visible.maxOf { numeric(it.valueJpy).toDouble() }
    val negativeShare = if (minValue < 0) abs(minValue) / (abs(minValue) + max(maxValue, 0.0)) else 0.0
    val maxPositive = visible.maxOf { max(numeric(it.valueJpy).toDouble(), 0.0) }
    val maxNegative = visible.maxOf { max(-numeric(it.valueJpy).toDouble(), 0.0) }
    val positiveSpace = 1.0 - negativeShare
    val valuePerUnit = maxOf(
        if (positiveSpace > 0) maxPositive / positiveSpace else 0.0,
        if (negativeShare > 0) maxNegative / negativeShare else 0.0,
        1e-9,
    )
    val axisColor = MaterialTheme.colorScheme.outline
    val colors = listOf(
        MaterialTheme.colorScheme.primary,
        MaterialTheme.colorScheme.tertiary,
        MaterialTheme.colorScheme.secondary,
    )
    Column(modifier, verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
        visible.forEachIndexed { index, item ->
            val value = numeric(item.valueJpy).toDouble()
            val slot = when (item.id) {
                "cash" -> 0
                "spot" -> 1
                "margin" -> 2
                else -> index % colors.size
            }
            val color = colors[slot]
            Row(Modifier.fillMaxWidth().height(28.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(item.label.ifBlank { item.id }, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.width(52.dp))
                Canvas(Modifier.weight(1f).fillMaxHeight().padding(vertical = 6.dp)) {
                    val zero = size.width * negativeShare.toFloat()
                    drawLine(axisColor, Offset(zero, 0f), Offset(zero, size.height), strokeWidth = 1.dp.toPx())
                    val length = (abs(value) / valuePerUnit * size.width).toFloat()
                    val left = if (value < 0) zero - length else zero
                    drawRect(color, Offset(left, 0f), Size(length, size.height))
                    val stripe = Color.White.copy(alpha = 0.45f)
                    val step = 6.dp.toPx()
                    when (slot) {
                        1 -> clipRect(left, 0f, left + length, size.height) {
                            var d = -size.height
                            while (d < length) {
                                drawLine(stripe, Offset(left + d, size.height), Offset(left + d + size.height, 0f), strokeWidth = 1.dp.toPx())
                                d += step
                            }
                        }
                        2 -> clipRect(left, 0f, left + length, size.height) {
                            var y = step
                            while (y < size.height) {
                                drawLine(stripe, Offset(left, y), Offset(left + length, y), strokeWidth = 1.dp.toPx())
                                y += step
                            }
                        }
                    }
                }
                Text(money(item.valueJpy), style = MaterialTheme.typography.bodySmall, textAlign = TextAlign.End, modifier = Modifier.widthIn(min = 88.dp))
            }
        }
        if (visible.any { numeric(it.valueJpy) < BigDecimal.ZERO }) {
            Text("0より左がマイナス", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}

@Composable
private fun ActivityPanel(data: PortfolioAnalytics, range: String, modifier: Modifier = Modifier) {
    val domain = portfolioDays(data, range)
    val startDay = domain.first
    val endDay = domain.last
    val buckets = activityBuckets(data.activity, range, startDay, endDay)
    if (buckets.isEmpty()) { EmptyText("約定がありません"); return }
    val unit = activityUnit(range)
    val maxCount = buckets.maxOf { max(it.buy, it.sell) }.coerceAtLeast(1)
    val buyColor = MaterialTheme.colorScheme.primary
    val sellColor = MaterialTheme.colorScheme.error
    val gridColor = MaterialTheme.colorScheme.outlineVariant
    val totalBuy = buckets.sumOf { it.buy }
    val totalSell = buckets.sumOf { it.sell }
    val slots = activityBucketSlots(buckets, startDay, endDay)
    Column(modifier) {
        Row(horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
            BarSeriesLabel("買付", "${totalBuy}件", color = buyColor, hatched = false)
            BarSeriesLabel("売付", "${totalSell}件", color = sellColor, hatched = true)
            Text("${unit}別", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        Spacer(Modifier.height(4.dp))
        Row(Modifier.fillMaxWidth().weight(1f)) {
            Column(Modifier.width(28.dp).fillMaxHeight(), verticalArrangement = Arrangement.SpaceBetween) {
                Text("$maxCount", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                Text("0", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            val chartDescription = "${unit}別約定件数 買付${totalBuy}件 売付${totalSell}件"
            Canvas(Modifier.weight(1f).fillMaxHeight().padding(start = 4.dp).semantics { contentDescription = chartDescription }) {
                val w = size.width
                val h = size.height
                repeat(3) { index ->
                    val y = h * index / 2f
                    drawLine(gridColor, Offset(0f, y), Offset(w, y), strokeWidth = 1f)
                }
                val stroke = 1.dp.toPx()
                buckets.forEachIndexed { index, bucket ->
                    val slot = slots[index]
                    val groupWidth = (slot.widthFraction * w).coerceAtLeast(2.dp.toPx())
                    val barWidth = groupWidth / 2f
                    val left = slot.centerFraction * w - groupWidth / 2f
                    val buyHeight = h * bucket.buy / maxCount
                    val sellHeight = h * bucket.sell / maxCount
                    if (bucket.buy > 0) {
                        drawRect(buyColor, Offset(left, h - buyHeight), Size(barWidth, buyHeight))
                    }
                    if (bucket.sell > 0) {
                        val top = h - sellHeight
                        drawRect(sellColor, Offset(left + barWidth, top), Size(barWidth, sellHeight), style = Stroke(stroke))
                        var y = top + 3.dp.toPx()
                        while (y < h) {
                            drawLine(sellColor, Offset(left + barWidth, y), Offset(left + groupWidth, y), strokeWidth = 1.dp.toPx())
                            y += 4.dp.toPx()
                        }
                    }
                }
            }
        }
        ChartDates(32.dp, portfolioDateTicks(startDay, endDay, range))
    }
}

@Composable
private fun ChartDates(axisInset: Dp, ticks: List<Pair<Float, String>>) {
    Layout(
        modifier = Modifier.fillMaxWidth().padding(start = axisInset),
        content = {
            ticks.forEach { (_, label) ->
                Text(label, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1)
            }
        },
    ) { measurables, constraints ->
        val labels = measurables.map { it.measure(constraints.copy(minWidth = 0, minHeight = 0)) }
        val width = constraints.maxWidth
        layout(width, labels.maxOfOrNull { it.height } ?: 0) {
            val starts = labels.mapIndexed { index, label ->
                (width * ticks[index].first - label.width / 2f).roundToInt().coerceIn(0, width - label.width)
            }
            labels.forEachIndexed { index, label ->
                val end = starts[index] + label.width
                val overlapsFirst = index > 0 && starts[index] < labels.first().width + 4.dp.roundToPx()
                val overlapsLast = index < labels.lastIndex && end + 4.dp.roundToPx() > starts.last()
                if (index == 0 || (!overlapsFirst && !overlapsLast)) label.placeRelative(starts[index], 0)
            }
        }
    }
}

@Composable
private fun BarSeriesLabel(name: String, value: String, color: Color, hatched: Boolean) {
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
        Canvas(Modifier.size(width = 10.dp, height = 8.dp)) {
            if (hatched) {
                drawRect(color, style = Stroke(1.dp.toPx()))
                var y = 2.dp.toPx()
                while (y < size.height) {
                    drawLine(color, Offset(0f, y), Offset(size.width, y), strokeWidth = 1.dp.toPx())
                    y += 3.dp.toPx()
                }
            } else {
                drawRect(color)
            }
        }
        Text(name, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        Text(value, style = MaterialTheme.typography.labelMedium)
    }
}

private val portfolioZone = ZoneId.of("Asia/Tokyo")

internal fun portfolioDays(data: PortfolioAnalytics, range: String): LongRange {
    val rangeDays = when (range) {
        "1m" -> 30L
        "1y" -> 365L
        else -> 90L
    }
    val recordedDays = (data.history.map { dayEpoch(it.date) } + data.activity.map { dayEpoch(it.date) }).filter { it != 0L }
    val asOf = runCatching { Instant.parse(data.asOf).atZone(portfolioZone).toLocalDate().toEpochDay() }.getOrNull()
        ?: dayEpoch(data.asOf).takeIf { it != 0L }
    val lastDay = maxOf(asOf ?: 0L, recordedDays.maxOrNull() ?: 0L)
    val selectedStart = lastDay - (rangeDays - 1)
    val recordStart = recordedDays.minOrNull()
    val startDay = if (recordStart == null) selectedStart else maxOf(selectedStart, recordStart.coerceAtMost(lastDay))
    return startDay..lastDay
}

private fun dayEpoch(date: String): Long =
    runCatching { java.time.LocalDate.parse(date.take(10)).toEpochDay() }.getOrDefault(0L)

private fun dateLabel(date: String): String {
    val raw = date.take(10)
    return if (raw.length >= 10) raw.substring(5).replace('-', '/') else raw
}

private fun axisDateLabel(day: Long, range: String): String {
    val date = runCatching { java.time.LocalDate.ofEpochDay(day) }.getOrNull() ?: return ""
    return if (range == "1y") "%02d/%d".format(date.year % 100, date.monthValue)
    else "%02d/%02d".format(date.monthValue, date.dayOfMonth)
}

internal fun portfolioDateTicks(first: Long, last: Long, range: String): List<Pair<Float, String>> {
    if (first == last) return listOf(0.5f to axisDateLabel(first, "1m"))
    val labelRange = if (axisDateLabel(first, range) == axisDateLabel(last, range)) "1m" else range
    val startLabel = axisDateLabel(first, labelRange)
    val endLabel = axisDateLabel(last, labelRange)
    val middleLabel = axisDateLabel(first + (last - first) / 2, labelRange)
    return buildList {
        add(0f to startLabel)
        if (middleLabel != startLabel && middleLabel != endLabel) add(0.5f to middleLabel)
        add(1f to endLabel)
    }
}


private fun compactMoney(value: BigDecimal, digits: Int = 0): String {
    val n = value.toDouble()
    val sign = if (n < 0) "-" else ""
    val absValue = abs(n)
    return when {
        absValue >= 100_000_000 -> "$sign${"%.1f".format(absValue / 100_000_000)}億"
        absValue >= 10_000 -> "$sign${"%.${digits}f".format(absValue / 10_000)}万"
        else -> "$sign${absValue.toLong()}"
    }
}

/** Leading shape for a list row: an expressive cookie with the first letter. */
@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
internal fun InitialBadge(name: String, accent: Boolean) {
    val shape = if (accent) MaterialShapes.Cookie9Sided.toShape() else MaterialShapes.Cookie4Sided.toShape()
    Surface(
        color = if (accent) MaterialTheme.colorScheme.tertiaryContainer else MaterialTheme.colorScheme.secondaryContainer,
        contentColor = if (accent) MaterialTheme.colorScheme.onTertiaryContainer else MaterialTheme.colorScheme.onSecondaryContainer,
        shape = shape,
        modifier = Modifier.size(40.dp),
    ) {
        Box(contentAlignment = Alignment.Center) { Text(name.take(1), style = MaterialTheme.typography.titleMediumEmphasized) }
    }
}

internal fun changePercent(price: String?, previousClose: String?): BigDecimal? {
    val p = price?.toBigDecimalOrNull() ?: return null
    val prev = previousClose?.toBigDecimalOrNull() ?: return null
    if (p.signum() <= 0 || prev.signum() <= 0) return null
    return p.divide(prev, 8, java.math.RoundingMode.HALF_UP).subtract(BigDecimal.ONE).multiply(BigDecimal(100)).setScale(2, java.math.RoundingMode.HALF_UP)
}
