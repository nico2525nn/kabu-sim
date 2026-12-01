import { beforeEach, afterEach, expect, it, vi } from 'vitest'
import { orders } from './api'
import { beginOperation, listUnresolved, markOperationUnknown } from './operations'
import { retryOperation } from './retryOperation'

beforeEach(() => localStorage.clear())
afterEach(() => vi.unstubAllGlobals())
it('actual HTTP serializer replays stored full command and original key after reload', async () => {
 const input = { accountId: 'A', instrumentId: 'US:AAPL', side: 'BUY' as const, product: 'CASH' as const, effect: 'OPEN' as const,
   type: 'LIMIT' as const, tif: 'DAY' as const, quantity: '3', limitPrice: '100.13', settlementCurrency: 'USD' as const, expectedVersion: 4,
   takeProfitPrice: '110', stopLossPrice: '90', memo: 'same frozen command' }
 const op = beginOperation('order', 'A', input, 4)
 const fetcher = vi.fn().mockRejectedValueOnce(new TypeError('response lost after server commit'))
   .mockResolvedValue(new Response(JSON.stringify({ orders: [{ id: 'order1', status: 'FILLED' }], fills: [] }), { status: 201 }))
 vi.stubGlobal('fetch', fetcher)
 await expect(orders.place(input, op.key)).rejects.toThrow()
 markOperationUnknown(op)
 const restored = listUnresolved('A')[0]
 expect(restored.expectedVersion).toBe(4)
 expect(listUnresolved('B')).toHaveLength(0)
 expect(await retryOperation(restored)).toEqual({ ok: true })
 for (const [url, opts] of fetcher.mock.calls) {
   expect(url).toBe('/api/v1/orders')
   expect(opts.body).toBe(JSON.stringify(input))
   expect(opts.headers['Idempotency-Key']).toBe(op.key)
 }
 expect(listUnresolved('A')).toHaveLength(0)
 expect(beginOperation('order', 'A', input, 4).key).not.toBe(op.key)
})
