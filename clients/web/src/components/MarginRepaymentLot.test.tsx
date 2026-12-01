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
afterEach(()=>{cleanup();vi.restoreAllMocks();vi.unstubAllGlobals()})

it('changing repayment lot from SHORT to LONG updates the close direction',async()=>{
 const full={...account,mode:'FULL' as const}
 const common={accountId:'acc1',instrumentId:instrument.id,symbol:'7203',name:'Toyota',market:'JP' as const,currency:'JPY' as const,quantity:'100',entryPrice:'1000',fxRateOpen:'1',depositJpy:'300000',accruedInterestJpy:'0',accruedBorrowJpy:'0',realizedPnlJpy:'0',transferredValueJpy:'0',transferCount:0,status:'OPEN',openedAt:'2026-11-30T00:00:00Z',originalOpenedAt:'2026-11-30T00:00:00Z',currentPrice:'1000',priceSource:'test',unrealizedJpy:'0',equityJpy:'300000',marketValueJpy:'100000',sellableQuantity:'100'}
 const positions=[{...common,id:'short-lot',side:'SHORT' as const},{...common,id:'long-lot',side:'LONG' as const}]
 const estimator=vi.spyOn(api.orders,'estimate').mockImplementation(async input=>({...estimate,mode:'FULL',side:input.side,product:input.product!,effect:input.effect!,type:input.type,quantity:input.quantity??'100'}))
 render(<OrderTicket open onClose={()=>{}} account={full} detail={{...detail,mode:'FULL',marginPositions:positions}} instrument={instrument} quote={quote} initialPositionId='short-lot' initialSide='BUY' onDone={()=>{}} />)
 await waitFor(()=>expect(estimator).toHaveBeenCalled())
 fireEvent.change(screen.getByRole('option',{name:/買建/}).parentElement!,{target:{value:'long-lot'}})
 await waitFor(()=>expect(estimator.mock.calls.at(-1)?.[0].marginPositionId).toBe('long-lot'))
 const input=estimator.mock.calls.at(-1)![0]
 console.log('OBSERVED changed close lot:',input)
 expect(input.effect).toBe('CLOSE')
 expect(input.side,'LONG repayment must send SELL after selecting LONG lot').toBe('SELL')
})
