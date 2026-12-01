package com.kabusim.app.ui

import androidx.compose.foundation.layout.padding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.ShortNavigationBar
import androidx.compose.material3.ShortNavigationBarItem
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Home
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material.icons.outlined.ReceiptLong
import androidx.compose.material3.Icon
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.collectAsState
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.compose.ui.graphics.Color
import androidx.navigation.NavGraph.Companion.findStartDestination
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.currentBackStackEntryAsState
import androidx.navigation.compose.rememberNavController
import kotlinx.coroutines.delay

private data class Tab(val route: String, val label: String, val icon: androidx.compose.ui.graphics.vector.ImageVector)

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
fun KabuSimApp(vm: AppViewModel) {
    val state by vm.state.collectAsState()
    val snackbar = remember { SnackbarHostState() }
    LaunchedEffect(state.toast) {
        state.toast?.let {
            snackbar.showSnackbar(it)
            delay(1500)
            vm.clearToast()
        }
    }
    if (state.booting) {
        Scaffold { padding -> Loading("kabu-sim").also { it } }
        return
    }
    if (!state.loggedIn) {
        AuthScreen(vm, state)
        return
    }
    val nav = rememberNavController()
    val backStack by nav.currentBackStackEntryAsState()
    val route = backStack?.destination?.route ?: "home"
    val activeRoute = when {
        route == "account/{id}" -> "home"
        route == "instrument/{id}" -> "market"
        route == "order/{id}" -> "orders"
        else -> route
    }
    val tabs = listOf(Tab("home", "ホーム", Icons.Outlined.Home), Tab("market", "マーケット", Icons.Outlined.Search), Tab("orders", "注文", Icons.Outlined.ReceiptLong))
    Scaffold(
        snackbarHost = { SnackbarHost(snackbar) },
        bottomBar = {
            ShortNavigationBar(containerColor = MaterialTheme.colorScheme.surfaceContainer) {
                tabs.forEach { tab ->
                    ShortNavigationBarItem(
                        selected = activeRoute == tab.route,
                        onClick = {
                            nav.navigate(tab.route) {
                                popUpTo(nav.graph.findStartDestination().id) { saveState = true }
                                launchSingleTop = true
                                restoreState = true
                            }
                        },
                        icon = { Icon(tab.icon, contentDescription = tab.label) },
                        label = { Text(tab.label) },
                    )
                }
            }
        },
        containerColor = MaterialTheme.colorScheme.background,
    ) { padding ->
        NavHost(navController = nav, startDestination = "home", modifier = Modifier.padding(padding)) {
            composable("home") { HomeScreen(vm, state, nav) }
            composable("market") { MarketScreen(vm, state, nav) }
            composable("orders") { OrdersScreen(vm, state, nav) }
            composable("account/{id}") { entry -> AccountScreen(vm, entry.arguments?.getString("id").orEmpty(), nav) }
            composable("instrument/{id}") { entry -> InstrumentScreen(vm, entry.arguments?.getString("id").orEmpty(), nav) }
            composable("transfer/{id}") { entry -> TransferScreen(vm, entry.arguments?.getString("id").orEmpty(), nav) }
            composable("settings") { SettingsScreen(vm, state, nav) }
            composable("notifications") { NotificationsScreen(vm, nav) }
            composable("journal") { JournalScreen(vm, state, nav) }
            composable("order/{id}") { entry -> OrderDetailScreen(vm, entry.arguments?.getString("id").orEmpty(), nav) }
        }
    }
}
