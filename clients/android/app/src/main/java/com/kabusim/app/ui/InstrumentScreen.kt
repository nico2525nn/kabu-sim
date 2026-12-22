package com.kabusim.app.ui

import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Surface
import androidx.compose.ui.graphics.Color
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.filled.ArrowDropDown
import androidx.compose.material.icons.outlined.Check
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Star
import androidx.compose.material.icons.outlined.StarBorder
import androidx.compose.material.icons.outlined.Tune
import androidx.compose.material3.Button
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.navigation.NavController
import com.kabusim.app.AppGraph
import com.kabusim.app.data.*
import com.google.gson.Gson
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import java.math.BigDecimal

@OptIn(ExperimentalMaterial3Api::class, ExperimentalMaterial3ExpressiveApi::class, ExperimentalLayoutApi::class)
@Composable
fun InstrumentScreen(vm: AppViewModel, id: String, nav: NavController, repayPositionId: String? = null) {
    val appState by vm.state.collectAsState()
    key(appState.email, id, repayPositionId) { InstrumentContent(vm, id, nav, appState, repayPositionId) }
}

private val chartWriteLock = Mutex()
private val chartGson = Gson()

@OptIn(ExperimentalMaterial3Api::class, ExperimentalMaterial3ExpressiveApi::class, ExperimentalLayoutApi::class)
@Composable
private fun InstrumentContent(vm: AppViewModel, id: String, nav: NavController, appState: AppUiState, repayPositionId: String? = null) {
    val account = appState.selected
    val accountId = account?.id.orEmpty()
    val scope = rememberCoroutineScope()
    val view = remember { AppGraph.store.views() }
    var instrument by remember { mutableStateOf<Instrument?>(null) }
    var quote by remember { mutableStateOf<Quote?>(null) }
    var detail by remember { mutableStateOf<AccountDetail?>(null) }
    var watch by remember { mutableStateOf(false) }
    var bars by remember { mutableStateOf<BarsResult?>(null) }
    var prefs by remember { mutableStateOf(ChartPrefs()) }
    var prefsReady by remember { mutableStateOf(accountId.isBlank()) }
    var prefsLoaded by remember { mutableStateOf(false) }
    var prefsAccount by remember { mutableStateOf<String?>(null) }
    var prefsError by remember { mutableStateOf<String?>(null) }
    var prefsUnsaved by remember { mutableStateOf(false) }
    var prefsRetry by remember { mutableIntStateOf(0) }
    var prefsSequence by remember { mutableIntStateOf(0) }
    var range by remember { mutableStateOf("3mo") }
    var interval by remember { mutableStateOf("1d") }
    var loading by remember { mutableStateOf(true) }
    var barsLoading by remember { mutableStateOf(false) }
    var barsError by remember { mutableStateOf(false) }
    var barsRetry by remember { mutableIntStateOf(0) }
    var error by remember { mutableStateOf<String?>(null) }
    var alerts by remember { mutableStateOf<List<Alert>>(emptyList()) }
    var alertError by remember { mutableStateOf<String?>(null) }
    var detailError by remember { mutableStateOf(false) }
    var alertSaveError by remember { mutableStateOf<String?>(null) }
    var alertAttempt by remember { mutableStateOf<Pair<List<String>, String>?>(null) }
    var alertsOpen by remember { mutableStateOf(false) }
    var alertPrice by remember { mutableStateOf("") }
    var alertAbove by remember { mutableStateOf(true) }
    var infoOpen by remember { mutableStateOf(false) }
    var company by remember { mutableStateOf<CompanyResult?>(null) }
    var events by remember { mutableStateOf<EventsResult?>(null) }
    var orderOwner by remember { mutableStateOf<String?>(null) }
    var orderSide by remember { mutableStateOf("BUY") }
    var orderPositionId by remember { mutableStateOf<String?>(null) }
    var drawTool by remember { mutableStateOf("none") }
    var chartSettingsOpen by remember { mutableStateOf(false) }
    var accountMenuOpen by remember { mutableStateOf(false) }
    var repayHandled by remember(repayPositionId) { mutableStateOf(false) }
    var repayError by remember(repayPositionId) { mutableStateOf<String?>(null) }
    var trendStart by remember { mutableStateOf<ChartTap?>(null) }
    var loadGeneration by remember { mutableIntStateOf(0) }
    var privateGeneration by remember { mutableIntStateOf(0) }
    var barsGeneration by remember { mutableIntStateOf(0) }
    var infoGeneration by remember { mutableIntStateOf(0) }
    var watchBusy by remember { mutableStateOf(false) }
    var alertBusy by remember { mutableStateOf(false) }
    var alertBusyId by remember { mutableStateOf<String?>(null) }
    DisposableEffect(id) {
        val close = vm.observeInstrument(id)
        onDispose { close() }
    }

    fun loadPublicInstrument() {
        val g = ++loadGeneration
        scope.launch {
            loading = true
            runCatching { AppGraph.api.instrument(id) }.onSuccess { r ->
                if (g == loadGeneration) { instrument = r.instrument; quote = r.quote; error = null }
            }.onFailure { if (g == loadGeneration) error = "銘柄を取得できません" }
            runCatching { AppGraph.api.watchlist() }.onSuccess { if (g == loadGeneration) watch = it.items.any { w -> w.instrument.id == id } }
            if (g == loadGeneration) loading = false
        }
    }
    fun loadPrivateAccount(reset: Boolean = true) {
        val a = account ?: return
        val g = ++privateGeneration
        if (reset) {
            detail = null
            orderOwner = null
        }
        alertError = null
        alertSaveError = null
        if (alertPrice.isBlank()) alertPrice = quote?.price ?: ""
        scope.launch {
            runCatching { AppGraph.api.account(a.id) }
                .onSuccess { if (g == privateGeneration) { detail = it; detailError = false } }
                .onFailure { if (g == privateGeneration) detailError = true }
            runCatching { AppGraph.api.alerts() }.onSuccess {
                if (g == privateGeneration) alerts = it.alerts.filter { a2 -> a2.instrumentId == id }
            }.onFailure { if (g == privateGeneration) alertError = "価格アラートを取得できません" }
        }
    }
    LaunchedEffect(id) { loadPublicInstrument() }
    LaunchedEffect(id, accountId) { loadPrivateAccount() }
    LaunchedEffect(id, accountId, prefsRetry) {
        if (accountId.isBlank()) return@LaunchedEffect
        prefsError = null
        prefsLoaded = false
        try {
            val saved = chartWriteLock.withLock { AppGraph.api.chartPrefs(accountId, id) }
            val pending = view.read("unsaved-chart", accountId, id)?.let {
                runCatching { chartGson.fromJson(it, ChartPrefs::class.java) }.getOrNull()
            }
            prefs = pending ?: saved
            range = prefs.range ?: "3mo"
            interval = prefs.interval ?: "1d"
            prefsUnsaved = pending != null
            prefsLoaded = true
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            prefsError = "チャート設定を取得できません"
        }
        prefsAccount = accountId
        prefsReady = true
    }
    LaunchedEffect(id, range, interval, prefsReady, barsRetry) {
        if (!prefsReady) return@LaunchedEffect
        val g = ++barsGeneration
        barsLoading = true; bars = null; barsError = false
        try {
            val result = AppGraph.api.bars(id, range, interval)
            if (g == barsGeneration) bars = result
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            if (g == barsGeneration) barsError = true
        }
        if (g == barsGeneration) barsLoading = false
    }
    LaunchedEffect(infoOpen, id, quote?.price) {
        if (!infoOpen || quote == null || company != null) return@LaunchedEffect
        val g = ++infoGeneration
        runCatching { AppGraph.api.company(id) }.onSuccess { if (g == infoGeneration) company = it }
        runCatching { AppGraph.api.events(id) }.onSuccess { if (g == infoGeneration) events = it }
    }
    val streamed = appState.quotes[id]
    val live: Quote? = if (streamed != null && streamed.price != "0") mergeStreamQuote(quote, streamed) else quote
    val change = live?.let { q ->
        val p = q.price.toDoubleOrNull(); val prev = q.previousClose.toDoubleOrNull()
        if (p != null && prev != null && prev > 0) ((p / prev - 1) * 100) else null
    }
    val scopedDetail = detail?.takeIf { it.id == accountId }
    val positions = scopedDetail?.marginPositions?.filter { it.instrumentId == id && it.status == "OPEN" } ?: emptyList()
    val holding = scopedDetail?.holdings?.firstOrNull { it.instrumentId == id }
    var repayAccountId by remember(repayPositionId) { mutableStateOf<String?>(null) }
    LaunchedEffect(repayPositionId, accountId) {
        if (repayPositionId != null && repayAccountId == null && accountId.isNotBlank()) repayAccountId = accountId
    }
    LaunchedEffect(repayPositionId, detail, accountId) {
        if (repayPositionId == null || repayHandled) return@LaunchedEffect
        val loaded = scopedDetail ?: return@LaunchedEffect
        if (repayAccountId != null && accountId != repayAccountId) {
            repayHandled = true
            repayError = "建玉を取得できません"
            return@LaunchedEffect
        }
        val target = loaded.marginPositions.firstOrNull { it.id == repayPositionId }
        if (target == null || target.instrumentId != id || target.status != "OPEN") {
            repayHandled = true
            repayError = "建玉を取得できません"
            return@LaunchedEffect
        }
        orderSide = if (target.side == "SHORT") "BUY" else "SELL"
        orderPositionId = target.id
        orderOwner = accountId
        repayHandled = true
    }

    fun savePrefs(new: ChartPrefs) {
        if (!prefsReady || (accountId.isNotBlank() && prefsAccount != accountId)) return
        prefs = new
        if (!prefsLoaded) return
        prefsError = null
        prefsUnsaved = false
        val body = chartGson.toJson(new)
        view.write(body, "unsaved-chart", accountId, id)
        val seq = ++prefsSequence
        scope.launch {
            try {
                chartWriteLock.withLock {
                    if (seq != prefsSequence) return@withLock
                    AppGraph.api.saveChartPrefs(accountId, id, new)
                    if (seq == prefsSequence && view.read("unsaved-chart", accountId, id) == body) {
                        view.write(null, "unsaved-chart", accountId, id)
                    }
                }
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                if (seq == prefsSequence) {
                    prefsUnsaved = true
                    prefsError = "チャート設定を保存できません"
                }
            }
        }
    }
    fun submitAlert() {
        if (alertBusy || numeric(alertPrice).signum() <= 0) return
        alertBusy = true
        alertSaveError = null
        // The same input after a lost response is the same request, not a second alert.
        val input = listOf(id, if (alertAbove) "ABOVE" else "BELOW", alertPrice)
        val attempt = alertAttempt?.takeIf { it.first == input } ?: (input to ApiClient.idem())
        alertAttempt = attempt
        suspend fun reload() = AppGraph.api.alerts().alerts.filter { it.instrumentId == id }.also { alerts = it }
        scope.launch {
            try {
                val saved = try {
                    AppGraph.api.createAlert(input[0], input[1], input[2], key = attempt.second)
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    // The alert may have been saved although the response was lost.
                    reload().find { it.triggeredAt == null && it.condition == input[1] && numeric(it.price).compareTo(numeric(input[2])) == 0 } ?: throw e
                }
                alertAttempt = null
                // The server checks a new alert against the current price at once, and a retry returns
                // the first alert even if it is gone by now. Show what exists, not what was answered.
                val rows = try { reload() } catch (e: CancellationException) { throw e } catch (_: Exception) { null }
                if (rows != null && rows.none { it.id == saved.id }) {
                    alertSaveError = "このアラートは削除されています。もう一度保存してください"
                    return@launch
                }
                if (rows == null) alerts = alerts.filter { it.id != saved.id } + saved
                alertsOpen = false
                alertError = null
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                alertSaveError = "価格アラートを保存できません"
            } finally {
                alertBusy = false
            }
        }
    }
    val activePrefs = if (prefsAccount == accountId) prefs else ChartPrefs()
    val chart = chartViewSettings(account?.mode ?: "EASY", activePrefs)
    val ma = chart.ma
    val isDetail = appState.settings.density == "DETAIL"

    Column(Modifier.fillMaxSize()) {
        TopAppBar(
            title = {
                Column(Modifier.fillMaxWidth()) {
                    Text(instrument?.name ?: "銘柄", style = MaterialTheme.typography.titleLargeEmphasized, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    Text(
                        instrument?.let { listOfNotNull(it.localSymbol, if (it.market == "JP") "東証${it.segment?.let { seg -> " $seg" } ?: ""}" else exchangeLabel(it.exchange), it.sector).filter { part -> part.isNotBlank() }.joinToString(" · ") } ?: id.substringAfter(':'),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            },
            navigationIcon = { IconButton({ nav.popBackStack() }) { Icon(Icons.AutoMirrored.Outlined.ArrowBack, "戻る") } },
            actions = {
                IconButton(enabled = !watchBusy, onClick = {
                    if (watchBusy) return@IconButton
                    watchBusy = true
                    scope.launch {
                        try {
                            if (watch) AppGraph.api.removeWatch(id) else AppGraph.api.addWatch(id)
                            watch = !watch; error = null
                        } catch (e: CancellationException) { throw e }
                        catch (e: Exception) { error = e.message ?: "お気に入りを更新できません" }
                        finally { watchBusy = false }
                    }
                }) {
                    Icon(if (watch) Icons.Outlined.Star else Icons.Outlined.StarBorder, if (watch) "お気に入り解除" else "お気に入り")
                }
                IconButton({ scope.launch { runCatching { AppGraph.api.refreshQuote(id) }.onSuccess { quote = it.quote; error = null }.onFailure { error = "価格を更新できません" } } }) {
                    Icon(Icons.Outlined.Refresh, "価格を更新")
                }
            },
            colors = TopAppBarDefaults.topAppBarColors(containerColor = MaterialTheme.colorScheme.background),
            windowInsets = WindowInsets(0, 0, 0, 0),
        )
    LazyColumn(Modifier.weight(1f).fillMaxWidth(), contentPadding = PaddingValues(Spacing.lg), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
        if (loading && instrument == null) item { Loading() }
        error?.let { item { ErrorBox(it) } }
        repayError?.let { item { ErrorBox(it) } }
        if (live != null) item {
            Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Spacing.md)) {
                    Text(priceMoney(live.price, live.currency), style = MaterialTheme.typography.displaySmallEmphasized, maxLines = 1)
                    if (change != null) ChangePill(change.toString())
                }
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    Text(
                        "${timeShort(live.marketTime)} · ${marketStateLabel(live.marketState)}",
                        style = MaterialTheme.typography.bodyMedium,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.weight(1f),
                    )
                    if (live.stale) Pill("古い価格", MaterialTheme.colorScheme.errorContainer, MaterialTheme.colorScheme.onErrorContainer)
                }
                Surface(color = MaterialTheme.colorScheme.surfaceContainer, shape = MaterialTheme.shapes.large) {
                    Column(Modifier.fillMaxWidth().padding(Spacing.lg), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
                        Row(horizontalArrangement = Arrangement.spacedBy(Spacing.lg)) {
                            Figure("前日終値", priceMoney(live.previousClose, live.currency), Modifier.weight(1f))
                            Figure("高値", priceMoney(live.dayHigh, live.currency), Modifier.weight(1f))
                        }
                        Row(horizontalArrangement = Arrangement.spacedBy(Spacing.lg)) {
                            Figure("出来高", numeric(live.volume).let { if (it.signum() > 0) "%,d".format(it.toLong()) else "—" }, Modifier.weight(1f))
                            Figure("安値", priceMoney(live.dayLow, live.currency), Modifier.weight(1f))
                        }
                    }
                }
            }
        }
        item {
            AppCard(padding = Spacing.md, spacing = Spacing.sm) {
                FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.xs), verticalArrangement = Arrangement.spacedBy(Spacing.xs), itemVerticalAlignment = Alignment.CenterVertically) {
                    ChartMenu(
                        label = "",
                        selected = chart.display,
                        value = if (chart.display == "line") "ライン" else "ローソク",
                        options = listOf("line" to "ライン", "candles" to "ローソク"),
                    ) { savePrefs(prefs.copy(display = it)) }
                    ChartMenu(
                        label = "",
                        selected = range,
                        value = when (range) { "1mo" -> "1か月"; "3mo" -> "3か月"; "1y" -> "1年"; else -> range },
                        options = listOf("1mo" to "1か月", "3mo" to "3か月", "1y" to "1年"),
                    ) { range = it; savePrefs(prefs.copy(range = it, interval = interval)) }
                    ChartMenu(
                        label = "",
                        selected = interval,
                        value = if (interval == "1d") "日足" else "60分",
                        options = listOf("1d" to "日足", "60m" to "60分足"),
                    ) { interval = it; savePrefs(prefs.copy(range = range, interval = it)) }
                    Spacer(Modifier.weight(1f))
                    IconButton({ chartSettingsOpen = true }, modifier = Modifier.size(48.dp), enabled = prefsReady) {
                        Icon(Icons.Outlined.Tune, "チャート設定")
                    }
                }
                if (!prefsReady || barsLoading || barsError || bars == null) {
                    Box(Modifier.fillMaxWidth().height(if (prefs.rsi == true) 360.dp else 300.dp), contentAlignment = Alignment.Center) {
                        if (!prefsReady || barsLoading) Loading()
                        else if (barsError) Column(horizontalAlignment = Alignment.CenterHorizontally) {
                            Text("チャートを取得できません")
                            QuietButton("再試行") { barsRetry++ }
                        }
                    }
                } else PriceChart(bars?.bars ?: emptyList(), chart.display, ma, activePrefs.rsi == true, activePrefs.drawings ?: emptyList(), showVolume = chart.showVolume, currency = bars?.currency ?: instrument?.currency ?: "JPY", onTap = { tap ->
                    when (drawTool) {
                        "horizontal" -> { savePrefs(prefs.copy(drawings = (prefs.drawings ?: emptyList()) + mapOf("type" to "horizontal", "price" to tap.price))); drawTool = "none" }
                        "trend" -> {
                            if (trendStart == null) trendStart = tap
                            else {
                                savePrefs(prefs.copy(drawings = (prefs.drawings ?: emptyList()) + trendDrawing(trendStart!!, tap)))
                                trendStart = null; drawTool = "none"
                            }
                        }
                    }
                })
                if (drawTool == "trend" && trendStart != null) Text("2点目を選択", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.primary)
                bars?.let { result ->
                    Text(
                        (if (result.stale) "キャッシュ" else "チャート") + " · ${timeShort(result.fetchedAt)}",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                prefsError?.let { message ->
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                        Text(message, style = MaterialTheme.typography.bodySmall)
                        QuietButton("再試行") { if (prefsUnsaved && prefsLoaded) savePrefs(prefs) else prefsRetry++ }
                    }
                }
                if (prefsUnsaved && prefsError == null) QuietButton("設定を再保存") { savePrefs(prefs) }
            }
        }
        // Without this a failed read looks like "nothing held".
        if (detailError) item {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text("保有を取得できません", Modifier.weight(1f), style = MaterialTheme.typography.bodySmall)
                QuietButton("再試行") { loadPrivateAccount(reset = false) }
            }
        }
        if (holding != null) item {
            AppCard {
                SectionHead("保有", trailing = account?.name)
                PositionLine(
                    title = "現物 ${quantity(holding.quantity)}株",
                    detail = "平均 ${priceMoney(holding.avgCost, holding.currency)}",
                    value = money(holding.marketValueJpy),
                    pnl = holding.unrealizedJpy,
                )
                holding.sinceTransferPnlJpy?.let { Text("移行後 ${money(it)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.primary) }
            }
        }
        if (positions.isNotEmpty()) item {
            AppCard {
                SectionHead("信用建玉", trailing = account?.name)
                positions.forEachIndexed { index, p ->
                    if (index > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                    PositionLine(
                        title = "${if (p.side == "SHORT") "売建" else "買建"} ${quantity(p.quantity)}株",
                        detail = "建値 ${priceMoney(p.entryPrice, p.currency)}",
                        value = null,
                        pnl = p.unrealizedJpy,
                    ) {
                        QuietButton("返済") { orderSide = if (p.side == "SHORT") "BUY" else "SELL"; orderPositionId = p.id; orderOwner = accountId }
                    }
                    p.sinceTransferPnlJpy?.let { Text("移行後 ${money(it)}", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.primary) }
                }
            }
        }
        item {
            AppCard {
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    Text("価格アラート", modifier = Modifier.weight(1f), style = MaterialTheme.typography.titleMediumEmphasized)
                    QuietButton(if (alertsOpen) "閉じる" else "追加") {
                        alertsOpen = !alertsOpen
                        alertError = null
                        if (alertPrice.isBlank()) alertPrice = live?.price.orEmpty()
                    }
                }
                if (alertsOpen) {
                    SingleChoiceSegments(value = alertAbove, options = listOf(true to "以上", false to "以下")) { alertAbove = it }
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalAlignment = Alignment.CenterVertically) {
                        OutlinedTextField(alertPrice, { alertPrice = it }, label = { Text("価格") }, singleLine = true, modifier = Modifier.weight(1f),
                            keyboardOptions = androidx.compose.foundation.text.KeyboardOptions(keyboardType = androidx.compose.ui.text.input.KeyboardType.Decimal))
                        QuietButton(if (alertBusy) "保存中…" else "保存", enabled = numeric(alertPrice).signum() > 0 && !alertBusy) {
                            submitAlert()
                        }
                    }
                    alertSaveError?.let { message ->
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalAlignment = Alignment.CenterVertically) {
                            Text(message, Modifier.weight(1f), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                            QuietButton("再試行", enabled = !alertBusy) { submitAlert() }
                        }
                    }
                }
                alertError?.let { ErrorBox(it) }
                alerts.forEach { a ->
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                        Text("${priceMoney(a.price, instrument?.currency ?: "JPY")} ${if (a.condition == "ABOVE") "以上" else "以下"}", Modifier.weight(1f), style = MaterialTheme.typography.bodyLarge)
                        Pill(if (a.triggeredAt != null) "到達" else "待機中")
                        QuietButton("削除", enabled = alertBusyId == null) {
                            alertBusyId = a.id
                            scope.launch {
                                try {
                                    AppGraph.api.removeAlert(a.id)
                                    alertAttempt = null
                                    alerts = alerts.filter { it.id != a.id }; alertError = null
                                } catch (e: CancellationException) { throw e }
                                catch (_: Exception) { alertError = "価格アラートを削除できません" }
                                finally { alertBusyId = null }
                            }
                        }
                    }
                }
            }
        }
        if (accountId.isNotBlank()) item(key = "notes:$accountId:$id") {
            InstrumentNotes(accountId, id, view)
        }
        item {
            AppCard {
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    Text("企業情報・予定", modifier = Modifier.weight(1f), style = MaterialTheme.typography.titleMediumEmphasized)
                    FilledTonalButton({ infoOpen = !infoOpen }, shapes = ButtonDefaults.shapes()) { Text(if (infoOpen) "閉じる" else "表示") }
                }
                if (!infoOpen) Text("時価総額・PER・PBRなどの指標と決算・配当予定", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                if (infoOpen) {
                    companyFacts(company?.data.orEmpty(), instrument?.currency ?: "JPY").take(if (isDetail) 12 else 6).forEach { (k, v) -> InfoRow(k, v) }
                    company?.warning?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error) }
                    events?.earnings?.take(2)?.forEach { Text("決算 ${it["date"] ?: "—"}", style = MaterialTheme.typography.bodySmall) }
                    Text(events?.note ?: "", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
        }
        }
        Surface(color = MaterialTheme.colorScheme.surfaceContainer, shape = RoundedCornerShape(topStart = 28.dp, topEnd = 28.dp)) {
        Row(
            Modifier.fillMaxWidth().padding(horizontal = Spacing.lg, vertical = Spacing.md),
            horizontalArrangement = Arrangement.spacedBy(Spacing.sm),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (account == null && instrument != null) {
                QuietButton("口座を選ぶ") { nav.navigate("home") }
            } else if (account != null) {
                Box(Modifier.weight(1.4f)) {
                    if (appState.accounts.size == 1) {
                        Text(account.name, style = MaterialTheme.typography.labelLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    } else {
                        OutlinedButton(
                            onClick = { accountMenuOpen = true },
                            modifier = Modifier.fillMaxWidth().heightIn(min = 56.dp),
                            contentPadding = PaddingValues(start = Spacing.md, end = Spacing.xs),
                        ) {
                            Column(Modifier.weight(1f, fill = false)) {
                                Text("注文口座", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                                Text(account.name, style = MaterialTheme.typography.labelLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                            Icon(Icons.Filled.ArrowDropDown, contentDescription = "注文口座を選択", modifier = Modifier.size(20.dp))
                        }
                        DropdownMenu(expanded = accountMenuOpen, onDismissRequest = { accountMenuOpen = false }) {
                            appState.accounts.forEach { candidate ->
                                DropdownMenuItem(
                                    text = { Text("${candidate.name}（${modeLabel(candidate.mode)}）") },
                                    onClick = { accountMenuOpen = false; vm.select(candidate.id) },
                                    trailingIcon = if (candidate.id == account.id) ({ Icon(Icons.Outlined.Check, contentDescription = "選択中") }) else null,
                                )
                            }
                        }
                    }
                }
                val canTrade = instrument != null && live?.price?.toBigDecimalOrNull()?.signum() == 1
                Button(
                    enabled = canTrade,
                    onClick = { orderSide = "BUY"; orderPositionId = null; orderOwner = accountId },
                    modifier = Modifier.weight(1f).heightIn(min = 56.dp),
                    shapes = ButtonDefaults.shapes(),
                    colors = ButtonDefaults.buttonColors(containerColor = Color(0xFFC62828), contentColor = Color.White),
                ) { Text("買う", style = MaterialTheme.typography.titleMediumEmphasized) }
                Button(
                    enabled = canTrade,
                    onClick = { orderSide = "SELL"; orderPositionId = null; orderOwner = accountId },
                    modifier = Modifier.weight(1f).heightIn(min = 56.dp),
                    shapes = ButtonDefaults.shapes(),
                    colors = ButtonDefaults.buttonColors(containerColor = Color(0xFF1565C0), contentColor = Color.White),
                ) { Text("売る", style = MaterialTheme.typography.titleMediumEmphasized) }
            }
        }
        }
    }

    if (chartSettingsOpen) {
        ChartSettingsSheet(
            quote = live,
            priceBasis = priceBasisLabel(bars?.priceBasis),
            ma = ma,
            rsi = prefs.rsi == true,
            drawTool = drawTool,
            onToggleMa = { period -> savePrefs(prefs.copy(ma = if (ma.contains(period)) ma - period else ma + period)) },
            onRsi = { savePrefs(prefs.copy(rsi = it)) },
            onDrawTool = { drawTool = it; if (it != "trend") trendStart = null },
            canClear = (prefs.drawings ?: emptyList()).isNotEmpty(),
            onClear = { savePrefs(prefs.copy(drawings = emptyList())); trendStart = null },
            onDismiss = { chartSettingsOpen = false },
        )
    }

    val orderInstrument = instrument
    if (orderOwner == accountId && account != null && orderInstrument != null) {
        OrderSheet(account, scopedDetail, orderInstrument, live, orderSide, orderPositionId,
            onDismiss = { orderOwner = null },
            onDone = { loadPrivateAccount(reset = false); vm.refreshAll() },
            onViewOrder = { orderId -> orderOwner = null; nav.navigate("order/$orderId") })
    }
}


/** What on the left (title, supporting figure); money on the right (value, signed P/L). */
@Composable
private fun PositionLine(title: String, detail: String, value: String?, pnl: String?, action: (@Composable () -> Unit)? = null) {
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(title, style = MaterialTheme.typography.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(detail, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        Column(horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(2.dp)) {
            if (value != null) Text(value, style = MaterialTheme.typography.titleSmall, maxLines = 1)
            GainText(pnl, style = if (value == null) MaterialTheme.typography.titleSmall else MaterialTheme.typography.bodySmall)
        }
        action?.invoke()
    }
}

@Composable
internal fun InstrumentNotes(accountId: String, instrumentId: String, view: SessionStore.ViewPreferences) {
    key(accountId, instrumentId) {
        val scope = rememberCoroutineScope()
        var notes by remember { mutableStateOf<List<JournalNote>>(emptyList()) }
        var note by remember { mutableStateOf(view.read("instrument-note", accountId, instrumentId).orEmpty()) }
        var saving by remember { mutableStateOf(false) }
        var saveError by remember { mutableStateOf<String?>(null) }
        var loadError by remember { mutableStateOf(false) }
        var retry by remember { mutableIntStateOf(0) }

        LaunchedEffect(retry) {
            try {
                notes = (notes + AppGraph.api.journal(accountId, instrumentId = instrumentId).notes).distinctBy { it.id }
                loadError = false
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                loadError = true
            }
        }
        AppCard {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalAlignment = Alignment.CenterVertically) {
                OutlinedTextField(note, {
                    note = it
                    saveError = null
                    view.write(it, "instrument-note", accountId, instrumentId)
                }, placeholder = { Text("メモを追加") }, singleLine = true, enabled = !saving, modifier = Modifier.weight(1f))
                QuietButton(if (saving) "保存中…" else "保存", enabled = note.isNotBlank() && !saving) {
                    val submitted = note
                    saving = true
                    saveError = null
                    scope.launch {
                        try {
                            val saved = AppGraph.api.addJournal(accountId, instrumentId, "", submitted.trim())
                            notes = listOf(saved) + notes.filter { it.id != saved.id }
                            if (view.read("instrument-note", accountId, instrumentId) == submitted) {
                                note = ""
                                view.write(null, "instrument-note", accountId, instrumentId)
                            }
                        } catch (e: CancellationException) {
                            throw e
                        } catch (_: Exception) {
                            saveError = "メモを保存できません"
                        } finally {
                            saving = false
                        }
                    }
                }
            }
            saveError?.let { ErrorBox(it) }
            if (loadError) QuietButton("メモを再取得") { retry++ }
            notes.take(3).forEach { n ->
                Text("${n.body} · ${timeShort(n.createdAt)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
    }
}

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
private fun ChartMenu(
    label: String,
    selected: String,
    value: String,
    options: List<Pair<String, String>>,
    onChange: (String) -> Unit,
) {
    var open by remember { mutableStateOf(false) }
    Box {
        TextButton(
            onClick = { open = true },
            modifier = Modifier.heightIn(min = 48.dp),
            contentPadding = PaddingValues(horizontal = Spacing.sm),
        ) {
            Text(if (label.isBlank()) value else "$label $value", style = MaterialTheme.typography.labelMedium, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Icon(Icons.Filled.ArrowDropDown, contentDescription = null, modifier = Modifier.size(18.dp))
        }
        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
            options.forEach { (key, text) ->
                DropdownMenuItem(
                    text = { Text(text) },
                    onClick = { open = false; onChange(key) },
                    trailingIcon = if (key == selected) ({ Icon(Icons.Outlined.Check, contentDescription = "選択中") }) else null,
                )
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalMaterial3ExpressiveApi::class)
@Composable
private fun ChartSettingsSheet(
    quote: Quote?,
    priceBasis: String,
    ma: List<Int>,
    rsi: Boolean,
    drawTool: String,
    canClear: Boolean,
    onToggleMa: (Int) -> Unit,
    onRsi: (Boolean) -> Unit,
    onDrawTool: (String) -> Unit,
    onClear: () -> Unit,
    onDismiss: () -> Unit,
) {
    ModalBottomSheet(onDismissRequest = onDismiss) {
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(horizontal = Spacing.xl).padding(bottom = Spacing.xl),
            verticalArrangement = Arrangement.spacedBy(Spacing.lg),
        ) {
            Text("チャート設定", style = MaterialTheme.typography.titleLarge)
            if (quote != null) {
                Text("価格情報", style = MaterialTheme.typography.labelLarge)
                InfoRow("前日", money(quote.previousClose, quote.currency))
                InfoRow("高値", money(quote.dayHigh, quote.currency))
                InfoRow("安値", money(quote.dayLow, quote.currency))
                if (priceBasis.isNotBlank()) InfoRow("価格基準", priceBasis)
            }
            Text("移動平均", style = MaterialTheme.typography.labelLarge)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                listOf(5, 25, 75).forEach { period ->
                    SelectChip("MA$period", ma.contains(period)) { onToggleMa(period) }
                }
            }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                Column {
                    Text("RSI", style = MaterialTheme.typography.bodyLarge)
                    Text("14期間", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                Switch(checked = rsi, onCheckedChange = onRsi)
            }
            Text("描画", style = MaterialTheme.typography.labelLarge)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                listOf("none" to "なし", "horizontal" to "水平線", "trend" to "トレンド").forEach { (value, label) ->
                    SelectChip(label, drawTool == value) { onDrawTool(value) }
                }
            }
            OutlinedButton(onClick = onClear, enabled = canClear, modifier = Modifier.heightIn(min = 48.dp)) {
                Text("描画を消す")
            }
        }
    }
}

private val companyFields = listOf(
    "marketCap" to "時価総額", "trailingPE" to "PER（実績）", "forwardPE" to "PER（予想）", "priceToBook" to "PBR",
    "trailingAnnualDividendRate" to "年間配当", "beta" to "ベータ", "fiftyTwoWeekHigh" to "52週高値", "fiftyTwoWeekLow" to "52週安値",
    "fiftyDayAverage" to "50日平均", "twoHundredDayAverage" to "200日平均", "fullTimeEmployees" to "従業員数",
)

/** Provider company fields as Japanese label/value pairs (unknown keys are not shown). */
internal fun companyFacts(data: Map<String, Any?>, currency: String): List<Pair<String, String>> = buildList {
    companyFields.forEach { (key, label) ->
        val raw = data[key] ?: return@forEach
        val n = raw.toString().toBigDecimalOrNull()
        val unit = if (currency == "USD") "ドル" else "円"
        val text = when {
            n == null -> raw.toString()
            key == "marketCap" -> if (n >= java.math.BigDecimal("1e12")) "${n.divide(java.math.BigDecimal("1e12"), 2, java.math.RoundingMode.HALF_UP)}兆$unit" else "${n.divide(java.math.BigDecimal("1e8"), 0, java.math.RoundingMode.HALF_UP)}億$unit"
            key == "fullTimeEmployees" -> "%,d人".format(n.toLong())
            key in setOf("trailingPE", "forwardPE", "priceToBook", "beta") -> n.setScale(2, java.math.RoundingMode.HALF_UP).toPlainString()
            else -> priceMoney(n.toPlainString(), currency)
        }
        add(label to text)
    }
    val rate = data["trailingAnnualDividendRate"]?.toString()?.toBigDecimalOrNull()
    val price = data["regularMarketPrice"]?.toString()?.toBigDecimalOrNull()
    if (rate != null && price != null && rate.signum() > 0 && price.signum() > 0) {
        add("配当利回り" to "${rate.multiply(java.math.BigDecimal(100)).divide(price, 2, java.math.RoundingMode.HALF_UP)}%")
    }
}
