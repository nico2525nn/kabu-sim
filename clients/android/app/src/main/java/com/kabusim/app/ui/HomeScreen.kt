package com.kabusim.app.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.MoreVert
import androidx.compose.material.icons.outlined.Notifications
import androidx.compose.material.icons.outlined.Settings
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.navigation.NavController
import com.kabusim.app.AppGraph
import com.kabusim.app.data.AccountSummary
import kotlinx.coroutines.launch
import java.math.BigDecimal

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun HomeScreen(vm: AppViewModel, state: AppUiState, nav: NavController) {
    var createOpen by remember { mutableStateOf(false) }
    var menuOpen by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val total = state.accounts.fold(BigDecimal.ZERO) { acc, a -> acc + numeric(a.totalAssetsJpy) }
    val funding = state.accounts.fold(BigDecimal.ZERO) { acc, a -> acc + numeric(a.fundingJpy) }
    LaunchedEffect(Unit) { if (state.accounts.isEmpty()) vm.refreshAll() }

    Scaffold(
        contentWindowInsets = WindowInsets(0, 0, 0, 0),
        topBar = {
            TopAppBar(
                title = { Column { Text("ホーム", style = MaterialTheme.typography.titleLarge); Text("全口座", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) } },
                actions = {
                    IconButton(onClick = { nav.navigate("notifications") }) {
                        Icon(Icons.Outlined.Notifications, contentDescription = "通知")
                    }
                    IconButton(onClick = { menuOpen = true }) { Icon(Icons.Outlined.MoreVert, contentDescription = "メニュー") }
                    DropdownMenu(expanded = menuOpen, onDismissRequest = { menuOpen = false }) {
                        DropdownMenuItem(text = { Text("口座を追加") }, leadingIcon = { Icon(Icons.Outlined.Add, null) }, onClick = { menuOpen = false; createOpen = true })
                        DropdownMenuItem(text = { Text("設定") }, leadingIcon = { Icon(Icons.Outlined.Settings, null) }, onClick = { menuOpen = false; nav.navigate("settings") })
                    }
                },
                windowInsets = WindowInsets(0, 0, 0, 0),
            )
        },
    ) { padding ->
        LazyColumn(Modifier.fillMaxSize().padding(padding), contentPadding = PaddingValues(vertical = Spacing.sm), verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
            item {
                Column(Modifier.fillMaxWidth().padding(horizontal = Spacing.lg, vertical = Spacing.md)) {
                    Text("総資産", style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    Text(money(total.toPlainString()), style = MaterialTheme.typography.headlineLarge)
                    val pnl = total - funding
                    Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm), verticalAlignment = Alignment.CenterVertically) {
                        GainText(pnl.toPlainString(), style = MaterialTheme.typography.bodyMedium)
                        Text("入出金除く", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                }
            }
            items(state.accounts, key = { it.id }) { account -> AccountRow(account, selected = state.selected?.id == account.id) {
                vm.select(account.id); nav.navigate("account/${account.id}")
            } }
            if (state.error != null) item {
                Column(Modifier.fillMaxWidth().padding(horizontal = Spacing.lg)) { ErrorBox(state.error) }
            }
        }
    }
    if (createOpen) {
        var name by remember { mutableStateOf("") }
        var mode by remember { mutableStateOf("EASY") }
        var funds by remember { mutableStateOf("2000000") }
        var busy by remember { mutableStateOf(false) }
        var error by remember { mutableStateOf<String?>(null) }
        AlertDialog(
            onDismissRequest = { if (!busy) createOpen = false },
            title = { Text("口座を追加") },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState()).imePadding(), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
                    OutlinedTextField(name, { name = it }, label = { Text("名前") }, singleLine = true)
                    SingleChoiceSegmentedButtonRow(Modifier.fillMaxWidth()) {
                        listOf("EASY" to "かんたん", "FULL" to "本格").forEachIndexed { index, option ->
                            SegmentedButton(selected = mode == option.first, onClick = { mode = option.first }, shape = SegmentedButtonDefaults.itemShape(index, 2)) { Text(option.second) }
                        }
                    }
                    OutlinedTextField(funds, { funds = it }, label = { Text("初期資金") }, singleLine = true)
                    if (error != null) ErrorBox(error!!)
                }
            },
            confirmButton = {
                TextButton(enabled = !busy, onClick = {
                    busy = true; error = null
                    scope.launch {
                        runCatching { AppGraph.api.createAccount(name.ifBlank { "口座" }, mode, funds) }
                            .onSuccess { created -> createOpen = false; vm.select(created.account.id); vm.refreshAll(); nav.navigate("account/${created.account.id}") }
                            .onFailure { error = it.message ?: "作成できません" }
                        busy = false
                    }
                }) { Text(if (busy) "作成中…" else "作成") }
            },
            dismissButton = { TextButton(onClick = { createOpen = false }) { Text("閉じる") } },
        )
    }
}

@Composable
private fun AccountRow(account: AccountSummary, selected: Boolean, onClick: () -> Unit) {
    ListItem(
        headlineContent = { Text(account.name, maxLines = 1, overflow = TextOverflow.Ellipsis) },
        supportingContent = {
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Spacing.sm),
                verticalArrangement = Arrangement.spacedBy(Spacing.xs),
            ) {
                Text(modeLabel(account.mode))
                Text("${account.holdingsCount}銘柄")
                GainText(account.investmentPnlJpy, text = "損益 ${signedMoney(account.investmentPnlJpy)}", style = MaterialTheme.typography.bodySmall)
                if (account.marginCall.callStatus == "CALL") Text("追証", color = MaterialTheme.colorScheme.error)
            }
        },
        trailingContent = {
            Column(Modifier.widthIn(max = 152.dp), horizontalAlignment = Alignment.End) {
                Text(money(account.totalAssetsJpy), style = MaterialTheme.typography.titleMedium, textAlign = androidx.compose.ui.text.style.TextAlign.End)
                Text(account.returnPercent?.let { "収益 $it%" } ?: "収益 —", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        },
        modifier = Modifier.fillMaxWidth().clickable(onClick = onClick),
        tonalElevation = if (selected) 1.dp else 0.dp,
    )
    androidx.compose.material3.HorizontalDivider()
}
