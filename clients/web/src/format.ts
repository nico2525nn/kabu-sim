import type { Currency, Density, Fill, Mode, OrderInput, OrderType, Quote, Side } from './types'

export function mergeStreamQuote(stored: Quote | null | undefined, event: Quote): Quote {
  if (!stored) return event
  const observed = Date.parse(event.marketTime)
  const previous = Date.parse(stored.marketTime)
  if (!Number.isFinite(observed) || observed < previous ||
      (observed === previous && Date.parse(event.receivedAt) <= Date.parse(stored.receivedAt))) return stored
  return { ...event, previousClose: event.previousClose || stored.previousClose,
    dayHigh: event.dayHigh || stored.dayHigh, dayLow: event.dayLow || stored.dayLow,
    volume: event.volume || stored.volume }
}

export const jpy = new Intl.NumberFormat('ja-JP', { maximumFractionDigits: 0 })
export const usd = new Intl.NumberFormat('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 })

export function formatMoney(value: string | number | null | undefined, currency: Currency, opts: { signed?: boolean } = {}): string {
  if (value === null || value === undefined || value === '') return '—'
  const n = typeof value === 'number' ? value : Number(value)
  if (!Number.isFinite(n)) return '—'
  // "-¥3,125", not "¥-3,125": the sign leads the currency symbol.
  const sign = n < 0 ? '-' : opts.signed && n > 0 ? '+' : ''
  const abs = Math.abs(n)
  return `${sign}${currency === 'JPY' ? '¥' : '$'}${currency === 'JPY' ? jpy.format(abs) : usd.format(abs)}`
}

export function formatNumber(value: string | number | null | undefined, digits = 2): string {
  if (value === null || value === undefined || value === '') return '—'
  const n = typeof value === 'number' ? value : Number(value)
  if (!Number.isFinite(n)) return '—'
  return new Intl.NumberFormat('ja-JP', { maximumFractionDigits: digits }).format(n)
}

export function formatQuantity(value: string | number | null | undefined): string {
  if (value === null || value === undefined || value === '') return '—'
  const raw = typeof value === 'string' ? value : String(value)
  const exact = /^(-?)(\d+)(?:\.(\d+))?$/.exec(raw)
  if (exact) {
    const integer = BigInt(exact[2]).toLocaleString('ja-JP')
    const fraction = (exact[3] ?? '').replace(/0+$/, '')
    const sign = exact[1] && (BigInt(exact[2]) !== 0n || fraction) ? '-' : ''
    return `${sign}${integer}${fraction ? `.${fraction}` : ''}`
  }
  const n = Number(raw)
  if (!Number.isFinite(n)) return raw
  return new Intl.NumberFormat('ja-JP', { maximumFractionDigits: 6 }).format(n)
}

export function formatPrice(value: string | number | null | undefined, currency: Currency, maximumDigits?: number): string {
  const formatted = maximumDigits === undefined ? formatQuantity(value) : formatNumber(value, maximumDigits)
  if (formatted === '—') return formatted
  if (currency === 'JPY') return `¥${formatted}`
  const [dollars, fraction = ''] = formatted.split('.')
  return `$${dollars}.${fraction.padEnd(2, '0')}`
}

export function orderIntentLabel(product: string, side: Side, effect: string): string {
  if (product !== 'MARGIN') return side === 'SELL' ? '現物売却' : '現物買付'
  if (effect === 'CLOSE') return side === 'BUY' ? '買い返済' : '売り返済'
  return side === 'SELL' ? '売建' : '買建'
}

export function formatFillAmount(fill: Fill): { label: string; value: string } {
  if (fill.product === 'MARGIN') {
    return { label: fill.effect === 'CLOSE' ? '精算額' : '約定代金（円換算）', value: formatMoney(fill.settledAmountJpy, 'JPY') }
  }
  const label = fill.side === 'SELL' ? '受取額' : '支払額'
  if (fill.settledAmount !== undefined) return { label, value: formatPrice(fill.settledAmount, fill.settlementCurrency) }
  return {
    label: fill.settlementCurrency === 'USD' ? `${label}（円換算）` : label,
    value: formatMoney(fill.settledAmountJpy, 'JPY'),
  }
}

export function formatPercent(value: string | number | null | undefined): string {
  if (value === null || value === undefined || value === '') return '—'
  const n = typeof value === 'number' ? value : Number(value)
  if (!Number.isFinite(n)) return '—'
  return `${n > 0 ? '+' : ''}${n.toFixed(2)}%`
}

export function formatChange(value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return '—'
  return `${value > 0 ? '+' : ''}${value.toFixed(2)}%`
}

export function changeClass(value: string | number | null | undefined): string {
  const n = Number(value)
  if (!Number.isFinite(n) || n === 0) return 'neutral'
  return n > 0 ? 'gain' : 'loss'
}

export function formatTime(iso: string | null | undefined): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString('ja-JP', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' })
}

export function formatDateTime(iso: string | null | undefined): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString('ja-JP', { year: 'numeric', month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' })
}

export function relativeTime(iso: string | null | undefined): string {
  if (!iso) return ''
  const ms = Date.now() - new Date(iso).getTime()
  if (!Number.isFinite(ms)) return ''
  const min = Math.max(0, Math.round(ms / 60000))
  if (min < 1) return '今'
  if (min < 60) return `${min}分前`
  const h = Math.round(min / 60)
  if (h < 24) return `${h}時間前`
  return `${Math.round(h / 24)}日前`
}

export function modeLabel(mode: Mode): string {
  return mode === 'EASY' ? 'かんたん' : '本格'
}

export function densityLabel(density: Density): string {
  return density === 'BEGINNER' ? 'ひかえめ' : '詳細'
}

export function sideLabel(side: Side): string {
  return side === 'BUY' ? '買' : '売'
}

export function statusLabel(status: string): string {
  const map: Record<string, string> = {
    PENDING: '予約', ACTIVE: '有効', FILLED: '約定', CANCELLED: '取消', EXPIRED: '失効', REJECTED: '不可',
  }
  return map[status] ?? status
}

export function orderTypeLabel(type: OrderType | string): string {
  const map: Record<string, string> = { MARKET: '成行', LIMIT: '指値', STOP: '逆指値', OCO: 'OCO' }
  return map[type] ?? type
}

export function productLabel(product: string): string {
  return product === 'MARGIN' ? '信用' : '現物'
}

export function effectLabel(effect: string | null | undefined): string {
  return effect === 'CLOSE' ? '返済' : '新規'
}

export function tifLabel(tif: string | null | undefined): string {
  const map: Record<string, string> = { DAY: '当日', GTC: '無期限', GTD: '日時指定' }
  return map[tif ?? ''] ?? (tif || '—')
}

export function storedOrderDetails(input: OrderInput): Array<[string, string]> {
  const currency = input.instrumentId.startsWith('US:') ? '$' : '¥'
  const type = input.type === 'easy' ? 'かんたん' : orderTypeLabel(input.type ?? 'MARKET')
  const trade = input.product === 'MARGIN' ? `信用${effectLabel(input.effect)}` : '現物'
  const rows: Array<[string, string]> = [
    ['売買', `${sideLabel(input.side)} · ${trade} · ${type}`],
    input.amountJpy ? ['金額', `¥${formatQuantity(input.amountJpy)}`]
      : ['数量', input.sellAll ? '全株' : `${formatQuantity(input.quantity)}株`],
    ['決済', input.settlementCurrency ?? 'JPY'],
  ]
  if (input.marginPositionId) rows.push(['返済建玉', input.marginPositionId])
  for (const [label, price] of [
    ['指値', input.limitPrice], ['逆指値', input.stopPrice], ['利益確定', input.takeProfitPrice], ['損切り', input.stopLossPrice],
  ] as const) {
    if (price) rows.push([label, currency + formatQuantity(price)])
  }
  if (input.type !== 'easy') rows.push(['期間', tifLabel(input.tif ?? 'DAY')])
  if (input.validUntil) rows.push(['期限', formatDateTime(input.validUntil)])
  return rows
}

export function priceBasisLabel(basis: string): string {
  const map: Record<string, string> = {
    TRADED: '売買価格', SPLIT_ADJUSTED: '分割調整', TOTAL_RETURN_ADJUSTED: '配当込調整', UNKNOWN: '基準不明',
  }
  return map[basis] ?? basis
}

export function errorText(error: unknown): string {
  if (error instanceof Error) return error.message
  return '取得できません'
}

export function isNegative(value: string | number | null | undefined): boolean {
  const n = Number(value)
  return Number.isFinite(n) && n < 0
}

export function decimalValue(value: string | number | null | undefined): number {
  const n = typeof value === 'number' ? value : Number(value)
  return Number.isFinite(n) ? n : 0
}


export function marketStateLabel(state: string | null | undefined): string {
  const map: Record<string, string> = {
    PREPRE: '取引前', PRE: '取引前', PREOPEN: '取引前', OPEN: '取引中', REGULAR: '取引中', POSTPOST: '取引後', POST: '取引後', CLOSED: '取引時間外',
  }
  return map[state ?? ''] ?? '—'
}

export function ledgerKindLabel(kind: string): string {
  const map: Record<string, string> = {
    INITIAL_DEPOSIT: '初期入金', DEPOSIT: '入金', WITHDRAWAL: '出金', TRADE_BUY: '買付', TRADE_SELL: '売却',
    FEE: '手数料', TAX: '税', DIVIDEND: '配当', INTEREST: '利息', FX_CONVERSION: '両替', TRANSFER_IN: '移行受入', TRANSFER_OUT: '移行出庫',
    CONVERSION_IN: '両替（受取）', CONVERSION_OUT: '両替（支払）', MARGIN_OPEN: '信用新規', MARGIN_CLOSE: '信用返済',
    MARGIN_COLLATERAL: '保証金', MARGIN_TRANSFER: '信用建玉の移行', MARGIN_MAINTENANCE: '信用の諸費用', FORCED_LIQUIDATION: '強制返済',
    CORPORATE_ACTION_RESTATE: '株式分割などの調整', REMAINDER_SELL: '端株売却',
  }
  // An internal code must never reach the screen; unknown kinds read as a generic entry.
  return map[kind] ?? (/^[A-Z0-9_]+$/.test(kind) ? 'その他' : kind)
}

const exchangeNames: Record<string, string> = {
  NMS: 'NASDAQ', NGM: 'NASDAQ', NCM: 'NASDAQ', NASDAQ: 'NASDAQ', NYQ: 'NYSE', NYSE: 'NYSE',
  ASE: 'NYSE American', AMEX: 'NYSE American', NYSEAMERICAN: 'NYSE American', PCX: 'NYSE Arca', BTS: 'Cboe BZX',
}
/** Exchange shown to people: NASDAQ instead of the provider code NMS. */
export function exchangeLabel(code: string | null | undefined): string {
  if (!code) return ''
  return exchangeNames[code.toUpperCase()] ?? code
}
