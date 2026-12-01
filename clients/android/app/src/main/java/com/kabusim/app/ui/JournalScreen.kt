package com.kabusim.app.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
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
import androidx.navigation.NavController
import com.kabusim.app.AppGraph
import com.kabusim.app.data.JournalNote
import kotlinx.coroutines.launch

@Composable
fun JournalScreen(vm: AppViewModel, state: AppUiState, nav: NavController) {
    var notes by remember { mutableStateOf<List<JournalNote>>(emptyList()) }
    var body by remember { mutableStateOf("") }
    var error by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    val account = state.selected
    fun load() { account?.let { a -> scope.launch { runCatching { AppGraph.api.journal(a.id) }.onSuccess { notes = it.notes }.onFailure { error = it.message } } } }
    LaunchedEffect(account?.id) { load() }
    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(Spacing.lg), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
        item { QuietButton("ホーム") { nav.navigate("home") }; Text("ジャーナル", style = MaterialTheme.typography.headlineMedium) }
        error?.let { item { ErrorBox(it) } }
        item {
            AppCard {
                OutlinedTextField(body, { body = it }, label = { Text("メモ") }, modifier = Modifier.fillMaxWidth())
                Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    AppButton("保存", {
                        account?.let { a ->
                            scope.launch {
                                runCatching { AppGraph.api.addJournal(a.id, "", "", body.trim()) }.onSuccess { notes = listOf(it) + notes; body = "" }.onFailure { error = it.message }
                            }
                        }
                    }, enabled = account != null && body.isNotBlank())
                }
            }
        }
        items(notes, key = { it.id }) { n ->
            AppCard {
                Text(n.body, style = MaterialTheme.typography.bodyLarge)
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                    Text(timeShort(n.createdAt), Modifier.weight(1f), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    if (n.orderId.isNotBlank()) QuietButton("注文") { nav.navigate("order/${n.orderId}") }
                    if (n.instrumentId.isNotBlank()) QuietButton("銘柄") { nav.navigate("instrument/${n.instrumentId}") }
                }
            }
        }
    }
}
