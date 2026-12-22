package com.kabusim.app.ui

import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.size
import androidx.compose.material.icons.outlined.AddCard
import androidx.compose.material.icons.outlined.CurrencyExchange
import androidx.compose.material.icons.outlined.SwapHoriz
import androidx.compose.material.icons.outlined.Tune
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Surface
import androidx.compose.ui.graphics.Color
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.MoreVert
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import androidx.navigation.NavController
import com.kabusim.app.AppGraph
import com.kabusim.app.data.AccountDetail
import com.kabusim.app.data.OperationJournal
import com.kabusim.app.data.OperationRetry
import com.kabusim.app.data.OrderInput
import com.google.gson.Gson
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.math.BigDecimal

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun AccountScreen(vm: AppViewModel, id: String, nav: NavController, ordersRevision: Long = 0) {
    val appState by vm.state.collectAsState()
    val context = LocalContext.current
    val isDetailUi = appState.settings.density == "DETAIL"
    var detail by remember { mutableStateOf<AccountDetail?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var loading by remember { mutableStateOf(true) }
    var depositOpen by remember { mutableStateOf(false) }
    var modeOpen by remember { mutableStateOf(false) }
    var convertOpen by remember { mutableStateOf(false) }
    var convertFrom by remember { mutableStateOf("JPY") }
    var convertTo by remember { mutableStateOf("USD") }
    var convertAmount by remember { mutableStateOf("10000") }
    var convertQuote by remember { mutableStateOf<com.kabusim.app.data.ConversionQuote?>(null) }
    var convertFrozen by remember { mutableStateOf<Triple<String, String, String>?>(null) }
    var convertOp by remember { mutableStateOf<OperationJournal.Record?>(null) }
    var convertSourceAccount by remember { mutableStateOf("") }
    var convertSeq by remember { mutableIntStateOf(0) }
    var convertError by remember { mutableStateOf<String?>(null) }
    var converting by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var loadGeneration by remember { mutableIntStateOf(0) }
    var journalRevision by remember { mutableIntStateOf(0) }
    var retryOrder by remember(id) { mutableStateOf<OperationJournal.Record?>(null) }
    var remainderEstimate by remember { mutableStateOf<com.kabusim.app.data.RemainderEstimate?>(null) }
    var remainderInstrument by remember { mutableStateOf("") }
    var menuOpen by remember { mutableStateOf(false) }
    var recentOrders by remember { mutableStateOf<List<com.kabusim.app.data.Order>>(emptyList()) }
    var recentOrdersError by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()

    fun load() {
        val g = ++loadGeneration
        scope.launch {
            loading = true
            runCatching { AppGraph.api.account(id) }.onSuccess { if (g == loadGeneration) { detail = it; error = null } }.onFailure { if (g == loadGeneration) error = it.message ?: "口座を取得できません" }
            if (g == loadGeneration) loading = false
        }
    }
    fun resend(record: OperationJournal.Record) {
        if (busy) return
        busy = true
        error = null
        scope.launch {
            try {
                val result = OperationRetry.retry(context, id, record, AppGraph.api)
                if (result.ok) { load(); vm.refreshAll() }
                else error = result.message
                journalRevision++
            } finally {
                retryOrder = null
                busy = false
            }
        }
    }
    val summary = appState.accounts.firstOrNull { it.id == id }
    LaunchedEffect(id) { vm.select(id); detail = null; error = null }
    LaunchedEffect(id, summary) { load() }
    LaunchedEffect(id, ordersRevision) {
        runCatching { AppGraph.api.orders(id, limit = 3) }
            .onSuccess { recentOrders = it.orders.take(3); recentOrdersError = false }
            .onFailure { e ->
                if (e is CancellationException) throw e
                recentOrders = emptyList(); recentOrdersError = true
            }
    }

    LaunchedEffect(id, detail?.version) {
        if (convertFrozen != null && (convertSourceAccount != id || convertOp?.expectedVersion != detail?.version)) {
            convertSeq++; convertQuote = null; convertFrozen = null; convertOp = null; convertSourceAccount = ""
        }
        if (remainderEstimate != null && (remainderEstimate!!.accountId != id || remainderEstimate!!.expectedVersion != detail?.version)) {
            remainderEstimate = null; remainderInstrument = ""
        }
    }

    Column(Modifier.fillMaxSize()) {
        PageTopBar(
            title = detail?.name ?: "口座",
            subtitle = modeLabel(detail?.mode ?: "EASY"),
            onBack = { nav.popBackStack() },
            actions = {
                Box {
                    IconButton(onClick = { menuOpen = true }) { Icon(Icons.Outlined.MoreVert, contentDescription = "口座メニュー") }
                    DropdownMenu(expanded = menuOpen, onDismissRequest = { menuOpen = false }) {
                        DropdownMenuItem(text = { Text("ジャーナル") }, onClick = { menuOpen = false; nav.navigate("journal") })
                        DropdownMenuItem(text = { Text("設定") }, onClick = { menuOpen = false; nav.navigate("settings") })
                    }
                }
            },
        )
        LazyColumn(Modifier.weight(1f).fillMaxWidth().testTag("account-content"), contentPadding = PaddingValues(Spacing.lg), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
        if (loading && detail == null) item { Loading() }
        val unresolved = if (journalRevision >= 0) OperationJournal.listUnresolved(context, id) else emptyList()
        if (unresolved.isNotEmpty()) item {
            AppCard {
                Text("未完了の操作があります", style = MaterialTheme.typography.titleMedium)
                unresolved.forEach { op ->
                    val command = remember(op.id) { storedOrderCommand(op) }
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                        Text(when (op.scope) {
                            "deposit" -> "入金"; "remainder" -> "端株売却"
                            "order" -> command?.let { input ->
                                val rows = storedOrderDetails(input)
                                val summary = rows.filter { it.first in listOf("売買", "金額", "数量", "指値", "逆指値") }.map { it.second }
                                (listOf(input.instrumentId) + summary).joinToString(" · ")
                            } ?: "注文"
                            "convert" -> "両替"; "transfer" -> "口座移行"; else -> op.scope
                        }, Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium)
                        QuietButton(if (op.scope == "order") "注文を見る" else "再試行", enabled = !busy) {
                            if (op.scope == "order") retryOrder = op else resend(op)
                        }
                    }
                }
            }
        }
        error?.let { item { ErrorBox(it) } }
        detail?.let { d ->
            item {
                Surface(color = MaterialTheme.colorScheme.primaryContainer, contentColor = MaterialTheme.colorScheme.onPrimaryContainer, shape = MaterialTheme.shapes.extraLarge) {
                    Column(Modifier.fillMaxWidth().padding(Spacing.xl), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text("総資産", style = MaterialTheme.typography.labelLarge)
                            Text(money(d.totalAssetsJpy), style = MaterialTheme.typography.displaySmallEmphasized, maxLines = 1)
                            Surface(color = MaterialTheme.colorScheme.surfaceContainerLowest, shape = CircleShape) {
                                GainText(d.investmentPnlJpy, Modifier.padding(horizontal = 10.dp, vertical = 4.dp),
                                    text = "損益 ${signedMoney(d.investmentPnlJpy)}（${percent(d.returnPercent)}）・入出金除く", style = MaterialTheme.typography.labelLarge)
                            }
                        }
                        val cashJpy = d.cash.fold(BigDecimal.ZERO) { acc, c -> acc + numeric(c.valueJpy) }
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.lg)) {
                            Figure("株式", money(d.holdingsValueJpy), Modifier.weight(1f))
                            Figure("現金", money(cashJpy.toPlainString()), Modifier.weight(1f),
                                sub = if (numeric(d.reservedCashJpy) != BigDecimal.ZERO) "拘束 ${money(d.reservedCashJpy)}" else null)
                            Figure("元本", money(d.fundingJpy), Modifier.weight(1f))
                        }
                        if (numeric(d.marginEquityJpy) != BigDecimal.ZERO || d.cash.any { it.currency == "USD" }) Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.lg)) {
                            if (numeric(d.marginEquityJpy) != BigDecimal.ZERO) Figure("信用純資産", money(d.marginEquityJpy), Modifier.weight(1f))
                            d.cash.firstOrNull { it.currency == "USD" }?.let { Figure("USD現金", money(it.amount, "USD"), Modifier.weight(1f), sub = "${money(it.valueJpy)}相当") }
                        }
                    }
                }
            }
            item {
                // Account actions as an expressive button group, right under
                // the balance they change.
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    listOf(
                        Triple("入金", Icons.Outlined.AddCard) { depositOpen = true },
                        Triple("両替", Icons.Outlined.CurrencyExchange) { convertOpen = true },
                        Triple("移行", Icons.Outlined.SwapHoriz) { nav.navigate("transfer/$id") },
                        Triple("モード", Icons.Outlined.Tune) { modeOpen = true },
                    ).forEach { (label, icon, action) ->
                        FilledTonalButton(onClick = action, shapes = ButtonDefaults.shapes(), modifier = Modifier.weight(1f).heightIn(min = 64.dp),
                            contentPadding = PaddingValues(horizontal = 4.dp, vertical = 8.dp)) {
                            Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Icon(icon, contentDescription = null, modifier = Modifier.size(20.dp))
                                Text(label, style = MaterialTheme.typography.labelMedium, maxLines = 1)
                            }
                        }
                    }
                }
            }
            if (d.marginCall.callStatus == "CALL") item { ErrorBox("追証。期限 ${timeLong(d.marginCall.callDeadline)}。返済または入金してください。") }
            if (numeric(d.negativeEquityJpy) > BigDecimal.ZERO) item { ErrorBox("不足金 ${money(d.negativeEquityJpy)}") }
            if (d.valuation.fallbackUsed) item { Text(d.valuation.fallbackNote ?: "一部の評価に取得原価を使用しています。", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
            item { Box(Modifier.padding(top = Spacing.sm)) { SectionHead("保有銘柄", "${d.holdings.size}銘柄 · 評価 ${timeShort(d.valuation.asOf)}") } }
            if (d.holdings.isEmpty()) item { EmptyText("マーケットで銘柄を選ぶと、ここに保有が並びます") }
            if (d.holdings.isNotEmpty()) item {
                GroupedList(
                    d.holdings,
                    onClick = { h -> vm.select(id); nav.navigate("instrument/${h.instrumentId}") },
                    supporting = { h ->
                        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text("${h.symbol} · ${quantity(h.quantity)}株 · 平均 ${priceMoney(h.avgCost, h.currency)}", maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis)
                            h.sinceTransferPnlJpy?.let { Text("移行後 ${signedMoney(it)}", color = MaterialTheme.colorScheme.primary) }
                        }
                    },
                    trailing = { h ->
                        Column(horizontalAlignment = Alignment.End) {
                            Text(money(h.marketValueJpy), style = MaterialTheme.typography.titleSmallEmphasized, color = MaterialTheme.colorScheme.onSurface)
                            GainText(h.unrealizedJpy, style = MaterialTheme.typography.labelMedium)
                                if (h.fractionalRemainder != "0" && h.fractionalRemainder != "0.0") {
                                    TextButton(onClick = {
                                        scope.launch {
                                            busy = true
                                            runCatching { AppGraph.api.remainderEstimate(id, h.instrumentId) }
                                                .onSuccess { remainderEstimate = it; remainderInstrument = h.instrumentId; error = null }
                                                .onFailure { error = it.message }
                                            busy = false
                                        }
                                    }, contentPadding = PaddingValues(horizontal = 4.dp)) { Text("端株を売却", style = MaterialTheme.typography.labelMedium) }
                                }
                        }
                    },
                ) { h -> Text(h.name.ifBlank { h.symbol }, maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis) }
            }
            if (d.mode == "FULL" || d.marginPositions.isNotEmpty()) {
                item { Box(Modifier.padding(top = Spacing.sm)) { SectionHead("信用建玉", d.marginGroups.joinToString(" · ") { g -> "${if (g.market == "JP") "日本" else "米国"} 維持率 ${g.maintenanceRatio ?: "—"}%" }.ifBlank { "${d.marginPositions.size}建玉" }) } }
                if (d.marginPositions.isEmpty()) item { EmptyText("建玉はありません") }
                else item {
                    GroupedList(
                        d.marginPositions,
                        onClick = { p ->
                            vm.select(id)
                            nav.navigate("instrument/${android.net.Uri.encode(p.instrumentId)}?repay=${android.net.Uri.encode(p.id)}")
                        },
                        leading = { p -> Pill(if (p.side == "SHORT") "売建" else "買建") },
                        supporting = { p -> Text("${quantity(p.quantity)}株 · 建単価 ${priceMoney(p.entryPrice, p.currency)} · 保証金 ${money(p.depositJpy)}", maxLines = 2) },
                        trailing = { p ->
                            Column(horizontalAlignment = Alignment.End) {
                                GainText(p.unrealizedJpy, style = MaterialTheme.typography.titleSmallEmphasized)
                                Text("返済へ", style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.primary)
                            }
                        },
                    ) { p -> Text(p.name.ifBlank { p.symbol }, maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis) }
                }
            }
            if (recentOrders.isNotEmpty() || recentOrdersError) {
                item {
                    Row(Modifier.fillMaxWidth().padding(top = Spacing.sm), verticalAlignment = Alignment.CenterVertically) {
                        Text("最近の注文", style = MaterialTheme.typography.titleMediumEmphasized, modifier = Modifier.weight(1f))
                        TextButton({ nav.navigate("orders") }) { Text("すべて") }
                    }
                }
                if (recentOrdersError) item { Text("最近の注文を取得できません", style = MaterialTheme.typography.bodySmall) }
                else item {
                    GroupedList(
                        recentOrders,
                        onClick = { order -> nav.navigate("order/${order.id}") },
                        leading = { order ->
                            SidePill(orderIntentLabel(order.product, order.side, order.effect), order.side == "BUY")
                        },
                        supporting = { order -> Text("${statusLabel(order.status)} · ${quantity(order.quantity)}株 · ${timeShort(order.createdAt)}") },
                    ) { order -> Text(order.name.ifBlank { order.symbol }, maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis) }
                }
            }
            if (isDetailUi) item {
                AppCard {
                    SectionHead("詳細")
                    Text("評価 ${timeShort(d.valuation.asOf)} · ${d.valuation.quoteSource}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    Text("拘束 ${money(d.reservedCashJpy)} · ルール ${d.ruleVersion}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
        }
    }
    }

    retryOrder?.let { record ->
        val command = remember(record.id) { storedOrderCommand(record) }
        AlertDialog(
            onDismissRequest = { if (!busy) retryOrder = null },
            title = { Text("未確認の注文") },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    if (command != null) {
                        Text(command.instrumentId)
                        storedOrderDetails(command).forEach { (label, value) -> InfoRow(label, value) }
                    }
                    Text("未受付の場合は注文が実行されます。")
                }
            },
            dismissButton = { TextButton(enabled = !busy, onClick = { retryOrder = null }) { Text("戻る") } },
            confirmButton = { TextButton(enabled = !busy && command != null, onClick = { resend(record) }) {
                Text(if (busy) "送信中…" else "同じ注文を再送")
            } },
        )
    }

    if (convertOpen && detail != null) {
        AlertDialog(onDismissRequest = { if (!converting) { convertSeq++; busy = false; convertOpen = false; convertQuote = null; convertFrozen = null; convertOp = null; convertSourceAccount = "" } }, title = { Text("両替") }, text = {
            Column(Modifier.verticalScroll(rememberScrollState()).imePadding(), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
                SingleChoiceSegments(
                    value = convertFrom,
                    options = listOf("JPY" to "円", "USD" to "USD"),
                    enabled = !converting,
                ) { c ->
                    convertFrom = c; convertTo = if (c == "JPY") "USD" else "JPY"
                    convertSeq++; busy = false; convertQuote = null; convertFrozen = null; convertOp = null; convertSourceAccount = ""
                }
                Text("→ $convertTo（仲値 ± 0.25円）", style = MaterialTheme.typography.bodySmall)
                OutlinedTextField(convertAmount, { convertAmount = it; convertSeq++; busy = false; convertQuote = null; convertFrozen = null; convertOp = null; convertSourceAccount = "" }, enabled = !converting, label = { Text("金額") }, singleLine = true)
                convertQuote?.let { q ->
                    Text("概算受取（確定時レート） ${money(q.toAmount, q.toCurrency)}", style = MaterialTheme.typography.titleMedium)
                    Text("レート ${q.rate} · スプレッド ${money(q.spreadJpy)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                convertError?.let { ErrorBox(it) }
            }
        }, confirmButton = { TextButton(enabled = !busy, onClick = {
            busy = true; convertError = null
            scope.launch {
                var requestSeq = convertSeq
                var attempted: OperationJournal.Record? = null
                runCatching {
                    val frozen = convertFrozen
                    if (convertQuote == null || frozen == null) {
                        val requestedFrom = convertFrom
                        val requestedTo = convertTo
                        val requestedAmount = convertAmount
                        val seq = ++convertSeq
                        requestSeq = seq
                        val q = AppGraph.api.conversionQuote(requestedFrom, requestedTo, requestedAmount)
                        if (seq == convertSeq && requestedFrom == convertFrom && requestedTo == convertTo && requestedAmount == convertAmount) {
                            convertQuote = q
                            convertFrozen = Triple(requestedFrom, requestedTo, requestedAmount)
                            convertOp = null
                            convertSourceAccount = id
                        }

                    } else {
                        converting = true
                        val op = convertOp ?: OperationJournal.begin(context, "convert", id,
                            mapOf("fromCurrency" to frozen.first, "toCurrency" to frozen.second, "amount" to frozen.third,
                                "expectedVersion" to detail?.version), detail?.version)
                        convertOp = op
                        attempted = op
                        AppGraph.api.convert(id, frozen.first, frozen.second, frozen.third, op.key)
                        OperationJournal.complete(context, op)
                        convertOpen = false; convertQuote = null; convertFrozen = null; convertOp = null; load(); vm.refreshAll()
                    }
                }.onFailure { e ->
                    if (e is kotlinx.coroutines.CancellationException) throw e
                    attempted?.let { OperationJournal.markUnknown(context, it); journalRevision++ }
                    if (requestSeq == convertSeq || converting) convertError = e.message
                }
                if (requestSeq == convertSeq || converting) busy = false
                converting = false
            }
        }) { Text(if (converting) "両替中…" else if (convertQuote == null) "確認" else "両替する") } }, dismissButton = { TextButton(enabled = !converting, onClick = { convertSeq++; busy = false; convertOpen = false; convertQuote = null; convertFrozen = null; convertOp = null; convertSourceAccount = "" }) { Text("閉じる") } })
    }

    if (depositOpen && detail != null) {
        var amount by remember { mutableStateOf("100000") }
        var currency by remember { mutableStateOf("JPY") }
        var localError by remember { mutableStateOf<String?>(null) }
        AlertDialog(onDismissRequest = { depositOpen = false }, title = { Text("入金") }, text = {
            Column(Modifier.verticalScroll(rememberScrollState()).imePadding(), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
                SingleChoiceSegments(currency, listOf("JPY" to "円", "USD" to "USD")) { currency = it }
                OutlinedTextField(amount, { amount = it }, label = { Text("金額") }, singleLine = true)
                localError?.let { ErrorBox(it) }
            }
        }, confirmButton = { TextButton(enabled = !busy, onClick = {
            busy = true
            scope.launch {
                val op = OperationJournal.begin(context, "deposit", id,
                    mapOf("currency" to currency, "amount" to amount, "expectedVersion" to detail?.version), detail?.version)
                runCatching { AppGraph.api.deposit(id, currency, amount, op.key) }
                    .onSuccess { OperationJournal.complete(context, op); depositOpen = false; load(); vm.refreshAll() }
                    .onFailure { e -> OperationJournal.markUnknown(context, op); journalRevision++; localError = e.message }
                busy = false
            }
        }) { Text(if (busy) "入金中…" else "入金") } }, dismissButton = { TextButton(onClick = { depositOpen = false }) { Text("閉じる") } })
    }
    remainderEstimate?.let { est ->
        AlertDialog(onDismissRequest = { remainderEstimate = null }, title = { Text("端株を売却") }, text = {
            Column(verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                Text("${detail?.takeIf { it.id == est.accountId }?.name ?: est.accountId} · ${est.symbol.ifBlank { est.instrumentId }}")
                Text("数量 ${quantity(est.quantity)} @ ${number(est.price)} ${est.currency}")
                Text("売却額 ${money(est.amountJpy)} · 手数料 ${money(est.feesNative, est.currency)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                Text("受取 ${money(est.proceedsJpy)}", style = MaterialTheme.typography.titleMedium)
                Text("価格時刻 ${timeShort(est.priceTime)}", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                if (est.reasons.isNotEmpty()) Text(est.reasons.joinToString(" / "), color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall)
            }
        }, confirmButton = { TextButton(enabled = est.canSubmit && !busy && est.accountId == id && est.expectedVersion == detail?.version, onClick = {
            if (est.accountId != id || est.expectedVersion != detail?.version) { remainderEstimate = null; return@TextButton }
            busy = true
            scope.launch {
                val payload = mapOf("instrumentId" to remainderInstrument, "quantity" to est.quantity,
                    "price" to est.price, "expectedVersion" to est.expectedVersion)
                val op = OperationJournal.begin(context, "remainder", id, payload, est.expectedVersion)
                runCatching { AppGraph.api.sellRemainder(id, remainderInstrument, op.key, est.quantity, est.price, est.expectedVersion) }
                    .onSuccess { OperationJournal.complete(context, op); remainderEstimate = null; load(); vm.refreshAll() }
                    .onFailure { e -> OperationJournal.markUnknown(context, op); journalRevision++; error = e.message }
                busy = false
            }
        }) { Text(if (busy) "売却中…" else "売却") } }, dismissButton = { TextButton(onClick = { remainderEstimate = null }) { Text("閉じる") } })
    }

    if (modeOpen && detail != null) {
        AlertDialog(onDismissRequest = { modeOpen = false }, title = { Text("モード変更") }, text = { Text("既存注文・建玉は発注時のルールを保ちます。新しい注文だけ変更後のルールになります。") },
            confirmButton = { TextButton(onClick = {
                modeOpen = false
                scope.launch { runCatching { AppGraph.api.patchAccount(id, mapOf("mode" to if (detail?.mode == "EASY") "FULL" else "EASY")) }.onSuccess { load(); vm.refreshAll() }.onFailure { error = it.message } }
            }) { Text(if (detail?.mode == "EASY") "本格へ" else "かんたんへ") } },
            dismissButton = { TextButton(onClick = { modeOpen = false }) { Text("閉じる") } })
    }
}

private val receiptGson = Gson()

private fun storedOrderCommand(record: OperationJournal.Record): OrderInput? {
    if (record.scope != "order") return null
    return runCatching { receiptGson.fromJson(record.payloadJson, OrderInput::class.java) }.getOrNull()
}
