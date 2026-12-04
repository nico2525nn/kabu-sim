export type Currency = 'JPY' | 'USD'
export type Market = 'JP' | 'US'
export type Mode = 'EASY' | 'FULL'
export type Side = 'BUY' | 'SELL'
export type Product = 'CASH' | 'MARGIN'
export type Effect = 'OPEN' | 'CLOSE'
export type OrderType = 'MARKET' | 'LIMIT' | 'STOP' | 'OCO'
export type TIF = 'DAY' | 'GTC' | 'GTD'
export type Density = 'BEGINNER' | 'DETAIL'

export interface User {
  id: string
  email: string
  createdAt: string
}

export interface Session {
  id: string
  createdAt: string
  expiresAt: string
  lastSeenAt: string
  userAgent: string
  ip: string
  revokedAt?: string
}

export interface AuthPayload {
  user: User
  token?: string
  session: Session
  account?: Account
}

export interface Settings {
  userId: string
  density: Density
  notifications: Record<string, boolean>
  dailySummary: boolean
  timezone: string
  updatedAt: string
}

export interface Account {
  id: string
  name: string
  mode: Mode
  initialCurrency: Currency
  ruleProfile: string
  ruleVersion: string
  version: number
  createdAt: string
  updatedAt: string
}

export interface CashView {
  currency: Currency
  amount: string
  valueJpy: string
}

export interface MarginGroup {
  market: Market
  depositJpy: string
  unrealizedJpy: string
  accruedFeesJpy: string
  grossExposureJpy: string
  equityJpy: string
  maintenanceRatio?: string
  initialRate: string
  maintenanceRate: string
}

export interface MarginState {
  accountId: string
  callStatus: string
  callDeadline?: string
  callReason: string
  callMarket: string
  negativeEquityJpy: string
  updatedAt: string
}

export interface Valuation {
  asOf: string
  fallbackUsed: boolean
  fallbackNote?: string
  fxRate?: string
  fxAsOf?: string
  quoteSource: string
}

export interface AccountSummary extends Account {
  cash: CashView[]
  holdingsCount: number
  holdingsValueJpy: string
  holdingsPnlJpy: string
  marginEquityJpy: string
  marginGroups: MarginGroup[]
  totalAssetsJpy: string
  fundingJpy: string
  investmentPnlJpy: string
  returnPercent: string | null
  negativeEquityJpy: string
  marginCall: MarginState
  valuation: Valuation
}

export type PortfolioRange = '1m' | '3m' | '1y'

export interface PortfolioAnalytics {
  asOf: string
  history: Array<{
    date: string
    totalAssetsJpy: string
    fundingJpy: string
    investmentPnlJpy: string
    quality: 'MARKET' | 'ESTIMATE'
  }>
  activity: Array<{ date: string; buyFills: number; sellFills: number }>
  allocation: Array<{ id: string; label: string; valueJpy: string }>
  lastCompleteDay?: string
}

export interface Holding {
  id: string
  accountId: string
  instrumentId: string
  symbol: string
  name: string
  market: Market
  currency: Currency
  quantity: string
  quantityS?: string
  avgCost: string
  costBasisNative: string
  transferredValueJpy: string
  transferredQuantity: string
  transferCount: number
  openedAt: string
  updatedAt: string
  price: string
  priceTime?: string
  priceSource: string
  marketValueNative: string
  marketValueJpy: string
  unrealizedNative: string
  unrealizedJpy: string
  unrealizedPercent?: string
  sinceTransferPnlJpy?: string
  sellableQuantity: string
  fractionalRemainder: string
}

export interface MarginPosition {
  id: string
  accountId: string
  instrumentId: string
  symbol: string
  name: string
  market: Market
  currency: Currency
  side: 'LONG' | 'SHORT'
  quantity: string
  entryPrice: string
  fxRateOpen: string
  depositJpy: string
  accruedInterestJpy: string
  accruedBorrowJpy: string
  realizedPnlJpy: string
  transferredValueJpy: string
  transferCount: number
  status: string
  openedAt: string
  originalOpenedAt: string
  currentPrice: string
  priceTime?: string
  priceSource: string
  unrealizedJpy: string
  equityJpy: string
  marketValueJpy: string
  sinceTransferPnlJpy?: string
  maintenanceRatio?: string
  sellableQuantity: string
}

export interface Performance {
  accountId: string
  cumulativeFactor: string
  baseEquityJpy: string
  initialDepositJpy: string
  updatedAt: string
}

