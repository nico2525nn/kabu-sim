package com.kabusim.app.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Checkbox
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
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
import androidx.compose.runtime.key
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
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.kabusim.app.AppGraph
import com.kabusim.app.data.*
import com.google.gson.Gson
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.time.LocalDateTime
import java.time.ZoneId

internal fun estimatedOrderAmount(estimate: OrderEstimate): Pair<String, String> = when {
    estimate.product == "CASH" -> {
        val label = if (estimate.side == "SELL") "受取概算" else "支払概算"
        label to if (estimate.settlementCurrency == "USD") priceMoney(estimate.totalNative, "USD") else money(estimate.totalJpy)
    }
    estimate.effect == "CLOSE" -> "精算見込" to money(estimate.totalJpy)
    else -> "約定概算" to money(estimate.totalJpy)
}

private fun orderEstimateReason(reason: String, currency: String): String = when (reason) {
    "minimum easy amount is ¥1,000" -> "金額は1,000円からです"
    "amount is too small for this price" -> "この価格では注文金額が不足しています"
    "insufficient cash", "残高が不足しています" -> if (currency == "USD") "USD残高が不足しています" else "円残高が不足しています"
    "insufficient cash for margin deposit (JPY 300,000 minimum applies)" -> "保証金に必要な円残高が不足しています"
    "insufficient position quantity" -> "返済できる建玉数量を超えています"
    "insufficient sellable quantity" -> "売却できる数量を超えています"
    "easy mode blocks new margin positions" -> "かんたん口座では新規の信用注文はできません"
    else -> reason
}

private data class FrozenOrderTarget(val accountName: String, val mode: String, val symbol: String, val name: String)
private data class OrderDraft(
    val side: String, val product: String, val effect: String, val type: String = "MARKET",
    val tif: String = "DAY", val validUntil: String = "", val quantity: String = "", val amount: String = "",
    val sellAll: Boolean = false, val limit: String = "", val stop: String = "",
    val takeProfit: String = "", val stopLoss: String = "", val bracket: Boolean = false,
    val settlement: String = "JPY", val memo: String = "", val positionId: String = "",
)

