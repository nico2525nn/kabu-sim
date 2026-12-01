import { describe, expect, it } from 'vitest'
import { changeClass, formatMoney, formatPercent, formatQuantity, modeLabel, statusLabel } from './format'

describe('format', () => {
  it('formats currencies without losing sign', () => {
    expect(formatMoney('2000000', 'JPY')).toContain('2,000,000')
    expect(formatMoney('-1500', 'JPY')).toContain('-')
    expect(formatMoney('12.5', 'USD')).toContain('12.50')
    expect(formatPercent('6.666')).toBe('+6.67%')
    expect(formatPercent(null)).toBe('—')
  })
  it('keeps up to six fractional quantity places', () => {
    expect(formatQuantity('29.550827')).toContain('29.550827')
  })
  it('preserves exact holdings after corporate actions', () => {
    expect(formatQuantity('0.3333333')).toBe('0.3333333')
    expect(formatQuantity('123456789012345.00000001')).toBe('123,456,789,012,345.00000001')
    expect(formatQuantity('-0.0000001')).toBe('-0.0000001')
    expect(formatQuantity('1.2300000')).toBe('1.23')
  })
  it('maps financial colors and labels', () => {
    expect(changeClass('1')).toBe('gain')
    expect(changeClass('-1')).toBe('loss')
    expect(changeClass('0')).toBe('neutral')
    expect(modeLabel('EASY')).toBe('かんたん')
    expect(statusLabel('PENDING')).toBe('予約')
  })
})
