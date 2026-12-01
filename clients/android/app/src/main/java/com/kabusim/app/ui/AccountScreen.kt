package com.kabusim.app.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.navigation.NavController
import com.kabusim.app.AppGraph
import com.kabusim.app.data.AccountDetail
import com.kabusim.app.data.OperationJournal
import com.kabusim.app.data.OperationRetry
import kotlinx.coroutines.launch
import java.math.BigDecimal

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun AccountScreen(vm: AppViewModel, id: String, nav: NavController) {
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
    var busy by remember { mutableStateOf(false) }
    var loadGeneration by remember { mutableIntStateOf(0) }
    var journalRevision by remember { mutableIntStateOf(0) }
    var remainderEstimate by remember { mutableStateOf<com.kabusim.app.data.RemainderEstimate?>(null) }
    var remainderInstrument by remember { mutableStateOf("") }
    var menuOpen by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()

    fun load() {
        val g = ++loadGeneration
        scope.launch {
            loading = true
            runCatching { AppGraph.api.account(id) }.onSuccess { if (g == loadGeneration) { detail = it; error = null } }.onFailure { if (g == loadGeneration) error = it.message ?: "口座を取得できません" }
            if (g == loadGeneration) loading = false
        }
    }
    LaunchedEffect(id) { detail = null; error = null; load() }

    LaunchedEffect(id, detail?.version) {
        if (convertFrozen != null && (convertSourceAccount != id || convertOp?.expectedVersion != detail?.version)) {
            convertSeq++; convertQuote = null; convertFrozen = null; convertOp = null; convertSourceAccount = ""
        }
        if (remainderEstimate != null && (remainderEstimate!!.accountId != id || remainderEstimate!!.expectedVersion != detail?.version)) {
            remainderEstimate = null; remainderInstrument = ""
        }
    }

    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(Spacing.lg), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
        item {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    QuietButton("ホーム") { nav.popBackStack() }
                    Text(detail?.name ?: "口座", style = MaterialTheme.typography.titleLarge, maxLines = 1)
                    Text(modeLabel(detail?.mode ?: "EASY"), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                Box {
                    IconButton(onClick = { menuOpen = true }) { Icon(Icons.Outlined.MoreVert, contentDescription = "口座メニュー") }
                    DropdownMenu(expanded = menuOpen, onDismissRequest = { menuOpen = false }) {
                        DropdownMenuItem(text = { Text("ジャーナル") }, onClick = { menuOpen = false; nav.navigate("journal") })
                        DropdownMenuItem(text = { Text("設定") }, onClick = { menuOpen = false; nav.navigate("settings") })
                    }
                }
            }
        }
        if (loading && detail == null) item { Loading() }
        val unresolved = if (journalRevision >= 0) OperationJournal.listUnresolved(context, id) else emptyList()
        if (unresolved.isNotEmpty()) item {
            AppCard {
                Text("未完了の操作があります", style = MaterialTheme.typography.titleMedium)
                unresolved.forEach { op ->
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                        Text(when (op.scope) {
                            "deposit" -> "入金"; "remainder" -> "端株売却"; "order" -> "注文"
                            "convert" -> "両替"; "transfer" -> "口座移行"; else -> op.scope
                        }, Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium)
                        QuietButton("再試行", enabled = !busy) {
                            busy = true
                            scope.launch {
                                val result = OperationRetry.retry(context, id, op, AppGraph.api)
                                if (!result.ok) error = result.message
                                busy = false
                                load(); vm.refreshAll()
                            }
                        }
                    }
                }
            }
        }
        error?.let { item { ErrorBox(it) } }
        detail?.let { d ->
            item {
                AppCard {
                    Text("総資産", style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    Text(money(d.totalAssetsJpy), style = MaterialTheme.typography.headlineMedium)
                    Row(horizontalArrangement = Arrangement.spacedBy(Spacing.md)) {
                        GainText(d.investmentPnlJpy, text = signedMoney(d.investmentPnlJpy))
                        GainText(d.returnPercent, text = percent(d.returnPercent))
                    }
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(Spacing.lg),
                        verticalArrangement = Arrangement.spacedBy(Spacing.sm),
                    ) {
                        Column { Text("現物", style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant); Text(money(d.holdingsValueJpy), style = MaterialTheme.typography.bodyMedium) }
                        Column { Text("信用", style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant); Text(money(d.marginEquityJpy), style = MaterialTheme.typography.bodyMedium) }
                        Column { Text("拘束", style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant); Text(money(d.reservedCashJpy), style = MaterialTheme.typography.bodyMedium) }
                    }
                    d.cash.forEach { c ->
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md)) {
                            Text(c.currency, Modifier.weight(1f), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                            Text(money(c.amount, c.currency), style = MaterialTheme.typography.bodyMedium)
                        }
                    }
                }
            }
            if (d.marginCall.callStatus == "CALL") item { ErrorBox("追証。期限 ${timeLong(d.marginCall.callDeadline)}。返済または入金してください。") }
            if (numeric(d.negativeEquityJpy) > BigDecimal.ZERO) item { ErrorBox("不足金 ${money(d.negativeEquityJpy)}") }
            if (d.valuation.fallbackUsed) item { Text(d.valuation.fallbackNote ?: "一部の評価に取得原価を使用しています。", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
            item { SectionHead("現物", "${d.holdings.size}銘柄") }
            if (d.holdings.isEmpty()) item { AppCard { EmptyText("保有なし") } }
            items(d.holdings, key = { it.id }) { h ->
                AppCard(Modifier.clickable { nav.navigate("instrument/${h.instrumentId}") }) {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md)) {
                        Column(Modifier.weight(1f)) {
                            Text("${h.symbol}  ${quantity(h.quantity)}", style = MaterialTheme.typography.titleMedium)
                            Text(h.name, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis)
                        }
                        Column(horizontalAlignment = Alignment.End) {
                            Text(money(h.marketValueJpy), style = MaterialTheme.typography.titleMedium)
                            GainText(h.unrealizedJpy)
                        }
                    }
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                        Text("平均 ${number(h.avgCost)}", style = MaterialTheme.typography.bodySmall)
                        Text("現在 ${number(h.price)}", style = MaterialTheme.typography.bodySmall)
                    }
                    h.sinceTransferPnlJpy?.let { Text("移行後 ${money(it)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.primary) }
                    if (h.fractionalRemainder != "0" && h.fractionalRemainder != "0.0") {
                        QuietButton("端株を売却") {
                            scope.launch {
                                busy = true
                                runCatching { AppGraph.api.remainderEstimate(id, h.instrumentId) }
                                    .onSuccess { remainderEstimate = it; remainderInstrument = h.instrumentId; error = null }
                                    .onFailure { error = it.message }
                                busy = false
                            }
                        }
                    }
                }
            }
            item {
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                    QuietButton("入金") { depositOpen = true }
                    QuietButton("両替") { convertOpen = true }
                    QuietButton("移行") { nav.navigate("transfer/$id") }
                    QuietButton("モード") { modeOpen = true }
                }
            }
            item { SectionHead("信用", "${d.marginPositions.size}建玉") }
            if (d.marginPositions.isEmpty()) item { AppCard { EmptyText("建玉なし") } }
            items(d.marginPositions, key = { it.id }) { p ->
                AppCard(Modifier.clickable { nav.navigate("instrument/${p.instrumentId}") }) {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                        Row(Modifier.weight(1f), horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) { Text(p.symbol, style = MaterialTheme.typography.titleMedium); Pill(if (p.side == "SHORT") "売建" else "買建") }
                        GainText(p.unrealizedJpy)
                    }
                    Text("${quantity(p.quantity)} @ ${number(p.entryPrice)} · 保証金 ${money(p.depositJpy)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    Text("維持率 ${p.maintenanceRatio ?: "—"}% · 返済へ", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.primary)
                    p.sinceTransferPnlJpy?.let { Text("移行後 ${money(it)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.primary) }
                }
            }
            if (isDetailUi) item {
                AppCard {
                    SectionHead("詳細")
                    Text("評価 ${timeShort(d.valuation.asOf)} · ${d.valuation.quoteSource}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    Text("拘束 ${money(d.reservedCashJpy)} · ルール ${d.ruleVersion}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
            item {
                AppCard {
                    SectionHead("成績")
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(Spacing.xl), verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                        Column { Text("運用損益", style = MaterialTheme.typography.labelSmall); GainText(d.investmentPnlJpy) }
                        Column { Text("収益率", style = MaterialTheme.typography.labelSmall); GainText(d.returnPercent, text = percent(d.returnPercent)) }
                        Column { Text("元本", style = MaterialTheme.typography.labelSmall); Text(money(d.fundingJpy), style = MaterialTheme.typography.bodyMedium) }
                    }
                }
            }
        }
    }

    if (convertOpen && detail != null) {
        AlertDialog(onDismissRequest = { convertSeq++; convertOpen = false; convertQuote = null; convertFrozen = null; convertOp = null; convertSourceAccount = "" }, title = { Text("両替") }, text = {
            Column(Modifier.verticalScroll(rememberScrollState()).imePadding(), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
                SingleChoiceSegments(
                    value = convertFrom,
                    options = listOf("JPY" to "円", "USD" to "USD"),
                ) { c ->
                    convertFrom = c; convertTo = if (c == "JPY") "USD" else "JPY"
                    convertSeq++; busy = false; convertQuote = null; convertFrozen = null; convertOp = null; convertSourceAccount = ""
                }
                Text("→ $convertTo（仲値 ± 0.25円）", style = MaterialTheme.typography.bodySmall)
                OutlinedTextField(convertAmount, { convertAmount = it; convertSeq++; busy = false; convertQuote = null; convertFrozen = null; convertOp = null; convertSourceAccount = "" }, label = { Text("金額") }, singleLine = true)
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
                        val op = convertOp ?: OperationJournal.begin(context, "convert", id,
                            mapOf("fromCurrency" to frozen.first, "toCurrency" to frozen.second, "amount" to frozen.third,
                                "expectedVersion" to detail?.version), detail?.version)
                        convertOp = op
                        AppGraph.api.convert(id, frozen.first, frozen.second, frozen.third, op.key)
                        OperationJournal.complete(context, op)
                        convertOpen = false; convertQuote = null; convertFrozen = null; convertOp = null; load(); vm.refreshAll()
                    }
                }.onFailure { e -> convertOp?.let { OperationJournal.markUnknown(context, it); journalRevision++ }; convertError = e.message }
                if (requestSeq == convertSeq) busy = false
            }
        }) { Text(if (convertQuote == null) "確認" else if (busy) "両替中…" else "両替する") } }, dismissButton = { TextButton(onClick = { convertSeq++; busy = false; convertOpen = false; convertQuote = null; convertFrozen = null; convertOp = null; convertSourceAccount = "" }) { Text("閉じる") } })
    }

    if (depositOpen && detail != null) {
        var amount by remember { mutableStateOf("100000") }
        var currency by remember { mutableStateOf("JPY") }
        var localError by remember { mutableStateOf<String?>(null) }
        AlertDialog(onDismissRequest = { depositOpen = false }, title = { Text("入金") }, text = {
            Column(Modifier.verticalScroll(rememberScrollState()).imePadding(), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
                SingleChoiceSegmentedButtonRow { listOf("JPY", "USD").forEachIndexed { i, c -> SegmentedButton(selected = currency == c, onClick = { currency = c }, shape = SegmentedButtonDefaults.itemShape(i, 2)) { Text(c) } } }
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
