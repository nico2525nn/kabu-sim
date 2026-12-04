package com.kabusim.app.ui

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.widthIn
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.FilterChip
import androidx.compose.material3.ListItemDefaults
import androidx.compose.material3.LoadingIndicator
import androidx.compose.material3.SegmentedListItem
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.ui.graphics.Color
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.ArrowDropDown
import androidx.compose.material.icons.outlined.Check
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material.icons.outlined.Star
import androidx.compose.material.icons.outlined.StarBorder
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.Modifier
import androidx.compose.foundation.layout.size
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import androidx.navigation.NavController
import com.kabusim.app.AppGraph
import com.kabusim.app.data.*
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.launch

private val presets = listOf("gainers" to "値上がり", "losers" to "値下がり", "volume" to "出来高", "active" to "売買代金", "custom" to "条件")

internal fun marketRestoreSettled(
    query: String,
    tab: String,
    preset: String,
    minPrice: String,
    minVolume: String,
    rankingArrived: Boolean,
    rankingFailed: Boolean,
    searchArrived: Boolean,
    searchFailed: Boolean,
    watchLoaded: Boolean,
): Boolean = when {
    query.isNotBlank() -> searchArrived || searchFailed
    tab == "watch" -> watchLoaded
    preset == "custom" && minPrice.isBlank() && minVolume.isBlank() -> true
    else -> rankingArrived || rankingFailed
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun MarketScreen(vm: AppViewModel, state: AppUiState, nav: NavController) {
    val focusManager = LocalFocusManager.current
    val store = AppGraph.store
    val owner = state.email
    val savedMarket = remember(owner) { store.viewValue("market", "market") ?: "JP" }
    val savedTab = remember(owner) { store.viewValue("market", "tab") ?: "rank" }
    val savedPreset = remember(owner) { store.viewValue("market", "preset") ?: "gainers" }
    val savedQuery = remember(owner) { store.viewValue("market", "query") ?: "" }
    val savedMinPrice = remember(owner) { store.viewValue("market", "minPrice") ?: "" }
    val savedMinVolume = remember(owner) { store.viewValue("market", "minVolume") ?: "" }
    val savedIndex = remember(owner) { store.viewValue("market", "index")?.toIntOrNull() ?: 0 }
    val savedOffset = remember(owner) { store.viewValue("market", "offset")?.toIntOrNull() ?: 0 }
    val listState = rememberLazyListState(savedIndex, savedOffset)
    var restoredScroll by remember { mutableStateOf(false) }
    var market by rememberSaveable { mutableStateOf(savedMarket) }
    var query by rememberSaveable { mutableStateOf(savedQuery) }
    var preset by rememberSaveable { mutableStateOf(savedPreset) }
    var ranking by remember { mutableStateOf<RankingResult?>(null) }
    var search by remember { mutableStateOf<SearchResponse?>(null) }
    var watch by remember { mutableStateOf<List<WatchRow>>(emptyList()) }
    var rankingLoading by remember { mutableStateOf(false) }
    var rankingError by remember { mutableStateOf<String?>(null) }
    var searchLoading by remember { mutableStateOf(false) }
    var rankingRetry by remember { mutableStateOf(0) }
    var searchRetry by remember { mutableStateOf(0) }
    var searchError by remember { mutableStateOf<String?>(null) }
    var watchBusyId by remember { mutableStateOf<String?>(null) }
    var watchError by remember { mutableStateOf<String?>(null) }
    var minPrice by rememberSaveable { mutableStateOf(savedMinPrice) }
    var minVolume by rememberSaveable { mutableStateOf(savedMinVolume) }
    var tab by rememberSaveable { mutableStateOf(savedTab) }
    var watchLoaded by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val watchIds = watch.map { it.instrument.id }.toSet()
    val marketWatch = watch.filter { it.instrument.market == market }

    fun refreshWatch() {
        scope.launch {
            try { watch = AppGraph.api.watchlist().items; watchError = null }
            catch (e: CancellationException) { throw e }
            catch (_: Exception) { watchError = "お気に入りを取得できません" }
            finally { watchLoaded = true }
        }
    }
    fun toggleWatch(instrumentId: String) {
        if (watchBusyId != null) return
        watchBusyId = instrumentId; watchError = null
        scope.launch {
            try {
                if (watchIds.contains(instrumentId)) AppGraph.api.removeWatch(instrumentId)
                else AppGraph.api.addWatch(instrumentId)
                watch = AppGraph.api.watchlist().items
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                watchError = "お気に入りを更新できません"
            } finally {
                watchBusyId = null
            }
        }
    }
    LaunchedEffect(Unit) { refreshWatch() }
    LaunchedEffect(market, preset, minPrice, minVolume, tab, query.isBlank(), rankingRetry) {
        ranking = null
        rankingError = null
        rankingLoading = query.isBlank() && tab == "rank" &&
            !(preset == "custom" && minPrice.isBlank() && minVolume.isBlank())
        if (!rankingLoading) return@LaunchedEffect
        try {
            if (preset == "custom") delay(350)
            ranking = AppGraph.api.rankings(market, preset, minPrice, minVolume, limit = 60)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            rankingError = "ランキングを取得できません"
        }
        rankingLoading = false
    }
    LaunchedEffect(query, market, searchRetry) {
        search = null
        searchError = null
        searchLoading = query.isNotBlank()
        if (!searchLoading) return@LaunchedEffect
        delay(350)
        try {
            search = AppGraph.api.search(query.trim(), market)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            searchError = "検索できません"
        }
        searchLoading = false
    }

    // Persist the user's choices immediately; scroll position only after the
    // first result has actually been applied (see restore effect below).
    LaunchedEffect(owner, market, tab, preset, query, minPrice, minVolume) {
        store.writeViewValue(market, "market", "market")
        store.writeViewValue(tab, "market", "tab")
        store.writeViewValue(preset, "market", "preset")
        store.writeViewValue(query, "market", "query")
        store.writeViewValue(minPrice, "market", "minPrice")
        store.writeViewValue(minVolume, "market", "minVolume")
    }
    LaunchedEffect(listState, owner) {
        snapshotFlow { listState.firstVisibleItemIndex to listState.firstVisibleItemScrollOffset }.collectLatest { (index, offset) ->
            if (!restoredScroll) return@collectLatest
            delay(150)
            store.writeViewValue(index.toString(), "market", "index")
            store.writeViewValue(offset.toString(), "market", "offset")
        }
    }
    LaunchedEffect(ranking, search, rankingLoading, searchLoading, rankingError, searchError, watchLoaded, tab, query, preset) {
        if (restoredScroll) return@LaunchedEffect
        val settled = marketRestoreSettled(
            query = query, tab = tab, preset = preset,
            minPrice = minPrice, minVolume = minVolume,
            rankingArrived = ranking != null, rankingFailed = rankingError != null,
            searchArrived = search != null, searchFailed = searchError != null,
            watchLoaded = watchLoaded,
        )
        if (!settled) return@LaunchedEffect
        val listDataPresent = when {
            query.isNotBlank() -> search?.results?.isNotEmpty() == true
            tab == "watch" -> marketWatch.isNotEmpty()
            else -> ranking?.items?.isNotEmpty() == true
        }
        if (listDataPresent && (savedIndex > 0 || savedOffset > 0)) listState.scrollToItem(savedIndex, savedOffset)
        restoredScroll = true
    }

    var previousQuery by remember { mutableStateOf(query) }
    var previousFilter by remember { mutableStateOf("$market|$tab|$preset|$minPrice|$minVolume") }
    LaunchedEffect(query) {
        if (previousQuery == query) return@LaunchedEffect
        previousQuery = query
        restoredScroll = true
        listState.scrollToItem(0)
    }
    LaunchedEffect(market, tab, preset, minPrice, minVolume) {
        val key = "$market|$tab|$preset|$minPrice|$minVolume"
        if (previousFilter == key) return@LaunchedEffect
        previousFilter = key
        restoredScroll = true
        listState.scrollToItem(0)
    }

    Column(Modifier.fillMaxSize()) {
        LazyColumn(state = listState, modifier = Modifier.weight(1f).fillMaxWidth(), contentPadding = PaddingValues(start = Spacing.lg, end = Spacing.lg, top = Spacing.sm, bottom = Spacing.xl), verticalArrangement = Arrangement.spacedBy(ListItemDefaults.SegmentedGap)) {
        item {
            Text("マーケット", style = MaterialTheme.typography.headlineSmallEmphasized, modifier = Modifier.padding(top = Spacing.sm, bottom = Spacing.md))
        }
        item {
            TextField(
                query, { query = it; search = null },
                placeholder = { Text("銘柄コード・企業名で検索") },
                leadingIcon = { Icon(Icons.Outlined.Search, null) },
                trailingIcon = if (query.isNotBlank()) ({
                    IconButton({ query = ""; search = null; focusManager.clearFocus() }) {
                        Icon(Icons.Outlined.Close, contentDescription = "検索をクリア")
                    }
                }) else null,
                singleLine = true,
                shape = CircleShape,
                colors = TextFieldDefaults.colors(
                    focusedIndicatorColor = Color.Transparent, unfocusedIndicatorColor = Color.Transparent, disabledIndicatorColor = Color.Transparent,
                    focusedContainerColor = MaterialTheme.colorScheme.surfaceContainerHigh, unfocusedContainerColor = MaterialTheme.colorScheme.surfaceContainerHigh,
                ),
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                keyboardActions = KeyboardActions(onSearch = { focusManager.clearFocus() }),
                modifier = Modifier.fillMaxWidth(),
            )
        }
        item {
            Row(Modifier.padding(top = Spacing.md), horizontalArrangement = Arrangement.spacedBy(Spacing.xl), verticalAlignment = Alignment.CenterVertically) {
                SingleChoiceSegments(market, listOf("JP" to "日本", "US" to "米国"), Modifier.weight(1f)) { market = it; search = null; ranking = null }
                if (query.isBlank()) SingleChoiceSegments(tab, listOf("rank" to "ランキング", "watch" to "お気に入り"), Modifier.weight(1.4f)) { tab = it }
            }
        }
        if (query.isBlank() && tab == "rank") {
            item {
                Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(top = Spacing.sm, bottom = Spacing.sm), horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    presets.forEach { (value, label) ->
                        FilterChip(selected = preset == value, onClick = { preset = value; ranking = null }, label = { Text(label) },
                            leadingIcon = if (preset == value) ({ Icon(Icons.Outlined.Check, null, Modifier.size(18.dp)) }) else null,
                            shape = CircleShape)
                    }
                }
            }
        } else item { Spacer(Modifier.height(Spacing.sm)) }
        if (query.isBlank() && tab == "rank") {
            if (preset == "custom") item {
                Row(Modifier.padding(bottom = Spacing.sm), horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    OutlinedTextField(minPrice, { minPrice = it }, label = { Text("最低価格") }, singleLine = true, modifier = Modifier.weight(1f))
                    OutlinedTextField(minVolume, { minVolume = it }, label = { Text("最低出来高") }, singleLine = true, modifier = Modifier.weight(1f))
                }
            }
            if (rankingLoading) item { Loading() }
            rankingError?.let { item { MarketRetry(it) { rankingRetry++ } } }
            watchError?.let { item { ErrorBox(it) } }
            ranking?.let { r ->
                if (r.stale) item {
                    Text("保存データ · ${timeShort(r.fetchedAt)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                if (r.items.isEmpty()) item { EmptyText("該当なし") }
                itemsIndexed(r.items, key = { _, it -> it.instrumentId }) { index, item ->
                    MarketRow(item.instrumentId, item.symbol, item.name, item.price, item.changePercent, item.currency, item.marketTime, watchIds.contains(item.instrumentId), watchBusyId == item.instrumentId,
                        { nav.navigate("instrument/${item.instrumentId}") },
                        { toggleWatch(item.instrumentId) }, index = index, count = r.items.size, rank = index + 1,
                        detail = listOfNotNull(item.segment?.takeIf { it.isNotBlank() }, item.sector?.takeIf { it.isNotBlank() }).joinToString(" · "))
                }
            }
        } else if (query.isBlank()) {
            watchError?.let { item { MarketRetry(it) { refreshWatch() } } }
            if (!watchLoaded && watchError == null) item { Loading() }
            if (watchLoaded && watchError == null && marketWatch.isEmpty()) item { EmptyText("お気に入りはありません") }
            itemsIndexed(marketWatch, key = { _, it -> it.instrument.id }) { index, row ->
                MarketRow(row.instrument.id, row.instrument.localSymbol, row.instrument.name, row.quote?.price ?: "0", changePercent(row.quote?.price, row.quote?.previousClose)?.toPlainString(), row.instrument.currency, row.quote?.marketTime ?: "", true, watchBusyId == row.instrument.id,
                    { nav.navigate("instrument/${row.instrument.id}") },
                    { toggleWatch(row.instrument.id) }, index = index, count = marketWatch.size, detail = row.instrument.segment.orEmpty())
            }
        }
        if (query.isNotBlank()) {
            item {
                Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                        Text("検索結果", style = MaterialTheme.typography.titleSmall)
                        Text(
                            when {
                                searchLoading -> "検索中"
                                searchError != null -> "エラー"
                                else -> "${search?.results?.size ?: 0}件"
                            },
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    search?.warning?.takeIf { it.isNotBlank() }?.let {
                        Text("キャッシュ / 注意: $it", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                }
            }
            searchError?.let { item { MarketRetry(it) { searchRetry++ } } }
            if (searchLoading) item { Loading() }
            val results = search?.results.orEmpty()
            results.forEachIndexed { index, row ->
                item(key = "s-${row.instrument.id}") { MarketRow(row.instrument.id, row.instrument.localSymbol, row.instrument.name, row.quote?.price ?: "0", changePercent(row.quote?.price, row.quote?.previousClose)?.toPlainString(), row.instrument.currency, row.quote?.marketTime ?: "", watchIds.contains(row.instrument.id), watchBusyId == row.instrument.id,
                    { nav.navigate("instrument/${row.instrument.id}") },
                    { toggleWatch(row.instrument.id) }, index = index, count = results.size,
                    detail = listOfNotNull(row.instrument.segment, row.instrument.sector).filter { it.isNotBlank() }.joinToString(" · ")) }
            }
            if (!searchLoading && searchError == null && search?.results.isNullOrEmpty()) item { EmptyText("該当なし") }
        }
        }
    }
}

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
private fun MarketRow(
    id: String, symbol: String, name: String, price: String, change: String?, currency: String, time: String, watched: Boolean, busy: Boolean,
    open: () -> Unit, toggle: () -> Unit, index: Int = 0, count: Int = 1, rank: Int? = null, detail: String = "",
) {
    SegmentedListItem(
        onClick = open,
        shapes = ListItemDefaults.segmentedShapes(index = index, count = count),
        colors = ListItemDefaults.segmentedColors(containerColor = MaterialTheme.colorScheme.surfaceContainer),
        leadingContent = if (rank != null) ({
            Text(rank.toString(), style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.widthIn(min = 20.dp))
        }) else null,
        supportingContent = { Text(if (detail.isBlank()) symbol else "$symbol · $detail", maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis) },
        trailingContent = {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(if (price.isBlank() || price == "0") "—" else priceMoney(price, currency), style = MaterialTheme.typography.titleSmallEmphasized, color = MaterialTheme.colorScheme.onSurface)
                    if (change != null) ChangePill(change) else Text(timeShort(time), style = MaterialTheme.typography.labelSmall)
                }
                IconButton(onClick = toggle, enabled = !busy) {
                    if (busy) LoadingIndicator(Modifier.size(24.dp))
                    else Icon(
                        if (watched) Icons.Outlined.Star else Icons.Outlined.StarBorder,
                        contentDescription = if (watched) "お気に入り解除 $symbol" else "お気に入り $symbol",
                        tint = if (watched) Color(0xFFE3A400) else MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        },
    ) { Text(name, maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis) }
}


@Composable
private fun MarketRetry(message: String, onRetry: () -> Unit) {
    Row(verticalAlignment = Alignment.CenterVertically) {
        Text(message, Modifier.weight(1f), style = MaterialTheme.typography.bodySmall)
        TextButton(onClick = onRetry) { Text("再試行") }
    }
}