private val orderGson = Gson()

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
    onViewOrder: (String) -> Unit = {},
) {
    key(account.id, account.mode, instrument.id, initialSide, initialPositionId) {
        OrderForm(account, detail, instrument, quote, initialSide, initialPositionId, onDismiss, onDone, onViewOrder)
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
private fun OrderForm(
    account: AccountSummary,
    detail: AccountDetail?,
    instrument: Instrument,
    quote: Quote?,
    initialSide: String,
    initialPositionId: String?,
    onDismiss: () -> Unit,
    onDone: () -> Unit,
    onViewOrder: (String) -> Unit,
) {
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    val view = remember { AppGraph.store.views() }
    fun draftPartsFor(direction: String) = arrayOf(account.id, account.mode, instrument.id,
        if (initialPositionId != null) initialSide else direction, initialPositionId.orEmpty())
    fun loadDraft(direction: String): OrderDraft =
        view.read("order-draft", *draftPartsFor(direction))?.let {
            runCatching { orderGson.fromJson(it, OrderDraft::class.java) }.getOrNull()
        }?.takeIf { it.side == direction && (initialPositionId == null || (it.positionId == initialPositionId && it.product == "MARGIN" && it.effect == "CLOSE")) } ?: OrderDraft(
            side = direction,
            product = if (initialPositionId != null) "MARGIN" else "CASH",
            effect = if (direction == "SELL" || initialPositionId != null) "CLOSE" else "OPEN",
            quantity = detail?.marginPositions?.firstOrNull { it.id == initialPositionId }?.sellableQuantity.orEmpty(),
            amount = if (direction == "BUY") "10000" else "",
            positionId = initialPositionId.orEmpty(),
        )
    val restored = remember { loadDraft(initialSide) }
    var side by remember { mutableStateOf(restored.side) }
    var product by remember { mutableStateOf(restored.product) }
    var effect by remember { mutableStateOf(restored.effect) }
    var type by remember { mutableStateOf(restored.type) }
    var tif by remember { mutableStateOf(restored.tif) }
    var validUntilLocal by remember { mutableStateOf(restored.validUntil) }
    var quantity by remember { mutableStateOf(restored.quantity) }
    var amount by remember { mutableStateOf(restored.amount) }
    var sellAll by remember { mutableStateOf(restored.sellAll) }
    var limit by remember { mutableStateOf(restored.limit) }
    var stop by remember { mutableStateOf(restored.stop) }
    var takeProfit by remember { mutableStateOf(restored.takeProfit) }
    var stopLoss by remember { mutableStateOf(restored.stopLoss) }
    var bracket by remember { mutableStateOf(restored.bracket) }
    var settlement by remember { mutableStateOf(restored.settlement) }
    var memo by remember { mutableStateOf(restored.memo) }
    var memoVisible by remember { mutableStateOf(restored.memo.isNotBlank()) }
    var positionId by remember { mutableStateOf(restored.positionId) }
    var estimate by remember { mutableStateOf<OrderEstimate?>(null) }
    var estimatedInput by remember { mutableStateOf<OrderInput?>(null) }
    var frozenInput by remember { mutableStateOf<OrderInput?>(null) }
    var frozenEstimate by remember { mutableStateOf<OrderEstimate?>(null) }
    var frozenTarget by remember { mutableStateOf<FrozenOrderTarget?>(null) }
    var frozenOp by remember { mutableStateOf<OperationJournal.Record?>(null) }
    var estimateSeq by remember { mutableIntStateOf(0) }
    var estimating by remember { mutableStateOf(false) }
    var estimateError by remember { mutableStateOf<String?>(null) }
    var estimateRetry by remember { mutableIntStateOf(0) }
    var error by remember { mutableStateOf<String?>(null) }
    var reviewInvalidReason by remember { mutableStateOf<String?>(null) }
    var step by remember { mutableStateOf("form") }
    var result by remember { mutableStateOf<String?>(null) }
    var resultAmount by remember { mutableStateOf<Pair<String, String>?>(null) }
    var resultDetail by remember { mutableStateOf<String?>(null) }
    var resultOrderId by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }
    val sheet = rememberModalBottomSheetState(skipPartiallyExpanded = true,
        confirmValueChange = { !busy || it != androidx.compose.material3.SheetValue.Hidden })
    val positions = detail?.marginPositions?.filter { it.instrumentId == instrument.id && it.status == "OPEN" } ?: emptyList()
    val holding = detail?.holdings?.firstOrNull { it.instrumentId == instrument.id }
    val easy = account.mode == "EASY" && !(product == "MARGIN" && effect == "CLOSE")
    val marginClose = product == "MARGIN" && effect == "CLOSE"
    val repaymentOnly = initialPositionId != null
    val bracketAllowed = effect == "OPEN" && (side == "BUY" || (product == "MARGIN" && side == "SELL"))
    val position = positions.firstOrNull { it.id == positionId }
    val positionMissing = marginClose && position == null
    LaunchedEffect(marginClose, positions.size, positionId) {
        if (marginClose && position != null) side = if (position.side == "SHORT") "BUY" else "SELL"
    }
    val available = if (marginClose) position?.sellableQuantity ?: "0" else holding?.sellableQuantity ?: "0"
    val formKey = listOf(account.id, account.version, instrument.id, side, product, effect, type, tif, validUntilLocal, quantity, amount, sellAll, limit, stop, takeProfit, stopLoss, bracket, bracketAllowed, settlement, positionId, memo).joinToString("|")
    val draft = OrderDraft(side, product, effect, type, tif, validUntilLocal, quantity, amount, sellAll,
        limit, stop, takeProfit, stopLoss, bracket, settlement, memo, positionId)
    val draftParts = draftPartsFor(side)
    LaunchedEffect(draft, step) {
        if (step == "form") view.write(orderGson.toJson(draft), "order-draft", *draftParts)
    }

    LaunchedEffect(bracketAllowed) {
        if (!bracketAllowed && bracket) {
            bracket = false; takeProfit = ""; stopLoss = ""
        }
    }

    LaunchedEffect(account.id, account.version, account.mode, instrument.id, step, busy, error, frozenInput?.accountId, frozenInput?.instrumentId) {
        if (step == "review" && !busy && error == null && frozenInput != null &&
            (frozenInput!!.accountId != account.id || frozenInput!!.instrumentId != instrument.id ||
                frozenInput!!.expectedVersion != account.version || frozenTarget?.mode != account.mode)) {
            step = "form"; frozenInput = null; frozenEstimate = null; frozenTarget = null; frozenOp = null
            estimate = null
            reviewInvalidReason = "口座情報が更新されたため、確認を破棄しました"
            estimateRetry++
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
        takeProfitPrice = if (!easy && bracketAllowed && bracket) takeProfit.ifBlank { null } else null,
        stopLossPrice = if (!easy && bracketAllowed && bracket) stopLoss.ifBlank { null } else null,
        marginPositionId = if (marginClose) position?.id else null,
        settlementCurrency = if (instrument.currency == "USD") settlement else "JPY",
        memo = memo.ifBlank { null }, expectedVersion = account.version,
    )

    val estimateFresh = estimate != null && estimatedInput == input()

    fun missingInput(): String? {
        if (account.id.isBlank()) return "口座を選択"
        if (positionMissing) return "返済建玉を選び直す"
        if (!easy && (quantity.toBigDecimalOrNull()?.signum() ?: 0) <= 0) return "数量を入力"
        if (easy && !(side == "SELL" && sellAll) &&
            (amount.toBigDecimalOrNull() ?: java.math.BigDecimal.ZERO) < java.math.BigDecimal.valueOf(1000)
        ) return "1,000円以上を入力"
        if (!easy && tif == "GTD" && toIsoDateTime(validUntilLocal) == null) return "期限を入力"
        if (!easy && (type == "LIMIT" || type == "OCO") && (limit.toBigDecimalOrNull()?.signum() ?: 0) <= 0) return "指値を入力"
        if (!easy && (type == "STOP" || type == "OCO") && (stop.toBigDecimalOrNull()?.signum() ?: 0) <= 0) return "逆指値を入力"
        if (!easy && bracketAllowed && bracket) {
            if (takeProfit.isBlank() && stopLoss.isBlank()) return "出口価格を入力"
            if (takeProfit.isNotBlank() && numeric(takeProfit).signum() <= 0) return "利益確定を入力"
            if (stopLoss.isNotBlank() && numeric(stopLoss).signum() <= 0) return "損切りを入力"
        }
        return null
    }

    LaunchedEffect(formKey, step, estimateRetry) {
        if (step != "form") { estimating = false; return@LaunchedEffect }
        val seq = ++estimateSeq
        estimate = null
        estimatedInput = null
        estimateError = null
        if (missingInput() != null) { estimating = false; return@LaunchedEffect }
        estimating = true
        delay(300)
        if (missingInput() != null) { estimating = false; return@LaunchedEffect }
        val snapshot = input()
        if (OperationJournal.unresolvedOrder(context, snapshot) != null) {
            estimating = false
            return@LaunchedEffect
        }
        try {
            val result = AppGraph.api.estimate(snapshot)
            if (seq == estimateSeq) {
                estimate = result
                estimatedInput = snapshot
                estimating = false
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (seq == estimateSeq) {
                estimateError = e.message ?: "見積を取得できません"
                estimating = false
            }
        }
    }

    val pending = remember(formKey, step, busy, error) {
        if (step == "form") OperationJournal.unresolvedOrder(context, input()) else null
    }
    fun send(op: OperationJournal.Record) {
        if (busy || op.owner != account.id) return
        val command = runCatching { orderGson.fromJson(op.payloadJson, OrderInput::class.java) }.getOrNull() ?: return
        if (command.accountId != account.id || command.instrumentId != instrument.id) return
        busy = true
        error = null
        frozenOp = op
        val submittedDraftParts = draftPartsFor(command.side)
        val draftAtSubmit = view.read("order-draft", *submittedDraftParts)
        scope.launch {
            try {
                val receipt = if (command.type == "easy") AppGraph.api.easy(command, op.key) else AppGraph.api.place(command, op.key)
                val fill = receipt.fill ?: receipt.fills.firstOrNull()
                val primary = receipt.orders.firstOrNull { it.id == fill?.orderId } ?: receipt.order
                    ?: receipt.orders.firstOrNull { it.status == "FILLED" } ?: receipt.orders.firstOrNull()
                OperationJournal.complete(context, op)
                if (view.read("order-draft", *submittedDraftParts) == draftAtSubmit) view.write(null, "order-draft", *submittedDraftParts)
                result = when (primary?.status) {
                    "FILLED" -> "約定しました"
                    "REJECTED" -> "注文できませんでした"
                    "CANCELLED", "EXPIRED" -> "${statusLabel(primary.status)}になりました"
                    else -> "注文を受け付けました"
                }
                val label = listOf(instrument.localSymbol, instrument.name).filter { it.isNotBlank() }.joinToString(" ")
                resultDetail = when {
                    fill != null -> "$label · ${quantity(fill.quantity)}株 @ ${priceMoney(fill.price, fill.currency)}"
                    primary != null -> "$label · ${quantity(primary.quantity)}株 · ${orderIntentLabel(primary.product, primary.side, primary.effect)}"
                    else -> label
                }
                resultAmount = fill?.let { fillAmount(it, command.product, command.side, command.effect) }
                resultOrderId = primary?.id
                step = "done"
                onDone()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                val message = e.message ?: "注文できません"
                if (commandRejected(e)) {
                    OperationJournal.markFailed(context, op, message)
                    frozenOp = null
                    estimate = null
                    step = "form"
                } else {
                    OperationJournal.markUnknown(context, op)
                }
                error = message
            } finally {
                busy = false
            }
        }
    }

    ModalBottomSheet(onDismissRequest = { if (!busy) onDismiss() }, sheetState = sheet) {
      Column(Modifier.fillMaxWidth().imePadding()) {
        Column(Modifier.weight(1f, fill = false).fillMaxWidth().verticalScroll(rememberScrollState()).padding(horizontal = Spacing.xl, vertical = Spacing.md), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
            if (step == "form") {
                Column(verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.Top) {
                        Text(
                            "${instrument.localSymbol} ${instrument.name}",
                            modifier = Modifier.weight(1f),
                            style = MaterialTheme.typography.titleMedium,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Text(quote?.let { priceMoney(it.price, it.currency) } ?: "価格なし", style = MaterialTheme.typography.titleMedium, maxLines = 1)
                    }
                    OrderAccountLine(account.name, account.mode)
                }
                reviewInvalidReason?.let {
                    Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                if (easy) {
                    SingleChoiceSegments(side, listOf("BUY" to "買う", "SELL" to "売る")) { next ->
                        if (side != next) {
                            view.write(orderGson.toJson(draft), "order-draft", *draftParts)
                            val target = loadDraft(next)
                            sellAll = target.sellAll
                            amount = target.amount
                            memo = target.memo
                            memoVisible = target.memo.isNotBlank()
                            settlement = target.settlement
                        }
                        side = next
                        effect = if (side == "SELL") "CLOSE" else "OPEN"
                    }
                    if (side == "BUY" || !sellAll) OutlinedTextField(amount, { amount = it }, label = { Text(if (side == "BUY") "金額（円）" else "売却額（円）") }, singleLine = true, keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal), modifier = Modifier.fillMaxWidth())
                    if (side == "SELL") Row(verticalAlignment = Alignment.CenterVertically) { Checkbox(sellAll, { sellAll = it }); Text("全部売る") }
                    if (instrument.currency == "USD") Column(verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                        Text("決済", style = MaterialTheme.typography.labelMedium)
                        SingleChoiceSegments(value = settlement, options = listOf("JPY" to "円", "USD" to "USD")) { settlement = it }
                    }
                } else {
                    val intents = if (repaymentOnly) {
                        listOf("MARGIN_CLOSE" to "返済")
                    } else buildList {
                        add("CASH_BUY" to "現物買い"); add("CASH_SELL" to "現物売り")
                        add("MARGIN_BUY_OPEN" to "買建"); add("MARGIN_SELL_OPEN" to "売建")
                        if (positions.isNotEmpty()) add("MARGIN_CLOSE" to "返済")
                    }
                    val selectedIntent = when {
                        product == "MARGIN" && effect == "CLOSE" -> "MARGIN_CLOSE"
                        product == "MARGIN" && side == "BUY" -> "MARGIN_BUY_OPEN"
                        product == "MARGIN" && side == "SELL" -> "MARGIN_SELL_OPEN"
                        side == "SELL" -> "CASH_SELL"
                        else -> "CASH_BUY"
                    }
                    if (!repaymentOnly) Text("目的", style = MaterialTheme.typography.labelMedium)
                    if (!repaymentOnly) FlowRow(horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                        intents.forEach { (value, label) ->
                            SelectChip(label, selectedIntent == value) {
                                when (value) {
                                    "CASH_BUY" -> { side = "BUY"; product = "CASH"; effect = "OPEN" }
                                    "CASH_SELL" -> { side = "SELL"; product = "CASH"; effect = "CLOSE"; if (quantity.isBlank() && available != "0") quantity = available }
                                    "MARGIN_BUY_OPEN" -> { side = "BUY"; product = "MARGIN"; effect = "OPEN" }
                                    "MARGIN_SELL_OPEN" -> { side = "SELL"; product = "MARGIN"; effect = "OPEN" }
                                    "MARGIN_CLOSE" -> {
                                        product = "MARGIN"; effect = "CLOSE"
                                        position?.let { side = if (it.side == "SHORT") "BUY" else "SELL" }
                                    }
                                }
                                if (effect == "OPEN" && type == "OCO") type = "MARKET"
                            }
                        }
                    }
                    if (repaymentOnly) {
                        position?.let {
                            Text(orderIntentLabel("MARGIN", side, "CLOSE"), style = MaterialTheme.typography.titleMedium)
                            InfoRow("対象建玉", "${quantity(it.quantity)}株 · 建単価 ${priceMoney(it.entryPrice, instrument.currency)}")
                        }
                    } else if (marginClose && positions.isNotEmpty()) {
                        Text("返済建玉", style = MaterialTheme.typography.labelMedium)
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                            positions.forEach { p ->
                                SelectChip(
                                    label = "${if (p.side == "SHORT") "売建" else "買建"} ${quantity(p.quantity)}株 · ${priceMoney(p.entryPrice, instrument.currency)}",
                                    selected = positionId == p.id,
                                ) { positionId = p.id; quantity = p.sellableQuantity; side = if (p.side == "SHORT") "BUY" else "SELL" }
                            }
                        }
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                        OutlinedTextField(
                            quantity, { quantity = it },
                            label = { Text(if (effect == "CLOSE") "数量（可能 ${quantity(available)}）" else "数量") },
                            singleLine = true,
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
                            modifier = Modifier.weight(1f),
                        )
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
                    if (positionMissing) {
                        ErrorBox("指定した返済建玉を確認できません。銘柄画面から返済する建玉を選び直してください。")
                    }
                    if (type == "LIMIT" || type == "OCO") OutlinedTextField(limit, { limit = it }, label = { Text("指値") }, singleLine = true, keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal))
                    if (type == "STOP" || type == "OCO") OutlinedTextField(stop, { stop = it }, label = { Text("逆指値") }, singleLine = true, keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal))
                    if (bracketAllowed) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Checkbox(
                                bracket,
                                { bracket = it },
                                modifier = Modifier.semantics { contentDescription = "出口を予約" },
                            )
                            Text("出口を予約")
                        }
                        if (bracket) {
                            OutlinedTextField(takeProfit, { takeProfit = it }, label = { Text("利益確定") }, singleLine = true, keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal))
                            OutlinedTextField(stopLoss, { stopLoss = it }, label = { Text("損切り") }, singleLine = true, keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal))
                        }
                    }
                }
                if (memoVisible || memo.isNotBlank()) {
                    OutlinedTextField(memo, { memo = it }, label = { Text("メモ（任意）") }, singleLine = true, modifier = Modifier.fillMaxWidth())
                } else {
                    TextButton({ memoVisible = true }, contentPadding = PaddingValues(start = 0.dp, end = Spacing.sm)) { Text("メモを追加", style = MaterialTheme.typography.labelLarge) }
                }
                estimate?.takeIf { estimateFresh }?.let { e ->
                    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                        HorizontalDivider(Modifier.padding(bottom = Spacing.xs), color = MaterialTheme.colorScheme.outlineVariant)
                        InfoRow("数量", "${quantity(e.quantity)}株")
                        estimatedOrderAmount(e).let { (label, value) -> InfoRow(label, value) }
                        if (!easy) InfoRow("必要資金", money(e.requiredCash, e.reservationCurrency))
                        if (e.marginDepositJpy != null && e.marginDepositJpy != "0") InfoRow("保証金", money(e.marginDepositJpy))
                        if (!e.canSubmit) Text(e.reasons.joinToString(" · ") { orderEstimateReason(it, e.reservationCurrency) }, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall)
                        if (!easy) {
                            val timing = when {
                                !e.marketOpen -> if (type == "MARKET") "次の取引に予約" else "次の取引に予約（条件成立時）"
                                type == "MARKET" -> "取引時間内に成行"
                                else -> "条件成立時に約定"
                            }
                            Text(timing, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                        }
                    }
                }
                estimateError?.let { ErrorBox(it) }
                error?.let { ErrorBox(it) }
            } else if (step == "review" && frozenEstimate != null && frozenInput != null) {
                val review = frozenEstimate!!
                val command = frozenInput!!
                Text("注文確認", style = MaterialTheme.typography.titleLarge)
                OrderAccountLine(frozenTarget?.accountName ?: account.name, frozenTarget?.mode ?: account.mode)
                Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                    val symbol = frozenTarget?.symbol ?: instrument.localSymbol
                    val name = frozenTarget?.name ?: instrument.name
                    ReviewRow("銘柄", "$symbol $name")
                    if (repaymentOnly && position != null) ReviewRow("対象建玉", "${quantity(position.quantity)}株 · ${priceMoney(position.entryPrice, instrument.currency)}")
                    val intent = orderIntentLabel(review.product, review.side, review.effect)
                    ReviewRow("売買", if (command.type == "easy") intent else "$intent · ${typeLabel(review.type)}")
                    ReviewRow("受付", when {
                        command.type == "easy" -> "最新の価格で即時"
                        !review.marketOpen -> if (review.type == "MARKET") "次の取引に予約" else "次の取引に予約（条件成立時）"
                        review.type == "MARKET" -> "取引時間内に成行"
                        else -> "条件成立時に約定"
                    })
                    if (command.type != "easy") {
                        ReviewRow("期間", tifLabel(command.tif))
                        if (command.tif == "GTD" && command.validUntil != null) ReviewRow("期限", timeShort(command.validUntil))
                    }
                    ReviewRow("価格", priceMoney(review.price, review.currency), supporting = review.priceTime?.let { timeShort(it) })
                    val currencySuffix = if (review.currency == "JPY") "" else " ${review.currency}"
                    command.limitPrice?.let { ReviewRow("指値", "${priceMoney(it, review.currency)}$currencySuffix") }
                    command.stopPrice?.let { ReviewRow("逆指値", "${priceMoney(it, review.currency)}$currencySuffix") }
                    command.takeProfitPrice?.let { ReviewRow("利益確定", "${priceMoney(it, review.currency)}$currencySuffix") }
                    command.stopLossPrice?.let { ReviewRow("損切り", "${priceMoney(it, review.currency)}$currencySuffix") }
                    ReviewRow("数量", "${quantity(review.quantity)}株")
                    if (review.currency != "JPY") ReviewRow("決済", review.settlementCurrency)
                    ReviewRow("手数料", money(review.feesNative, review.currency))
                    if (command.type != "easy" && numeric(review.requiredCash).signum() > 0) {
                        ReviewRow("必要資金", money(review.requiredCash, review.reservationCurrency))
                    }
                    if (review.marginDepositJpy != null && review.marginDepositJpy != "0") ReviewRow("保証金", money(review.marginDepositJpy))
                    HorizontalDivider(color = MaterialTheme.colorScheme.outline)
                    estimatedOrderAmount(review).let { (label, value) -> ReviewRow(label, value, emphasized = true) }
                    command.memo?.takeIf { it.isNotBlank() }?.let { ReviewRow("メモ", it) }
                }
                error?.let { ErrorBox(it) }
                if (frozenOp != null) Text("未受付の場合は注文が実行されます。", style = MaterialTheme.typography.bodySmall)
            } else if (step == "retry") {
                val op = frozenOp
                val command = op?.let { orderGson.fromJson(it.payloadJson, OrderInput::class.java) }
                if (op != null && command != null) {
                    Text("未確認の注文", style = MaterialTheme.typography.titleLarge)
                    Text("${account.name} · ${instrument.localSymbol}")
                    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                        HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                        storedOrderDetails(command).forEach { (label, value) -> ReviewRow(label, value) }
                    }
                    Text("未受付の場合は注文が実行されます。", style = MaterialTheme.typography.bodySmall)
                    error?.let { ErrorBox(it) }
                }
            } else {
                Text(result ?: "—", style = MaterialTheme.typography.headlineSmallEmphasized)
                resultDetail?.let { Text(it, style = MaterialTheme.typography.bodyLarge, color = MaterialTheme.colorScheme.onSurfaceVariant) }
                resultAmount?.let { (label, value) ->
                    Row(Modifier.fillMaxWidth().padding(top = Spacing.sm), verticalAlignment = Alignment.Bottom) {
                        Text(label, Modifier.weight(1f), style = MaterialTheme.typography.titleSmall)
                        Text(value, style = MaterialTheme.typography.headlineSmall)
                    }
                }
            }
        }
        HorizontalDivider()
        Column(Modifier.fillMaxWidth().padding(horizontal = Spacing.xl, vertical = Spacing.sm)) {
            when (step) {
                "form" -> {
                    if (pending != null) {
                        AppButton("前の注文を確認", {
                            frozenOp = pending
                            step = "retry"
                            error = null
                        }, Modifier.fillMaxWidth().heightIn(min = 48.dp), enabled = !busy)
                    } else {
                        val missing = missingInput()
                        val label = when {
                            missing != null -> missing
                            estimating -> "見積中…"
                            estimateError != null -> "見積を再試行"
                            estimate == null -> "見積を待っています"
                            !estimateFresh -> "見積更新中…"
                            estimate?.canSubmit != true -> "注文条件を確認"
                            else -> "確認へ"
                        }
                        val actionable = label == "確認へ" || label == "見積を再試行"
                        AppButton(label, {
                            if (label == "見積を再試行") {
                                estimateRetry++
                            } else if (label == "確認へ" && !busy && estimate?.canSubmit == true && estimatedInput == input()) {
                                val confirmed = estimate!!
                                val command = estimatedInput?.let {
                                    if (it.type != "easy") it else it.copy(
                                        expectedPrice = confirmed.price,
                                        expectedFxRate = confirmed.fxRate?.takeIf { confirmed.currency == "USD" },
                                    )
                                }
                                frozenInput = command
                                frozenEstimate = estimate
                                frozenTarget = FrozenOrderTarget(account.name, account.mode, instrument.localSymbol, instrument.name)
                                frozenOp = null
                                reviewInvalidReason = null
                                step = "review"
                            }
                        }, Modifier.fillMaxWidth().heightIn(min = 48.dp), enabled = !busy && actionable)
                    }
                }
                "review" -> Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    OutlinedButton(
                        onClick = { if (!busy) { step = "form"; frozenInput = null; frozenEstimate = null; frozenTarget = null; frozenOp = null } },
                        enabled = !busy,
                        modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                    ) { Text("戻る", style = MaterialTheme.typography.labelLarge) }
                    AppButton(if (busy) "送信中…" else if (frozenOp != null) "同じ注文を再送" else if (frozenInput?.side == "BUY") "買い注文を確定" else "売り注文を確定", {
                        val frozen = frozenInput ?: return@AppButton
                        if (frozenOp == null && OperationJournal.unresolvedOrder(context, frozen) != null) {
                            step = "form"
                            return@AppButton
                        }
                        send(frozenOp ?: OperationJournal.begin(context, "order", account.id, frozen, frozen.expectedVersion))
                    }, Modifier.weight(2f).heightIn(min = 48.dp), enabled = !busy)
                }
                "retry" -> {
                    val op = frozenOp
                    if (op != null) Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                        OutlinedButton(
                            onClick = { step = "form"; frozenOp = null; error = null },
                            enabled = !busy,
                            modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                        ) { Text("戻る", style = MaterialTheme.typography.labelLarge) }
                        AppButton(if (busy) "送信中…" else "同じ注文を再送", { send(op) }, Modifier.weight(2f).heightIn(min = 48.dp), enabled = !busy)
                    }
                }
                else -> Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    QuietButton("閉じる") { onDismiss() }
                    resultOrderId?.let { id -> AppButton("注文詳細", { onViewOrder(id) }, Modifier.weight(1f)) }
                }
            }
        }
      }
    }
}

