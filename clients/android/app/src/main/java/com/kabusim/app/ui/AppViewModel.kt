package com.kabusim.app.ui

import android.app.Application
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.ProcessLifecycleOwner
import androidx.lifecycle.viewModelScope
import com.google.gson.Gson
import com.google.gson.JsonObject
import com.kabusim.app.AppGraph
import com.kabusim.app.data.*
import com.kabusim.app.data.NotificationScheduler
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.isActive
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

enum class AccountsLoad { Loading, Ready, Error }

data class AppUiState(
    val booting: Boolean = true,
    val authenticating: Boolean = false,
    val canReconnect: Boolean = false,
    val email: String = "",
    val accounts: List<AccountSummary> = emptyList(),
    val accountsLoad: AccountsLoad = AccountsLoad.Loading,
    val selectedId: String? = null,
    val settings: Settings = Settings(),
    val notifications: List<AppNotification> = emptyList(),
    val nextNotificationBefore: String = "",
    val nextNotificationId: String = "",
    val capabilities: Capabilities = Capabilities(),
    val quotes: Map<String, Quote> = emptyMap(),
    val sseStatus: String = "connecting",
    val ordersRevision: Long = 0,
    val error: String? = null,
    val toast: String? = null,
) {
    val loggedIn: Boolean get() = email.isNotBlank()
    val selected: AccountSummary? get() = accounts.firstOrNull { it.id == selectedId } ?: accounts.firstOrNull()
    val unread: Int get() = notifications.count { it.readAt == null }
}

class AppViewModel(app: Application) : AndroidViewModel(app) {
    private val api = AppGraph.api
    private val store = AppGraph.store
    private val gson = Gson()
    private val _state = MutableStateFlow(AppUiState(email = if (store.token() != null) store.email() else ""))
    val state: StateFlow<AppUiState> = _state
    private var sseJob: Job? = null
    private var pollJob: Job? = null
    private var valuationJob: Job? = null
    private var accountEventJob: Job? = null
    private var ordersEventJob: Job? = null
    private var notificationEventJob: Job? = null
    private var accountRead = 0
    private var notificationRead = 0
    private var settingsRead = 0
    private val settingsWrites = Mutex()
    private var retryAccounts = false
    private var retryNotifications = false
    private var retrySettings = false
    private val lifecycle = ProcessLifecycleOwner.get().lifecycle
    private val foregroundObserver = LifecycleEventObserver { _, event ->
        if (event == Lifecycle.Event.ON_START && _state.value.loggedIn && !_state.value.booting) refreshSession()
    }
    @Volatile private var generation = 0

    init {
        viewModelScope.launch { lifecycle.addObserver(foregroundObserver) }
        bootstrap()
    }

    override fun onCleared() {
        lifecycle.removeObserver(foregroundObserver)
        super.onCleared()
    }

    fun bootstrap() {
        viewModelScope.launch {
            val g = ++generation
            _state.update { it.copy(booting = true, canReconnect = false, error = null) }
            val token = store.token()
            if (token == null) {
                _state.update { it.copy(booting = false) }
                return@launch
            }
            api.token = token
            try {
                val me = api.me()
                if (g != generation) return@launch
                _state.update { it.copy(email = me.user.email, settings = me.settings, selectedId = store.viewValue("selected-account")) }
                NotificationScheduler.schedule(getApplication())
                refreshSession(hasSettings = true, initial = true)
                startEvents()
            } catch (e: Exception) {
                if (g != generation) return@launch
                val expired = e is ApiException && e.status == 401
                if (expired) store.clear()
                api.token = null
                _state.update { it.copy(email = "", booting = false, canReconnect = !expired,
                    error = if (expired) null else e.friendly()) }
            }
        }
    }

    fun login(email: String, password: String) = viewModelScope.launch {
        val g = ++generation
        _state.update { it.copy(authenticating = true, error = null) }
        runCatching {
            val auth = api.login(email.trim(), password)
            if (g != generation) return@launch
            api.token = auth.token
            store.save(auth.token, auth.user.email)
            _state.update { it.copy(email = auth.user.email, authenticating = false, error = null, accounts = emptyList(), accountsLoad = AccountsLoad.Loading,
                selectedId = store.viewValue("selected-account"), quotes = emptyMap(), notifications = emptyList()) }
            NotificationScheduler.schedule(getApplication())
            refreshSession(initial = true); startEvents()
        }.onFailure { e -> if (g == generation) _state.update { it.copy(authenticating = false, error = e.friendly()) } }
    }

