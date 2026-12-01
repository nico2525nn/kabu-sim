package com.kabusim.app.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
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
import androidx.navigation.NavController
import com.kabusim.app.AppGraph
import com.kabusim.app.data.Order
import kotlinx.coroutines.launch

@Composable
fun OrdersScreen(vm: AppViewModel, state: AppUiState, nav: NavController) {
    val account = state.selected
    var orders by remember { mutableStateOf<List<Order>>(emptyList()) }
    var ordersAccountId by remember { mutableStateOf<String?>(null) }
    var openOnly by remember { mutableStateOf(true) }
    var error by remember { mutableStateOf<String?>(null) }
    var loading by remember { mutableStateOf(true) }
    var generation by remember { mutableIntStateOf(0) }
    val scope = rememberCoroutineScope()
    fun load() {
        val accountId = account?.id ?: return
        val g = ++generation
        orders = emptyList()
        ordersAccountId = null
        loading = true
        scope.launch {
            runCatching { AppGraph.api.orders(accountId, if (openOnly) "PENDING,ACTIVE" else "") }
                .onSuccess {
                    if (g == generation) { orders = it.orders; ordersAccountId = accountId; error = null }
                }
                .onFailure {
                    if (g == generation) { orders = emptyList(); ordersAccountId = accountId; error = it.message }
                }
            if (g == generation) loading = false
        }
    }
    LaunchedEffect(account?.id, account?.version, openOnly) {
        orders = emptyList(); ordersAccountId = null; error = null; loading = true
        load()
    }
    val visibleOrders = if (ordersAccountId == account?.id) orders else emptyList()
    val visibleLoading = loading || (account != null && ordersAccountId != account.id)
    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(Spacing.lg), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
        item {
            Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                Column(Modifier.fillMaxWidth()) {
                    Text("注文", style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    Text(account?.name ?: "口座", style = MaterialTheme.typography.titleLarge, maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis)
                }
                SingleChoiceSegments(value = openOnly, options = listOf(true to "未約定", false to "すべて")) { openOnly = it }
            }
        }
        if (visibleLoading) item { Loading() }
        error?.let { item { ErrorBox(it) } }
        if (visibleOrders.isEmpty() && !visibleLoading && error == null) item { AppCard { EmptyText(if (openOnly) "未約定の注文はありません" else "注文履歴はありません") } }
        items(visibleOrders, key = { it.id }) { o ->
            AppCard(Modifier.clickable { nav.navigate("order/${o.id}") }) {
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                    Row(Modifier.weight(1f), horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalAlignment = Alignment.CenterVertically) {
                        Pill(sideLabel(o.side))
                        Text(o.symbol, style = MaterialTheme.typography.titleMedium, maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis)
                    }
                    Pill(statusLabel(o.status))
                }
                Text("${productLabel(o.product)} · ${typeLabel(o.type)} · ${effectLabel(o.effect)} · ${quantity(o.quantity)}株", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                val condition = when (o.type) {
                    "MARKET" -> "成行"
                    "LIMIT" -> "指値 ${number(o.limitPrice)}"
                    "STOP" -> "逆指値 ${number(o.stopPrice)}"
                    "OCO" -> "指値 ${number(o.limitPrice)} / 逆指値 ${number(o.stopPrice)}"
                    else -> ""
                }
                if (condition.isNotBlank()) Text("条件 $condition", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                Text("期間 ${tifLabel(o.tif)}" + (o.validUntil?.takeIf { it.isNotBlank() }?.let { " · ${timeShort(it)}" } ?: ""), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                    Text(timeShort(o.createdAt), Modifier.weight(1f), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    if (o.status == "ACTIVE" || o.status == "PENDING") QuietButton("取消", enabled = o.accountId == account?.id) {
                        val accountId = account?.id ?: return@QuietButton
                        if (o.accountId != accountId) return@QuietButton
                        scope.launch {
                            runCatching { AppGraph.api.cancel(o.id) }
                                .onSuccess { if (account?.id == accountId) { load(); vm.refreshAll() } }
                        }
                    }
                }
            }
        }
    }
}
