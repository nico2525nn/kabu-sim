package com.kabusim.app.ui

import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.ListItemDefaults
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.SegmentedListItem
import androidx.compose.ui.graphics.Color
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.items
import androidx.compose.runtime.snapshotFlow
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.ArrowDropDown
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.navigation.NavController
import com.kabusim.app.AppGraph
import com.kabusim.app.data.Order
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
fun OrdersScreen(vm: AppViewModel, state: AppUiState, nav: NavController) {
    val account = state.selected
    val accountId = account?.id.orEmpty()
    val store = AppGraph.store
    val savedScope = remember(accountId) { store.viewValue("orders", accountId, "scope") ?: "open" }
    val savedIndex = remember(accountId) { store.viewValue("orders", accountId, "index")?.toIntOrNull() ?: 0 }
    val savedOffset = remember(accountId) { store.viewValue("orders", accountId, "offset")?.toIntOrNull() ?: 0 }
    val listState = remember(accountId) { LazyListState(savedIndex, savedOffset) }
    var restoredScroll by remember(accountId) { mutableStateOf(false) }
    var orders by remember { mutableStateOf<List<Order>>(emptyList()) }
    var loadedList by remember { mutableStateOf<Triple<String, Boolean, String?>?>(null) }
    var failedList by remember { mutableStateOf<Triple<String, Boolean, String?>?>(null) }
    var openOnly by remember(accountId) { mutableStateOf(savedScope == "open") }
    var cursors by rememberSaveable(accountId, openOnly) { mutableStateOf(arrayListOf<String>()) }
    val cursor = cursors.lastOrNull()
    var nextCursor by remember { mutableStateOf<String?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var loading by remember { mutableStateOf(true) }
    var generation by remember { mutableIntStateOf(0) }
    var cancelTarget by remember { mutableStateOf<Order?>(null) }
    var cancelBusy by remember { mutableStateOf(false) }
    var accountPicker by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    fun load() {
        val accountId = account?.id ?: return
        val g = ++generation
        val request = Triple(accountId, openOnly, cursor)
        loading = true
        error = null
        failedList = null
        scope.launch {
            runCatching { AppGraph.api.orders(accountId, if (request.second) "PENDING,ACTIVE" else "", beforeId = request.third) }
                .onSuccess {
                    if (g == generation) { orders = it.orders; nextCursor = it.nextCursor?.takeIf { id -> id.isNotBlank() }; loadedList = request; error = null }
                }
                .onFailure {
                    if (g == generation) { failedList = request; error = "注文を取得できません" }
                }
            if (g == generation) loading = false
        }
    }
    LaunchedEffect(account?.id, openOnly, cursor, state.ordersRevision) {
        load()
    }
    val currentList = Triple(accountId, openOnly, cursor)
    val visibleOrders = if (loadedList == currentList) orders else emptyList()
    val visibleLoading = account != null && loadedList != currentList && failedList != currentList
    val listError = error?.takeIf { failedList == currentList || loadedList == currentList }
    LaunchedEffect(accountId, openOnly) {
        if (accountId.isNotBlank()) store.writeViewValue(if (openOnly) "open" else "all", "orders", accountId, "scope")
    }
    LaunchedEffect(listState, accountId) {
        snapshotFlow { listState.firstVisibleItemIndex to listState.firstVisibleItemScrollOffset }.collectLatest { (index, offset) ->
            if (!restoredScroll || accountId.isBlank()) return@collectLatest
            kotlinx.coroutines.delay(150)
            store.writeViewValue(index.toString(), "orders", accountId, "index")
            store.writeViewValue(offset.toString(), "orders", accountId, "offset")
        }
    }
    LaunchedEffect(visibleLoading, accountId) {
        if (restoredScroll || visibleLoading || accountId.isBlank()) return@LaunchedEffect
        if (savedIndex > 0 || savedOffset > 0) listState.scrollToItem(savedIndex, savedOffset)
        restoredScroll = true
    }
    LazyColumn(state = listState, modifier = Modifier.fillMaxSize(), contentPadding = PaddingValues(start = Spacing.lg, end = Spacing.lg, top = Spacing.sm, bottom = Spacing.xl), verticalArrangement = Arrangement.spacedBy(ListItemDefaults.SegmentedGap)) {
        item {
            Column(Modifier.fillMaxWidth().padding(bottom = Spacing.md), verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                Text("注文", style = MaterialTheme.typography.headlineSmallEmphasized, modifier = Modifier.padding(top = Spacing.sm))
                if (state.accounts.size > 1) {
                    Box {
                        OutlinedButton(onClick = { accountPicker = true }, enabled = !cancelBusy, shape = CircleShape) {
                            Text(
                                account?.name ?: "口座", modifier = Modifier.weight(1f, fill = false),
                                style = MaterialTheme.typography.titleMedium, maxLines = 1,
                                overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis,
                            )
                            Icon(Icons.Filled.ArrowDropDown, "口座を切り替える")
                        }
                        DropdownMenu(expanded = accountPicker, onDismissRequest = { accountPicker = false }) {
                            state.accounts.forEach { choice ->
                                DropdownMenuItem(text = { Text(choice.name) }, onClick = {
                                    accountPicker = false
                                    cancelTarget = null
                                    vm.select(choice.id)
                                })
                            }
                        }
                    }
                } else if (account != null) {
                    Text(account.name, style = MaterialTheme.typography.titleMedium)
                }
                if (account != null) {
                    SingleChoiceSegments(value = openOnly, options = listOf(true to "未約定", false to "すべて")) { openOnly = it }
                }
            }
        }
        if (visibleLoading) item { Loading() }
        listError?.let { item { ErrorBox(it); QuietButton("再試行", enabled = !loading) { load() } } }
        if (visibleOrders.isEmpty() && !visibleLoading && listError == null) item {
            EmptyText(if (account == null) "口座がありません" else if (openOnly) "未約定の注文はありません" else "注文履歴はありません")
        }
        itemsIndexed(visibleOrders, key = { _, it -> it.id }) { index, o ->
            val condition = when (o.type) {
                "LIMIT" -> "指値 ${priceMoney(o.limitPrice, o.currency)}"
                "STOP" -> "逆指値 ${priceMoney(o.stopPrice, o.currency)}"
                "OCO" -> "指値 ${priceMoney(o.limitPrice, o.currency)} / 逆指値 ${priceMoney(o.stopPrice, o.currency)}"
                else -> if (o.mode == "EASY" && numeric(o.amountJpy).signum() > 0) "金額 ${money(o.amountJpy)}" else "成行"
            }
            val open = o.status == "ACTIVE" || o.status == "PENDING"
            SegmentedListItem(
                onClick = { nav.navigate("order/${o.id}") },
                shapes = ListItemDefaults.segmentedShapes(index = index, count = visibleOrders.size),
                colors = ListItemDefaults.segmentedColors(containerColor = MaterialTheme.colorScheme.surfaceContainer),
                overlineContent = { Text("${timeShort(o.createdAt)} · ${tifLabel(o.tif)}${o.validUntil?.takeIf { it.isNotBlank() }?.let { " ${timeShort(it)}" } ?: ""}") },
                supportingContent = {
                    Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalAlignment = Alignment.CenterVertically) {
                        SidePill(orderIntentLabel(o.product, o.side, o.effect), o.side == "BUY")
                        Text("${quantity(if (o.status == "FILLED") o.filledQuantity else o.quantity)}株 · $condition", maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis)
                    }
                },
                trailingContent = {
                    Column(horizontalAlignment = Alignment.End) {
                        Pill(statusLabel(o.status),
                            if (open) MaterialTheme.colorScheme.primaryContainer else MaterialTheme.colorScheme.surfaceContainerHighest,
                            if (open) MaterialTheme.colorScheme.onPrimaryContainer else MaterialTheme.colorScheme.onSurfaceVariant)
                        if (open) QuietButton("取消", enabled = o.accountId == account?.id && !cancelBusy) {
                            if (o.accountId == account?.id) cancelTarget = o
                        }
                    }
                },
            ) { Text(o.name.ifBlank { o.symbol }, maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis) }
        }
        val next = nextCursor.takeIf { loadedList == currentList }
        if (cursor != null || next != null) item {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                if (cursor != null) QuietButton("前へ", enabled = !loading) {
                    cursors = ArrayList(cursors.dropLast(1))
                    scope.launch { listState.scrollToItem(0) }
                }
                if (next != null) QuietButton("次へ", enabled = !loading) {
                    cursors = ArrayList(cursors + next)
                    scope.launch { listState.scrollToItem(0) }
                }
            }
        }
    }
    cancelTarget?.let { target ->
        AlertDialog(
            onDismissRequest = { if (!cancelBusy) cancelTarget = null },
            title = { Text("注文を取消") },
            text = { Text("${target.symbol} ${sideLabel(target.side)} ${quantity(target.quantity)}株を取消します。") },
            confirmButton = {
                TextButton(enabled = !cancelBusy, onClick = {
                    val accountId = account?.id ?: return@TextButton
                    if (target.accountId != accountId) { cancelTarget = null; error = "口座が切り替わりました"; return@TextButton }
                    cancelBusy = true; error = null
                    scope.launch {
                        runCatching { AppGraph.api.cancel(target.id) }
                            .onSuccess { if (account?.id == accountId) { cancelTarget = null; load(); vm.refreshAll() } }
                            .onFailure { error = it.message ?: "取消できません" }
                        cancelBusy = false
                    }
                }) { Text(if (cancelBusy) "取消中…" else "取消") }
            },
            dismissButton = { TextButton(enabled = !cancelBusy, onClick = { cancelTarget = null }) { Text("戻る") } },
        )
    }
}