    fun register(email: String, password: String, mode: String, funds: String) = viewModelScope.launch {
        val g = ++generation
        _state.update { it.copy(authenticating = true, error = null) }
        runCatching {
            val auth = api.register(email.trim(), password, mode, funds)
            if (g != generation) return@launch
            api.token = auth.token
            store.save(auth.token, auth.user.email)
            _state.update { it.copy(email = auth.user.email, authenticating = false, error = null, accounts = emptyList(), accountsLoad = AccountsLoad.Loading,
                selectedId = store.viewValue("selected-account"), quotes = emptyMap(), notifications = emptyList()) }
            NotificationScheduler.schedule(getApplication())
            refreshSession(initial = true); startEvents()
        }.onFailure { e -> if (g == generation) _state.update { it.copy(authenticating = false, error = e.friendly()) } }
    }

    fun logout() = viewModelScope.launch {
        // Invalidate every private in-flight response before clearing state.
        val g = ++generation
        runCatching { api.logout() }
        if (g != generation) return@launch
        stopEvents()
        NotificationScheduler.cancel(getApplication())
        NotificationHelper.cancelAll(getApplication())
        NotificationCursor.clearAll(getApplication())
        store.clear(); api.token = null
        _state.value = AppUiState(booting = false)
    }

    fun refreshAll() = viewModelScope.launch {
        val g = generation
        val read = ++accountRead
        if (_state.value.accounts.isEmpty()) _state.update { it.copy(accountsLoad = AccountsLoad.Loading) }
        runCatching {
            val overview = api.accounts()
            if (g != generation || read != accountRead) return@launch
            retryAccounts = false
            val preferred = _state.value.selectedId ?: store.viewValue("selected-account")
            val selected = preferred?.takeIf { id -> overview.accounts.any { it.id == id } }
                ?: overview.accounts.firstOrNull()?.id
            store.writeViewValue(selected, "selected-account")
            _state.update { it.copy(booting = false, accounts = overview.accounts, accountsLoad = AccountsLoad.Ready, selectedId = selected, error = null) }
        }.onFailure { e ->
            if (e is CancellationException) throw e
            if (g == generation && read == accountRead) {
                retryAccounts = true
                _state.update { it.copy(booting = false, accountsLoad = AccountsLoad.Error) }
            }
        }
    }

    private fun refreshSettings() = viewModelScope.launch {
        val g = generation
        val read = ++settingsRead
        runCatching { api.settings() }.onSuccess { settings ->
            if (g == generation && read == settingsRead) {
                retrySettings = false
                _state.update { it.copy(settings = settings) }
            }
        }.onFailure { e ->
            if (e is CancellationException) throw e
            if (g == generation && read == settingsRead) retrySettings = true
        }
    }

    private fun refreshSession(hasSettings: Boolean = false, initial: Boolean = false) {
        if (!initial) _state.update { it.copy(ordersRevision = it.ordersRevision + 1) }
        refreshAll()
        refreshNotifications()
        if (!hasSettings) refreshSettings()
        if (initial) viewModelScope.launch {
            val g = generation
            runCatching { api.capabilities() }.onSuccess { caps ->
                if (g == generation) _state.update { it.copy(capabilities = caps) }
            }
        }
    }

    fun refreshNotifications() = viewModelScope.launch {
        val g = generation
        val read = ++notificationRead
        runCatching { api.notifications() }.onSuccess { result ->
            if (g != generation || read != notificationRead) return@onSuccess
            retryNotifications = false
            _state.update { it.copy(notifications = result.notifications, nextNotificationBefore = result.nextBefore, nextNotificationId = result.nextBeforeId) }
            if (!lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) {
                result.notifications.filter { it.readAt == null }.forEach { NotificationHelper.post(getApplication(), it) }
            }
        }.onFailure { e ->
            if (e is CancellationException) throw e
            if (g == generation && read == notificationRead) retryNotifications = true
        }
    }

    fun select(id: String) {
        store.writeViewValue(id, "selected-account")
        _state.update { it.copy(selectedId = id) }
    }

    fun setDensity(density: String) = updateSettings(mapOf("density" to density))
    fun setDailySummary(enabled: Boolean) = updateSettings(mapOf("dailySummary" to enabled))
    fun setNotification(key: String, enabled: Boolean) = updateSettings(mapOf("notifications" to mapOf(key to enabled)))

    private fun updateSettings(patch: Map<String, Any>) {
        val g = generation
        viewModelScope.launch {
            settingsWrites.withLock {
                if (g != generation) return@withLock
                try {
                    val settings = api.patchSettings(patch)
                    if (g == generation) {
                        settingsRead++
                        _state.update { it.copy(settings = settings) }
                    }
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    if (g == generation) toast("設定を保存できません")
                }
            }
        }
    }

    fun toast(message: String) { _state.update { it.copy(toast = message) } }
    fun clearToast() { _state.update { it.copy(toast = null) } }
    fun clearError() { _state.update { it.copy(error = null) } }

    fun setBaseUrl(url: String): Boolean {
        val normalized = SessionStore.normalizeBaseUrl(url) ?: return false
        if (normalized == api.baseUrl) return true
        // Credentials are bound to the endpoint. Never send an A bearer token
        // to B, and discard private A state/in-flight-visible results.
        generation++
        stopEvents()
        NotificationScheduler.cancel(getApplication())
        NotificationHelper.cancelAll(getApplication())
        NotificationCursor.clearAll(getApplication())
        store.setBaseUrl(normalized)
        api.baseUrl = normalized
        _state.value = AppUiState(booting = false)
        return true
    }

