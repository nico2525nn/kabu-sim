package com.kabusim.app.ui

import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.requiredSize
import androidx.compose.ui.res.colorResource
import androidx.compose.ui.res.painterResource
import com.kabusim.app.R
import androidx.compose.foundation.layout.size
import androidx.compose.material3.MaterialShapes
import androidx.compose.material3.toShape
import androidx.compose.ui.unit.dp
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import com.kabusim.app.AppGraph
import com.kabusim.app.data.SessionStore

@OptIn(ExperimentalMaterial3Api::class, androidx.compose.material3.ExperimentalMaterial3ExpressiveApi::class)
@Composable
fun AuthScreen(vm: AppViewModel, state: AppUiState) {
    var register by remember { mutableStateOf(false) }
    var email by remember { mutableStateOf(state.email) }
    var password by remember { mutableStateOf("") }
    var mode by remember { mutableStateOf("EASY") }
    var funds by remember { mutableStateOf("2000000") }
    var server by remember { mutableStateOf(AppGraph.api.baseUrl) }
    var advanced by remember { mutableStateOf(server.isBlank()) }
    val busy = state.authenticating
    val endpointValid = SessionStore.normalizeBaseUrl(server) != null

    Column(
        Modifier.fillMaxSize().verticalScroll(rememberScrollState()).safeDrawingPadding().imePadding().padding(Spacing.xl),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center,
    ) {
        // The launcher icon's own artwork and background, so the app reads as one brand.
        Surface(shape = MaterialShapes.Cookie9Sided.toShape(), color = colorResource(R.color.ic_launcher_background), modifier = Modifier.size(88.dp)) {
            Box(contentAlignment = Alignment.Center) {
                Image(painterResource(R.mipmap.ic_launcher_foreground), contentDescription = null, modifier = Modifier.requiredSize(120.dp))
            }
        }
        Text("kabu-sim", Modifier.padding(top = Spacing.md), style = MaterialTheme.typography.displaySmall)
        Text("実株価で練習する仮想口座", color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodySmall)
        Surface(Modifier.widthIn(max = 480.dp).fillMaxWidth().padding(top = Spacing.xl), shape = MaterialTheme.shapes.extraLarge, color = MaterialTheme.colorScheme.surface, tonalElevation = 2.dp) {
            Column(Modifier.padding(Spacing.xl), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
                Text(if (register) "はじめる" else "ログイン", style = MaterialTheme.typography.titleLarge)
                if (advanced) {
                    OutlinedTextField(server, { server = it }, label = { Text("サーバーURL") }, placeholder = { Text("https://…") },
                        enabled = !busy, singleLine = true, isError = server.isNotBlank() && !endpointValid,
                        modifier = Modifier.fillMaxWidth())
                }
                OutlinedTextField(email, { email = it }, label = { Text("メールアドレス") }, singleLine = true, modifier = Modifier.fillMaxWidth())
                OutlinedTextField(password, { password = it }, label = { Text("パスワード") }, singleLine = true, visualTransformation = PasswordVisualTransformation(), modifier = Modifier.fillMaxWidth())
                if (register) {
                    Text("はじめのモード", style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    SingleChoiceSegments(mode, listOf("EASY" to "かんたん", "FULL" to "本格")) { mode = it }
                    OutlinedTextField(funds, { funds = it }, label = { Text("初期資金（円）") }, singleLine = true, modifier = Modifier.fillMaxWidth())
                }
                if (state.error != null) ErrorBox(state.error)
                if (state.canReconnect) TextButton(enabled = !busy, onClick = vm::bootstrap) { Text("再接続") }
                AppButton(
                    text = if (busy) "接続中…" else if (register) "口座を作成" else "ログイン",
                    onClick = {
                        if (vm.setBaseUrl(server)) {
                            if (register) vm.register(email, password, mode, funds) else vm.login(email, password)
                        }
                    },
                    modifier = Modifier.fillMaxWidth(),
                    enabled = !busy && endpointValid && email.isNotBlank() && password.length >= (if (register) 10 else 1),
                )
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.Center) {
                    TextButton(enabled = !busy, onClick = { register = !register; vm.clearError() }) {
                        Text(if (register) "ログインへ" else "口座を作成")
                    }
                }
                if (AppGraph.api.baseUrl.isNotBlank()) {
                    TextButton(enabled = !busy, onClick = { advanced = !advanced }) { Text("接続先", style = MaterialTheme.typography.labelSmall) }
                }
                Text(
                    if (register) "確認メールは送信しません。パスワード再設定・復旧コードはありません。" else "メール再設定はありません。",
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    textAlign = TextAlign.Center,
                    modifier = Modifier.fillMaxWidth(),
                )
            }
        }
    }
}
