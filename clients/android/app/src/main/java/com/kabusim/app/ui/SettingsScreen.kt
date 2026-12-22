package com.kabusim.app.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowForward
import androidx.compose.material.icons.outlined.ExpandLess
import androidx.compose.material.icons.outlined.ExpandMore
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.navigation.NavController
import com.kabusim.app.AppGraph
import kotlinx.coroutines.launch

private data class SettingRow(
    val key: String,
    val title: String,
    val detail: String? = null,
    val onClick: (() -> Unit)? = null,
    val trailing: (@Composable () -> Unit)? = null,
)

@Composable
private fun SettingGroup(title: String, rows: List<SettingRow>) {
    Column(verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
        Text(title, Modifier.padding(start = Spacing.sm), style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.primary)
        GroupedList(
            items = rows,
            onClick = { row -> row.onClick?.invoke() },
            clickable = { it.onClick != null },
            trailing = { row -> row.trailing?.invoke() },
            supporting = { row -> row.detail?.let { Text(it) } },
        ) { row -> Text(row.title) }
    }
}

private fun deviceLabel(ua: String): String = when {
    ua.isBlank() -> "不明な端末"
    Regex("kabu-sim-android|okhttp", RegexOption.IGNORE_CASE).containsMatchIn(ua) -> "Androidアプリ"
    ua.contains("Edg/") -> "Edge"
    ua.contains("Chrome/") -> "Chrome"
    ua.contains("Firefox/") -> "Firefox"
    ua.contains("Safari/") -> "Safari"
    else -> "ブラウザ"
}