export interface LedgerEntry {
  kind: string
  currency: string
  amount: string
  instrumentId: string
  quantity: string
  refType: string
  refId: string
  memo: string
  createdAt: string
}

export interface AccountDetail extends AccountSummary {
  holdings: Holding[]
  marginPositions: MarginPosition[]
  performance: Performance
  modeHistory: Array<Record<string, string>>
  recentLedger: LedgerEntry[]
  reservedCashJpy: string
  reservedCashUsd: string
}

export interface AccountsOverview {
  accounts: AccountSummary[]
  totalAssetsJpy: string
  totalFundingJpy: string
  totalInvestmentPnlJpy: string
  valuation: Valuation
}

export interface Instrument {
  id: string
  market: Market
  exchange: string
  localSymbol: string
  name: string
  currency: Currency
  quoteType: string
  lotSize: string
  active: boolean
  updatedAt: string
  /** JP listings: provider (English) name, exchange segment and 33-sector. */
  nameEn?: string
  segment?: string
  sector?: string
}

export interface Quote {
  instrumentId: string
  price: string
  previousClose: string
  dayHigh: string
  dayLow: string
  volume: string
  currency: Currency
  marketTime: string
  providerTime: string
  receivedAt: string
  source: string
  priceBasis: string
  marketState: string
  stale: boolean
}

export interface SearchRow {
  instrument: Instrument
  quote?: Quote
}

export interface RankingItem {
  instrumentId: string
  symbol: string
  market: Market
  name: string
  exchange: string
  currency: Currency
  quoteType: string
  price: string
  changePercent: string
  volume: string
  marketCap: string
  marketTime: string
  segment?: string
  sector?: string
}

export interface RankingResult {
  market: Market
  preset: string
  universe: string
  provider: string
  fetchedAt: string
  asOf: string
  total: number
  items: RankingItem[]
  stale: boolean
  warning?: string
}

export interface Bar {
  t: string
  o: string
  h: string
  l: string
  c: string
  adjClose?: string
  v: string
  dividend?: string
  split?: string
}

export interface BarsResult {
  instrumentId: string
  interval: string
  range: string
  adjusted: boolean
  priceBasis: string
  currency: string
  provider: string
  fetchedAt: string
  bars: Bar[]
  stale: boolean
  warning?: string
  quarantined?: number
}

export interface CompanyResult {
  available: boolean
  symbol?: string
  data?: Record<string, string | number | null>
  provider?: string
  fetchedAt?: string
  stale?: boolean
  warning?: string
}

export interface EventRow {
  date?: string
  exDate?: string
  paymentDate?: string | null
  amount?: string | null
  type?: string
  estimated?: boolean
  source?: string
}

export interface EventsResult {
  earnings: EventRow[]
  dividends: EventRow[]
  provider?: string
  fetchedAt?: string
  note?: string
  warning?: string
}

export interface WatchRow {
  instrument: Instrument
  quote?: Quote
}

export interface Order {
  id: string
  accountId: string
  instrumentId: string
  symbol: string
  name: string
  market: Market
  currency: Currency
  side: Side
  product: Product
  effect: Effect
  type: OrderType
  quantity: string
  amountJpy: string
  filledQuantity: string
  limitPrice: string
  stopPrice: string
  takeProfitPrice: string
  stopLossPrice: string
  status: string
  tif: TIF
  validUntil?: string
  mode: Mode
  settlementCurrency: Currency
  memo: string
  ocoGroup?: string
  parentId?: string
  exitKind?: string
  marginPositionId?: string
  reservedCashAmount: string
  reservedCashCurrency: Currency
  reservedQuantity: string
  ruleProfile: string
  ruleVersion: string
  determination?: string
  rejectReason?: string
  createdAt: string
  acceptedAt: string
  updatedAt: string
  activatedAt?: string
  triggeredAt?: string
  expiresAt?: string
  version: number
}

export interface Fill {
  id: string
  orderId: string
  accountId: string
  instrumentId: string
  symbol: string
  side: Side
  product: Product
  effect: Effect
  quantity: string
  price: string
  currency: Currency
  fxRate: string
  feeNative: string
  feeJpy: string
  secFeeNative: string
  settlementCurrency: Currency
  settledAmountJpy: string
  settledAmount?: string
  priceBasis: string
  quoteTime: string
  marketTime: string
  determination?: string
  filledAt: string
}

