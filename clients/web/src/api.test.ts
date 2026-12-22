import { afterEach, describe, expect, it, vi } from 'vitest'
import { accounts, newIdempotencyKey, onSessionExpired, orders } from './api'

describe('api client', () => {
  afterEach(() => vi.restoreAllMocks())

  it('sends cookie, CSRF and idempotency headers for money commands', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({ order: { id: 'o1' } }), { status: 201, headers: { 'Content-Type': 'application/json' } }))
    vi.stubGlobal('fetch', fetchMock)
    await orders.easy({ accountId: 'a', instrumentId: 'JP:7203', side: 'BUY', amountJpy: '10000' }, 'idem-1')
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/v1/orders/easy')
    expect(init.credentials).toBe('include')
    expect(init.headers['X-Requested-With']).toBe('kabu-sim')
    expect(init.headers['Idempotency-Key']).toBe('idem-1')
    expect(init.headers['Content-Type']).toBe('application/json')
    expect(JSON.parse(init.body)).toMatchObject({ accountId: 'a', amountJpy: '10000' })
  })

  it('parses machine-readable API errors', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ error: { code: 'MODE_BLOCKED', message: 'この口座では使えません', retryable: false, requestId: 'r1' } }), { status: 409 })))
    await expect(accounts.get('a')).rejects.toMatchObject({ status: 409, code: 'MODE_BLOCKED', message: 'この口座では使えません' })
  })

  it('reports a connection lost while the body arrives in Japanese', async () => {
    const body = new ReadableStream({ start(controller) { controller.error(new TypeError('network error')) } })
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(body, { status: 200 })))
    await expect(accounts.get('a')).rejects.toThrow('サーバーと通信できませんでした')
  })

  it('never surfaces raw English server messages', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(JSON.stringify({ error: { code: 'VALIDATION', message: 'invalid amount' } }), { status: 400 })))
    await expect(accounts.get('a')).rejects.toMatchObject({ status: 400, code: 'VALIDATION', message: '入力内容を確認してください' })
  })

  it('reports a 401 under the session generation the request was sent in', async () => {
    let respond!: (r: Response) => void
    vi.stubGlobal('fetch', vi.fn().mockImplementation(() => new Promise<Response>((r) => { respond = r })))
    let generation = 1
    const expired = vi.fn()
    onSessionExpired({ generation: () => generation, expired })
    try {
      const pending = accounts.list()
      generation = 2 // logout and a new login happen while the request is in flight
      respond(new Response(JSON.stringify({ error: { code: 'UNAUTHENTICATED', message: 'ログインしてください' } }), { status: 401 }))
      await expect(pending).rejects.toMatchObject({ status: 401 })
      expect(expired).toHaveBeenCalledWith(1)
    } finally { onSessionExpired(null) }
  })

  it('creates non-empty idempotency keys', () => {
    const a = newIdempotencyKey()
    const b = newIdempotencyKey()
    expect(a.length).toBeGreaterThan(8)
    expect(a).not.toBe(b)
  })

  it('handles 204 without JSON', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(null, { status: 204 })))
    await expect(accounts.get('x')).resolves.toBeUndefined()
  })
})