    private fun stopEvents() {
        sseJob?.cancel()
        pollJob?.cancel()
        valuationJob?.cancel()
        accountEventJob?.cancel()
        ordersEventJob?.cancel()
        notificationEventJob?.cancel()
    }

    private fun startEvents() {
        stopEvents()
        val token = api.token ?: return
        val g = generation
        val base = api.baseUrl
        sseJob = viewModelScope.launch {
            var retryDelay = 3000L
            while (isActive && g == generation) {
                try {
                    SseClient(base, token, { type, _ ->
                        viewModelScope.launch { if (g == generation) onAccountEvent(type) }
                    }, {
                        // A connection that opened resets the backoff for the next drop.
                        retryDelay = 3000L
                        viewModelScope.launch {
                            if (g == generation) {
                                _state.update { it.copy(sseStatus = "open") }
                                if (lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) refreshSession()
                            }
                        }
                    }).run()
                } catch (e: CancellationException) {
                    throw e
                } catch (_: Exception) {
                    // REST remains available while a stream is reconnecting.
                }
                if (g != generation) break
                _state.update { it.copy(sseStatus = "error") }
                delay(retryDelay)
                retryDelay = (retryDelay * 2).coerceAtMost(60000L)
            }
        }
        pollJob = viewModelScope.launch {
            while (isActive && g == generation) {
                delay(60000)
                if (!lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) continue
                if (_state.value.sseStatus != "open") {
                    refreshSession()
                } else {
                    if (retryAccounts) refreshAll()
                    if (retryNotifications) refreshNotifications()
                    if (retrySettings) refreshSettings()
                }
            }
        }
    }

    fun observeInstrument(id: String): () -> Unit {
        val token = api.token ?: return {}
        val base = api.baseUrl
        val g = generation
        val job = viewModelScope.launch {
            var retryDelay = 3000L
            while (isActive && g == generation) {
                try {
                    SseClient(base, token, { type, raw ->
                        if (type == "quote" && g == generation) onQuote(raw, id)
                    }, { retryDelay = 3000L }, id).run()
                } catch (e: CancellationException) {
                    throw e
                } catch (_: Exception) {
                    // The screen keeps its last REST observation during reconnect.
                }
                delay(retryDelay)
                retryDelay = (retryDelay * 2).coerceAtMost(60000L)
            }
        }
        return { job.cancel() }
    }

    private fun onAccountEvent(type: String) {
        val visible = lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)
        if (visible && (type.startsWith("order.") || type == "transfer" || type == "margin.liquidated") && ordersEventJob?.isActive != true) {
            ordersEventJob = viewModelScope.launch {
                delay(250)
                _state.update { it.copy(ordersRevision = it.ordersRevision + 1) }
            }
        }
        when {
            type == "notification" || type == "notification.read" -> {
                if (notificationEventJob?.isActive != true) notificationEventJob = viewModelScope.launch {
                    delay(250)
                    refreshNotifications()
                }
            }
            type == "settings.updated" && visible -> refreshSettings()
            type == "valuation" && visible -> {
                if (valuationJob?.isActive != true) valuationJob = viewModelScope.launch {
                    delay(30000)
                    if (lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) refreshAll()
                }
            }
            visible && (type.startsWith("account.") || type.startsWith("order.") || type.startsWith("margin.") || type == "transfer") -> {
                if (accountEventJob?.isActive != true) accountEventJob = viewModelScope.launch {
                    delay(250)
                    refreshAll()
                }
            }
        }
    }

    private fun onQuote(raw: String, expectedInstrument: String) {
        runCatching {
            val data = gson.fromJson(raw, JsonObject::class.java).getAsJsonObject("data") ?: return
            val id = data.get("instrumentId")?.asString ?: return
            if (id != expectedInstrument) return
            val price = data.get("price")?.asString ?: return
            val quote = Quote(
                instrumentId = id, price = price, previousClose = data.get("previousClose")?.asString ?: "0",
                currency = data.get("currency")?.asString ?: "JPY", marketTime = data.get("marketTime")?.asString ?: "",
                receivedAt = data.get("receivedAt")?.asString ?: "", source = data.get("source")?.asString ?: "",
                priceBasis = data.get("priceBasis")?.asString ?: "", marketState = data.get("marketState")?.asString ?: "",
                stale = data.get("stale")?.asBoolean ?: false,
            )
            _state.update { it.copy(quotes = it.quotes + (id to mergeStreamQuote(it.quotes[id], quote))) }
        }
    }

    private fun Throwable.friendly(): String = when (this) {
        is ApiException -> message
        else -> "通信できません"
    }
}
