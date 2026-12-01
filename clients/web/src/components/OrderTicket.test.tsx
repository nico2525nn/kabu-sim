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

describe('OrderTicket', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    vi.spyOn(api.orders, 'estimate').mockResolvedValue(estimate)
  })
  it('requires the review step before sending a money command', async () => {
    const easy = vi.spyOn(api.orders, 'easy').mockResolvedValue({ estimate, order: { id: 'o1', status: 'FILLED' } as never, fill: undefined })
    const onDone = vi.fn()
    render(<OrderTicket open onClose={() => undefined} account={account} detail={detail} instrument={instrument} quote={quote} onDone={onDone} />)
    await waitFor(() => expect(api.orders.estimate).toHaveBeenCalled())
    await waitFor(() => expect(screen.getByRole('button', { name: '確認へ' })).toBeEnabled())
    fireEvent.click(screen.getByRole('button', { name: '確認へ' }))
    expect(easy).not.toHaveBeenCalled()
    expect(screen.getByText('注文確認')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '確定' }))
    await waitFor(() => expect(easy).toHaveBeenCalledTimes(1))
    expect(easy.mock.calls[0][1]).toMatch(/[a-z0-9-]{8,}/i)
    expect(onDone).toHaveBeenCalled()
  })
})
