package com.kabusim.app.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.navigation.NavController
import com.kabusim.app.AppGraph
import com.kabusim.app.data.JournalNote
import com.kabusim.app.data.OrderDetailResponse
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

private fun open(order: com.kabusim.app.data.Order) = order.status == "ACTIVE" || order.status == "PENDING"

@Composable
fun OrderDetailScreen(vm: AppViewModel, id: String, nav: NavController, ordersRevision: Long = 0) {
    key(id) { OrderDetails(vm, id, nav, ordersRevision) }
}

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
private fun OrderDetails(vm: AppViewModel, id: String, nav: NavController, ordersRevision: Long) {
    val view = remember { AppGraph.store.views() }
    val scope = rememberCoroutineScope()
    var data by remember { mutableStateOf<OrderDetailResponse?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var cancelOpen by remember { mutableStateOf(false) }
    var cancelling by remember { mutableStateOf(false) }
    var reload by remember { mutableStateOf(0) }
    var note by remember { mutableStateOf(view.read("order-note", id).orEmpty()) }
    var notes by remember { mutableStateOf(emptyList<JournalNote>()) }
    var saving by remember { mutableStateOf(false) }
    val order = data?.order

    LaunchedEffect(id, ordersRevision, reload) {
        try {
            data = AppGraph.api.order(id)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            error = e.message ?: "注文を取得できません"
        }
    }
    LaunchedEffect(order?.accountId) {
        val accountId = order?.accountId ?: return@LaunchedEffect
        try {
            notes = (notes + AppGraph.api.journal(accountId, orderId = id).notes).distinctBy { it.id }
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            error = "メモを取得できません"
        }
    }

    Column(Modifier.fillMaxSize()) {
        PageTopBar(title = order?.symbol ?: "注文", subtitle = order?.name, onBack = { nav.popBackStack() })
        LazyColumn(
            Modifier.weight(1f).fillMaxWidth(), contentPadding = PaddingValues(Spacing.lg),
            verticalArrangement = Arrangement.spacedBy(Spacing.md),
        ) {
            error?.let { item { ErrorBox(it) } }
            if (order == null) {
                item {
                    if (error == null) EmptyText("読み込み中")
                    else QuietButton("再読み込み") { error = null; reload++ }
                }
                return@LazyColumn
            }
            item {
                val open = order.status == "ACTIVE" || order.status == "PENDING"
                val price = when {
                    order.type == "STOP" -> "逆指値 ${priceMoney(order.stopPrice, order.currency)}"
                    order.limitPrice.toBigDecimalOrNull()?.signum() == 1 -> "${typeLabel(order.type)} ${priceMoney(order.limitPrice, order.currency)}"
                    order.mode == "EASY" && order.product != "MARGIN" -> "かんたん注文"
                    else -> typeLabel(order.type)
                }
                AppCard(padding = Spacing.xl) {
                    Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalAlignment = Alignment.CenterVertically) {
                        SidePill(orderIntentLabel(order.product, order.side, order.effect), order.side == "BUY")
                        Pill(statusLabel(order.status),
                            if (open) MaterialTheme.colorScheme.primaryContainer else MaterialTheme.colorScheme.surfaceContainerHighest,
                            if (open) MaterialTheme.colorScheme.onPrimaryContainer else MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    Text("${quantity(order.quantity)}株", style = MaterialTheme.typography.displaySmallEmphasized)
                    Text(price, style = MaterialTheme.typography.titleMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    if (order.type == "OCO" && order.stopPrice.toBigDecimalOrNull()?.signum() == 1) {
                        Text("逆指値 ${priceMoney(order.stopPrice, order.currency)}", style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    Row(Modifier.fillMaxWidth().padding(top = Spacing.sm), horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                        FilledTonalButton(onClick = { vm.select(order.accountId); nav.navigate("instrument/${order.instrumentId}") }, modifier = Modifier.weight(1f), shapes = ButtonDefaults.shapes()) { Text("銘柄を見る") }
                        if (open) OutlinedButton(onClick = { cancelOpen = true }, modifier = Modifier.weight(1f), enabled = !cancelling, shapes = ButtonDefaults.shapes(),
                            colors = ButtonDefaults.outlinedButtonColors(contentColor = MaterialTheme.colorScheme.error)) { Text("取り消す") }
                    }
                }
            }
            item {
                val rows = buildList {
                    vm.state.value.accounts.firstOrNull { it.id == order.accountId }?.let { add("口座" to it.name) }
                    if (order.status != "FILLED" && order.filledQuantity.toBigDecimalOrNull()?.signum() == 1) add("約定済み" to "${quantity(order.filledQuantity)}株")
                    if (order.mode != "EASY" || order.product == "MARGIN") add("期間" to tifLabel(order.tif))
                    if (open(order) && !order.expiresAt.isNullOrBlank()) add("期限" to timeLong(order.expiresAt))
                    add("決済通貨" to if (order.settlementCurrency == "USD") "米ドル" else "円")
                    add("発注" to timeLong(order.createdAt))
                }
                GroupedList(rows, trailing = { (_, v) -> Text(v, style = MaterialTheme.typography.bodyLarge) }) { (k, _) ->
                    Text(k, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                order.rejectReason?.let { Column(Modifier.padding(top = Spacing.sm)) { ErrorBox(it) } }
            }
            val fills = data?.fills.orEmpty()
            if (fills.isNotEmpty()) {
                item { SectionHead("約定", "${fills.size}件") }
                item {
                    GroupedList(fills,
                        supporting = { fill -> Text(timeLong(fill.filledAt)) },
                        trailing = { fill ->
                            val (label, value) = fillAmount(fill, order.product, order.side, order.effect)
                            Column(horizontalAlignment = Alignment.End) {
                                Text(value, style = MaterialTheme.typography.titleSmall)
                                Text(label, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                            }
                        },
                    ) { fill -> Text("${quantity(fill.quantity)}株 @ ${priceMoney(fill.price, fill.currency)}") }
                }
            }
            item {
                AppCard {
                    SectionHead("メモ")
                    order.memo.takeIf { it.isNotBlank() }?.let { Text(it) }
                    OutlinedTextField(note, {
                        note = it.take(140)
                        view.write(note, "order-note", id)
                    }, label = { Text("メモを追加") }, modifier = Modifier.fillMaxWidth(), maxLines = 3)
                    QuietButton(if (saving) "保存中…" else "保存", enabled = !saving && note.isNotBlank()) {
                        val submitted = note
                        saving = true
                        error = null
                        scope.launch {
                            try {
                                val saved = AppGraph.api.addJournal(order.accountId, order.instrumentId, id, submitted.trim())
                                notes = listOf(saved) + notes.filter { it.id != saved.id }
                                if (view.read("order-note", id) == submitted) view.write(null, "order-note", id)
                                if (note == submitted) note = ""
                            } catch (e: CancellationException) {
                                throw e
                            } catch (_: Exception) {
                                error = "メモを保存できません"
                            } finally {
                                saving = false
                            }
                        }
                    }
                    notes.forEach { saved ->
                        Text(saved.body)
                        Text(timeLong(saved.createdAt), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                }
            }
        }
    }

    if (cancelOpen && order != null) {
        AlertDialog(
            onDismissRequest = { if (!cancelling) cancelOpen = false },
            title = { Text("注文を取り消す") },
            text = { Text("${order.symbol} · ${sideLabel(order.side)} · ${quantity(order.quantity)}株") },
            dismissButton = { TextButton(enabled = !cancelling, onClick = { cancelOpen = false }) { Text("戻る") } },
            confirmButton = {
                TextButton(enabled = !cancelling, onClick = {
                    cancelling = true
                    error = null
                    scope.launch {
                        try {
                            AppGraph.api.cancel(id)
                            reload++
                            vm.refreshAll()
                        } catch (e: CancellationException) {
                            throw e
                        } catch (e: Exception) {
                            error = e.message ?: "取消できません"
                        } finally {
                            cancelling = false
                            cancelOpen = false
                        }
                    }
                }) { Text(if (cancelling) "取消中…" else "取り消す") }
            },
        )
    }
}
