import { beforeEach, describe, expect, it } from 'vitest'
import { beginOperation, completeOperation, markOperationUnknown } from './operations'

beforeEach(() => localStorage.clear())

describe('durable operation journal', () => {
  it('reuses the exact unknown command key, then issues a fresh key after confirmed completion', () => {
    const payload = { accountId: 'A', amount: '10000', expectedVersion: 3 }
    const first = beginOperation('deposit', 'A', payload, 3)
    expect(first.expectedVersion).toBe(3)
    expect(beginOperation('deposit', 'A', payload, 3).key).toBe(first.key)
    markOperationUnknown(first)
    // Simulate a process reload: only localStorage remains.
    expect(beginOperation('deposit', 'A', payload, 3).key).toBe(first.key)
    completeOperation(first)
    const next = beginOperation('deposit', 'A', payload, 3)
    expect(next.key).not.toBe(first.key)
  })

  it('isolates accounts and prevents a stale completion from clearing a new intent', () => {
    const payload = { accountId: 'A', quantity: '100' }
    const old = beginOperation('order', 'A', payload, 1)
    const other = beginOperation('order', 'B', payload, 1)
    expect(other.key).not.toBe(old.key)
    completeOperation(old)
    const fresh = beginOperation('order', 'A', payload, 1)
    expect(fresh.key).not.toBe(old.key)
    // An old response arriving after the new intent must not remove it.
    completeOperation(old)
    expect(beginOperation('order', 'A', payload, 1).id).toBe(fresh.id)
  })
})
