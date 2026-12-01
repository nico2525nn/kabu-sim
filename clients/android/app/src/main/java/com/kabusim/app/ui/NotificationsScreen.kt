package com.kabusim.app.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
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
import com.kabusim.app.data.AppNotification
import kotlinx.coroutines.launch

@Composable
fun NotificationsScreen(vm: AppViewModel, nav: NavController) {
    val state by vm.state.collectAsState()
    var notifications by remember { mutableStateOf(state.notifications) }
    var nextBefore by remember { mutableStateOf("") }
    var nextBeforeId by remember { mutableStateOf("") }
    val scope = rememberCoroutineScope()
    fun load() {
        scope.launch {
            runCatching { AppGraph.api.notifications(limit = 100) }.onSuccess {
                notifications = it.notifications
                nextBefore = it.nextBefore
                nextBeforeId = it.nextBeforeId
            }
        }
    }
    fun loadMore() {
        if (nextBefore.isBlank()) return
        scope.launch {
            runCatching { AppGraph.api.notifications(limit = 100, before = nextBefore, beforeId = nextBeforeId) }.onSuccess {
                val seen = notifications.map { n -> n.id }.toSet()
                notifications = notifications + it.notifications.filter { n -> n.id !in seen }
                nextBefore = it.nextBefore
                nextBeforeId = it.nextBeforeId
            }
        }
    }
    LaunchedEffect(Unit) { load() }
    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(Spacing.lg), verticalArrangement = Arrangement.spacedBy(Spacing.md)) {
        item {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) { QuietButton("ホーム") { nav.navigate("home") }; Text("通知", style = MaterialTheme.typography.headlineMedium) }
                QuietButton("既読") { scope.launch { AppGraph.api.readNotifications(); load(); vm.refreshNotifications() } }
            }
        }
        if (notifications.isEmpty()) item { AppCard { EmptyText("通知はありません") } }
        if (nextBefore.isNotBlank()) item { QuietButton("さらに読み込む") { loadMore() } }
        items(notifications, key = { it.id }) { n ->
            AppCard(Modifier.clickable {
                scope.launch { AppGraph.api.readNotifications(listOf(n.id)); load(); vm.refreshNotifications() }
                val orderId = n.data["orderId"]?.toString()
                val instrumentId = n.data["instrumentId"]?.toString()
                val accountId = n.data["accountId"]?.toString()
                when { !orderId.isNullOrBlank() -> nav.navigate("order/$orderId"); !instrumentId.isNullOrBlank() -> nav.navigate("instrument/$instrumentId"); !accountId.isNullOrBlank() -> nav.navigate("account/$accountId") }
            }) {
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Spacing.md), verticalAlignment = Alignment.CenterVertically) {
                    Text(notificationKindLabel(n.kind), Modifier.weight(1f), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.primary)
                    Text(timeShort(n.createdAt), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                Text(n.title, style = MaterialTheme.typography.titleMedium)
                Text(n.body, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                if (n.readAt == null) Pill("未読")
            }
        }
    }
}
