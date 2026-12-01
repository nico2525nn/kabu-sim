package com.kabusim.app.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Star
import androidx.compose.material.icons.outlined.StarBorder
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.navigation.NavController
import com.kabusim.app.AppGraph
import com.kabusim.app.data.*
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

private val presets = listOf("gainers" to "値上がり", "losers" to "値下がり", "volume" to "出来高", "active" to "売買代金", "custom" to "条件")

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun MarketScreen(vm: AppViewModel, state: AppUiState, nav: NavController) {
    var market by remember { mutableStateOf("JP") }
    var query by remember { mutableStateOf("") }
    var preset by remember { mutableStateOf("gainers") }
    var ranking by remember { mutableStateOf<RankingResult?>(null) }
    var search by remember { mutableStateOf<SearchResponse?>(null) }
    var watch by remember { mutableStateOf<List<WatchRow>>(emptyList()) }
    var error by remember { mutableStateOf<String?>(null) }
    var loading by remember { mutableStateOf(false) }
    var minPrice by remember { mutableStateOf("") }
    var minVolume by remember { mutableStateOf("") }
    var tab by remember { mutableStateOf("rank") }
    val scope = rememberCoroutineScope()
    val watchIds = watch.map { it.instrument.id }.toSet()

    fun refreshWatch() { scope.launch { runCatching { AppGraph.api.watchlist() }.onSuccess { watch = it.items } } }
    LaunchedEffect(Unit) { refreshWatch() }
    LaunchedEffect(market, preset, minPrice, minVolume) {
        if (preset == "custom" && minPrice.isBlank() && minVolume.isBlank()) return@LaunchedEffect
        loading = true; error = null
        runCatching { AppGraph.api.rankings(market, preset, minPrice, minVolume, limit = 60) }
            .onSuccess { ranking = it }.onFailure { error = it.message ?: "取得できません" }
        loading = false
    }
    LaunchedEffect(query, market) {
        if (query.isBlank()) { search = null; return@LaunchedEffect }
        delay(350); loading = true; error = null
        runCatching { AppGraph.api.search(query.trim(), market) }.onSuccess { search = it }.onFailure { error = it.message ?: "検索できません" }
        loading = false
    }

    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(Spacing.lg), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
        item {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) { Text("マーケット", style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant); Text("銘柄", style = MaterialTheme.typography.headlineMedium) }
                Row { QuietButton("お気に入り ${watch.size}") { tab = if (tab == "watch") "rank" else "watch" }; QuietButton("設定") { nav.navigate("settings") } }
            }
        }
        item {
            SingleChoiceSegments(
                value = market,
                options = listOf("JP" to "日本", "US" to "米国"),
            ) { market = it }
        }
        item { OutlinedTextField(query, { query = it }, label = { Text("コード・企業名") }, singleLine = true, modifier = Modifier.fillMaxWidth()) }
        if (query.isBlank() && tab == "rank") {
            item {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                    presets.forEach { (p, label) ->
                        SelectChip(label, preset == p) { preset = p; query = "" }
                    }
                }
            }
            if (preset == "custom") item {
                AppCard {
                    Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                        OutlinedTextField(minPrice, { minPrice = it }, label = { Text("最低価格") }, singleLine = true, modifier = Modifier.weight(1f))
                        OutlinedTextField(minVolume, { minVolume = it }, label = { Text("最低出来高") }, singleLine = true, modifier = Modifier.weight(1f))
                    }
                }
            }
            if (loading) item { Loading() }
            error?.let { item { ErrorBox(it) } }
            ranking?.let { r ->
                item { Text("${if (r.market == "JP") "日本" else "米国"} · ${r.total}件", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
                if (r.warning != null) item { Text(r.warning!!, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
                items(r.items, key = { it.instrumentId }) { item ->
                    MarketRow(item.instrumentId, item.symbol, item.name, item.price, item.changePercent, item.currency, item.marketTime, watchIds.contains(item.instrumentId),
                        { nav.navigate("instrument/${item.instrumentId}") },
                        { scope.launch { if (watchIds.contains(item.instrumentId)) AppGraph.api.removeWatch(item.instrumentId) else AppGraph.api.addWatch(item.instrumentId); refreshWatch() } })
                }
            }
        } else if (query.isBlank()) {
            if (watch.isEmpty()) item { AppCard { EmptyText("お気に入りはありません") } }
            items(watch, key = { it.instrument.id }) { row ->
                MarketRow(row.instrument.id, row.instrument.localSymbol, row.instrument.name, row.quote?.price ?: "0", null, row.instrument.currency, row.quote?.marketTime ?: "", true,
                    { nav.navigate("instrument/${row.instrument.id}") },
                    { scope.launch { AppGraph.api.removeWatch(row.instrument.id); refreshWatch() } })
            }
        }
        if (query.isNotBlank()) {
            item { Text("検索", style = MaterialTheme.typography.titleMedium) }
            search?.results?.forEach { row ->
                item(key = "s-${row.instrument.id}") { MarketRow(row.instrument.id, row.instrument.localSymbol, row.instrument.name, row.quote?.price ?: "0", null, row.instrument.currency, row.quote?.marketTime ?: "", watchIds.contains(row.instrument.id),
                    { nav.navigate("instrument/${row.instrument.id}") },
                    { scope.launch { if (watchIds.contains(row.instrument.id)) AppGraph.api.removeWatch(row.instrument.id) else AppGraph.api.addWatch(row.instrument.id); refreshWatch() } }) }
            }
            if (!loading && search?.results.isNullOrEmpty()) item { AppCard { EmptyText("該当なし") } }
        }
    }
}

@Composable
private fun MarketRow(id: String, symbol: String, name: String, price: String, change: String?, currency: String, time: String, watched: Boolean, open: () -> Unit, toggle: () -> Unit) {
    AppCard(Modifier.clickable(onClick = open)) {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f)) {
                Text(symbol, style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis)
                Text(name, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis)
            }
            Column(horizontalAlignment = Alignment.End) {
                Text(if (price.isBlank() || price == "0") "—" else money(price, currency), style = MaterialTheme.typography.titleMedium)
                if (change != null) GainText(change, text = percent(change)) else Text(timeShort(time), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            IconButton(onClick = toggle) {
                Icon(
                    if (watched) Icons.Outlined.Star else Icons.Outlined.StarBorder,
                    contentDescription = if (watched) "お気に入り解除" else "お気に入り",
                    tint = if (watched) gainColor() else MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
    }
}
