import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, expect, it, vi } from 'vitest'
import * as api from '../api'
import type { Alert } from '../types'
import { InstrumentPage } from './InstrumentPage'

vi.mock('../state', () => ({ useApp: () => ({ accounts: [], lastQuotes: {}, ordersRevision: 0, streamState: 'open', selectedAccount: null, settings: { density: 'DETAIL' }, showToast: () => undefined, selectAccount: () => undefined, refreshAccounts: async () => undefined }) }))
vi.mock('../components/PriceChart', () => ({ PriceChart: () => null }))
vi.mock('../components/OrderTicket', () => ({ OrderTicket: () => null }))
afterEach(() => vi.restoreAllMocks())

const instrument = { id: 'JP:7203', market: 'JP', exchange: 'JPX', localSymbol: '7203', name: 'Toyota', currency: 'JPY', quoteType: 'EQUITY', lotSize: '100', active: true, updatedAt: '' }

// A server that keeps receipts: a repeated key gets the first answer, even if the alert is gone.
function serve() {
  const server = { alerts: [] as Alert[], receipts: new Map<string, Alert>(), keys: [] as string[], lose: false, offline: false }
  vi.spyOn(api.market, 'instrument').mockResolvedValue({ instrument, quote: null } as never)
  vi.spyOn(api.market, 'watchlist').mockResolvedValue({ items: [] })
  vi.spyOn(api.market, 'company').mockResolvedValue({} as never)
  vi.spyOn(api.market, 'events').mockResolvedValue({ events: [] } as never)
  vi.spyOn(api.alerts, 'list').mockImplementation(async () => {
    if (server.offline) throw new Error('offline')
    return { alerts: [...server.alerts] }
  })
  vi.spyOn(api.alerts, 'remove').mockImplementation(async (id) => { server.alerts = server.alerts.filter((a) => a.id !== id) })
  vi.spyOn(api.alerts, 'create').mockImplementation(async (body, key = '') => {
    server.keys.push(key)
    let alert = server.receipts.get(key)
    if (!alert) {
      alert = { ...body, id: `a${server.receipts.size + 1}`, symbol: '7203', enabled: true, createdAt: '' } as Alert
      server.receipts.set(key, alert)
      server.alerts = [alert, ...server.alerts]
    }
    if (server.lose) throw new Error('lost')
    return alert
  })
  render(<MemoryRouter initialEntries={['/instruments/JP:7203']}><Routes><Route path="/instruments/:instrumentId" element={<InstrumentPage />} /></Routes></MemoryRouter>)
  return server
}
const open = async (price: string) => {
  fireEvent.click(await screen.findByRole('button', { name: '追加' }))
  fireEvent.change(screen.getByLabelText('アラート価格'), { target: { value: price } })
}
const save = () => fireEvent.click(screen.getByRole('button', { name: '保存' }))
const closed = () => waitFor(() => expect(screen.queryByRole('button', { name: '保存' })).toBeNull())

it('retries a lost alert with the same key and starts a new one after success', async () => {
  const server = serve()
  await open('3000')
  server.lose = server.offline = true
  save()
  await screen.findByText('アラートを作成できません')
  server.lose = server.offline = false
  save()
  await closed()
  expect(server.alerts).toHaveLength(1)
  await open('3000')
  save()
  await closed()
  expect(server.alerts).toHaveLength(2)
  expect(server.keys[1]).toBe(server.keys[0])
  expect(server.keys[2]).not.toBe(server.keys[0])
})

it('finds the saved alert when only the response was lost', async () => {
  const server = serve()
  await open('3000')
  server.lose = true
  save()
  await closed()
  expect(screen.queryByText('アラートを作成できません')).toBeNull()
  server.lose = false
  // The attempt is over: the same input after a delete is a new alert.
  fireEvent.click(await screen.findByRole('button', { name: '削除' }))
  await waitFor(() => expect(screen.queryByText('待機中')).toBeNull())
  await open('3000')
  save()
  await closed()
  expect(server.keys[1]).not.toBe(server.keys[0])
})

it('does not show an alert that was deleted before the retry', async () => {
  const server = serve()
  await open('3000')
  server.lose = server.offline = true
  save()
  await screen.findByText('アラートを作成できません')
  server.lose = server.offline = false
  server.alerts = []
  save()
  await screen.findByText('このアラートは削除されています。もう一度保存してください')
  expect(screen.queryByText('待機中')).toBeNull()
  save()
  await closed()
  expect(server.alerts).toHaveLength(1)
  await screen.findByText('待機中')
})

it('keeps the key of a lost alert when another alert is deleted', async () => {
  const server = serve()
  await open('5000')
  save()
  await closed()
  await open('3000')
  server.lose = server.offline = true
  save()
  await screen.findByText('アラートを作成できません')
  server.lose = server.offline = false
  fireEvent.click(screen.getByRole('button', { name: '削除' }))
  await waitFor(() => expect(screen.queryByText('待機中')).toBeNull())
  save()
  await closed()
  expect(server.alerts.map((a) => a.price)).toEqual(['3000'])
})
