package com.kabusim.app.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Checkbox
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import com.kabusim.app.AppGraph
import com.kabusim.app.data.*
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.time.LocalDateTime
import java.time.ZoneId

private data class FrozenOrderTarget(val accountName: String, val mode: String, val symbol: String, val name: String)

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun OrderSheet(
    account: AccountSummary,
    detail: AccountDetail?,
    instrument: Instrument,
    quote: Quote?,
    initialSide: String,
    initialPositionId: String?,
    onDismiss: () -> Unit,
    onDone: () -> Unit,
) {
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    var side by remember { mutableStateOf(initialSide) }
    var product by remember { mutableStateOf(if (initialPositionId != null) "MARGIN" else "CASH") }
    var effect by remember { mutableStateOf(if (initialSide == "SELL" || initialPositionId != null) "CLOSE" else "OPEN") }
    var type by remember { mutableStateOf("MARKET") }
    var tif by remember { mutableStateOf("DAY") }
    var validUntilLocal by remember { mutableStateOf("") }
    var quantity by remember { mutableStateOf(if (initialPositionId != null) (detail?.marginPositions?.firstOrNull { it.id == initialPositionId }?.sellableQuantity ?: "") else "") }
    var amount by remember { mutableStateOf("10000") }
    var sellAll by remember { mutableStateOf(initialSide == "SELL") }
    var limit by remember { mutableStateOf("") }
    var stop by remember { mutableStateOf("") }
    var takeProfit by remember { mutableStateOf("") }
    var stopLoss by remember { mutableStateOf("") }
    var bracket by remember { mutableStateOf(false) }
    var settlement by remember { mutableStateOf("JPY") }
    var memo by remember { mutableStateOf("") }
    var positionId by remember { mutableStateOf(initialPositionId ?: "") }
    var estimate by remember { mutableStateOf<OrderEstimate?>(null) }
    var estimatedInput by remember { mutableStateOf<OrderInput?>(null) }
    var frozenInput by remember { mutableStateOf<OrderInput?>(null) }
    var frozenEstimate by remember { mutableStateOf<OrderEstimate?>(null) }
    var frozenTarget by remember { mutableStateOf<FrozenOrderTarget?>(null) }
    var frozenOp by remember { mutableStateOf<OperationJournal.Record?>(null) }
    var estimateSeq by remember { mutableIntStateOf(0) }
    var error by remember { mutableStateOf<String?>(null) }
    var step by remember { mutableStateOf("form") }
    var idem by remember { mutableStateOf("") }
    var result by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }
    val sheet = rememberModalBottomSheetState(skipPartiallyExpanded = true,
        confirmValueChange = { !busy || it != androidx.compose.material3.SheetValue.Hidden })
    val positions = detail?.marginPositions?.filter { it.instrumentId == instrument.id && it.status == "OPEN" } ?: emptyList()
    val holding = detail?.holdings?.firstOrNull { it.instrumentId == instrument.id }
    val easy = account.mode == "EASY" && !(product == "MARGIN" && effect == "CLOSE")
    val marginClose = product == "MARGIN" && effect == "CLOSE"
    val position = positions.firstOrNull { it.id == positionId } ?: positions.firstOrNull()
    LaunchedEffect(marginClose, position?.id, position?.side) {
        if (marginClose && position != null) side = if (position.side == "SHORT") "BUY" else "SELL"
    }
    val available = if (marginClose) position?.sellableQuantity ?: "0" else holding?.sellableQuantity ?: "0"
    val formKey = listOf(account.id, account.version, instrument.id, side, product, effect, type, tif, validUntilLocal, quantity, amount, sellAll, limit, stop, takeProfit, stopLoss, bracket, settlement, positionId, memo).joinToString("|")

    LaunchedEffect(account.id, account.version, account.mode, instrument.id, step, error, frozenInput?.accountId, frozenInput?.instrumentId) {
        if (step == "review" && error == null && frozenInput != null &&
            (frozenInput!!.accountId != account.id || frozenInput!!.instrumentId != instrument.id ||
                frozenInput!!.expectedVersion != account.version || frozenTarget?.mode != account.mode)) {
            step = "form"; frozenInput = null; frozenEstimate = null; frozenTarget = null; frozenOp = null
            estimate = null; idem = ""
        }
    }

    fun input(): OrderInput = OrderInput(
        accountId = account.id, instrumentId = instrument.id, side = side,
        product = if (easy) "CASH" else product, effect = if (easy) (if (side == "SELL") "CLOSE" else "OPEN") else effect,
        type = if (easy) "easy" else type, tif = if (easy) "DAY" else tif,
        validUntil = if (!easy && tif == "GTD") toIsoDateTime(validUntilLocal) else null,
        quantity = if (easy) null else quantity,
        amountJpy = if (easy) (if (side == "SELL" && sellAll) null else amount) else null,
        sellAll = if (easy && side == "SELL") sellAll else null,
        limitPrice = if (!easy && (type == "LIMIT" || type == "OCO")) limit else null,
        stopPrice = if (!easy && (type == "STOP" || type == "OCO")) stop else null,
        takeProfitPrice = if (!easy && bracket) takeProfit.ifBlank { null } else null,
        stopLossPrice = if (!easy && bracket) stopLoss.ifBlank { null } else null,
        marginPositionId = if (marginClose) position?.id else null,
        settlementCurrency = if (instrument.currency == "USD") settlement else "JPY",
        memo = memo.ifBlank { null }, expectedVersion = account.version,
    )

    val estimateFresh = estimate != null && estimatedInput != null && estimatedInput.toString() == input().toString()

    LaunchedEffect(formKey) {
        delay(300)
        val seq = ++estimateSeq
        if (quantity.isBlank() && !easy) { estimate = null; return@LaunchedEffect }
        if (!easy && tif == "GTD" && toIsoDateTime(validUntilLocal) == null) { estimate = null; return@LaunchedEffect }
        if (easy && side == "BUY" && (amount.toBigDecimalOrNull() ?: java.math.BigDecimal.ZERO) < java.math.BigDecimal.valueOf(1000)) { estimate = null; return@LaunchedEffect }
        val snapshot = input()
        runCatching { AppGraph.api.estimate(snapshot) }.onSuccess {
            if (seq == estimateSeq) { estimate = it; estimatedInput = snapshot; error = null }
        }.onFailure { if (seq == estimateSeq) { estimate = null; estimatedInput = null; error = it.message } }
    }

    ModalBottomSheet(onDismissRequest = { if (!busy) onDismiss() }, sheetState = sheet) {
        Column(Modifier.fillMaxWidth().imePadding().padding(horizontal = Spacing.xl).padding(bottom = Spacing.xl).verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
            if (step == "form") {
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                    Column(Modifier.weight(1f)) {
                        Text("注文", style = MaterialTheme.typography.titleLarge)
                        Text("${instrument.localSymbol} ${instrument.name}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis)
                    }
                    Text(quote?.let { money(it.price, it.currency) } ?: "価格なし", style = MaterialTheme.typography.titleMedium, maxLines = 1)
                }
                SingleChoiceSegmentedButtonRow(Modifier.fillMaxWidth()) {
                    listOf("BUY" to "買う", "SELL" to "売る").forEachIndexed { i, s ->
                        SegmentedButton(selected = side == s.first, onClick = {
                            side = s.first
                            if (s.first == "SELL") { effect = "CLOSE"; if (quantity.isBlank() && available != "0") quantity = available }
                        }, shape = SegmentedButtonDefaults.itemShape(i, 2)) { Text(s.second) }
                    }
                }
                if (easy) {
                    if (side == "BUY" || !sellAll) OutlinedTextField(amount, { amount = it }, label = { Text(if (side == "BUY") "金額（円）" else "売却額（円）") }, singleLine = true, modifier = Modifier.fillMaxWidth())
                    if (side == "SELL") Row(verticalAlignment = Alignment.CenterVertically) { Checkbox(sellAll, { sellAll = it }); Text("全部売る") }
                    if (instrument.currency == "USD") Column(verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                        Text("決済", style = MaterialTheme.typography.labelMedium)
                        SingleChoiceSegments(value = settlement, options = listOf("JPY" to "円", "USD" to "USD")) { settlement = it }
                    }
                    Text("表示価格で確認", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                } else {
                    Text("商品", style = MaterialTheme.typography.labelMedium)
                    SingleChoiceSegments(value = product, options = listOf("CASH" to "現物", "MARGIN" to "信用")) {
                        product = it
                        effect = if (side == "SELL") "CLOSE" else "OPEN"
                        if (effect == "OPEN" && type == "OCO") type = "MARKET"
                    }
                    Text("新規/返済", style = MaterialTheme.typography.labelMedium)
                    SingleChoiceSegments(value = effect, options = listOf("OPEN" to "新規", "CLOSE" to "返済")) {
                        effect = it
                        if (it == "OPEN" && type == "OCO") type = "MARKET"
                    }
                    if (marginClose && positions.isNotEmpty()) {
                        Text("返済建玉", style = MaterialTheme.typography.labelMedium)
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                            positions.forEach { p ->
                                SelectChip(
                                    label = "${if (p.side == "SHORT") "売建" else "買建"} ${quantity(p.quantity)} @ ${number(p.entryPrice)}",
                                    selected = positionId == p.id,
                                ) { positionId = p.id; quantity = p.sellableQuantity; side = if (p.side == "SHORT") "BUY" else "SELL" }
                            }
                        }
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                        OutlinedTextField(quantity, { quantity = it }, label = { Text("数量（可能 ${quantity(available)}）") }, singleLine = true, modifier = Modifier.weight(1f))
                    }
                    if (instrument.currency == "USD") Column(verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                        Text("決済", style = MaterialTheme.typography.labelMedium)
                        SingleChoiceSegments(value = settlement, options = listOf("JPY" to "円", "USD" to "USD")) { settlement = it }
                    }
                    Text("期間", style = MaterialTheme.typography.labelMedium)
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                        listOf("DAY" to "当日", "GTC" to "無期限", "GTD" to "日時指定").forEach { (value, label) ->
                            SelectChip(label, tif == value) { tif = value }
                        }
                    }
                    if (tif == "GTD") OutlinedTextField(
                        validUntilLocal,
                        { validUntilLocal = it },
                        label = { Text("期限（YYYY-MM-DDTHH:MM）") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                    )
                    Text("注文方法", style = MaterialTheme.typography.labelMedium)
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                        buildList {
                            add("MARKET" to "成行"); add("LIMIT" to "指値"); add("STOP" to "逆指値")
                            if (effect == "CLOSE") add("OCO" to "OCO")
                        }.forEach { (value, label) ->
                            SelectChip(label, type == value) { type = value }
                        }
                    }
                    if (type == "LIMIT" || type == "OCO") OutlinedTextField(limit, { limit = it }, label = { Text("指値") }, singleLine = true)
                    if (type == "STOP" || type == "OCO") OutlinedTextField(stop, { stop = it }, label = { Text("逆指値") }, singleLine = true)
                    if (effect == "OPEN" && (side == "BUY" || (product == "MARGIN" && side == "SELL"))) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Checkbox(
                                bracket,
                                { bracket = it },
                                modifier = Modifier.semantics { contentDescription = "出口を予約" },
                            )
                            Text("出口を予約")
                        }
                        if (bracket) {
                            OutlinedTextField(takeProfit, { takeProfit = it }, label = { Text("利益確定") }, singleLine = true)
                            OutlinedTextField(stopLoss, { stopLoss = it }, label = { Text("損切り") }, singleLine = true)
                        }
                    }
                }
                OutlinedTextField(memo, { memo = it }, label = { Text("メモ（任意）") }, singleLine = true, modifier = Modifier.fillMaxWidth())
                estimate?.let { e ->
                    AppCard {
                        InfoRow("数量", quantity(e.quantity))
                        InfoRow(if (e.product == "MARGIN" && e.effect == "CLOSE") "概算精算額" else "約定概算", money(e.totalJpy))
                        InfoRow("必要資金", money(e.requiredCash, e.reservationCurrency))
                        if (e.marginDepositJpy != null && e.marginDepositJpy != "0") InfoRow("保証金", money(e.marginDepositJpy))
                        if (!e.canSubmit) Text(e.reasons.joinToString(" / "), color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall)
                        val timing = when {
                            easy -> "表示価格で即時"
                            !e.marketOpen -> if (type == "MARKET") "次の取引に予約" else "次の取引に予約（条件成立時）"
                            type == "MARKET" -> "取引時間内に成行"
                            else -> "条件成立時に約定"
                        }
                        Text(timing, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                }
                error?.let { ErrorBox(it) }
                AppButton("確認へ", {
                    if (!busy && estimate?.canSubmit == true && estimatedInput?.toString() == input().toString()) {
                        val command = estimatedInput
                        frozenInput = command
                        frozenEstimate = estimate
                        frozenTarget = FrozenOrderTarget(account.name, account.mode, instrument.localSymbol, instrument.name)
                        frozenOp = null
                        step = "review"
                        idem = ""
                    }
                }, Modifier.fillMaxWidth(), enabled = !busy && estimateFresh && estimate?.canSubmit == true)
            } else if (step == "review" && frozenEstimate != null && frozenInput != null) {
                Text("注文確認", style = MaterialTheme.typography.titleLarge)
                Text("${frozenTarget?.accountName ?: account.name}（${modeLabel(frozenTarget?.mode ?: account.mode)}） · ${frozenTarget?.symbol ?: instrument.localSymbol} · ${sideLabel(frozenEstimate!!.side)} / ${productLabel(frozenEstimate!!.product)} / ${effectLabel(frozenEstimate!!.effect)} / ${typeLabel(frozenEstimate!!.type)}", style = MaterialTheme.typography.bodySmall)
                AppCard {
                    listOf(
                        "数量" to quantity(frozenEstimate!!.quantity), "価格" to number(frozenEstimate!!.price),
                        (if (frozenEstimate!!.product == "MARGIN" && frozenEstimate!!.effect == "CLOSE") "概算精算額" else "約定概算") to money(frozenEstimate!!.totalJpy), "手数料" to money(frozenEstimate!!.feesNative, frozenEstimate!!.currency),
                        "必要資金" to money(frozenEstimate!!.requiredCash, frozenEstimate!!.reservationCurrency), "決済" to frozenEstimate!!.settlementCurrency,
                    ).forEach { (k, v) -> InfoRow(k, v) }
                    val reviewTiming = when {
                        frozenInput!!.type == "easy" -> "表示価格で即時"
                        !frozenEstimate!!.marketOpen -> if (frozenEstimate!!.type == "MARKET") "次の取引に予約" else "次の取引に予約（条件成立時）"
                        frozenEstimate!!.type == "MARKET" -> "取引時間内に成行"
                        else -> "条件成立時に約定"
                    }
                    InfoRow("受付", reviewTiming)
                    if (frozenInput!!.type != "easy") {
                        InfoRow("期間", tifLabel(frozenInput!!.tif))
                        if (frozenInput!!.tif == "GTD" && frozenInput!!.validUntil != null) {
                            InfoRow("期限", timeShort(frozenInput!!.validUntil))
                        }
                    }
                    frozenInput!!.limitPrice?.let { Text("指値 ${number(it)} ${frozenEstimate!!.currency}") }
                    frozenInput!!.stopPrice?.let { Text("逆指値 ${number(it)} ${frozenEstimate!!.currency}") }
                    frozenInput!!.takeProfitPrice?.let { Text("利益確定 ${number(it)} ${frozenEstimate!!.currency}") }
                    frozenInput!!.stopLossPrice?.let { Text("損切り ${number(it)} ${frozenEstimate!!.currency}") }
                    frozenEstimate!!.priceTime?.let { Text("価格時刻 ${timeShort(it)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
                    frozenInput!!.memo?.takeIf { it.isNotBlank() }?.let { Text("「$it」", style = MaterialTheme.typography.bodySmall) }
                }
                error?.let { ErrorBox(it) }
                Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    QuietButton("戻る", enabled = !busy) { if (!busy) { step = "form"; idem = ""; frozenInput = null; frozenEstimate = null; frozenTarget = null; frozenOp = null } }
                    AppButton(if (busy) "送信中…" else "確定", {
                        busy = true; error = null
                        val frozen = frozenInput ?: return@AppButton
                        val op = frozenOp ?: OperationJournal.begin(context, "order", account.id, frozen, frozen.expectedVersion)
                        frozenOp = op
                        val key = op.key
                        idem = key
                        scope.launch {
                            runCatching {
                                if (frozen.type == "easy") AppGraph.api.easy(frozen, key)
                                else AppGraph.api.place(frozen, key)
                            }.onSuccess { r ->
                                OperationJournal.complete(context, op)
                                val primary = r.order ?: r.orders.firstOrNull { it.status == "FILLED" } ?: r.orders.firstOrNull()
                                result = primary?.let { "${statusLabel(it.status)} ${it.symbol}" } ?: "受付"
                                step = "done"; onDone()
                            }.onFailure { e -> OperationJournal.markUnknown(context, op); error = e.message }
                            busy = false
                        }
                    }, enabled = !busy)
                }
            } else {
                Text("注文結果", style = MaterialTheme.typography.titleLarge)
                Text(result ?: "—")
                AppButton("閉じる", onDismiss, Modifier.fillMaxWidth())
            }
        }
    }
}


private fun toIsoDateTime(value: String): String? = runCatching {
    LocalDateTime.parse(value).atZone(ZoneId.systemDefault()).toInstant().toString()
}.getOrNull()
