import type {
  Account, AccountDetail, AccountsOverview, Alert, ApiErrorBody, AuthPayload, BarsResult,
  Capabilities, ChartPrefs, CompanyResult, ConversionQuote, EventsResult, Instrument, JournalNote,
  Notification, Order, OrderEstimate, OrderInput, OrderResponse, Quote, RankingResult, SearchRow,
  Session, Settings, TransferInput, TransferPreview, TransferResult, User, WatchRow,
} from './types'

const BASE = (import.meta.env.VITE_API_BASE as string | undefined) ?? '/api/v1'

export function apiIdentity(): string {
  return new URL(BASE, window.location.origin).href.replace(/\/+$/, '')
}

export class ApiError extends Error {
  status: number
  code: string
  retryable: boolean
  details: Record<string, unknown> | null
  requestId?: string

  constructor(status: number, code: string, message: string, retryable = false, details: Record<string, unknown> | null = null, requestId?: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.retryable = retryable
    this.details = details
    this.requestId = requestId
  }
}

export function commandRejected(error: unknown): boolean {
  return error instanceof ApiError && error.status >= 400 && error.status < 500 &&
    ![401, 403, 408, 429].includes(error.status) && !error.retryable &&
    !['HTTP_ERROR', 'IDEMPOTENCY_CONFLICT'].includes(error.code)
}

type RequestOptions = {
  method?: 'GET' | 'POST' | 'PATCH' | 'PUT' | 'DELETE'
  body?: unknown
  idempotencyKey?: string
  signal?: AbortSignal
}

const JAPANESE = /[\u3040-\u30ff\u4e00-\u9fff]/

/** Some server errors (routing, CSRF, low-level validation) are English; never show them raw. */
export function userMessage(status: number, message: string | undefined): string {
  if (message && JAPANESE.test(message)) return message
  if (status === 401) return 'ログインし直してください'
  if (status === 403) return 'この操作は許可されていません'
  if (status === 404) return '見つかりません'
  if (status === 409) return '状態が変わりました。更新してからやり直してください'
  if (status === 429) return '操作が多すぎます。少し待ってからやり直してください'
  if (status >= 400 && status < 500) return '入力内容を確認してください'
  if (status >= 500) return 'サーバーで問題が発生しました。しばらくしてからやり直してください'
  return '通信できません'
}

type SessionWatch = { generation: () => number; expired: (generation: number) => void }
let sessionWatch: SessionWatch | null = null
/**
 * Registered by the app state so any request that finds the session gone signs the viewer out.
 * Each request remembers the session generation it was sent under, so a late 401 from a session
 * that was already replaced (logout, re-login) cannot clear the new one.
 */
export function onSessionExpired(watch: SessionWatch | null): void { sessionWatch = watch }

async function request<T>(path: string, opts: RequestOptions = {}): Promise<T> {
  const method = opts.method ?? 'GET'
  const generation = sessionWatch?.generation()
  const headers: Record<string, string> = {
    Accept: 'application/json',
    'X-Requested-With': 'kabu-sim',
  }
  if (opts.body !== undefined) headers['Content-Type'] = 'application/json'
  if (opts.idempotencyKey) headers['Idempotency-Key'] = opts.idempotencyKey
  // The browser's own text ("Failed to fetch") is English and says nothing useful. The request may still have arrived.
  const lost = (error: unknown): never => {
    throw opts.signal?.aborted ? error : new Error('サーバーと通信できませんでした')
  }
  const response = await fetch(`${BASE}${path}`, {
    method,
    credentials: 'include',
    headers,
    body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined,
    signal: opts.signal,
  }).catch(lost)
  if (response.status === 204) return undefined as T
  const text = await response.text().catch(lost)
  let data: unknown = null
  if (text) {
    try { data = JSON.parse(text) } catch { data = null }
  }
  if (!response.ok) {
    const body = (data ?? {}) as ApiErrorBody
    const code = body.error?.code ?? 'HTTP_ERROR'
    if (response.status === 401 && code === 'UNAUTHENTICATED' && !path.startsWith('/auth/') && generation !== undefined) sessionWatch?.expired(generation)
    throw new ApiError(
      response.status,
      code,
      userMessage(response.status, body.error?.message),
      body.error?.retryable ?? false,
      body.error?.details ?? null,
      body.error?.requestId,
    )
  }
  return data as T
}

