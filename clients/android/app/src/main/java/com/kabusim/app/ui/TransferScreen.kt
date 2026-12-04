package com.kabusim.app.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.material3.Checkbox
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.key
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
import com.google.gson.Gson
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

private data class FrozenTransferTarget(val fromName: String, val toName: String, val toMode: String)
private data class TransferDraft(
    val destination: String = "",
    val cash: String = "",
    val currency: String = "JPY",
    val spot: Map<String, String> = emptyMap(),
    val margin: Map<String, String> = emptyMap(),
)
private val transferGson = Gson()

@Composable
fun TransferScreen(vm: AppViewModel, id: String, nav: NavController) {
    val appState by vm.state.collectAsState()
    key(appState.email, id) { TransferDetails(vm, appState, id, nav) }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun TransferDetails(vm: AppViewModel, appState: AppUiState, id: String, nav: NavController) {
    val destinations = appState.accounts.filter { it.id != id }
    val view = remember { AppGraph.store.views() }
    val restored = remember {
        runCatching { transferGson.fromJson(view.read("transfer-draft", id), TransferDraft::class.java) }.getOrNull() ?: TransferDraft()
    }
    var detail by remember { mutableStateOf<AccountDetail?>(null) }
    var destination by remember { mutableStateOf(restored.destination.ifBlank { destinations.firstOrNull()?.id.orEmpty() }) }
    var cash by remember { mutableStateOf(restored.cash) }
    var currency by remember { mutableStateOf(restored.currency) }
    val spotChecked = remember { mutableStateMapOf<String, Boolean>().apply { putAll(restored.spot.mapValues { true }) } }
    val spotQty = remember { mutableStateMapOf<String, String>().apply { putAll(restored.spot) } }
    val marginChecked = remember { mutableStateMapOf<String, Boolean>().apply { putAll(restored.margin.mapValues { true }) } }
    val marginQty = remember { mutableStateMapOf<String, String>().apply { putAll(restored.margin) } }
    var preview by remember { mutableStateOf<TransferPreview?>(null) }
    var frozenInput by remember { mutableStateOf<TransferInput?>(null) }
    var frozenTarget by remember { mutableStateOf<FrozenTransferTarget?>(null) }
    var frozenOp by remember { mutableStateOf<OperationJournal.Record?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var previewing by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var previewSeq by remember { mutableStateOf(0) }
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    LaunchedEffect(id, appState.accounts.firstOrNull { it.id == id }?.version) {
        try {
            detail = AppGraph.api.account(id)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            error = e.message ?: "口座を取得できません"
        }
    }
    LaunchedEffect(destinations.map { it.id }) {
        if (destinations.none { it.id == destination }) destination = destinations.firstOrNull()?.id.orEmpty()
    }
    val draft = TransferDraft(destination, cash, currency,
        spotQty.filterKeys { spotChecked[it] == true }, marginQty.filterKeys { marginChecked[it] == true })
    LaunchedEffect(draft) { view.write(transferGson.toJson(draft), "transfer-draft", id) }

    fun input(): TransferInput = TransferInput(
        fromAccountId = id, toAccountId = destination,
        cash = if (cash.toBigDecimalOrNull()?.signum() == 1) listOf(TransferCash(currency, cash)) else emptyList(),
        spot = spotChecked.filter { it.value }.map { (i, _) -> TransferSpot(i, spotQty[i] ?: "0") },
        margin = marginChecked.filter { it.value }.map { (p, _) -> TransferMargin(p, marginQty[p] ?: "0") },
    )
    fun validationError(snapshot: TransferInput): String? {
        if (detail == null) return "口座を取得できません"
        if (snapshot.fromAccountId == snapshot.toAccountId || snapshot.toAccountId.isBlank()) return "移行先の口座を選択してください"
        if (snapshot.spot.any { item -> detail?.holdings?.none { it.instrumentId == item.instrumentId } == true } ||
            snapshot.margin.any { item -> detail?.marginPositions?.none { it.id == item.positionId && it.status == "OPEN" } == true }) {
            return "保有が更新されました。移行する資産を選び直してください"
        }
        if (cash.isNotBlank() && (cash.toBigDecimalOrNull()?.signum() ?: 0) <= 0) return "現金の金額は0より大きい値を入力してください"
        snapshot.spot.forEach { if ((it.quantity.toBigDecimalOrNull()?.signum() ?: 0) <= 0) return "現物の移行株数を確認してください" }
        snapshot.margin.forEach { if ((it.quantity.toBigDecimalOrNull()?.signum() ?: 0) <= 0) return "信用建玉の移行数量を確認してください" }
        if (snapshot.cash.isEmpty() && snapshot.spot.isEmpty() && snapshot.margin.isEmpty()) return "移行する資産を選択してください"
        return null
    }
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
    Column(Modifier.fillMaxSize()) {
        PageTopBar(title = "口座間移行", subtitle = detail?.name, onBack = { nav.popBackStack() })
        LazyColumn(Modifier.weight(1f).fillMaxWidth(), contentPadding = PaddingValues(Spacing.lg), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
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
                if (detail != null && (draft.spot.keys.any { key -> detail?.holdings?.none { it.instrumentId == key } == true } ||
                    draft.margin.keys.any { key -> detail?.marginPositions?.none { it.id == key && it.status == "OPEN" } == true })) {
                    QuietButton("資産を選び直す") { spotChecked.clear(); marginChecked.clear() }
                }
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
                detail?.cash?.firstOrNull { it.currency == currency }?.let { c -> Text("残高 ${money(c.amount, c.currency)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
            }
        }
        detail?.holdings?.let { holdings ->
            item { SectionHead("現物", "${holdings.size}銘柄") }
            item {
                if (holdings.isEmpty()) EmptyText("現物なし")
                else GroupedList(holdings,
                    onClick = { h -> val on = spotChecked[h.instrumentId] != true; spotChecked[h.instrumentId] = on; spotQty[h.instrumentId] = h.quantity; preview = null },
                    leading = { h -> Checkbox(spotChecked[h.instrumentId] == true, null) },
                    trailing = { h -> Text(money(h.marketValueJpy), style = MaterialTheme.typography.titleSmall) },
                    supporting = { h ->
                        Column {
                            Text("${h.symbol} · ${quantity(h.quantity)}株")
                            if (spotChecked[h.instrumentId] == true) OutlinedTextField(spotQty[h.instrumentId] ?: h.quantity, { spotQty[h.instrumentId] = it; preview = null },
                                label = { Text("移行する株数") }, singleLine = true, modifier = Modifier.fillMaxWidth().padding(top = Spacing.sm))
                        }
                    },
                ) { h -> Text(h.name.ifBlank { h.symbol }, maxLines = 1) }
            }
        }
        detail?.marginPositions?.let { ps ->
            item { SectionHead("信用建玉", "${ps.size}建玉") }
            item {
                if (ps.isEmpty()) EmptyText("建玉なし")
                else GroupedList(ps,
                    onClick = { p -> val on = marginChecked[p.id] != true; marginChecked[p.id] = on; marginQty[p.id] = p.quantity; preview = null },
                    leading = { p -> Checkbox(marginChecked[p.id] == true, null) },
                    trailing = { p -> SidePill(if (p.side == "SHORT") "売建" else "買建", p.side != "SHORT") },
                    supporting = { p ->
                        Column {
                            Text("${p.symbol} · ${quantity(p.quantity)}株")
                            if (marginChecked[p.id] == true) OutlinedTextField(marginQty[p.id] ?: p.quantity, { marginQty[p.id] = it; preview = null },
                                label = { Text("移行する数量") }, singleLine = true, modifier = Modifier.fillMaxWidth().padding(top = Spacing.sm))
                        }
                    },
                ) { p -> Text(p.name.ifBlank { p.symbol }, maxLines = 1) }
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
                        val currency = item["currency"]?.toString() ?: "JPY"
                        val side = when (item["side"]?.toString()) { "SHORT" -> " 売建"; "LONG" -> " 買建"; else -> "" }
                        val amount = if (label == "現金") money(item["amount"]?.toString(), currency) else
                            "${quantity(item["quantity"]?.toString())}株" +
                                (item["entryPrice"]?.toString()?.let { " · 建値 ${money(it, currency)}" } ?: "")
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md)) {
                            Column(Modifier.weight(1f)) {
                                Text("$label ${item["symbol"] ?: item["instrumentId"] ?: ""}$side".trim(), style = MaterialTheme.typography.bodyMedium)
                                Text(amount, style = MaterialTheme.typography.bodySmall)
                            }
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
                    validationError(snapshot)?.let { error = it; return@AppButton }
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
                                frozenOp = null
                            }
                        }.onFailure { if (seq == previewSeq) error = it.message }
                        if (seq == previewSeq) previewing = false
                    }
                }, Modifier.weight(1f), enabled = !busy && !previewing && destination.isNotBlank())
                if (activePreview?.canSubmit == true) AppButton(if (busy) "移行中…" else "移行", {
                    val frozen = frozenInput ?: return@AppButton
                    validationError(frozen)?.let { error = it; return@AppButton }
                    val destinationId = frozen.toAccountId
                    val draftAtSubmit = view.read("transfer-draft", id)
                    busy = true
                    scope.launch {
                        val op = frozenOp ?: OperationJournal.beginTransfer(context, frozen.fromAccountId, frozen)
                        frozenOp = op
                        try {
                            AppGraph.api.transfer(frozen, op.key)
                            OperationJournal.complete(context, op)
                            if (view.read("transfer-draft", id) == draftAtSubmit) view.write(null, "transfer-draft", id)
                            vm.select(destinationId); vm.refreshAll()
                            nav.navigate("account/$destinationId") { popUpTo("transfer/$id") { inclusive = true } }
                        } catch (e: CancellationException) {
                            throw e
                        } catch (e: Exception) {
                            if (commandRejected(e)) { OperationJournal.markFailed(context, op, e.message.orEmpty()); frozenOp = null }
                            else OperationJournal.markUnknown(context, op)
                            error = e.message
                        } finally {
                            busy = false
                        }
                    }
                }, Modifier.weight(1f), enabled = !busy)
            }
        }
    }
    }
}
