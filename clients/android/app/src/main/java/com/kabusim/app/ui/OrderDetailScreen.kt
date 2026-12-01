package com.kabusim.app.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.MaterialTheme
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
import androidx.compose.ui.text.style.TextAlign
import androidx.navigation.NavController
import com.kabusim.app.AppGraph
import com.kabusim.app.data.Order
import com.kabusim.app.data.Fill
import kotlinx.coroutines.launch

@Composable
fun OrderDetailScreen(vm: AppViewModel, id: String, nav: NavController) {
    var order by remember { mutableStateOf<Order?>(null) }
    var fills by remember { mutableStateOf<List<Fill>>(emptyList()) }
    var error by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    fun load() { scope.launch { runCatching { AppGraph.api.order(id) }.onSuccess { order = it.order; fills = it.fills }.onFailure { error = it.message } } }
    LaunchedEffect(id) { load() }
    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(Spacing.lg), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
        item { QuietButton("注文一覧") { nav.popBackStack() }; Text(order?.symbol ?: "注文", style = MaterialTheme.typography.headlineMedium) }
        error?.let { item { ErrorBox(it) } }
        order?.let { o ->
            item {
                AppCard {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                        Text("${sideLabel(o.side)} / ${productLabel(o.product)} / ${effectLabel(o.effect)} / ${typeLabel(o.type)}", Modifier.weight(1f))
                        Pill(statusLabel(o.status))
                    }
                    listOf(
                        "数量" to "${quantity(o.quantity)}（約定 ${quantity(o.filledQuantity)}）",
                        "指値" to number(o.limitPrice), "逆指値" to number(o.stopPrice), "期間" to tifLabel(o.tif), "決済" to o.settlementCurrency,
                        "拘束" to money(o.reservedCashAmount, o.reservedCashCurrency), "作成" to timeLong(o.createdAt),
                        "期限" to timeLong(o.expiresAt), "注文ID" to o.id,
                    ).forEach { (k, v) -> InfoRow(k, v) }
                    o.determination?.let { Text(it, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
                    o.rejectReason?.let { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall) }
                    o.memo.takeIf { it.isNotBlank() }?.let { Text("「$it」", style = MaterialTheme.typography.bodySmall) }
                    Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                        if (o.status == "ACTIVE" || o.status == "PENDING") AppButton(if (busy) "取消中…" else "取消", {
                            busy = true
                            scope.launch { runCatching { AppGraph.api.cancel(id) }.onSuccess { load(); vm.refreshAll() }.onFailure { error = it.message }; busy = false }
                        }, danger = true)
                        QuietButton("銘柄") { nav.navigate("instrument/${o.instrumentId}") }
                    }
                }
            }
            item { SectionHead("約定", "${fills.size}") }
            if (fills.isEmpty()) item { AppCard { EmptyText("約定なし") } }
            items(fills, key = { it.id }) { f ->
                AppCard {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md)) {
                        Text("${quantity(f.quantity)} @ ${number(f.price)}", Modifier.weight(1f))
                        Text(money(f.settledAmountJpy), textAlign = TextAlign.End)
                    }
                    Text("手数料 ${money(f.feeJpy)} · ${timeLong(f.filledAt)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
        }
    }
}
