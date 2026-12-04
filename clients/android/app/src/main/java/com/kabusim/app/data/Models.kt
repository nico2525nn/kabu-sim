package com.kabusim.app.data

data class User(val id: String = "", val email: String = "", val createdAt: String = "")
data class Session(val id: String = "", val expiresAt: String = "", val userAgent: String = "", val lastSeenAt: String = "")
data class AuthResponse(val user: User = User(), val token: String = "", val session: Session = Session(), val account: Account? = null)
data class MeResponse(val user: User = User(), val settings: Settings = Settings())

data class Account(
    val id: String = "", val name: String = "", val mode: String = "EASY", val initialCurrency: String = "JPY",
    val ruleProfile: String = "", val ruleVersion: String = "", val version: Int = 1, val createdAt: String = "", val updatedAt: String = "",
)
data class Cash(val currency: String = "JPY", val amount: String = "0", val valueJpy: String = "0")
data class MarginGroup(
    val market: String = "", val depositJpy: String = "0", val unrealizedJpy: String = "0", val accruedFeesJpy: String = "0",
    val grossExposureJpy: String = "0", val equityJpy: String = "0", val maintenanceRatio: String? = null,
    val initialRate: String = "", val maintenanceRate: String = "",
)
data class MarginCall(
    val accountId: String = "", val callStatus: String = "NONE", val callDeadline: String? = null,
    val callReason: String = "", val callMarket: String = "", val negativeEquityJpy: String = "0", val updatedAt: String = "",
)
data class Valuation(
    val asOf: String = "", val fallbackUsed: Boolean = false, val fallbackNote: String? = null,
    val fxRate: String? = null, val fxAsOf: String? = null, val quoteSource: String = "",
)
data class AccountSummary(
    val id: String = "", val name: String = "", val mode: String = "EASY", val initialCurrency: String = "JPY",
    val ruleProfile: String = "", val ruleVersion: String = "", val version: Int = 1, val createdAt: String = "", val updatedAt: String = "",
    val cash: List<Cash> = emptyList(), val holdingsCount: Int = 0, val holdingsValueJpy: String = "0", val holdingsPnlJpy: String = "0",
    val marginEquityJpy: String = "0", val marginGroups: List<MarginGroup> = emptyList(), val totalAssetsJpy: String = "0",
    val fundingJpy: String = "0", val investmentPnlJpy: String = "0", val returnPercent: String? = null,
    val negativeEquityJpy: String = "0", val marginCall: MarginCall = MarginCall(), val valuation: Valuation = Valuation(),
)
data class Holding(
    val id: String = "", val accountId: String = "", val instrumentId: String = "", val symbol: String = "", val name: String = "",
    val market: String = "", val currency: String = "JPY", val quantity: String = "0", val avgCost: String = "0",
    val costBasisNative: String = "0", val transferredValueJpy: String = "0", val transferredQuantity: String = "0", val transferCount: Int = 0,
    val openedAt: String = "", val updatedAt: String = "", val price: String = "0", val priceTime: String? = null, val priceSource: String = "",
    val marketValueNative: String = "0", val marketValueJpy: String = "0", val unrealizedNative: String = "0", val unrealizedJpy: String = "0",
    val unrealizedPercent: String? = null, val sinceTransferPnlJpy: String? = null, val sellableQuantity: String = "0", val fractionalRemainder: String = "0",
)
data class MarginPosition(
    val id: String = "", val accountId: String = "", val instrumentId: String = "", val symbol: String = "", val name: String = "",
    val market: String = "", val currency: String = "JPY", val side: String = "LONG", val quantity: String = "0", val entryPrice: String = "0",
    val fxRateOpen: String = "0", val depositJpy: String = "0", val accruedInterestJpy: String = "0", val accruedBorrowJpy: String = "0",
    val realizedPnlJpy: String = "0", val transferredValueJpy: String = "0", val transferCount: Int = 0, val status: String = "OPEN",
    val openedAt: String = "", val originalOpenedAt: String = "", val currentPrice: String = "0", val priceTime: String? = null,
    val priceSource: String = "", val unrealizedJpy: String = "0", val equityJpy: String = "0", val marketValueJpy: String = "0",
    val sinceTransferPnlJpy: String? = null, val maintenanceRatio: String? = null, val sellableQuantity: String = "0",
)
data class Performance(val accountId: String = "", val cumulativeFactor: String = "1", val baseEquityJpy: String = "0", val initialDepositJpy: String = "0", val updatedAt: String = "")
data class AccountDetail(
    val id: String = "", val name: String = "", val mode: String = "EASY", val initialCurrency: String = "JPY",
    val ruleProfile: String = "", val ruleVersion: String = "", val version: Int = 1, val createdAt: String = "", val updatedAt: String = "",
    val cash: List<Cash> = emptyList(), val holdingsCount: Int = 0, val holdingsValueJpy: String = "0", val holdingsPnlJpy: String = "0",
    val marginEquityJpy: String = "0", val marginGroups: List<MarginGroup> = emptyList(), val totalAssetsJpy: String = "0",
    val fundingJpy: String = "0", val investmentPnlJpy: String = "0", val returnPercent: String? = null,
    val negativeEquityJpy: String = "0", val marginCall: MarginCall = MarginCall(), val valuation: Valuation = Valuation(),
    val holdings: List<Holding> = emptyList(), val marginPositions: List<MarginPosition> = emptyList(),
    val performance: Performance = Performance(), val modeHistory: List<Map<String, Any>> = emptyList(),
    val recentLedger: List<Map<String, Any>> = emptyList(), val reservedCashJpy: String = "0", val reservedCashUsd: String = "0",
)
data class AccountsOverview(
    val accounts: List<AccountSummary> = emptyList(), val totalAssetsJpy: String = "0", val totalFundingJpy: String = "0",
    val totalInvestmentPnlJpy: String = "0", val valuation: Valuation = Valuation(),
)
data class Instrument(
    val id: String = "", val market: String = "", val exchange: String = "", val localSymbol: String = "", val name: String = "",
    val currency: String = "JPY", val quoteType: String = "", val lotSize: String = "1", val active: Boolean = true, val updatedAt: String = "",
    val nameEn: String? = null, val segment: String? = null, val sector: String? = null,
)
data class Quote(
    val instrumentId: String = "", val price: String = "0", val previousClose: String = "0", val dayHigh: String = "0", val dayLow: String = "0",
    val volume: String = "0", val currency: String = "JPY", val marketTime: String = "", val providerTime: String = "", val receivedAt: String = "",
    val source: String = "", val priceBasis: String = "", val marketState: String = "", val stale: Boolean = false,
)
data class SearchRow(val instrument: Instrument = Instrument(), val quote: Quote? = null)
data class SearchResponse(val results: List<SearchRow> = emptyList(), val warning: String? = null)
data class RankingItem(
    val instrumentId: String = "", val symbol: String = "", val market: String = "", val name: String = "", val exchange: String = "",
    val currency: String = "JPY", val quoteType: String = "", val price: String = "0", val changePercent: String = "0",
    val volume: String = "0", val marketCap: String = "0", val marketTime: String = "",
    val segment: String? = null, val sector: String? = null,
)
data class RankingResult(
    val market: String = "", val preset: String = "", val universe: String = "", val provider: String = "", val fetchedAt: String = "",
    val asOf: String = "", val total: Int = 0, val items: List<RankingItem> = emptyList(), val stale: Boolean = false, val warning: String? = null,
)
data class Bar(val t: String = "", val o: String = "0", val h: String = "0", val l: String = "0", val c: String = "0", val adjClose: String? = null, val v: String = "0")
data class BarsResult(
    val instrumentId: String = "", val interval: String = "", val range: String = "", val adjusted: Boolean = false,
    val priceBasis: String = "", val currency: String = "JPY", val provider: String = "", val fetchedAt: String = "",
    val bars: List<Bar> = emptyList(), val stale: Boolean = false, val warning: String? = null, val quarantined: Int = 0,
)
data class CompanyResult(val available: Boolean = false, val data: Map<String, Any?> = emptyMap(), val warning: String? = null, val stale: Boolean = false)
data class EventsResult(val earnings: List<Map<String, Any?>> = emptyList(), val dividends: List<Map<String, Any?>> = emptyList(), val note: String? = null, val warning: String? = null)
data class WatchRow(val instrument: Instrument = Instrument(), val quote: Quote? = null)
data class WatchResponse(val items: List<WatchRow> = emptyList())
data class Order(
    val id: String = "", val accountId: String = "", val instrumentId: String = "", val symbol: String = "", val name: String = "",
    val market: String = "", val currency: String = "JPY", val side: String = "BUY", val product: String = "CASH", val effect: String = "OPEN",
    val type: String = "MARKET", val quantity: String = "0", val amountJpy: String = "0", val filledQuantity: String = "0",
    val limitPrice: String = "0", val stopPrice: String = "0", val takeProfitPrice: String = "0", val stopLossPrice: String = "0",
    val status: String = "PENDING", val tif: String = "DAY", val validUntil: String? = null, val mode: String = "EASY",
    val settlementCurrency: String = "JPY", val memo: String = "", val ocoGroup: String? = null, val parentId: String? = null,
    val exitKind: String? = null, val marginPositionId: String? = null, val reservedCashAmount: String = "0",
    val reservedCashCurrency: String = "JPY", val reservedQuantity: String = "0", val determination: String? = null,
    val rejectReason: String? = null, val createdAt: String = "", val updatedAt: String = "", val expiresAt: String? = null,
)
data class Fill(
    val id: String = "", val orderId: String = "", val quantity: String = "0", val price: String = "0", val currency: String = "JPY",
    val fxRate: String = "0", val feeNative: String = "0", val feeJpy: String = "0", val settlementCurrency: String = "JPY",
    val settledAmountJpy: String = "0", val determination: String? = null, val filledAt: String = "",
    val settledAmount: String? = null,
)
data class OrderEstimate(
    val accountId: String = "", val instrumentId: String = "", val symbol: String = "", val name: String = "", val market: String = "",
    val currency: String = "JPY", val mode: String = "EASY", val side: String = "BUY", val product: String = "CASH", val effect: String = "OPEN",
    val type: String = "MARKET", val quantity: String = "0", val amountJpy: String? = null, val price: String = "0", val priceTime: String? = null,
    val priceSource: String = "", val fxRate: String? = null, val grossNative: String = "0", val commissionNative: String = "0",
    val secFeeNative: String = "0", val feesNative: String = "0", val totalNative: String = "0", val totalJpy: String = "0",
    val requiredCash: String = "0", val reservationCurrency: String = "JPY", val marginDepositJpy: String? = null,
    val availableCash: String = "0", val availableQuantity: String = "0", val settlementCurrency: String = "JPY",
    val canSubmit: Boolean = false, val reasons: List<String> = emptyList(), val marketOpen: Boolean = false, val nextOpen: String? = null,
    val takeProfitPrice: String? = null, val stopLossPrice: String? = null, val oco: Boolean = false, val bracket: Boolean = false,
)
data class OrderData(
    val estimate: OrderEstimate = OrderEstimate(),
    val order: Order? = null,
    val fill: Fill? = null,
    @com.google.gson.annotations.SerializedName("orders") private val receivedOrders: List<Order>? = null,
    @com.google.gson.annotations.SerializedName("fills") private val receivedFills: List<Fill>? = null,
) {
    val orders: List<Order> get() = receivedOrders.orEmpty()
    val fills: List<Fill> get() = receivedFills.orEmpty()
}
data class OrdersResponse(val orders: List<Order> = emptyList(), val nextCursor: String? = null)
data class OrderResponse(val order: Order = Order(), val fills: List<Fill> = emptyList())
data class TransferCash(val currency: String = "JPY", val amount: String = "0")
data class TransferSpot(val instrumentId: String = "", val quantity: String = "0")
data class TransferMargin(val positionId: String = "", val quantity: String = "0")
data class TransferInput(
    val fromAccountId: String = "", val toAccountId: String = "",
    val cash: List<TransferCash> = emptyList(), val spot: List<TransferSpot> = emptyList(), val margin: List<TransferMargin> = emptyList(), val note: String = "",
)
data class TransferPreview(val valueJpy: String = "0", val items: List<Map<String, Any?>> = emptyList(), val warnings: List<String> = emptyList(), val canSubmit: Boolean = false)
data class TransferResult(val id: String = "", val status: String = "", val valueJpy: String = "0", val createdAt: String = "")
data class Alert(val id: String = "", val instrumentId: String = "", val symbol: String = "", val condition: String = "ABOVE", val price: String = "0", val triggeredAt: String? = null, val createdAt: String = "")
data class AlertResponse(val alerts: List<Alert> = emptyList())
data class AppNotification(val id: String = "", val kind: String = "", val title: String = "", val body: String = "", val data: Map<String, Any?> = emptyMap(), val readAt: String? = null, val createdAt: String = "")
data class NotificationResponse(
    val notifications: List<AppNotification> = emptyList(),
    val nextBefore: String = "",
    val nextBeforeId: String = "",
)
data class Settings(val userId: String = "", val density: String = "BEGINNER", val notifications: Map<String, Boolean> = emptyMap(), val dailySummary: Boolean = false, val timezone: String = "Asia/Tokyo", val updatedAt: String = "")
data class JournalNote(val id: String = "", val accountId: String = "", val instrumentId: String = "", val orderId: String = "", val body: String = "", val createdAt: String = "")
data class JournalResponse(val notes: List<JournalNote> = emptyList())
data class ChartPrefs(
    val display: String? = null, val ma: List<Int>? = null, val rsi: Boolean? = null, val range: String? = null,
    val interval: String? = null, val drawings: List<Map<String, Any?>>? = null,
)
data class CapabilityProvider(
    val quoteStream: Boolean = false, val streamNote: String = "", val history: Boolean = false, val fx: Boolean = false,
    val ranking: Boolean = false, val company: Boolean = false, val events: Boolean = false, val provider: String = "", val providerVersion: String = "",
)
data class RuleInfo(val id: String = "", val version: String = "", val referenceAt: String = "")
data class Capabilities(
    val ruleSet: RuleInfo = RuleInfo(), val markets: List<String> = emptyList(), val modes: List<String> = emptyList(),
    val orderTypes: List<String> = emptyList(), val chartIntervals: List<String> = emptyList(), val chartRanges: List<String> = emptyList(),
    val provider: CapabilityProvider = CapabilityProvider(), val replay: Boolean = false,
)

