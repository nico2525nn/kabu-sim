import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { OrderTicket } from './OrderTicket'
import * as api from '../api'
import { listUnresolved } from '../operations'
import type { AccountDetail, AccountSummary, Instrument, OrderEstimate, Quote } from '../types'

const account: AccountSummary = {
  id: 'acc1', name: 'Main', mode: 'EASY', initialCurrency: 'JPY', ruleProfile: 'r', ruleVersion: 'v', version: 1,
  createdAt: '', updatedAt: '', cash: [], holdingsCount: 0, holdingsValueJpy: '0', holdingsPnlJpy: '0', marginEquityJpy: '0',
  marginGroups: [], totalAssetsJpy: '2000000', fundingJpy: '2000000', investmentPnlJpy: '0', returnPercent: '0',
  negativeEquityJpy: '0', marginCall: { accountId: 'acc1', callStatus: 'NONE', callReason: '', callMarket: '', negativeEquityJpy: '0', updatedAt: '' },
  valuation: { asOf: '', fallbackUsed: false, quoteSource: 'test' },
}
const detail: AccountDetail = { ...account, holdings: [], marginPositions: [], performance: { accountId: 'acc1', cumulativeFactor: '1', baseEquityJpy: '2000000', initialDepositJpy: '2000000', updatedAt: '' }, modeHistory: [], recentLedger: [], reservedCashJpy: '0', reservedCashUsd: '0' }
const us: Instrument = { id: 'US:AAPL', market: 'US', exchange: 'NMS', localSymbol: 'AAPL', name: 'Apple', currency: 'USD', quoteType: 'EQUITY', lotSize: '1', active: true, updatedAt: '' }
const quote: Quote = { instrumentId: 'US:AAPL', price: '100', previousClose: '99', dayHigh: '101', dayLow: '99', volume: '1', currency: 'USD', marketTime: new Date().toISOString(), providerTime: '', receivedAt: '', source: 'test', priceBasis: 'TRADED', marketState: 'OPEN', stale: false }
const estimate = (price: string, fxRate: string): OrderEstimate => ({
  accountId: 'acc1', instrumentId: 'US:AAPL', symbol: 'AAPL', name: 'Apple', market: 'US', currency: 'USD', mode: 'EASY', side: 'BUY', product: 'CASH', effect: 'OPEN', type: 'MARKET',
  quantity: '0.6', amountJpy: '10000', price, fxRate, priceSource: 'QUOTE', grossNative: '60', commissionNative: '0.3', secFeeNative: '0', feesNative: '0.3', totalNative: '60.3',
  totalJpy: '10000', requiredCash: '10000', reservationCurrency: 'JPY', availableCash: '2000000', availableQuantity: '0', settlementCurrency: 'JPY', canSubmit: true,
  reasons: [], policy: 'p', marketOpen: true, oco: false, bracket: false,
})

beforeEach(() => localStorage.clear())
afterEach(() => { cleanup(); vi.restoreAllMocks() })

it('sends the reviewed price and FX, and a moved price returns to a fresh review instead of an unknown order', async () => {
  vi.spyOn(api.orders, 'estimate')
    .mockResolvedValueOnce(estimate('100', '150.25'))
    .mockResolvedValue(estimate('105', '150.25'))
  const send = vi.spyOn(api.orders, 'easy')
    .mockRejectedValueOnce(new api.ApiError(409, 'PRICE_CHANGED', '価格が変わりました。新しい価格で確認してください'))
  render(<OrderTicket open onClose={() => {}} account={account} detail={detail} instrument={us} quote={quote} onDone={() => {}} />)
  await waitFor(() => expect(screen.getByRole('button', { name: '確認へ' })).toBeEnabled())
  fireEvent.click(screen.getByRole('button', { name: '確認へ' }))
  fireEvent.click(await screen.findByRole('button', { name: '買い注文を確定' }))

  await screen.findByText('価格が変わりました。新しい価格で確認してください')
  expect(send).toHaveBeenCalledTimes(1)
  expect(send.mock.calls[0][0]).toMatchObject({ type: 'easy', amountJpy: '10000', expectedPrice: '100', expectedFxRate: '150.25' })
  // Definitive rejection: no "前の注文を確認" trap, and the form re-estimates at the new price.
  expect(listUnresolved('acc1')).toHaveLength(0)
  await waitFor(() => expect(screen.getByRole('button', { name: '確認へ' })).toBeEnabled())
  fireEvent.click(screen.getByRole('button', { name: '確認へ' }))
  expect(await screen.findByText('$105.00', { exact: false })).toBeInTheDocument()
})
