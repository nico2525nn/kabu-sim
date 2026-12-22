package com.kabusim.app.data

import com.google.gson.Gson
import com.google.gson.JsonParser
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.util.UUID
import java.util.concurrent.TimeUnit

class ApiClient(
    baseUrl: String,
    private val gson: Gson = Gson(),
    private val http: OkHttpClient = OkHttpClient.Builder()
        .connectTimeout(20, TimeUnit.SECONDS)
        .readTimeout(40, TimeUnit.SECONDS)
        .build(),
) {
    private data class Connection(val baseUrl: String, val token: String?)
    private data class MarketRead(val expiry: Long, val value: Any)
    @Volatile private var connection = Connection(baseUrl, null)
    private val marketReads = LinkedHashMap<String, MarketRead>()

    var baseUrl: String
        get() = connection.baseUrl
        set(value) = synchronized(this) {
            if (value != connection.baseUrl) {
                connection = Connection(value, null)
                marketReads.clear()
            }
        }

    var token: String?
        get() = connection.token
        set(value) = synchronized(this) {
            if (value != connection.token) marketReads.clear()
            connection = connection.copy(token = value)
        }
    private val jsonType = "application/json; charset=utf-8".toMediaType()

    suspend fun login(email: String, password: String): AuthResponse =
        call("POST", "/auth/login", mapOf("email" to email, "password" to password))

    suspend fun register(email: String, password: String, mode: String, initialFunds: String): AuthResponse =
        call("POST", "/auth/register", mapOf("email" to email, "password" to password, "mode" to mode, "initialFunds" to initialFunds))

    suspend fun me(): MeResponse = call("GET", "/auth/me")
    suspend fun logout() { callUnit("POST", "/auth/logout", emptyMap<String, Any>()) }
    suspend fun capabilities(): Capabilities = call("GET", "/capabilities")
    suspend fun settings(): Settings = call("GET", "/settings")
    suspend fun patchSettings(body: Map<String, Any?>): Settings = call("PATCH", "/settings", body)
    suspend fun changePassword(current: String, next: String) {
        callUnit("POST", "/auth/password", mapOf("currentPassword" to current, "newPassword" to next))
    }
    suspend fun sessions(): Map<String, Any?> = call("GET", "/auth/sessions")
    suspend fun revokeSession(id: String) { callUnit("DELETE", "/auth/sessions/$id", null) }

    suspend fun accounts(): AccountsOverview = call("GET", "/accounts")
    suspend fun account(id: String): AccountDetail = call("GET", "/accounts/$id")
    suspend fun portfolioAnalytics(range: String): PortfolioAnalytics = call("GET", "/portfolio/analytics?range=${enc(range)}")
    suspend fun createAccount(name: String, mode: String, initialFunds: String, currency: String = "JPY", key: String = idem()): AccountCreateResponse =
        confirmed(call<AccountCreateResponse>("POST", "/accounts",
            mapOf("name" to name, "mode" to mode, "initialFunds" to initialFunds, "currency" to currency), key)) { it.account.id.isNotBlank() }
    suspend fun patchAccount(id: String, body: Map<String, Any?>): AccountDetail = call("PATCH", "/accounts/$id", body)
    suspend fun deposit(id: String, currency: String, amount: String, key: String = idem()): AccountSummaryResponse =
        confirmed(call<AccountSummaryResponse>("POST", "/accounts/$id/deposits", mapOf("currency" to currency, "amount" to amount), key)) {
            it.account.id == id
        }
    suspend fun chartPrefs(accountId: String, instrumentId: String): ChartPrefs =
        call("GET", "/accounts/$accountId/instruments/${enc(instrumentId)}/chart-prefs")
    suspend fun saveChartPrefs(accountId: String, instrumentId: String, prefs: ChartPrefs): ChartPrefs =
        call("PUT", "/accounts/$accountId/instruments/${enc(instrumentId)}/chart-prefs", prefs)
    suspend fun remainderEstimate(accountId: String, instrumentId: String): RemainderEstimate =
        call("GET", "/accounts/$accountId/holdings/${enc(instrumentId)}/sell-remainder/estimate")
    suspend fun sellRemainder(accountId: String, instrumentId: String, key: String = idem(),
                              quantity: String, price: String, expectedVersion: Int): OrderData =
        confirmed(call<OrderData>("POST", "/accounts/$accountId/holdings/${enc(instrumentId)}/sell-remainder",
            mapOf("quantity" to quantity, "price" to price, "expectedVersion" to expectedVersion), key)) { !it.order?.id.isNullOrBlank() }

    suspend fun search(query: String, market: String): SearchResponse = call("GET", "/instruments/search?q=${enc(query)}&market=$market")
    suspend fun instrument(id: String): InstrumentDetailResponse = call("GET", "/instruments/${enc(id)}")
    suspend fun refreshQuote(id: String): QuoteResponse = call("POST", "/instruments/${enc(id)}/refresh", emptyMap<String, Any>())
    suspend fun bars(id: String, range: String, interval: String): BarsResult = marketRead("/instruments/${enc(id)}/bars?range=$range&interval=$interval", 15000)
    suspend fun company(id: String): CompanyResult = marketRead("/instruments/${enc(id)}/company", 120000)
    suspend fun events(id: String): EventsResult = marketRead("/instruments/${enc(id)}/events", 120000)
    suspend fun rankings(market: String, preset: String, minPrice: String = "", minVolume: String = "", sort: String = "", limit: Int = 50): RankingResult {
        val q = buildString {
            append("?market=$market&preset=$preset&limit=$limit")
            if (minPrice.isNotBlank()) append("&minPrice=${enc(minPrice)}")
            if (minVolume.isNotBlank()) append("&minVolume=${enc(minVolume)}")
            if (sort.isNotBlank()) append("&sort=${enc(sort)}")
        }
        return call("GET", "/markets/rankings$q")
    }
    suspend fun watchlist(): WatchResponse = call("GET", "/watchlist")
    suspend fun addWatch(id: String) { callUnit("POST", "/watchlist", mapOf("instrumentId" to id)) }
    suspend fun removeWatch(id: String) { callUnit("DELETE", "/watchlist/${enc(id)}", null) }

    suspend fun estimate(input: OrderInput): OrderEstimate = call("POST", "/orders/estimate", input)
    suspend fun easy(input: OrderInput, key: String = idem()): OrderData = submitOrder("/orders/easy", input, key)
    suspend fun place(input: OrderInput, key: String = idem()): OrderData = submitOrder("/orders", input, key)

    private suspend fun submitOrder(path: String, input: OrderInput, key: String): OrderData {
        val receipt = call<OrderData>("POST", path, input, key)
        check(!receipt.order?.id.isNullOrBlank() || receipt.orders.any { it.id.isNotBlank() }) {
            "注文の受付結果を確認できません"
        }
        return receipt
    }
    suspend fun orders(accountId: String, status: String = "", limit: Int? = null, beforeId: String? = null): OrdersResponse {
        val query = buildString {
            append("?accountId=${enc(accountId)}")
            if (status.isNotBlank()) append("&status=${enc(status)}")
            limit?.let { append("&limit=$it") }
            beforeId?.let { append("&beforeId=${enc(it)}") }
        }
        return call("GET", "/orders$query")
    }
    suspend fun order(id: String): OrderDetailResponse = call("GET", "/orders/$id")
    suspend fun cancel(id: String): CancelResponse = call("POST", "/orders/$id/cancel", emptyMap<String, Any>())

    suspend fun transferPreview(input: TransferInput): TransferPreview = call("POST", "/transfers/preview", input)
    suspend fun transfer(input: TransferInput, key: String = idem()): TransferResult =
        confirmed(call<TransferResult>("POST", "/transfers", input, key)) { it.id.isNotBlank() }
    suspend fun conversionQuote(from: String, to: String, amount: String): ConversionQuote =
        call("POST", "/conversions/quote", mapOf("fromCurrency" to from, "toCurrency" to to, "amount" to amount))
    suspend fun convert(accountId: String, from: String, to: String, amount: String, key: String = idem()): ConversionQuote =
        confirmed(call<ConversionQuote>("POST", "/conversions", mapOf("accountId" to accountId, "fromCurrency" to from, "toCurrency" to to, "amount" to amount), key)) {
            it.fromCurrency == from && it.toCurrency == to &&
                it.fromAmount.toBigDecimalOrNull()?.signum() == 1 && it.rate.toBigDecimalOrNull()?.signum() == 1
        }

    private fun <T> confirmed(receipt: T, valid: (T) -> Boolean): T {
        check(receipt != null && valid(receipt)) { "送信結果を確認できません" }
        return receipt
    }

    suspend fun alerts(): AlertResponse = call("GET", "/alerts")
    suspend fun createAlert(instrumentId: String, condition: String, price: String, key: String): Alert = call("POST", "/alerts", mapOf("instrumentId" to instrumentId, "condition" to condition, "price" to price), key)
    suspend fun removeAlert(id: String) { callUnit("DELETE", "/alerts/$id", null) }
    suspend fun notifications(unread: Boolean = false, limit: Int = 100, before: String = "", beforeId: String = ""): NotificationResponse {
        val q = buildString {
            append("?limit=$limit")
            if (unread) append("&unread=true")
            if (before.isNotBlank()) append("&before=${enc(before)}&beforeId=${enc(beforeId)}")
        }
        return call("GET", "/notifications$q")
    }
    suspend fun readNotifications(ids: List<String> = emptyList()) { callUnit("POST", "/notifications/read", mapOf("ids" to ids)) }
    suspend fun journal(accountId: String, orderId: String? = null, instrumentId: String? = null): JournalResponse =
        call("GET", "/journal?accountId=${enc(accountId)}" + (orderId?.let { "&orderId=${enc(it)}" } ?: "") +
            (instrumentId?.let { "&instrumentId=${enc(it)}" } ?: ""))
    suspend fun addJournal(accountId: String, instrumentId: String, orderId: String, body: String): JournalNote =
        call("POST", "/journal", mapOf("accountId" to accountId, "instrumentId" to instrumentId, "orderId" to orderId, "body" to body))

    private suspend inline fun <reified T> call(method: String, path: String, body: Any? = null, idempotencyKey: String? = null): T =
        execute(method, path, body, idempotencyKey) { raw -> gson.fromJson(raw, T::class.java) }

    private suspend inline fun <reified T : Any> marketRead(path: String, ttlMs: Long): T {
        val target = connection
        val cached = synchronized(this) {
            marketReads[path]?.takeIf { it.expiry > System.nanoTime() && target == connection }?.value
        }
        if (cached is T) return cached
        val value = call<T>("GET", path)
        synchronized(this) {
            if (target == connection) {
                if (marketReads.size >= 64) marketReads.remove(marketReads.keys.first())
                marketReads[path] = MarketRead(System.nanoTime() + ttlMs * 1_000_000L, value)
            }
        }
        return value
    }

    private suspend fun callUnit(method: String, path: String, body: Any?, idempotencyKey: String? = null) {
        execute(method, path, body, idempotencyKey) { }
    }

    private suspend fun <T> execute(method: String, path: String, body: Any?, idempotencyKey: String?, parse: (String) -> T): T {
        val target = connection
        return withContext(Dispatchers.IO) {
            val fullUrl = target.baseUrl.trimEnd('/') + path
            val builder = Request.Builder().url(fullUrl)
            target.token?.let { builder.header("Authorization", "Bearer $it") }
            idempotencyKey?.let { builder.header("Idempotency-Key", it) }
            when (method) {
                "GET" -> builder.get()
                "DELETE" -> builder.delete()
                "POST", "PATCH", "PUT" -> {
                    val text = if (body == null) "" else gson.toJson(body)
                    builder.method(method, text.toRequestBody(jsonType))
                }
                else -> error("unsupported method")
            }
            try {
                http.newCall(builder.build()).execute().use { response ->
                val raw = response.body?.string().orEmpty()
                if (!response.isSuccessful) {
                    var code = "HTTP_${response.code}"
                    var message = ""
                    try {
                        val obj = JsonParser.parseString(raw).asJsonObject
                        val err = obj.getAsJsonObject("error")
                        code = err.get("code")?.asString ?: code
                        message = err.get("message")?.asString ?: message
                    } catch (_: Exception) { }
                    throw ApiException(response.code, code, userMessage(response.code, message))
                }
                if (raw.isBlank()) parse("{}") else parse(raw)
                }
            } catch (e: Exception) {
                throw e
            }
        }
    }

    companion object {
        fun idem(): String = UUID.randomUUID().toString()
        fun enc(value: String): String = java.net.URLEncoder.encode(value, "UTF-8").replace("+", "%20")
    }
}