class ApiException(val status: Int, val code: String, override val message: String) : Exception(message)

data class InstrumentDetailResponse(val instrument: Instrument = Instrument(), val quote: Quote? = null, val quoteStatus: String? = null, val companyCached: Boolean = false)
data class QuoteResponse(val quote: Quote = Quote())
data class OrderDetailResponse(val order: Order = Order(), val fills: List<Fill> = emptyList())
data class CancelResponse(val order: Order = Order())
data class AccountCreateResponse(val account: Account = Account())
data class AccountDetailResponse(val account: AccountDetail = AccountDetail())
data class PortfolioHistoryPoint(
    val date: String = "", val totalAssetsJpy: String = "0", val fundingJpy: String = "0",
    val investmentPnlJpy: String = "0", val quality: String = "ESTIMATE",
)
data class PortfolioActivity(val date: String = "", val buyFills: Int = 0, val sellFills: Int = 0)
data class PortfolioAllocation(val id: String = "", val label: String = "", val valueJpy: String = "0")
data class PortfolioAnalytics(
    val asOf: String = "", val history: List<PortfolioHistoryPoint> = emptyList(),
    val activity: List<PortfolioActivity> = emptyList(), val allocation: List<PortfolioAllocation> = emptyList(),
    val lastCompleteDay: String? = null,
)

data class AccountSummaryResponse(val account: AccountSummary = AccountSummary())
data class ConversionQuote(
    val fromCurrency: String = "JPY", val toCurrency: String = "USD", val fromAmount: String = "0", val toAmount: String = "0",
    val rate: String = "0", val fxMid: String = "0", val spreadJpy: String = "0", val asOf: String = "",
)

data class RemainderEstimate(
    val accountId: String = "", val instrumentId: String = "", val symbol: String = "", val currency: String = "JPY",
    val quantity: String = "0", val price: String = "0", val priceTime: String = "", val priceSource: String = "",
    val amountJpy: String = "0", val feesNative: String = "0", val feesJpy: String = "0", val proceedsJpy: String = "0",
    val expectedVersion: Int = 1, val canSubmit: Boolean = false, val reasons: List<String> = emptyList(),
)
