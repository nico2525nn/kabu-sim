package com.kabusim.app.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.material3.Checkbox
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.navigation.NavController
import com.kabusim.app.AppGraph
import com.kabusim.app.data.*
import kotlinx.coroutines.launch

private data class FrozenTransferTarget(val fromName: String, val toName: String, val toMode: String)

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun TransferScreen(vm: AppViewModel, id: String, nav: NavController) {
    val appState by vm.state.collectAsState()
    val destinations = appState.accounts.filter { it.id != id }
    var detail by remember { mutableStateOf<AccountDetail?>(null) }
    var destination by remember { mutableStateOf(destinations.firstOrNull()?.id ?: "") }
    var cash by remember { mutableStateOf("") }
    var currency by remember { mutableStateOf("JPY") }
    val spotChecked = remember { mutableStateMapOf<String, Boolean>() }
    val spotQty = remember { mutableStateMapOf<String, String>() }
    val marginChecked = remember { mutableStateMapOf<String, Boolean>() }
    val marginQty = remember { mutableStateMapOf<String, String>() }
    var preview by remember { mutableStateOf<TransferPreview?>(null) }
    var frozenInput by remember { mutableStateOf<TransferInput?>(null) }
    var frozenTarget by remember { mutableStateOf<FrozenTransferTarget?>(null) }
    var frozenOp by remember { mutableStateOf<OperationJournal.Record?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var previewing by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var idem by remember { mutableStateOf("") }
    var previewSeq by remember { mutableStateOf(0) }
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    LaunchedEffect(id) { runCatching { AppGraph.api.account(id) }.onSuccess { detail = it } }

    LaunchedEffect(id, detail?.version) {
        if (frozenOp != null && frozenOp?.expectedVersion != detail?.version) {
            preview = null; frozenInput = null; frozenOp = null; idem = ""
        }
    }

    fun input(): TransferInput = TransferInput(
        fromAccountId = id, toAccountId = destination,
        cash = if (cash.toBigDecimalOrNull()?.signum() == 1) listOf(TransferCash(currency, cash)) else emptyList(),
        spot = spotChecked.filter { it.value }.map { (i, _) -> TransferSpot(i, spotQty[i] ?: "0") },
        margin = marginChecked.filter { it.value }.map { (p, _) -> TransferMargin(p, marginQty[p] ?: "0") },
    )
    val currentInput = input()
    val activePreview = if (preview != null && frozenInput == currentInput && frozenInput?.fromAccountId == id && frozenInput?.toAccountId == currentInput.toAccountId) preview else null

    // A preview is a command snapshot, not a live form view. Any edit, route
    // change or account-version refresh invalidates it immediately.
    LaunchedEffect(currentInput, id, detail?.version) {
        previewSeq++
        preview = null
        frozenInput = null
        frozenTarget = null
        previewing = false
    }
    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(Spacing.lg), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
        item { QuietButton("口座") { nav.popBackStack() }; Text("口座間移行", style = MaterialTheme.typography.headlineMedium) }
        error?.let { item { ErrorBox(it) } }
        if (destinations.isEmpty()) item { AppCard { EmptyText("移行先の口座がありません") } }
        item {
            AppCard {
                SectionHead("移行先")
                FlowRow(horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                    destinations.forEach { a ->
                        SelectChip(a.name, destination == a.id) { destination = a.id; preview = null }
                    }
                }
                Text("未約定の注文・予約がある資産は、関連注文ごと全数量を移行します。部分移行は関連注文がない場合のみです。", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
        item {
            AppCard {
                SectionHead("現金")
                SingleChoiceSegments(
                    value = currency,
                    options = listOf("JPY" to "円", "USD" to "USD"),
                ) { currency = it }
                OutlinedTextField(cash, { cash = it; preview = null }, label = { Text("金額") }, singleLine = true, modifier = Modifier.fillMaxWidth())
                detail?.cash?.forEach { c -> Text("${c.currency} ${money(c.amount, c.currency)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
            }
        }
        detail?.holdings?.let { holdings ->
            item { SectionHead("現物", "${holdings.size}") }
            if (holdings.isEmpty()) item { AppCard { EmptyText("現物なし") } }
            holdings.forEach { h ->
                item(key = "spot-${h.id}") {
                    AppCard {
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                            Row(Modifier.weight(1f), horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalAlignment = Alignment.CenterVertically) {
                                Checkbox(spotChecked[h.instrumentId] == true, { spotChecked[h.instrumentId] = it; spotQty[h.instrumentId] = h.quantity; preview = null })
                                Text("${h.symbol}  ${quantity(h.quantity)}株")
                            }
                            Text(money(h.marketValueJpy))
                        }
                        if (spotChecked[h.instrumentId] == true) OutlinedTextField(spotQty[h.instrumentId] ?: h.quantity, { spotQty[h.instrumentId] = it; preview = null }, label = { Text("株数") }, singleLine = true)
                    }
                }
            }
        }
        detail?.marginPositions?.let { ps ->
            item { SectionHead("信用建玉", "${ps.size}") }
            if (ps.isEmpty()) item { AppCard { EmptyText("建玉なし") } }
            ps.forEach { p ->
                item(key = "margin-${p.id}") {
                    AppCard {
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                            Row(Modifier.weight(1f), horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalAlignment = Alignment.CenterVertically) {
                                Checkbox(marginChecked[p.id] == true, { marginChecked[p.id] = it; marginQty[p.id] = p.quantity; preview = null })
                                Text("${p.symbol}  ${quantity(p.quantity)}")
                            }
                            Pill(if (p.side == "SHORT") "売建" else "買建")
                        }
                        if (marginChecked[p.id] == true) OutlinedTextField(marginQty[p.id] ?: p.quantity, { marginQty[p.id] = it; preview = null }, label = { Text("数量") }, singleLine = true)
                    }
                }
            }
        }
        activePreview?.let { p ->
            item {
                AppCard {
                    SectionHead("確認", money(p.valueJpy))
                    InfoRow("移行元", frozenTarget?.fromName ?: id)
                    InfoRow("移行先", (frozenTarget?.toName ?: currentInput.toAccountId) + (frozenTarget?.toMode?.let { " · $it" } ?: ""))
                    p.items.forEach { item ->
                        val label = when (item["kind"]?.toString()) {
                            "CASH" -> "現金"; "SPOT" -> "現物"; "MARGIN" -> "信用"; else -> item["kind"]?.toString().orEmpty()
                        }
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md)) {
                            Text("$label ${item["symbol"] ?: item["instrumentId"] ?: item["currency"] ?: ""}".trim(), Modifier.weight(1f), style = MaterialTheme.typography.bodySmall)
                            Text(item["quantity"]?.toString().orEmpty(), style = MaterialTheme.typography.bodySmall)
                            Text(money(item["valueJpy"]?.toString() ?: "0"), textAlign = androidx.compose.ui.text.style.TextAlign.End)
                        }
                    }
                    p.warnings.forEach { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall) }
                }
            }
        }
        item {
            Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                AppButton(if (previewing) "確認中…" else "確認", {
                    val snapshot = input()
                    val seq = ++previewSeq
                    previewing = true; error = null
                    preview = null; frozenInput = null; frozenTarget = null
                    scope.launch {
                        runCatching { AppGraph.api.transferPreview(snapshot) }.onSuccess { p ->
                            if (seq == previewSeq && snapshot == input()) {
                                preview = p; frozenInput = snapshot
                                frozenTarget = FrozenTransferTarget(
                                    fromName = detail?.name ?: id,
                                    toName = appState.accounts.firstOrNull { it.id == snapshot.toAccountId }?.name ?: snapshot.toAccountId,
                                    toMode = modeLabel(appState.accounts.firstOrNull { it.id == snapshot.toAccountId }?.mode ?: ""),
                                )
                                frozenOp = null; idem = ""
                            }
                        }.onFailure { if (seq == previewSeq) error = it.message }
                        if (seq == previewSeq) previewing = false
                    }
                }, Modifier.weight(1f), enabled = !busy && !previewing && destination.isNotBlank())
                if (activePreview?.canSubmit == true) AppButton(if (busy) "移行中…" else "移行", {
                    val frozen = frozenInput ?: return@AppButton
                    val destinationId = frozen.toAccountId
                    busy = true
                    scope.launch {
                        val op = frozenOp ?: OperationJournal.beginTransfer(context, frozen.fromAccountId, frozen)
                        frozenOp = op; idem = op.key
                        runCatching { AppGraph.api.transfer(frozen, op.key) }
                            .onSuccess {
                                OperationJournal.complete(context, op); vm.refreshAll()
                                nav.navigate("account/$destinationId") { popUpTo("transfer/$id") { inclusive = true } }
                            }
                            .onFailure { e -> OperationJournal.markUnknown(context, op); error = e.message }
                        busy = false
                    }
                }, Modifier.weight(1f), enabled = !busy)
            }
        }
    }
}