data class OrderInput(
    val accountId: String,
    val instrumentId: String,
    val side: String,
    val product: String = "CASH",
    val effect: String = "OPEN",
    val type: String = "MARKET",
    val tif: String = "DAY",
    val validUntil: String? = null,
    val quantity: String? = null,
    val amountJpy: String? = null,
    val sellAll: Boolean? = null,
    val limitPrice: String? = null,
    val stopPrice: String? = null,
    val takeProfitPrice: String? = null,
    val stopLossPrice: String? = null,
    val marginPositionId: String? = null,
    val settlementCurrency: String? = null,
    val memo: String? = null,
    val expectedVersion: Int? = null,
    /** Easy orders: the price / FX rate the user confirmed (the server answers PRICE_CHANGED if it moved too far). */
    val expectedPrice: String? = null,
    val expectedFxRate: String? = null,
)

/**
 * Some server errors (routing, CSRF, low-level validation) carry English text.
 * Never show those raw; fall back to a Japanese message chosen by status.
 */
internal fun userMessage(status: Int, message: String): String {
    if (message.any { it in '\u3040'..'\u30ff' || it in '\u4e00'..'\u9fff' }) return message
    return when {
        status == 401 -> "ログインし直してください"
        status == 403 -> "この操作は許可されていません"
        status == 404 -> "見つかりません。サーバーが古い場合は更新してください"
        status == 409 -> "状態が変わりました。更新してからやり直してください"
        status == 429 -> "操作が多すぎます。少し待ってからやり直してください"
        status in 400..499 -> "入力内容を確認してください"
        status >= 500 -> "サーバーで問題が発生しました。しばらくしてからやり直してください"
        else -> "通信できません"
    }
}
