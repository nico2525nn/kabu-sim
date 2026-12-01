package com.kabusim.app.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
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
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.navigation.NavController
import com.kabusim.app.AppGraph
import kotlinx.coroutines.launch

@Composable
fun SettingsScreen(vm: AppViewModel, state: AppUiState, nav: NavController) {
    var server by remember { mutableStateOf(AppGraph.api.baseUrl) }
    var current by remember { mutableStateOf("") }
    var next by remember { mutableStateOf("") }
    var message by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }
    var sessionList by remember { mutableStateOf<List<Map<String, Any?>>>(emptyList()) }
    var currentSessionId by remember { mutableStateOf("") }
    val scope = rememberCoroutineScope()
    fun loadSessions() {
        scope.launch {
            runCatching { AppGraph.api.sessions() }.onSuccess { s ->
                @Suppress("UNCHECKED_CAST")
                sessionList = (s["sessions"] as? List<*>)?.filterIsInstance<Map<String, Any?>>() ?: emptyList()
                currentSessionId = s["currentSessionId"]?.toString() ?: ""
            }
        }
    }
    LaunchedEffect(Unit) { loadSessions() }
    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(Spacing.lg), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
        item { QuietButton("ホーム") { nav.navigate("home") }; Text("設定", style = MaterialTheme.typography.headlineMedium) }
        item {
            AppCard {
                SectionHead("表示", if (state.settings.density == "DETAIL") "詳細" else "ひかえめ")
                SingleChoiceSegments(
                    value = state.settings.density == "DETAIL",
                    options = listOf(false to "ひかえめ", true to "詳細"),
                ) { detailed -> vm.setDensity(if (detailed) "DETAIL" else "BEGINNER") }
                Text("表示密度は取引モードと独立です。", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
        item {
            AppCard {
                SectionHead("通知")
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                    Text("日次サマリー", Modifier.weight(1f))
                    Switch(state.settings.dailySummary, { vm.setDailySummary(it) })
                }
                Text("約定・失効、価格アラート、決算・配当予定をアプリ内に保存します。市場開始・終了は通知しません。", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
        item {
            AppCard {
                SectionHead("接続")
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                    Text("SSE", Modifier.weight(1f))
                    Text(state.sseStatus, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.primary)
                }
                Text("${state.capabilities.provider.provider} ${state.capabilities.provider.providerVersion}", style = MaterialTheme.typography.bodySmall)
                Text("価格ストリーム: ${if (state.capabilities.provider.quoteStream) "提供元" else "制限付きポーリング"}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                Text("ルール ${state.capabilities.ruleSet.version}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                OutlinedTextField(server, { server = it }, label = { Text("API URL") }, singleLine = true, modifier = Modifier.fillMaxWidth())
                QuietButton("保存") {
                    message = if (vm.setBaseUrl(server)) "接続先を保存しました" else "サーバーURLを確認してください"
                }
            }
        }
        item {
            AppCard {
                SectionHead("認証")
                Text(state.email, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                Text("端末セッション ${sessionList.size}（この端末を含む）", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                sessionList.forEach { session ->
                    val id = session["id"]?.toString() ?: ""
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                        Text(if (id == currentSessionId) "この端末" else "別の端末", Modifier.weight(1f), style = MaterialTheme.typography.bodySmall)
                        if (id != currentSessionId) QuietButton("失効") { scope.launch { runCatching { AppGraph.api.revokeSession(id) }.onSuccess { loadSessions() } } }
                    }
                }
                OutlinedTextField(current, { current = it }, label = { Text("現在のパスワード") }, visualTransformation = PasswordVisualTransformation(), singleLine = true, modifier = Modifier.fillMaxWidth())
                OutlinedTextField(next, { next = it }, label = { Text("新しいパスワード（10文字以上）") }, visualTransformation = PasswordVisualTransformation(), singleLine = true, modifier = Modifier.fillMaxWidth())
                Row(horizontalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    AppButton(if (busy) "変更中…" else "パスワード変更", {
                        busy = true; message = null
                        scope.launch {
                            runCatching { AppGraph.api.changePassword(current, next) }.onSuccess { current = ""; next = ""; message = "変更しました" }.onFailure { message = it.message }
                            busy = false
                        }
                    }, enabled = !busy && next.length >= 10)
                }
                message?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.primary) }
                Text("有効なログイン中の端末からのみ変更できます。メール・復旧コードによる再設定はありません。", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
        item {
            AppCard {
                SectionHead("データ")
                QuietButton("ジャーナル") { nav.navigate("journal") }
                QuietButton("通知") { nav.navigate("notifications") }
                AppButton("ログアウト", { vm.logout() }, danger = true)
            }
        }
    }
}