/** 口座 + name + mode: identical on the form and the review, so the target account never changes wording. */
@Composable
private fun OrderAccountLine(name: String, mode: String) {
    Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalAlignment = Alignment.CenterVertically) {
        Text("口座", style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurfaceVariant)
        Text(name, Modifier.weight(1f, fill = false), style = MaterialTheme.typography.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
        Pill(modeLabel(mode))
    }
}

/** Review line on the sheet's own edges; the settlement total is the one emphasized row. */
@Composable
private fun ReviewRow(label: String, value: String, supporting: String? = null, emphasized: Boolean = false) {
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = if (emphasized) Alignment.CenterVertically else Alignment.Top) {
        Text(
            label,
            style = MaterialTheme.typography.bodyMedium,
            color = if (emphasized) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.onSurfaceVariant,
            fontWeight = if (emphasized) FontWeight.SemiBold else null,
        )
        Column(Modifier.weight(1f), horizontalAlignment = Alignment.End) {
            Text(
                value,
                style = if (emphasized) MaterialTheme.typography.titleLarge else MaterialTheme.typography.bodyMedium,
                fontWeight = if (emphasized) FontWeight.Bold else FontWeight.Medium,
                textAlign = TextAlign.End,
            )
            if (supporting != null) Text(supporting, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}

private fun toIsoDateTime(value: String): String? = runCatching {
    LocalDateTime.parse(value).atZone(ZoneId.systemDefault()).toInstant().toString()
}.getOrNull()
