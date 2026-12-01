import { describe, expect, it } from 'vitest'
import { movingAverage, niceTicks, numericBars, rsi } from './chart'

describe('chart math', () => {
  it('computes a trailing moving average', () => {
    expect(movingAverage([1, 2, 3, 4], 2)).toEqual([null, 1.5, 2.5, 3.5])
  })
  it('computes bounded RSI', () => {
    const values = Array.from({ length: 40 }, (_, i) => 100 + i)
    const r = rsi(values, 14)
    expect(r[13]).toBeNull()
    expect(r[39]).toBeGreaterThan(90)
    expect(r[39]).toBeLessThanOrEqual(100)
  })
  it('filters malformed bars and produces ticks', () => {
    const bars = numericBars([
      { t: '2026-11-30T00:00:00Z', o: '1', h: '3', l: '1', c: '2', v: '10' },
      { t: 'bad', o: '1', h: '1', l: '1', c: '1', v: '1' },
    ])
    expect(bars).toHaveLength(1)
    expect(niceTicks(0, 10, 4).length).toBeGreaterThan(1)
  })
})