@Composable
fun SettingsScreen(vm: AppViewModel, state: AppUiState, nav: NavController) {
    var server by remember { mutableStateOf(AppGraph.api.baseUrl) }
    var editServer by remember { mutableStateOf(false) }
    var editPassword by remember { mutableStateOf(false) }
    var showOthers by remember { mutableStateOf(false) }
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
                sessionList = (s["sessions"] as? List<*>)?.filterIsInstance<Map<String, Any?>>()
                    ?.filter { it["revokedAt"] == null } ?: emptyList()
                currentSessionId = s["currentSessionId"]?.toString() ?: ""
            }.onFailure { message = "ログイン中の端末を取得できません" }
        }
    }
    LaunchedEffect(Unit) { loadSessions() }
    val caps = state.capabilities
    val notifications = listOf("executions" to "約定・失効", "alerts" to "価格アラート", "events" to "決算・配当予定").map { (key, label) ->
        val on = state.settings.notifications[key] != false
        SettingRow(key, label, onClick = { vm.setNotification(key, !on) }, trailing = { Switch(on, { vm.setNotification(key, it) }) })
    } + SettingRow("daily", "日次サマリー", "取引日の終わりに損益をまとめて通知",
        onClick = { vm.setDailySummary(!state.settings.dailySummary) },
        trailing = { Switch(state.settings.dailySummary, { vm.setDailySummary(it) }) })
    val mine = sessionList.firstOrNull { it["id"]?.toString() == currentSessionId }
    val others = sessionList.filter { it["id"]?.toString() != currentSessionId }
    val sessions = buildList {
        mine?.let { add(SettingRow("session:mine", "この端末", deviceLabel(it["userAgent"]?.toString() ?: ""))) }
        if (others.isNotEmpty()) add(SettingRow("others", "ほかの端末 ${others.size}台", "ログイン中の端末を確認・失効", onClick = { showOthers = !showOthers },
            trailing = { Icon(if (showOthers) Icons.Outlined.ExpandLess else Icons.Outlined.ExpandMore, null) }))
        if (showOthers) others.forEach { s ->
            val id = s["id"]?.toString() ?: ""
            add(SettingRow("session:$id", deviceLabel(s["userAgent"]?.toString() ?: ""),
                s["lastSeenAt"]?.toString()?.let { "最終 ${timeLong(it)}" },
                trailing = { TextButton({ scope.launch {
                    // The other device stays signed in when this fails.
                    runCatching { AppGraph.api.revokeSession(id) }.onSuccess { message = null; loadSessions() }.onFailure { message = "端末を失効できませんでした" }
                } }) { Text("失効") } }))
        }
    }
    val open: @Composable () -> Unit = { Icon(Icons.AutoMirrored.Outlined.ArrowForward, null) }

    Column(Modifier.fillMaxSize()) {
        PageTopBar(title = "設定", onBack = { nav.popBackStack() })
        LazyColumn(Modifier.weight(1f).fillMaxWidth(), contentPadding = PaddingValues(Spacing.lg), verticalArrangement = Arrangement.spacedBy(Spacing.xl)) {
            item {
                Column(verticalArrangement = Arrangement.spacedBy(Spacing.sm)) {
                    Text("表示", Modifier.padding(start = Spacing.sm), style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.primary)
                    SingleChoiceSegments(
                        value = state.settings.density == "DETAIL",
                        options = listOf(false to "ひかえめ", true to "詳細"),
                    ) { detailed -> vm.setDensity(if (detailed) "DETAIL" else "BEGINNER") }
                }
            }
            item { SettingGroup("通知", notifications) }
            item {
                SettingGroup("ログイン", listOf(SettingRow("email", state.email.ifBlank { "—" }, "メールアドレス")) + sessions +
                    SettingRow("password", "パスワードを変更", "ログイン中の端末からのみ変更できます", onClick = { editPassword = !editPassword }))
                if (editPassword) {
                    AppCard(Modifier.padding(top = Spacing.sm)) {
                        OutlinedTextField(current, { current = it }, label = { Text("現在のパスワード") }, visualTransformation = PasswordVisualTransformation(), singleLine = true, modifier = Modifier.fillMaxWidth())
                        OutlinedTextField(next, { next = it }, label = { Text("新しいパスワード（10文字以上）") }, visualTransformation = PasswordVisualTransformation(), singleLine = true, modifier = Modifier.fillMaxWidth())
                        AppButton(if (busy) "変更中…" else "変更", {
                            busy = true; message = null
                            scope.launch {
                                runCatching { AppGraph.api.changePassword(current, next) }
                                    .onSuccess { current = ""; next = ""; editPassword = false; message = "パスワードを変更しました" }
                                    .onFailure { message = it.message }
                                busy = false
                            }
                        }, modifier = Modifier.fillMaxWidth(), enabled = !busy && current.isNotEmpty() && next.length >= 10)
                    }
                }
                message?.let { Text(it, Modifier.padding(top = Spacing.sm, start = Spacing.sm), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.primary) }
            }
            item {
                SettingGroup("接続", listOf(
                    SettingRow("sse", "リアルタイム更新", when (state.sseStatus) { "open" -> "接続中"; "error" -> "切断（再接続します）"; else -> "接続しています" }),
                    SettingRow("provider", "価格データ", "${caps.provider.provider} ${caps.provider.providerVersion} · ${if (caps.provider.quoteStream) "ストリーム" else "定期取得"}".trim()),
                    SettingRow("rules", "取引ルール", caps.ruleSet.version.ifBlank { "—" }),
                    SettingRow("server", "接続先", AppGraph.api.baseUrl, onClick = { editServer = !editServer }),
                ))
                if (editServer) {
                    AppCard(Modifier.padding(top = Spacing.sm)) {
                        OutlinedTextField(server, { server = it }, label = { Text("サーバーURL") }, singleLine = true, modifier = Modifier.fillMaxWidth())
                        AppButton("保存", {
                            if (vm.setBaseUrl(server)) { editServer = false; message = "接続先を保存しました" } else message = "サーバーURLを確認してください"
                        }, modifier = Modifier.fillMaxWidth())
                    }
                }
            }
            item {
                SettingGroup("データ", listOf(
                    SettingRow("journal", "メモ", onClick = { nav.navigate("journal") }, trailing = open),
                    SettingRow("notifications", "通知の履歴", onClick = { nav.navigate("notifications") }, trailing = open),
                ))
            }
            item {
                Row(Modifier.fillMaxWidth()) {
                    AppButton("ログアウト", { vm.logout() }, modifier = Modifier.fillMaxWidth(), danger = true)
                }
            }
        }
    }
}
