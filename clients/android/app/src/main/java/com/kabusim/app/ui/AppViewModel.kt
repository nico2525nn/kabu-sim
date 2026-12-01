package com.kabusim.app.ui

import android.app.Application
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.ProcessLifecycleOwner
import androidx.lifecycle.viewModelScope
import com.google.gson.Gson
import com.google.gson.JsonObject
import com.kabusim.app.AppGraph
import com.kabusim.app.data.*
import com.kabusim.app.data.NotificationScheduler
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.isActive

data class AppUiState(
    val booting: Boolean = true,
    val authenticating: Boolean = false,
    val canReconnect: Boolean = false,
    val email: String = "",
    val accounts: List<AccountSummary> = emptyList(),
    val selectedId: String? = null,
    val settings: Settings = Settings(),
    val notifications: List<AppNotification> = emptyList(),
    val capabilities: Capabilities = Capabilities(),
    val quotes: Map<String, Quote> = emptyMap(),
    val sseStatus: String = "connecting",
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
    @Volatile private var generation = 0

    init { bootstrap() }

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
                _state.update { it.copy(email = me.user.email, settings = me.settings) }
                NotificationScheduler.schedule(getApplication())
                refreshAll()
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
            _state.update { it.copy(email = auth.user.email, authenticating = false, error = null) }
            NotificationScheduler.schedule(getApplication())
            refreshAll(); startEvents()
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
            _state.update { it.copy(email = auth.user.email, authenticating = false, error = null) }
            NotificationScheduler.schedule(getApplication())
            refreshAll(); startEvents()
        }.onFailure { e -> if (g == generation) _state.update { it.copy(authenticating = false, error = e.friendly()) } }
    }

    fun logout() = viewModelScope.launch {
        // Invalidate every private in-flight response before clearing state.
        val g = ++generation
        runCatching { api.logout() }
        if (g != generation) return@launch
        sseJob?.cancel(); pollJob?.cancel()
        NotificationScheduler.cancel(getApplication())
        NotificationHelper.cancelAll(getApplication())
        NotificationCursor.clearAll(getApplication())
        store.clear(); api.token = null
        _state.value = AppUiState(booting = false)
    }

    fun refreshAll() = viewModelScope.launch {
        val g = generation
        runCatching {
            val overview = api.accounts()
            if (g != generation) return@launch
            val selected = _state.value.selectedId ?: overview.accounts.firstOrNull()?.id
            val settings = runCatching { api.settings() }.getOrDefault(_state.value.settings)
            val notif = runCatching { api.notifications() }.getOrDefault(NotificationResponse()).notifications
            val caps = runCatching { api.capabilities() }.getOrDefault(_state.value.capabilities)
            if (g != generation) return@launch
            _state.update { it.copy(booting = false, accounts = overview.accounts, selectedId = selected, settings = settings, notifications = notif, capabilities = caps, error = null) }
            if (!ProcessLifecycleOwner.get().lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) {
                notif.filter { it.readAt == null }.forEach { NotificationHelper.post(getApplication(), it) }
            }
        }.onFailure { e -> if (g == generation) _state.update { it.copy(booting = false, error = e.friendly()) } }
    }

    fun refreshNotifications() = viewModelScope.launch {
        val g = generation
        runCatching { api.notifications() }.onSuccess { r -> if (g == generation) _state.update { it.copy(notifications = r.notifications) } }
    }

    fun select(id: String) { _state.update { it.copy(selectedId = id) } }

    fun setDensity(density: String) = viewModelScope.launch {
        val g = generation
        runCatching { api.patchSettings(mapOf("density" to density)) }.onSuccess { s -> if (g == generation) _state.update { it.copy(settings = s) } }
    }

    fun setDailySummary(enabled: Boolean) = viewModelScope.launch {
        val g = generation
        runCatching { api.patchSettings(mapOf("dailySummary" to enabled)) }.onSuccess { s -> if (g == generation) _state.update { it.copy(settings = s) } }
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
        sseJob?.cancel(); pollJob?.cancel()
        NotificationScheduler.cancel(getApplication())
        NotificationHelper.cancelAll(getApplication())
        NotificationCursor.clearAll(getApplication())
        store.setBaseUrl(normalized)
        api.baseUrl = normalized
        _state.value = AppUiState(booting = false)
        return true
    }

    private fun startEvents() {
        sseJob?.cancel(); pollJob?.cancel()
        val token = api.token ?: return
        val g = generation
        val base = api.baseUrl
        sseJob = viewModelScope.launch {
            while (isActive && g == generation) {
                try {
                    val client = SseClient(base, token, { type, raw -> onSse(g, type, raw) }, { status -> if (g == generation) _state.update { it.copy(sseStatus = status) } })
                    client.run()
                } catch (_: Exception) {
                    if (g == generation) _state.update { it.copy(sseStatus = "error") }
                }
                delay(3000)
            }
        }
        pollJob = viewModelScope.launch {
            while (isActive && g == generation) { delay(20_000); refreshAll() }
        }
    }

    private fun onSse(g: Int, type: String, raw: String) {
        if (g != generation) return
        if (type == "quote") {
            try {
                val root = gson.fromJson(raw, JsonObject::class.java)
                val data = root.getAsJsonObject("data") ?: return
                val id = data.get("instrumentId")?.asString ?: return
                val price = data.get("price")?.asString ?: return
                val q = Quote(
                    instrumentId = id, price = price, previousClose = data.get("previousClose")?.asString ?: "0",
                    currency = data.get("currency")?.asString ?: "JPY", marketTime = data.get("marketTime")?.asString ?: "",
                    receivedAt = data.get("receivedAt")?.asString ?: "", source = data.get("source")?.asString ?: "",
                    priceBasis = data.get("priceBasis")?.asString ?: "", marketState = data.get("marketState")?.asString ?: "",
                    stale = data.get("stale")?.asBoolean ?: false,
                )
                _state.update { it.copy(quotes = it.quotes + (id to mergeStreamQuote(it.quotes[id], q))) }
            } catch (_: Exception) { }
        } else if (type != "ready") {
            refreshAll()
        }
    }

    private fun Throwable.friendly(): String = when (this) {
        is ApiException -> message
        else -> "通信できません"
    }
}