async function confirmed<T>(pending: Promise<T>, valid: (receipt: T) => boolean, message = '送信結果を確認できません'): Promise<T> {
  const receipt = await pending
  if (!receipt || !valid(receipt)) throw new Error(message)
  return receipt
}

export function newIdempotencyKey(): string {
  if (typeof crypto !== 'undefined' && 'randomUUID' in crypto) return crypto.randomUUID()
  return `web-${Date.now()}-${Math.random().toString(36).slice(2)}`
}

const q = (params: Record<string, string | number | boolean | undefined>) => {
  const s = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== '') s.set(k, String(v))
  const text = s.toString()
  return text ? `?${text}` : ''
}

export type MeResponse = { user: User; session: Session; settings: Settings }

const marketReads = new Map<string, { until: number; pending: Promise<unknown> }>()

function marketRead<T>(path: string, ttlMs: number): Promise<T> {
  const now = Date.now()
  const cached = marketReads.get(path)
  if (cached && cached.until > now) return cached.pending as Promise<T>
  if (marketReads.size >= 64) {
    const oldest = marketReads.keys().next().value
    if (oldest !== undefined) marketReads.delete(oldest)
  }
  const pending = request<T>(path).catch((error: unknown) => {
    if (marketReads.get(path)?.pending === pending) marketReads.delete(path)
    throw error
  })
  marketReads.set(path, { until: now + ttlMs, pending })
  return pending
}

