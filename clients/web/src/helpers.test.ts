import { beforeEach, describe, expect, it } from 'vitest'
import { normalizeNumberText } from './components/ui'
import { returnPath } from './authRedirect'
import { intervalForRange } from './chart'
import { ApiError } from './api'
import { beginOperation, listUnresolved } from './operations'
import { settleFailedOperation } from './retryOperation'

describe('normalizeNumberText', () => {
  it('turns full-width digits, separators and signs into plain ASCII', () => {
    expect(normalizeNumberText('１０，０００')).toBe('10000')
    expect(normalizeNumberText('１．５')).toBe('1.5')
    expect(normalizeNumberText('－１')).toBe('-1')
    expect(normalizeNumberText('1,234 567')).toBe('1234567')
  })
})

describe('returnPath', () => {
  it('returns to the protected page only for same-origin paths', () => {
    expect(returnPath({ from: '/orders?status=open' })).toBe('/orders?status=open')
    expect(returnPath({ from: '//evil.example' })).toBe('/')
    expect(returnPath({ from: 'https://evil.example' })).toBe('/')
    expect(returnPath({ from: '/login' })).toBe('/')
    expect(returnPath({ from: '/register' })).toBe('/')
    expect(returnPath(null)).toBe('/')
  })
})

describe('intervalForRange', () => {
  it('picks an intraday interval when narrowing to one day or five days', () => {
    expect(intervalForRange('1d', '1d')).toBe('5m')
    expect(intervalForRange('5d', '1wk')).toBe('30m')
    expect(intervalForRange('1mo', '1wk')).toBe('1d')
  })
})

describe('settleFailedOperation', () => {
  beforeEach(() => localStorage.clear())
  it('drops a command the server refused but keeps an ambiguous one for retry', () => {
    const refused = beginOperation('deposit', 'A', { amount: '-1' })
    settleFailedOperation(refused, new ApiError(400, 'VALIDATION', '入金額は0より大きい金額にしてください'))
    expect(listUnresolved('A').map((o) => o.id)).not.toContain(refused.id)

    const lost = beginOperation('deposit', 'A', { amount: '100' })
    settleFailedOperation(lost, new TypeError('Failed to fetch'))
    expect(listUnresolved('A').map((o) => o.id)).toContain(lost.id)
  })
})
