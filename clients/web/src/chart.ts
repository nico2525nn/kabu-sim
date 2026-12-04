import type { Bar, Drawing } from './types'

export interface NumericBar {
  t: string
  time: number
  o: number
  h: number
  l: number
  c: number
  v: number
}

export function numericBars(bars: Bar[]): NumericBar[] {
  return bars
    .map((b) => ({
      t: b.t,
      time: new Date(b.t).getTime(),
      o: Number(b.o),
      h: Number(b.h),
      l: Number(b.l),
      c: Number(b.c),
      v: Number(b.v),
    }))
    .filter((b) => [b.time, b.o, b.h, b.l, b.c, b.v].every((n) => Number.isFinite(n)) && b.c > 0)
}

export function movingAverage(values: number[], period: number): Array<number | null> {
  if (period <= 0) return values.map(() => null)
  const out: Array<number | null> = []
  let sum = 0
  for (let i = 0; i < values.length; i++) {
    sum += values[i]
    if (i >= period) sum -= values[i - period]
    out.push(i >= period - 1 ? sum / period : null)
  }
  return out
}

export function rsi(values: number[], period = 14): Array<number | null> {
  if (values.length <= period) return values.map(() => null)
  const out: Array<number | null> = values.map(() => null)
  let gain = 0
  let loss = 0
  for (let i = 1; i <= period; i++) {
    const d = values[i] - values[i - 1]
    if (d >= 0) gain += d
    else loss -= d
  }
  let avgGain = gain / period
  let avgLoss = loss / period
  out[period] = avgLoss === 0 ? 100 : 100 - 100 / (1 + avgGain / avgLoss)
  for (let i = period + 1; i < values.length; i++) {
    const d = values[i] - values[i - 1]
    const g = d > 0 ? d : 0
    const l = d < 0 ? -d : 0
    avgGain = (avgGain * (period - 1) + g) / period
    avgLoss = (avgLoss * (period - 1) + l) / period
    out[i] = avgLoss === 0 ? 100 : 100 - 100 / (1 + avgGain / avgLoss)
  }
  return out
}

export function niceTicks(min: number, max: number, count = 5): number[] {
  if (!Number.isFinite(min) || !Number.isFinite(max) || min === max) return [min]
  const span = max - min
  const step0 = span / Math.max(1, count)
  const mag = Math.pow(10, Math.floor(Math.log10(step0)))
  const norm = step0 / mag
  const step = (norm >= 5 ? 10 : norm >= 2 ? 5 : norm >= 1 ? 2 : 1) * mag
  const first = Math.ceil(min / step) * step
  const out: number[] = []
  for (let v = first; v <= max + step * 0.01; v += step) out.push(Number(v.toFixed(8)))
  return out
}

export function drawingKey(d: Drawing): string {
  return d.type === 'horizontal' ? `h:${d.price}` : `t:${d.points[0].t}:${d.points[1].t}`
}

export function clampDrawingPrice(price: number, low: number, high: number): number {
  return Math.min(high, Math.max(low, price))
}

export function validChartInterval(range: string, interval: string): boolean {
  if (interval === '1m') return range === '1d' || range === '5d'
  if (interval === '5m' || interval === '15m' || interval === '30m') return ['1d', '5d', '1mo'].includes(range)
  if (interval === '60m') return range !== '5y'
  return true
}

/**
 * Interval to use after the range changes: keep the current one when it still makes a
 * readable chart, otherwise the natural bar size for that range (a 1-day range on daily
 * bars would be a single candle).
 */
export function intervalForRange(range: string, current: string): string {
  const coarse = current === '1d' || current === '1wk'
  if (range === '1d' && coarse) return '5m'
  if (range === '5d' && coarse) return '30m'
  if (range === '1mo' && current === '1wk') return '1d'
  if (validChartInterval(range, current)) return current
  return range === '5y' ? '1wk' : range === '1d' ? '5m' : range === '5d' ? '30m' : '1d'
}
