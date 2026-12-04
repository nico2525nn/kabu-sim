import { beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from './api'
import { beginOperation, listUnresolved, markOperationFailed } from './operations'
import { retryOperation } from './retryOperation'

beforeEach(() => { localStorage.clear(); vi.restoreAllMocks() })

describe('uncertain operation retry', () => {
  it('retries the exact deposit body/key after transport loss, then new intent gets a new key', async () => {
    const payload = { currency: 'JPY', amount: '10000', expectedVersion: 3 }
    const op = beginOperation('deposit', 'acc1', payload, 3)
    const deposit = vi.spyOn(api.accounts, 'deposit').mockRejectedValueOnce(new TypeError('lost after commit'))
      .mockResolvedValue({ account: {} } as never)
    const first = await retryOperation(op)
    expect(first.ok).toBe(false)
    expect(deposit.mock.calls[0][2]).toBe(op.key)
    expect(beginOperation('deposit', 'acc1', payload, 3).key).toBe(op.key)
    const second = await retryOperation(beginOperation('deposit', 'acc1', payload, 3))
    expect(second.ok).toBe(true)
    expect(deposit.mock.calls[1][2]).toBe(op.key)
    expect(beginOperation('deposit', 'acc1', payload, 3).key).not.toBe(op.key)
  })

  it('definitive validation failure resolves the draft and does not retry it implicitly', async () => {
    const op = beginOperation('order', 'acc1', { accountId: 'acc1', instrumentId: 'JP', side: 'BUY', type: 'easy' }, 1)
    vi.spyOn(api.orders, 'easy').mockRejectedValueOnce(new api.ApiError(400, 'VALIDATION', 'bad quantity'))
    const result = await retryOperation(op)
    expect(result.ok).toBe(false)
    expect(listUnresolved('acc1')).toHaveLength(0)
    expect(beginOperation('order', 'acc1', op.payload, 1).key).not.toBe(op.key)
  })

  it('failed records are not listed as unresolved', () => {
    const op = beginOperation('deposit', 'acc1', { currency: 'JPY', amount: '1' }, 1)
    markOperationFailed(op, 'definitive')
    expect(listUnresolved('acc1')).toHaveLength(0)
  })

  it.each([
    [408, 'HTTP_ERROR'],
    [429, 'RATE_LIMITED'],
    [409, 'IDEMPOTENCY_CONFLICT'],
  ] as const)('keeps the original order after %s %s', async (status, code) => {
    const payload = { accountId: 'acc1', instrumentId: 'JP:7203', side: 'BUY', type: 'easy', amountJpy: '10000' }
    const op = beginOperation('order', 'acc1', payload, 1)
    vi.spyOn(api.orders, 'easy').mockRejectedValueOnce(new api.ApiError(status, code, 'try again'))
    expect((await retryOperation(op)).ok).toBe(false)
    expect(listUnresolved('acc1')).toMatchObject([{ key: op.key, status: 'unknown' }])
  })
})
