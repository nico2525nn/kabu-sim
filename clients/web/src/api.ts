import type {
  Account, AccountDetail, AccountsOverview, Alert, ApiErrorBody, AuthPayload, BarsResult,
  Capabilities, ChartPrefs, CompanyResult, ConversionQuote, EventsResult, Instrument, JournalNote,
  Notification, Order, OrderEstimate, OrderInput, OrderResponse, Quote, RankingResult, SearchRow,
  Session, Settings, TransferInput, TransferPreview, TransferResult, User, WatchRow,
} from './types'

const BASE = (import.meta.env.VITE_API_BASE as string | undefined) ?? '/api/v1'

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

type RequestOptions = {
  method?: 'GET' | 'POST' | 'PATCH' | 'PUT' | 'DELETE'
  body?: unknown
  idempotencyKey?: string
  signal?: AbortSignal
}

async function request<T>(path: string, opts: RequestOptions = {}): Promise<T> {
  const method = opts.method ?? 'GET'
  const headers: Record<string, string> = {
    Accept: 'application/json',
    'X-Requested-With': 'kabu-sim',
  }
  if (opts.body !== undefined) headers['Content-Type'] = 'application/json'
  if (opts.idempotencyKey) headers['Idempotency-Key'] = opts.idempotencyKey
  const response = await fetch(`${BASE}${path}`, {
    method,
    credentials: 'include',
    headers,
    body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined,
    signal: opts.signal,
  })
  if (response.status === 204) return undefined as T
  const text = await response.text()
  let data: unknown = null
  if (text) {
    try { data = JSON.parse(text) } catch { data = null }
  }
  if (!response.ok) {
    const body = (data ?? {}) as ApiErrorBody
    throw new ApiError(
      response.status,
      body.error?.code ?? 'HTTP_ERROR',
      body.error?.message ?? `HTTP ${response.status}`,
      body.error?.retryable ?? false,
      body.error?.details ?? null,
      body.error?.requestId,
    )
  }
  return data as T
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
  create: (body: { name?: string; mode: 'EASY' | 'FULL'; initialFunds?: string; currency?: 'JPY' | 'USD' }) =>
    request<{ account: Account }>('/accounts', { method: 'POST', body }),
  get: (id: string) => request<AccountDetail>(`/accounts/${encodeURIComponent(id)}`),
  patch: (id: string, body: { name?: string; mode?: 'EASY' | 'FULL' }) =>
    request<AccountDetail>(`/accounts/${encodeURIComponent(id)}`, { method: 'PATCH', body }),
  deposit: (id: string, body: { currency: 'JPY' | 'USD'; amount: string }, idempotencyKey: string) =>
    request<{ account: AccountDetail }>(`/accounts/${encodeURIComponent(id)}/deposits`, { method: 'POST', body, idempotencyKey }),
  ledger: (id: string) => request<{ entries: Array<Record<string, string>> }>(`/accounts/${encodeURIComponent(id)}/ledger`),
  chartPrefs: (accountId: string, instrumentId: string) =>
    request<ChartPrefs>(`/accounts/${encodeURIComponent(accountId)}/instruments/${encodeURIComponent(instrumentId)}/chart-prefs`),
  saveChartPrefs: (accountId: string, instrumentId: string, prefs: ChartPrefs) =>
    request<ChartPrefs>(`/accounts/${encodeURIComponent(accountId)}/instruments/${encodeURIComponent(instrumentId)}/chart-prefs`, { method: 'PUT', body: prefs }),
  remainderEstimate: (accountId: string, instrumentId: string) =>
    request<import('./types').RemainderEstimate>(`/accounts/${encodeURIComponent(accountId)}/holdings/${encodeURIComponent(instrumentId)}/sell-remainder/estimate`),
  sellRemainder: (accountId: string, instrumentId: string, idempotencyKey: string, body: { quantity: string; price: string; expectedVersion: number }) =>
    request<{ order: Order; fill: unknown }>(`/accounts/${encodeURIComponent(accountId)}/holdings/${encodeURIComponent(instrumentId)}/sell-remainder`, { method: 'POST', body, idempotencyKey }),
}

