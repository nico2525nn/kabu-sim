package com.kabusim.app.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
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
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedIconButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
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
import kotlinx.coroutines.launch
import java.math.BigDecimal

@OptIn(ExperimentalMaterial3Api::class, ExperimentalMaterial3ExpressiveApi::class, ExperimentalLayoutApi::class)
@Composable
fun InstrumentScreen(vm: AppViewModel, id: String, nav: NavController) {
    val appState by vm.state.collectAsState()
    val account = appState.selected
    val scope = rememberCoroutineScope()
    var instrument by remember { mutableStateOf<Instrument?>(null) }
    var quote by remember { mutableStateOf<Quote?>(null) }
    var detail by remember { mutableStateOf<AccountDetail?>(null) }
    var watch by remember { mutableStateOf(false) }
    var bars by remember { mutableStateOf<BarsResult?>(null) }
    var prefs by remember { mutableStateOf(ChartPrefs()) }
    var range by remember { mutableStateOf("3mo") }
    var interval by remember { mutableStateOf("1d") }
    var loading by remember { mutableStateOf(true) }
    var barsLoading by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var alerts by remember { mutableStateOf<List<Alert>>(emptyList()) }
    var alertPrice by remember { mutableStateOf("") }
    var alertAbove by remember { mutableStateOf(true) }
    var notes by remember { mutableStateOf<List<JournalNote>>(emptyList()) }
    var note by remember { mutableStateOf("") }
    var infoOpen by remember { mutableStateOf(false) }
    var company by remember { mutableStateOf<CompanyResult?>(null) }
    var events by remember { mutableStateOf<EventsResult?>(null) }
    var orderOpen by remember { mutableStateOf(false) }
    var orderSide by remember { mutableStateOf("BUY") }
    var orderPositionId by remember { mutableStateOf<String?>(null) }
    var drawTool by remember { mutableStateOf("none") }
    var chartSettingsOpen by remember { mutableStateOf(false) }
    var trendStart by remember { mutableStateOf<ChartTap?>(null) }
    var loadGeneration by remember { mutableIntStateOf(0) }
    var barsGeneration by remember { mutableIntStateOf(0) }
    var infoGeneration by remember { mutableIntStateOf(0) }

    fun reload() {
        val g = ++loadGeneration
        scope.launch {
            loading = true
            runCatching { AppGraph.api.instrument(id) }.onSuccess { r -> if (g == loadGeneration) { instrument = r.instrument; quote = r.quote; error = null } }.onFailure { if (g == loadGeneration) error = it.message }
            account?.let { a ->
                runCatching { AppGraph.api.account(a.id) }.onSuccess { if (g == loadGeneration) { detail = it; if (alertPrice.isBlank()) alertPrice = quote?.price ?: "" } }
                runCatching { AppGraph.api.watchlist() }.onSuccess { if (g == loadGeneration) watch = it.items.any { w -> w.instrument.id == id } }
                runCatching { AppGraph.api.journal(a.id) }.onSuccess { if (g == loadGeneration) notes = it.notes.filter { n -> n.instrumentId == id } }
                runCatching { AppGraph.api.alerts() }.onSuccess { if (g == loadGeneration) alerts = it.alerts.filter { a2 -> a2.instrumentId == id } }
                runCatching { AppGraph.api.chartPrefs(a.id, id) }.onSuccess { p -> if (g == loadGeneration) { prefs = p; p.range?.let { range = it }; p.interval?.let { interval = it } } }
            }
            if (g == loadGeneration) loading = false
        }
    }
    LaunchedEffect(id, account?.id) {
        instrument = null; quote = null; detail = null; watch = false; bars = null
        prefs = ChartPrefs(); range = "3mo"; interval = "1d"; company = null; events = null
        alerts = emptyList(); notes = emptyList(); note = ""; alertPrice = ""
        chartSettingsOpen = false; drawTool = "none"; trendStart = null
        orderOpen = false; orderSide = "BUY"; orderPositionId = null
        infoGeneration++
        reload(); vm.refreshAll()
    }
    LaunchedEffect(id, range, interval) {
        val g = ++barsGeneration
        barsLoading = true
        runCatching { AppGraph.api.bars(id, range, interval) }.onSuccess { if (g == barsGeneration) bars = it }.onFailure { if (g == barsGeneration) error = it.message }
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
    val positions = detail?.marginPositions?.filter { it.instrumentId == id && it.status == "OPEN" } ?: emptyList()
    val holding = detail?.holdings?.firstOrNull { it.instrumentId == id }

    fun savePrefs(new: ChartPrefs) {
        prefs = new
        account?.let { a -> scope.launch { runCatching { AppGraph.api.saveChartPrefs(a.id, id, new) } } }
    }
    val chart = chartViewSettings(account?.mode ?: "EASY", prefs)
    val ma = chart.ma
    val isDetail = appState.settings.density == "DETAIL"

    Column(Modifier.fillMaxSize()) {
        TopAppBar(
            title = {
                Column(Modifier.fillMaxWidth()) {
                    Text(instrument?.localSymbol ?: id, style = MaterialTheme.typography.titleLarge, maxLines = 1)
                    Text(
                        instrument?.name ?: "銘柄",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            },
            navigationIcon = { IconButton({ nav.popBackStack() }) { Icon(Icons.AutoMirrored.Outlined.ArrowBack, "戻る") } },
            actions = {
                IconButton({ scope.launch { runCatching { AppGraph.api.refreshQuote(id) }.onSuccess { quote = it.quote } } }) {
                    Icon(Icons.Outlined.Refresh, "価格を更新")
                }
                IconButton({ scope.launch { if (watch) AppGraph.api.removeWatch(id) else AppGraph.api.addWatch(id); watch = !watch } }) {
                    Icon(if (watch) Icons.Outlined.Star else Icons.Outlined.StarBorder, if (watch) "お気に入り解除" else "お気に入り")
                }
            },
            colors = TopAppBarDefaults.topAppBarColors(containerColor = MaterialTheme.colorScheme.background),
            windowInsets = WindowInsets(0, 0, 0, 0),
        )
    LazyColumn(Modifier.weight(1f).fillMaxWidth(), contentPadding = PaddingValues(Spacing.lg), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
        if (loading && instrument == null) item { Loading() }
        error?.let { item { ErrorBox(it) } }
        if (live != null) item {
            AppCard(padding = Spacing.lg, spacing = Spacing.sm) {
                FlowRow(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(Spacing.md),
                    verticalArrangement = Arrangement.spacedBy(Spacing.xs),
                ) {
                    Text(money(live.price, live.currency), style = MaterialTheme.typography.headlineLarge, maxLines = 1)
                    if (change != null) {
                        Text(
                            percent(change.toString()),
                            style = MaterialTheme.typography.titleMedium,
                            color = if (change > 0) gainColor() else lossColor(),
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                }
                Text(
                    "${timeShort(live.marketTime)} · ${marketStateLabel(live.marketState)}",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                FlowRow(horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                    Text("前日 ${money(live.previousClose, live.currency)}", style = MaterialTheme.typography.bodySmall)
                    Text("高 ${money(live.dayHigh, live.currency)}", style = MaterialTheme.typography.bodySmall)
                    Text("安 ${money(live.dayLow, live.currency)}", style = MaterialTheme.typography.bodySmall)
                }
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                    Text(account?.name ?: "口座未選択", Modifier.weight(1f), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    if (live.stale) Text("古い価格", color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall)
                }
            }
        }
        item {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                Button(
                    onClick = { orderSide = "BUY"; orderPositionId = null; orderOpen = true },
                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                ) { Text("買う") }
                FilledTonalButton(
                    onClick = { orderSide = "SELL"; orderPositionId = null; orderOpen = true },
                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                ) { Text("売る") }
            }
        }
        item {
            AppCard(spacing = Spacing.md) {
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                    Text("チャート", style = MaterialTheme.typography.titleMedium)
                    val basis = priceBasisLabel(bars?.priceBasis)
                    if (basis.isNotBlank()) Text(basis, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                SingleChoiceSegments(
                    value = chart.display,
                    options = listOf("line" to "ライン", "candles" to "ローソク"),
                ) { display -> savePrefs(prefs.copy(display = display)) }
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalAlignment = Alignment.CenterVertically) {
                    ChartMenu(
                        label = "期間",
                        selected = range,
                        value = when (range) { "1mo" -> "1ヶ月"; "3mo" -> "3ヶ月"; "1y" -> "1年"; else -> range },
                        options = listOf("1mo" to "1ヶ月", "3mo" to "3ヶ月", "1y" to "1年"),
                        modifier = Modifier.weight(1f),
                    ) { range = it; savePrefs(prefs.copy(range = it, interval = interval)) }
                    ChartMenu(
                        label = "足",
                        selected = interval,
                        value = if (interval == "1d") "日足" else "60分足",
                        options = listOf("1d" to "日足", "60m" to "60分足"),
                        modifier = Modifier.weight(1f),
                    ) { interval = it; savePrefs(prefs.copy(range = range, interval = it)) }
                    OutlinedIconButton({ chartSettingsOpen = true }, modifier = Modifier.size(48.dp)) {
                        Icon(Icons.Outlined.Tune, "チャート設定")
                    }
                }
                if (barsLoading) Loading() else PriceChart(bars?.bars ?: emptyList(), chart.display, ma, prefs.rsi == true, prefs.drawings ?: emptyList(), showVolume = chart.showVolume, onTap = { tap ->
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
                if (bars?.warning != null) Text(bars!!.warning!!, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
        if (holding != null) item {
            AppCard {
                SectionHead("保有", "現物")
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                    Text("${quantity(holding.quantity)} @ ${number(holding.avgCost)}", Modifier.weight(1f))
                    GainText(holding.unrealizedJpy)
                }
                Text("評価 ${money(holding.marketValueJpy)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                holding.sinceTransferPnlJpy?.let { Text("移行後 ${money(it)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.primary) }
            }
        }
        if (positions.isNotEmpty()) item {
            AppCard {
                SectionHead("信用建玉")
                positions.forEach { p ->
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                        Column(Modifier.weight(1f)) {
                            Text("${if (p.side == "SHORT") "売建" else "買建"} ${quantity(p.quantity)} @ ${number(p.entryPrice)}")
                            GainText(p.unrealizedJpy)
                            p.sinceTransferPnlJpy?.let { Text("移行後 ${money(it)}", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.primary) }
                        }
                        QuietButton("返済") { orderSide = if (p.side == "SHORT") "BUY" else "SELL"; orderPositionId = p.id; orderOpen = true }
                    }
                }
            }
        }
        item {
            AppCard {
                SectionHead("価格アラート", "${alerts.size}")
                SingleChoiceSegments(
                    value = alertAbove,
                    options = listOf(true to "以上", false to "以下"),
                ) { alertAbove = it }
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalAlignment = Alignment.CenterVertically) {
                    OutlinedTextField(alertPrice, { alertPrice = it }, label = { Text("価格") }, singleLine = true, modifier = Modifier.weight(1f))
                    AppButton("追加", {
                        scope.launch { runCatching { AppGraph.api.createAlert(id, if (alertAbove) "ABOVE" else "BELOW", alertPrice) }.onSuccess { alerts = alerts + it } }
                    }, enabled = alertPrice.isNotBlank())
                }
                alerts.forEach { a ->
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                        Text("${if (a.condition == "ABOVE") "≥" else "≤"} ${number(a.price)}", Modifier.weight(1f))
                        QuietButton("削除") { scope.launch { AppGraph.api.removeAlert(a.id); alerts = alerts.filter { it.id != a.id } } }
                    }
                }
            }
        }
        item {
            AppCard {
                SectionHead("メモ")
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    OutlinedTextField(note, { note = it }, label = { Text("短いメモ") }, singleLine = true, modifier = Modifier.weight(1f))
                    QuietButton("保存") { account?.let { a -> scope.launch { runCatching { AppGraph.api.addJournal(a.id, id, "", note.trim()) }.onSuccess { notes = listOf(it) + notes; note = "" } } } }
                }
                notes.take(3).forEach { n -> Text("${n.body} · ${timeShort(n.createdAt)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
            }
        }
        item {
            AppCard {
                SectionHead("企業・予定")
                OutlinedButton({ infoOpen = !infoOpen }) { Text(if (infoOpen) "閉じる" else "表示") }
                if (infoOpen) {
                    company?.data?.entries?.take(if (isDetail) 12 else 4)?.forEach { (k, v) -> InfoRow(k, v?.toString() ?: "—") }
                    company?.warning?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error) }
                    events?.earnings?.take(2)?.forEach { Text("決算 ${it["date"] ?: "—"}", style = MaterialTheme.typography.bodySmall) }
                    Text(events?.note ?: "", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
        }
        item {
            val basis = priceBasisLabel(bars?.priceBasis)
            Text("更新 ${timeShort(bars?.fetchedAt)}" + if (basis.isBlank()) "" else " · $basis", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        }
    }

    if (chartSettingsOpen) {
        ChartSettingsSheet(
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

    if (orderOpen && account != null) {
        OrderSheet(account, detail, instrument ?: Instrument(id = id, localSymbol = id), live, orderSide, orderPositionId,
            onDismiss = { orderOpen = false },
            onDone = { orderOpen = false; reload(); vm.refreshAll() })
    }
}


@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
private fun ChartMenu(
    label: String,
    selected: String,
    value: String,
    options: List<Pair<String, String>>,
    modifier: Modifier = Modifier,
    onChange: (String) -> Unit,
) {
    var open by remember { mutableStateOf(false) }
    Box(modifier) {
        OutlinedButton(
            onClick = { open = true },
            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
            contentPadding = PaddingValues(horizontal = Spacing.sm),
        ) {
            Text("$label $value", style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false))
            Icon(Icons.Filled.ArrowDropDown, contentDescription = null)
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
