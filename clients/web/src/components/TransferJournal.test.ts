import { beforeEach, describe, expect, it } from 'vitest'
import { beginOperation, beginTransferOperation, markOperationUnknown } from '../operations'
import type { TransferInput } from '../types'

const owner = 'acc1'
const origin = window.location.origin
const prefix = 'kabu.operation.'

function writeLegacy(scope: string, fingerprint: string, payload: unknown, key: string) {
  localStorage.setItem(`${prefix}${origin}.${scope}.${encodeURIComponent(owner)}.${encodeURIComponent(fingerprint)}`, JSON.stringify({
    id: `legacy-${scope}`, scope, owner, origin, fingerprint, key, payload, status: 'unknown', createdAt: '',
  }))
}

describe('versionless wire journal compatibility', () => {
  beforeEach(() => localStorage.clear())

  it('reuses a transfer key after version changes and accepts a legacy versioned record', () => {
    const command: TransferInput = { fromAccountId: owner, toAccountId: 'acc2', cash: [{ currency: 'JPY', amount: '10000' }], spot: [], margin: [] }
    const first = beginTransferOperation(owner, command)
    markOperationUnknown(first)
    const replay = beginTransferOperation(owner, command)
    expect(replay.key).toBe(first.key)

    localStorage.clear()
    writeLegacy('transfer', 'legacy-transfer', { command, expectedVersion: 1 }, 'legacy-key')
    const legacy = beginTransferOperation(owner, command)
    expect(legacy.key).toBe('legacy-key')
  })

  it('does not duplicate deposit/convert after a version change, but keeps order/remainder versioned', () => {
    const deposit1 = beginOperation('deposit', owner, { currency: 'JPY', amount: '1000', expectedVersion: 1 }, 1)
    markOperationUnknown(deposit1)
    expect(beginOperation('deposit', owner, { currency: 'JPY', amount: '1000', expectedVersion: 2 }, 2).key).toBe(deposit1.key)

    const convert1 = beginOperation('convert', owner, { accountId: owner, fromCurrency: 'JPY', toCurrency: 'USD', amount: '1000', expectedVersion: 1 }, 1)
    markOperationUnknown(convert1)
    expect(beginOperation('convert', owner, { accountId: owner, fromCurrency: 'JPY', toCurrency: 'USD', amount: '1000', expectedVersion: 2 }, 2).key).toBe(convert1.key)

    const order1 = beginOperation('order', owner, { accountId: owner, expectedVersion: 1 }, 1)
    markOperationUnknown(order1)
    expect(beginOperation('order', owner, { accountId: owner, expectedVersion: 2 }, 2).key).not.toBe(order1.key)

    const remainder1 = beginOperation('remainder', owner, { instrumentId: 'JP:7203', expectedVersion: 1 }, 1)
    markOperationUnknown(remainder1)
    expect(beginOperation('remainder', owner, { instrumentId: 'JP:7203', expectedVersion: 2 }, 2).key).not.toBe(remainder1.key)
  })

  it('reuses legacy deposit/convert payloads by wire body', () => {
    writeLegacy('deposit', 'legacy-deposit', { currency: 'JPY', amount: '1000', expectedVersion: 9 }, 'legacy-deposit-key')
    expect(beginOperation('deposit', owner, { currency: 'JPY', amount: '1000', expectedVersion: 10 }, 10).key).toBe('legacy-deposit-key')
    writeLegacy('convert', 'legacy-convert', { accountId: owner, fromCurrency: 'JPY', toCurrency: 'USD', amount: '1000', expectedVersion: 9 }, 'legacy-convert-key')
    expect(beginOperation('convert', owner, { accountId: owner, fromCurrency: 'JPY', toCurrency: 'USD', amount: '1000', expectedVersion: 10 }, 10).key).toBe('legacy-convert-key')
  })
})
