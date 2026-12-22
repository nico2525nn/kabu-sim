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

import { cleanup, within } from '@testing-library/react'
import { afterEach } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'
import { PriceChart } from './PriceChart'

afterEach(() => { cleanup(); vi.restoreAllMocks() })
beforeEach(() => { vi.spyOn(api.orders, 'estimate').mockResolvedValue({ ...estimate, amountJpy: '10000', totalJpy: '10000', quantity: '10' }) })

it('easy US must expose settlement selector', async () => {
  render(<OrderTicket open onClose={() => undefined} account={account} detail={detail} instrument={{...instrument, id:'US:AAPL', market:'US', currency:'USD'}} quote={quote} onDone={() => undefined}/>)
  expect(screen.queryByRole('combobox', {name:'決済'})).not.toBeNull()
})

it('full short entry must submit SELL OPEN', async () => {
  render(<OrderTicket open initialSide="SELL" onClose={() => undefined} account={{...account, mode:'FULL'}} detail={detail} instrument={instrument} quote={quote} onDone={() => undefined}/>)
  fireEvent.change(screen.getByRole('combobox', {name:'売買'}), {target:{value:'margin-short'}})
  fireEvent.change(screen.getByRole('textbox', {name:/数量/}), {target:{value:'100'}})
  await waitFor(() => expect(api.orders.estimate).toHaveBeenCalled())
  const calls = vi.mocked(api.orders.estimate).mock.calls
  expect(calls[calls.length-1][0]).toMatchObject({ side: 'SELL', effect: 'OPEN', product: 'MARGIN' })
})

it('short repayment must stay BUY CLOSE', async () => {
  const p={id:'short1', instrumentId:instrument.id, status:'OPEN', side:'SHORT', quantity:'100', sellableQuantity:'100'}
  render(<OrderTicket open initialSide="BUY" initialPositionId="short1" onClose={() => undefined} account={{...account,mode:'FULL'}} detail={{...detail, marginPositions:[p as never]}} instrument={instrument} quote={quote} onDone={() => undefined}/>)
  await waitFor(() => expect(api.orders.estimate).toHaveBeenCalled())
  const calls=vi.mocked(api.orders.estimate).mock.calls
  expect(calls[calls.length-1][0]).toMatchObject({side:'BUY',effect:'CLOSE',marginPositionId:'short1'})
})

it('must not confirm an edited amount using previous estimate', async () => {
  const submit=vi.spyOn(api.orders,'easy').mockResolvedValue({order:{id:'o1',status:'FILLED'} as never})
  render(<OrderTicket open onClose={() => undefined} account={account} detail={detail} instrument={instrument} quote={quote} onDone={() => undefined}/>)
  await waitFor(() => expect(screen.getByRole('button',{name:'確認へ'})).toBeEnabled())
  fireEvent.change(screen.getByRole('textbox',{name:/金額/}),{target:{value:'900000'}})
  // The old estimate is invalid immediately; confirm after the new estimate.
  await waitFor(() => expect(screen.getByRole('button',{name:'確認へ'})).toBeEnabled())
  fireEvent.click(screen.getByRole('button',{name:'確認へ'}))
  expect(screen.getByText('注文確認')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button',{name:/注文を確定$/}))
  await waitFor(() => expect(submit).toHaveBeenCalled())
  expect(submit.mock.calls[0][0].amountJpy).toBe('900000')
})

it('indicator paths must begin with moveto after warmup', () => {
  const bars=Array.from({length:20},(_,i)=>({t:new Date(2026,0,i+1).toISOString(),o:String(100+i),h:String(102+i),l:String(99+i),c:String(101+i),v:'1000'}))
  const html=renderToStaticMarkup(<PriceChart data={{bars,currency:'JPY'} as never} currency="JPY" prefs={{ma:[5],rsi:true}} mode="FULL" loading={false} error={null} range="1mo" interval="1d" onQuery={()=>undefined} onPrefs={()=>undefined}/>)
  const doc=new DOMParser().parseFromString(html,'text/html')
  expect(doc.querySelector('.ma')?.getAttribute('d')).toMatch(/^M/)
  expect(doc.querySelector('.rsi-line')?.getAttribute('d')).toMatch(/^M/)
})
