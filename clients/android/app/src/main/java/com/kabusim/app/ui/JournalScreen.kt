package com.kabusim.app.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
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
import com.kabusim.app.data.AccountSummary
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

@Composable
fun JournalScreen(vm: AppViewModel, state: AppUiState, nav: NavController) {
    key(state.email, state.selected?.id) { AccountJournal(vm, state.selected, nav) }
}

@Composable
private fun AccountJournal(vm: AppViewModel, account: AccountSummary?, nav: NavController) {
    val accountId = account?.id.orEmpty()
    val view = remember { AppGraph.store.views() }
    var notes by remember { mutableStateOf<List<JournalNote>>(emptyList()) }
    var body by remember { mutableStateOf(view.read("account-note", accountId).orEmpty()) }
    var error by remember { mutableStateOf<String?>(null) }
    var saving by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    LaunchedEffect(accountId) {
        if (accountId.isBlank()) return@LaunchedEffect
        try {
            notes = (notes + AppGraph.api.journal(accountId).notes).distinctBy { it.id }
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            error = "メモを取得できません"
        }
    }
    Column(Modifier.fillMaxSize()) {
        LazyColumn(Modifier.weight(1f).fillMaxWidth(), contentPadding = PaddingValues(start = Spacing.lg, end = Spacing.lg, top = Spacing.sm, bottom = Spacing.xl), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
        item {
            Column(Modifier.padding(top = Spacing.sm)) {
                Text("メモ", style = MaterialTheme.typography.headlineSmallEmphasized)
                Text("${account?.name ?: "口座未選択"} · ${notes.size}件", style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
        error?.let { item { ErrorBox(it) } }
        item {
            AppCard {
                OutlinedTextField(body, {
                    body = it
                    view.write(it, "account-note", accountId)
                }, label = { Text("メモ") }, placeholder = { Text("相場観・反省点など（140文字まで）") }, modifier = Modifier.fillMaxWidth(), enabled = account != null)
                Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    AppButton("保存", {
                        val submitted = body
                        saving = true
                        scope.launch {
                            try {
                                val saved = AppGraph.api.addJournal(accountId, "", "", submitted.trim())
                                notes = listOf(saved) + notes.filter { it.id != saved.id }
                                if (body == submitted) {
                                    body = ""
                                    view.write(null, "account-note", accountId)
                                }
                                error = null
                            } catch (e: CancellationException) {
                                throw e
                            } catch (_: Exception) {
                                error = "メモを保存できません"
                            } finally {
                                saving = false
                            }
                        }
                    }, enabled = account != null && body.isNotBlank() && !saving)
                }
            }
        }
        if (notes.isEmpty() && error == null) item { EmptyText("メモはありません。銘柄や注文の画面からも残せます") }
        items(notes, key = { it.id }) { n ->
            AppCard {
                Text(n.body, style = MaterialTheme.typography.bodyLarge)
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                    Text(timeShort(n.createdAt), Modifier.weight(1f), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    if (n.orderId.isNotBlank()) QuietButton("注文") { nav.navigate("order/${n.orderId}") }
                    if (n.instrumentId.isNotBlank()) QuietButton("銘柄") { vm.select(n.accountId); nav.navigate("instrument/${n.instrumentId}") }
                }
            }
        }
    }
    }
}