export interface OrderEstimate {
  accountId: string
  instrumentId: string
  symbol: string
  name: string
  market: Market
  currency: Currency
  mode: Mode
  side: Side
  product: Product
  effect: Effect
  type: OrderType
  quantity: string
  amountJpy?: string
  price: string
  priceTime?: string
  priceSource: string
  fxRate?: string
  grossNative: string
  commissionNative: string
  secFeeNative: string
  feesNative: string
  totalNative: string
  totalJpy: string
  requiredCash: string
  reservationCurrency: Currency
  marginDepositJpy?: string
  availableCash: string
  availableQuantity: string
  settlementCurrency: Currency
  canSubmit: boolean
  reasons: string[]
  policy: string
  marketOpen: boolean
  nextOpen?: string
  takeProfitPrice?: string
  stopLossPrice?: string
  oco: boolean
  bracket: boolean
}

export interface OrderInput {
  accountId: string
  instrumentId: string
  side: Side
  product?: Product
  effect?: Effect
  type?: string
  tif?: TIF
  quantity?: string
  amountJpy?: string
  sellAll?: boolean
  limitPrice?: string
  stopPrice?: string
  takeProfitPrice?: string
  stopLossPrice?: string
  marginPositionId?: string
  settlementCurrency?: Currency
  memo?: string
  validUntil?: string
  expectedVersion?: number
  /** Easy orders: the price / mid FX rate the user confirmed. */
  expectedPrice?: string
  expectedFxRate?: string
}

export interface OrderResponse {
  estimate: OrderEstimate
  order?: Order
  fill?: Fill
  orders?: Order[]
  fills?: Fill[]
}

export interface TransferCash {
  currency: Currency
  amount: string
}

export interface TransferSpot {
  instrumentId: string
  quantity: string
}

export interface TransferMargin {
  positionId: string
  quantity: string
}

export interface TransferInput {
  fromAccountId: string
  toAccountId: string
  cash: TransferCash[]
  spot: TransferSpot[]
  margin: TransferMargin[]
  note?: string
}

export interface TransferPreview {
  fromAccountId: string
  toAccountId: string
  valueJpy: string
  items: Array<Record<string, string>>
  warnings: string[]
  canSubmit: boolean
}

export interface TransferResult {
  id: string
  fromAccountId: string
  toAccountId: string
  status: string
  valueJpy: string
  items: Array<Record<string, string>>
  createdAt: string
}

export interface Alert {
  id: string
  instrumentId: string
  symbol: string
  condition: 'ABOVE' | 'BELOW'
  price: string
  enabled: boolean
  triggeredAt?: string
  lastPrice?: string
  createdAt: string
}

export interface Notification {
  id: string
  kind: string
  title: string
  body: string
  data: Record<string, unknown>
  readAt?: string
  createdAt: string
}

export interface JournalNote {
  id: string
  accountId: string
  instrumentId: string
  orderId: string
  body: string
  createdAt: string
}

export interface ConversionQuote {
  fromCurrency: Currency
  toCurrency: Currency
  fromAmount: string
  toAmount: string
  rate: string
  fxMid: string
  spreadJpy: string
  asOf: string
}

export interface ChartPoint {
  t: string
  price: number
}

export type Drawing =
  | { type: 'horizontal'; price: number; color?: string }
  | { type: 'trend'; points: [ChartPoint, ChartPoint]; color?: string }

export interface ChartPrefs {
  display?: 'line' | 'candles'
  ma?: number[]
  rsi?: boolean
  range?: string
  interval?: string
  drawings?: Drawing[]
}

export interface Capabilities {
  ruleSet: {
    id: string
    version: string
    referenceAt: string
    short: {
      id: string
      version: string
      eligibility: string
      borrowInventorySource: string
      borrowInventoryVerified: boolean
      notes: string
    }
  }
  markets: Market[]
  modes: Mode[]
  currencies: Currency[]
  orderTypes: string[]
  products: string[]
  chartIntervals: string[]
  chartRanges: string[]
  provider: {
    quoteStream: boolean
    streamNote: string
    history: boolean
    fx: boolean
    ranking: boolean
    company: boolean
    events: boolean
    provider: string
    providerVersion: string
  }
  replay: boolean
  emailDelivery: boolean
  recoveryCode: boolean
}

export interface ApiErrorBody {
  error?: {
    code?: string
    message?: string
    retryable?: boolean
    requestId?: string
    details?: Record<string, unknown> | null
  }
}

export type RemainderEstimate = {
  accountId: string
  instrumentId: string
  symbol: string
  currency: string
  quantity: string
  price: string
  priceTime: string
  priceSource: string
  amountJpy: string
  feesNative: string
  feesJpy: string
  proceedsJpy: string
  expectedVersion: number
  canSubmit: boolean
  reasons: string[]
}