export const market = {
  search: (query: string, market?: 'JP' | 'US') =>
    request<{ results: SearchRow[]; warning?: string }>(`/instruments/search${q({ q: query, market })}`),
  instrument: (id: string) =>
    request<{ instrument: Instrument; quote: Quote | null; quoteStatus?: string; companyCached: boolean }>(`/instruments/${encodeURIComponent(id)}`),
  refreshQuote: (id: string) =>
    request<{ quote: Quote }>(`/instruments/${encodeURIComponent(id)}/refresh`, { method: 'POST' }),
  bars: (id: string, range: string, interval: string, adjusted = false) =>
    request<BarsResult>(`/instruments/${encodeURIComponent(id)}/bars${q({ range, interval, adjusted })}`),
  company: (id: string) => request<CompanyResult>(`/instruments/${encodeURIComponent(id)}/company`),
  events: (id: string) => request<EventsResult>(`/instruments/${encodeURIComponent(id)}/events`),
  rankings: (params: { market: 'JP' | 'US'; preset: string; minPrice?: string; maxPrice?: string; minChange?: string; maxChange?: string; minVolume?: string; sector?: string; sort?: string; limit?: number }) =>
    request<RankingResult>(`/markets/rankings${q(params)}`),
  watchlist: () => request<{ items: WatchRow[] }>('/watchlist'),
  addWatch: (instrumentId: string) => request<Record<string, unknown>>('/watchlist', { method: 'POST', body: { instrumentId } }),
  removeWatch: (instrumentId: string) => request<void>(`/watchlist/${encodeURIComponent(instrumentId)}`, { method: 'DELETE' }),
}

export const orders = {
  estimate: (input: OrderInput) => request<OrderEstimate>('/orders/estimate', { method: 'POST', body: input }),
  easy: (input: OrderInput, idempotencyKey: string) => request<OrderResponse>('/orders/easy', { method: 'POST', body: input, idempotencyKey }),
  place: (input: OrderInput, idempotencyKey: string) => request<OrderResponse>('/orders', { method: 'POST', body: input, idempotencyKey }),
  list: (accountId: string, status?: string) => request<{ orders: Order[] }>(`/orders${q({ accountId, status })}`),
  get: (id: string) => request<{ order: Order; fills: import('./types').Fill[] }>(`/orders/${encodeURIComponent(id)}`),
  cancel: (id: string) => request<{ order: Order }>(`/orders/${encodeURIComponent(id)}/cancel`, { method: 'POST', body: {} }),
}

export const transfers = {
  preview: (input: TransferInput) => request<TransferPreview>('/transfers/preview', { method: 'POST', body: input }),
  commit: (input: TransferInput, idempotencyKey: string) => request<TransferResult>('/transfers', { method: 'POST', body: input, idempotencyKey }),
  list: () => request<{ transfers: TransferResult[] }>('/transfers'),
}

export const conversions = {
  quote: (body: { fromCurrency: 'JPY' | 'USD'; toCurrency: 'JPY' | 'USD'; amount: string }) =>
    request<ConversionQuote>('/conversions/quote', { method: 'POST', body }),
  commit: (body: { accountId: string; fromCurrency: 'JPY' | 'USD'; toCurrency: 'JPY' | 'USD'; amount: string }, idempotencyKey: string) =>
    request<ConversionQuote>('/conversions', { method: 'POST', body, idempotencyKey }),
}

export const alerts = {
  list: () => request<{ alerts: Alert[] }>('/alerts'),
  create: (body: { instrumentId: string; condition: 'ABOVE' | 'BELOW'; price: string }) =>
    request<Alert>('/alerts', { method: 'POST', body }),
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
  list: (accountId?: string) => request<{ notes: JournalNote[] }>(`/journal${q({ accountId })}`),
  add: (body: { accountId: string; instrumentId?: string; orderId?: string; body: string }) =>
    request<JournalNote>('/journal', { method: 'POST', body }),
}

export const system = {
  capabilities: () => request<Capabilities>('/capabilities'),
  health: () => request<{ ok: boolean; version: string; database: boolean }>('/health'),
}

export type StreamEvent = { type: string; data: Record<string, unknown>; at: string }

export function connectEvents(onEvent: (ev: StreamEvent) => void, onStatus?: (status: 'open' | 'error') => void): () => void {
  const source = new EventSource(`${BASE}/events`, { withCredentials: true })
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
    'notification', 'margin.call', 'margin.liquidated', 'transfer',
  ]
  for (const t of types) source.addEventListener(t, handler)
  source.onopen = () => onStatus?.('open')
  source.onerror = () => onStatus?.('error')
  return () => source.close()
}
