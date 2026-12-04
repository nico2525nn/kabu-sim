import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { OrderTicket } from './OrderTicket'
import * as api from '../api'
import type { AccountDetail, AccountSummary, Instrument, OrderEstimate, Quote } from '../types'

const account: AccountSummary = {
  id: 'acc1', name: 'Main', mode: 'EASY', initialCurrency: 'JPY', ruleProfile: 'r', ruleVersion: 'v', version: 1,
  createdAt: '', updatedAt: '', cash: [], holdingsCount: 0, holdingsValueJpy: '0', holdingsPnlJpy: '0', marginEquityJpy: '0',
  marginGroups: [], totalAssetsJpy: '2000000', fundingJpy: '2000000', investmentPnlJpy: '0', returnPercent: '0',
  negativeEquityJpy: '0', marginCall: { accountId: 'acc1', callStatus: 'NONE', callReason: '', callMarket: '', negativeEquityJpy: '0', updatedAt: '' },
  valuation: { asOf: '', fallbackUsed: false, quoteSource: 'test' },
}
const detail: AccountDetail = { ...account, holdings: [], marginPositions: [], performance: { accountId: 'acc1', cumulativeFactor: '1', baseEquityJpy: '2000000', initialDepositJpy: '2000000', updatedAt: '' }, modeHistory: [], recentLedger: [], reservedCashJpy: '0', reservedCashUsd: '0' }
const instrument: Instrument = { id: 'JP:7203', market: 'JP', exchange: 'JPX', localSymbol: '7203', name: 'Toyota', currency: 'JPY', quoteType: 'EQUITY', lotSize: '100', active: true, updatedAt: '' }
const quote: Quote = { instrumentId: 'JP:7203', price: '3384', previousClose: '3377', dayHigh: '3427', dayLow: '3377', volume: '1', currency: 'JPY', marketTime: new Date().toISOString(), providerTime: '', receivedAt: '', source: 'test', priceBasis: 'TRADED', marketState: 'OPEN', stale: false }
const estimate: OrderEstimate = {
  accountId: 'acc1', instrumentId: 'JP:7203', symbol: '7203', name: 'Toyota', market: 'JP', currency: 'JPY', mode: 'EASY', side: 'BUY', product: 'CASH', effect: 'OPEN', type: 'MARKET',
  quantity: '29.550827', amountJpy: '100000', price: '3384', priceSource: 'QUOTE', grossNative: '100000', commissionNative: '0', secFeeNative: '0', feesNative: '0', totalNative: '100000',
  totalJpy: '100000', requiredCash: '100000', reservationCurrency: 'JPY', availableCash: '2000000', availableQuantity: '0', settlementCurrency: 'JPY', canSubmit: true,
  reasons: [], policy: 'p', marketOpen: false, oco: false, bracket: false,
}

import { afterEach } from 'vitest'
import { cleanup } from '@testing-library/react'
import { UnresolvedOperations } from './UnresolvedOperations'
import { beginOperation, listUnresolved } from '../operations'
afterEach(() => { cleanup(); vi.restoreAllMocks(); localStorage.clear() })
beforeEach(() => {
  localStorage.clear()
  vi.spyOn(api.orders, 'estimate').mockResolvedValue(estimate)
})

it('account switch must not leave A financial operations executable under B', async () => {
  const a = beginOperation('deposit', 'accA', {currency:'JPY', amount:'50000'}, 1)
  const send = vi.spyOn(api.accounts, 'deposit').mockResolvedValue({account} as never)
  const view = render(<UnresolvedOperations accountId='accA' onDone={() => undefined}/>)
  expect(screen.getByText('未完了の操作')).toBeInTheDocument()
  view.rerender(<UnresolvedOperations accountId='accB' onDone={() => undefined}/>)
  const retry = screen.queryByRole('button', {name:'再試行'})
  if (retry) fireEvent.click(retry)
  await new Promise(r => setTimeout(r, 10))
  // B has no operation. Actual: deposit(accA, body, a.key) is called under B's view.
  expect(send).not.toHaveBeenCalled()
})

it('cancelled order confirmation is a draft, never an executable unresolved command', async () => {
  const send = vi.spyOn(api.orders, 'easy').mockResolvedValue({order:{id:'o',status:'FILLED'}} as never)
  const props = {open:true,onClose:()=>undefined,account,detail,instrument,quote,onDone:()=>undefined}
  render(<OrderTicket {...props}/>)
  await waitFor(() => expect(screen.getByRole('button',{name:'確認へ'})).toBeEnabled())
  fireEvent.click(screen.getByRole('button',{name:'確認へ'}))
  await screen.findByRole('button',{name:/注文を確定$/})
  // User closes review without ever choosing 確定. Simulate reload/new page.
  cleanup()
  expect(send).not.toHaveBeenCalled()
  render(<UnresolvedOperations accountId='acc1' onDone={() => undefined}/>)
  const retry = screen.queryByRole('button',{name:'再試行'})
  if (retry) fireEvent.click(retry)
  await new Promise(r => setTimeout(r, 10))
  // Actual: recovery sends the command although no original POST ever happened.
  expect(send).not.toHaveBeenCalled()
})

it('separates unresolved orders that differ only in executable price', async () => {
  const base = { accountId: 'acc1', instrumentId: 'JP:7203', side: 'BUY', product: 'CASH', quantity: '100', type: 'LIMIT' }
  const first = beginOperation('order', 'acc1', { ...base, limitPrice: '1200.1' })
  beginOperation('order', 'acc1', { ...base, limitPrice: '1200.2' })
  const send = vi.spyOn(api.orders, 'place').mockResolvedValue({ orders: [{ id: 'accepted' }] } as never)
  render(<UnresolvedOperations accountId="acc1" onDone={() => {}} />)
  expect(screen.getByText(/¥1,200\.2/)).toBeInTheDocument()
  const row = screen.getByText(/¥1,200\.1/).closest('.row-line')!
  fireEvent.click(row.querySelector('button')!)
  expect(send).not.toHaveBeenCalled()
  const dialog = screen.getByRole('dialog', { name: '未確認の注文' })
  expect(dialog).toHaveTextContent('¥1,200.1')
  expect(dialog).not.toHaveTextContent('¥1,200.2')
  fireEvent.click(screen.getByRole('button', { name: '同じ注文を再送' }))
  await waitFor(() => expect(send).toHaveBeenCalledWith(first.payload, first.key))
})
