import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, expect, it, vi } from 'vitest'
import * as api from '../api'
import { InstrumentPage } from './InstrumentPage'

vi.mock('../state', () => ({ useApp: () => ({ accounts: [], lastQuotes: {}, ordersRevision: 0, streamState: 'open', selectedAccount: null, settings: { density: 'DETAIL' }, showToast: () => undefined, selectAccount: () => undefined, refreshAccounts: async () => undefined }) }))
vi.mock('../components/PriceChart', () => ({ PriceChart: () => null }))
vi.mock('../components/OrderTicket', () => ({ OrderTicket: () => null }))
afterEach(() => vi.restoreAllMocks())

it('retries a lost alert with the same key and starts a new one after success', async () => {
  const instrument = { id: 'JP:7203', market: 'JP', exchange: 'JPX', localSymbol: '7203', name: 'Toyota', currency: 'JPY', quoteType: 'EQUITY', lotSize: '100', active: true, updatedAt: '' }
  vi.spyOn(api.market, 'instrument').mockResolvedValue({ instrument, quote: null } as never)
  vi.spyOn(api.market, 'watchlist').mockResolvedValue({ items: [] })
  vi.spyOn(api.market, 'company').mockResolvedValue({} as never)
  vi.spyOn(api.market, 'events').mockResolvedValue({ events: [] } as never)
  vi.spyOn(api.alerts, 'list').mockResolvedValue({ alerts: [] })
  const create = vi.spyOn(api.alerts, 'create').mockRejectedValueOnce(new Error('lost'))
    .mockResolvedValue({ id: 'a1', instrumentId: 'JP:7203', symbol: '7203', condition: 'ABOVE', price: '3000', enabled: true, createdAt: '' } as never)
  render(<MemoryRouter initialEntries={['/instruments/JP:7203']}><Routes><Route path="/instruments/:instrumentId" element={<InstrumentPage />} /></Routes></MemoryRouter>)
  const fill = async (price: string) => {
    fireEvent.click(await screen.findByRole('button', { name: '追加' }))
    fireEvent.change(screen.getByLabelText('アラート価格'), { target: { value: price } })
  }
  const save = () => fireEvent.click(screen.getByRole('button', { name: '保存' }))
  await fill('3000')
  save()
  await screen.findByText('アラートを作成できません')
  save()
  await waitFor(() => expect(create).toHaveBeenCalledTimes(2))
  await fill('3000')
  save()
  await waitFor(() => expect(create).toHaveBeenCalledTimes(3))
  const keys = create.mock.calls.map((call) => call[1])
  expect(keys[0]).toBeTruthy()
  expect(keys[1]).toBe(keys[0])
  expect(keys[2]).not.toBe(keys[0])
})