export const auth = {
  register: (body: { email: string; password: string; mode: 'EASY' | 'FULL'; initialFunds?: string; accountName?: string; initialCurrency?: 'JPY' | 'USD' }) =>
    request<AuthPayload>('/auth/register', { method: 'POST', body }),
  login: (body: { email: string; password: string }) =>
    request<AuthPayload>('/auth/login', { method: 'POST', body }),
  logout: () => request<void>('/auth/logout', { method: 'POST' }),
  me: () => request<MeResponse>('/auth/me'),
  sessions: () => request<{ sessions: Session[]; currentSessionId: string }>('/auth/sessions'),
  revokeSession: (id: string) => request<void>(`/auth/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  password: (body: { currentPassword: string; newPassword: string }) =>
    request<{ ok: boolean }>('/auth/password', { method: 'POST', body }),
}

export const accounts = {
  list: () => request<AccountsOverview>('/accounts'),
  create: (body: { name?: string; mode: 'EASY' | 'FULL'; initialFunds?: string; currency?: 'JPY' | 'USD' }, idempotencyKey: string) =>
    confirmed(request<{ account: Account }>('/accounts', { method: 'POST', body, idempotencyKey }),
      (receipt) => Boolean(receipt.account?.id)),
  get: (id: string) => request<AccountDetail>(`/accounts/${encodeURIComponent(id)}`),
  patch: (id: string, body: { name?: string; mode?: 'EASY' | 'FULL' }) =>
    request<AccountDetail>(`/accounts/${encodeURIComponent(id)}`, { method: 'PATCH', body }),
  deposit: (id: string, body: { currency: 'JPY' | 'USD'; amount: string }, idempotencyKey: string) =>
    confirmed(request<{ account: AccountDetail }>(`/accounts/${encodeURIComponent(id)}/deposits`, { method: 'POST', body, idempotencyKey }),
      (receipt) => receipt.account?.id === id),
  ledger: (id: string) => request<{ entries: Array<Record<string, string>> }>(`/accounts/${encodeURIComponent(id)}/ledger`),
  chartPrefs: (accountId: string, instrumentId: string) =>
    request<ChartPrefs>(`/accounts/${encodeURIComponent(accountId)}/instruments/${encodeURIComponent(instrumentId)}/chart-prefs`),
  saveChartPrefs: (accountId: string, instrumentId: string, prefs: ChartPrefs) =>
    request<ChartPrefs>(`/accounts/${encodeURIComponent(accountId)}/instruments/${encodeURIComponent(instrumentId)}/chart-prefs`, { method: 'PUT', body: prefs }),
  remainderEstimate: (accountId: string, instrumentId: string) =>
    request<import('./types').RemainderEstimate>(`/accounts/${encodeURIComponent(accountId)}/holdings/${encodeURIComponent(instrumentId)}/sell-remainder/estimate`),
  sellRemainder: (accountId: string, instrumentId: string, idempotencyKey: string, body: { quantity: string; price: string; expectedVersion: number }) =>
    confirmed(request<{ order: Order; fill: unknown }>(`/accounts/${encodeURIComponent(accountId)}/holdings/${encodeURIComponent(instrumentId)}/sell-remainder`, { method: 'POST', body, idempotencyKey }),
      (receipt) => Boolean(receipt.order?.id)),
}

export const market = {
  search: (query: string, market?: 'JP' | 'US', signal?: AbortSignal) =>
    request<{ results: SearchRow[]; warning?: string }>(`/instruments/search${q({ q: query, market })}`, { signal }),
  instrument: (id: string) =>
    request<{ instrument: Instrument; quote: Quote | null; quoteStatus?: string; companyCached: boolean }>(`/instruments/${encodeURIComponent(id)}`),
  refreshQuote: (id: string) =>
    request<{ quote: Quote }>(`/instruments/${encodeURIComponent(id)}/refresh`, { method: 'POST' }),
  bars: (id: string, range: string, interval: string, adjusted = false) =>
    marketRead<BarsResult>(`/instruments/${encodeURIComponent(id)}/bars${q({ range, interval, adjusted })}`, 15000),
  company: (id: string) => marketRead<CompanyResult>(`/instruments/${encodeURIComponent(id)}/company`, 120000),
  events: (id: string) => marketRead<EventsResult>(`/instruments/${encodeURIComponent(id)}/events`, 120000),
  rankings: (params: { market: 'JP' | 'US'; preset: string; minPrice?: string; maxPrice?: string; minChange?: string; maxChange?: string; minVolume?: string; sector?: string; sort?: string; limit?: number }) =>
    request<RankingResult>(`/markets/rankings${q(params)}`),
  watchlist: () => request<{ items: WatchRow[] }>('/watchlist'),
  addWatch: (instrumentId: string) => request<Record<string, unknown>>('/watchlist', { method: 'POST', body: { instrumentId } }),
  removeWatch: (instrumentId: string) => request<void>(`/watchlist/${encodeURIComponent(instrumentId)}`, { method: 'DELETE' }),
}

export const portfolio = {
  analytics: (range: import('./types').PortfolioRange, signal?: AbortSignal) =>
    request<import('./types').PortfolioAnalytics>(`/portfolio/analytics${q({ range })}`, { signal }),
}

function submitOrder(path: string, input: OrderInput, idempotencyKey: string): Promise<OrderResponse> {
  return confirmed(request<OrderResponse>(path, { method: 'POST', body: input, idempotencyKey }),
    (receipt) => Boolean(receipt.order?.id || (Array.isArray(receipt.orders) && receipt.orders.some((order) => order?.id))),
    '注文の受付結果を確認できません')
}

export const orders = {
  estimate: (input: OrderInput, signal?: AbortSignal) => request<OrderEstimate>('/orders/estimate', { method: 'POST', body: input, signal }),
  easy: (input: OrderInput, idempotencyKey: string) => submitOrder('/orders/easy', input, idempotencyKey),
  place: (input: OrderInput, idempotencyKey: string) => submitOrder('/orders', input, idempotencyKey),
  list: (accountId: string, status?: string, limit?: number, beforeId?: string) => request<{ orders: Order[]; nextCursor?: string }>(`/orders${q({ accountId, status, limit, beforeId })}`),
  get: (id: string) => request<{ order: Order; fills: import('./types').Fill[] }>(`/orders/${encodeURIComponent(id)}`),
  cancel: (id: string) => request<{ order: Order }>(`/orders/${encodeURIComponent(id)}/cancel`, { method: 'POST', body: {} }),
}

export const transfers = {
  preview: (input: TransferInput) => request<TransferPreview>('/transfers/preview', { method: 'POST', body: input }),
  commit: (input: TransferInput, idempotencyKey: string) =>
    confirmed(request<TransferResult>('/transfers', { method: 'POST', body: input, idempotencyKey }),
      (receipt) => Boolean(receipt.id)),
  list: () => request<{ transfers: TransferResult[] }>('/transfers'),
}

export const conversions = {
  quote: (body: { fromCurrency: 'JPY' | 'USD'; toCurrency: 'JPY' | 'USD'; amount: string }) =>
    request<ConversionQuote>('/conversions/quote', { method: 'POST', body }),
  commit: (body: { accountId: string; fromCurrency: 'JPY' | 'USD'; toCurrency: 'JPY' | 'USD'; amount: string }, idempotencyKey: string) =>
    confirmed(request<ConversionQuote>('/conversions', { method: 'POST', body, idempotencyKey }),
      (receipt) => receipt.fromCurrency === body.fromCurrency && receipt.toCurrency === body.toCurrency && Number(receipt.fromAmount) > 0 && Number(receipt.rate) > 0),
}

export const alerts = {
  list: () => request<{ alerts: Alert[] }>('/alerts'),
  create: (body: { instrumentId: string; condition: 'ABOVE' | 'BELOW'; price: string }, idempotencyKey: string) =>
    confirmed(request<Alert>('/alerts', { method: 'POST', body, idempotencyKey }), (receipt) => Boolean(receipt.id)),
  remove: (id: string) => request<void>(`/alerts/${encodeURIComponent(id)}`, { method: 'DELETE' }),
}

export const notifications = {
  list: (unread = false, before = '', beforeId = '', limit = 100) =>
    request<{ notifications: Notification[]; nextBefore: string; nextBeforeId: string }>(
      `/notifications${q({ unread, before, beforeId, limit })}`,
    ),
  read: (ids: string[] = []) => request<{ ok: boolean }>('/notifications/read', { method: 'POST', body: { ids } }),
}

export const settings = {
  get: () => request<Settings>('/settings'),
  patch: (body: Partial<Pick<Settings, 'density' | 'notifications' | 'dailySummary' | 'timezone'>>) =>
    request<Settings>('/settings', { method: 'PATCH', body }),
}

export const journal = {
  list: (accountId?: string, filter?: { orderId?: string; instrumentId?: string }) =>
    request<{ notes: JournalNote[] }>(`/journal${q({ accountId, ...filter })}`),
  add: (body: { accountId: string; instrumentId?: string; orderId?: string; body: string }) =>
    request<JournalNote>('/journal', { method: 'POST', body }),
}

export const system = {
  capabilities: () => request<Capabilities>('/capabilities'),
  health: () => request<{ ok: boolean; version: string; database: boolean }>('/health'),
}

export type StreamEvent = { type: string; data: Record<string, unknown>; at: string }

export function connectEvents(onEvent: (ev: StreamEvent) => void, onStatus?: (status: 'open' | 'error') => void, scope?: 'portfolio' | { instrument: string }): () => void {
  const query = scope === 'portfolio' ? '?mode=portfolio'
    : scope ? `?mode=quote&instrument=${encodeURIComponent(scope.instrument)}` : ''
  const handler = (event: MessageEvent) => {
    try {
      const parsed = JSON.parse(event.data) as StreamEvent
      onEvent(parsed)
    } catch {
      // A malformed stream frame is ignored; authoritative GET remains.
    }
  }
  const types: string[] = [
    'ready', 'quote', 'order.filled', 'order.updated', 'account.updated', 'account.created',
    'notification', 'notification.read', 'settings.updated', 'valuation', 'margin.call', 'margin.liquidated', 'transfer',
  ]
  let source: EventSource | null = null
  const open = () => {
    if (source) return
    source = new EventSource(`${BASE}/events${query}`, { withCredentials: true })
    for (const t of types) source.addEventListener(t, handler)
    source.onopen = () => onStatus?.('open')
    source.onerror = () => onStatus?.('error')
  }
  const close = () => { source?.close(); source = null }
  // A page kept in the back/forward cache would otherwise hold its stream
  // open; browsers allow only ~6 connections per host over HTTP/1.1, so a
  // few cached pages starve every later request. Close on hide, reopen on show.
  const onHide = () => close()
  const onShow = (event: PageTransitionEvent) => { if (event.persisted) open() }
  window.addEventListener('pagehide', onHide)
  window.addEventListener('pageshow', onShow)
  open()
  return () => {
    window.removeEventListener('pagehide', onHide)
    window.removeEventListener('pageshow', onShow)
    close()
  }
}
