package com.kabusim.app.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.ListItemDefaults
import androidx.compose.material3.SegmentedListItem
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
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
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.time.Instant

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
fun NotificationsScreen(vm: AppViewModel, nav: NavController) {
    val state by vm.state.collectAsState()
    var older by remember { mutableStateOf<List<AppNotification>>(emptyList()) }
    var retainedHead by remember { mutableStateOf<List<AppNotification>>(emptyList()) }
    var olderCursor by remember { mutableStateOf<Pair<String, String>?>(null) }
    val (nextBefore, nextBeforeId) = olderCursor ?: (state.nextNotificationBefore to state.nextNotificationId)
    val notifications = (state.notifications + retainedHead + older).distinctBy { it.id }
        .sortedWith(compareByDescending<AppNotification> { it.createdAt }.thenByDescending { it.id })
    var error by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    LaunchedEffect(state.notifications, olderCursor != null) {
        if (olderCursor != null) retainedHead = (state.notifications + retainedHead).distinctBy { it.id }
    }
    fun markRead(ids: List<String>, onSuccess: () -> Unit = {}) {
        if (busy) return
        busy = true
        scope.launch {
            try {
                AppGraph.api.readNotifications(ids)
                val readAt = Instant.now().toString()
                older = older.map { if (it.readAt == null && (ids.isEmpty() || it.id in ids)) it.copy(readAt = readAt) else it }
                retainedHead = retainedHead.map { if (it.readAt == null && (ids.isEmpty() || it.id in ids)) it.copy(readAt = readAt) else it }
                vm.refreshNotifications()
                error = null
                onSuccess()
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                error = "既読にできませんでした"
            } finally {
                busy = false
            }
        }
    }
    fun loadMore() {
        if (nextBefore.isBlank() || busy) return
        if (olderCursor == null) retainedHead = state.notifications
        busy = true
        scope.launch {
            try {
                val page = AppGraph.api.notifications(limit = 100, before = nextBefore, beforeId = nextBeforeId)
                older = (older + page.notifications).distinctBy { it.id }
                olderCursor = page.nextBefore to page.nextBeforeId
                error = null
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                error = "通知を取得できません"
            } finally {
                busy = false
            }
        }
    }
    Column(Modifier.fillMaxSize()) {
        PageTopBar(title = "通知", onBack = { nav.popBackStack() }, actions = {
            QuietButton("すべて既読", enabled = !busy) { markRead(emptyList()) }
        })
        LazyColumn(Modifier.weight(1f).fillMaxWidth(), contentPadding = PaddingValues(start = Spacing.lg, end = Spacing.lg, top = Spacing.sm, bottom = Spacing.xl), verticalArrangement = Arrangement.spacedBy(ListItemDefaults.SegmentedGap)) {
        error?.let { item { Box(Modifier.padding(bottom = Spacing.md)) { ErrorBox(it) } } }
        if (notifications.isEmpty() && error == null) item { EmptyText("通知はありません") }
        itemsIndexed(notifications, key = { _, it -> it.id }) { index, n ->
            val unread = n.readAt == null
            SegmentedListItem(
                onClick = {
                    if (busy) return@SegmentedListItem
                    val open = {
                        val orderId = n.data["orderId"]?.toString()
                        val instrumentId = n.data["instrumentId"]?.toString()
                        val accountId = n.data["accountId"]?.toString()
                        if (!accountId.isNullOrBlank()) vm.select(accountId)
                        when {
                            !orderId.isNullOrBlank() -> nav.navigate("order/$orderId")
                            !instrumentId.isNullOrBlank() -> nav.navigate("instrument/$instrumentId")
                            !accountId.isNullOrBlank() -> nav.navigate("account/$accountId")
                        }
                        Unit
                    }
                    if (unread) markRead(listOf(n.id), open) else open()
                },
                shapes = ListItemDefaults.segmentedShapes(index = index, count = notifications.size),
                colors = ListItemDefaults.segmentedColors(containerColor = if (unread) MaterialTheme.colorScheme.secondaryContainer else MaterialTheme.colorScheme.surfaceContainer),
                leadingContent = {
                    Box(Modifier.size(10.dp).background(if (unread) MaterialTheme.colorScheme.primary else Color.Transparent, CircleShape))
                },
                overlineContent = { Text("${notificationKindLabel(n.kind)} · ${timeShort(n.createdAt)}") },
                supportingContent = { Text(n.body, maxLines = 2, overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis) },
            ) { Text(n.title, maxLines = 2, fontWeight = if (unread) FontWeight.SemiBold else FontWeight.Normal) }
        }
        if (nextBefore.isNotBlank()) item { QuietButton("さらに読み込む", enabled = !busy) { loadMore() } }
    }
    }
}
