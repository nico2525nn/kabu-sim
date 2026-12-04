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
import { beginOperation, listUnresolved, markOperationUnknown } from '../operations'
import { retryOperation } from '../retryOperation'
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals() })
beforeEach(() => localStorage.clear())

it('selectable GTD must provide a deadline to public serializer', async () => {
 const full = {...account, mode:'FULL' as const}
 vi.spyOn(api.orders,'estimate').mockImplementation(async input => ({...estimate,mode:'FULL',type:input.type,quantity:input.quantity ?? '100'}))
 const fetcher=vi.fn().mockResolvedValue(new Response(JSON.stringify({error:{code:'VALIDATION',message:'GTD requires validUntil'}}),{status:400}))
 vi.stubGlobal('fetch',fetcher)
 render(<OrderTicket open onClose={()=>{}} account={full} detail={{...detail,mode:'FULL'}} instrument={instrument} quote={quote} onDone={()=>{}} />)
 fireEvent.change(screen.getByPlaceholderText('100'),{target:{value:'100'}})
 const select=screen.getByRole('option',{name:'日時指定'}).parentElement!
 fireEvent.change(select,{target:{value:'GTD'}})
 expect(screen.getByRole('button',{name:'確認へ'})).toBeDisabled()
 const deadline = '2099-12-31T12:30'
 fireEvent.change(screen.getByLabelText('期限'),{target:{value:deadline}})
 await waitFor(()=>expect(screen.getByRole('button',{name:'確認へ'})).toBeEnabled())
 fireEvent.click(screen.getByRole('button',{name:'確認へ'}))
 fireEvent.click(screen.getByRole('button',{name:/注文を確定$/}))
 await screen.findByText(/GTD requires validUntil/)
 const sent=JSON.parse(fetcher.mock.calls[0][1].body)
 expect(sent.tif).toBe('GTD')
 expect(sent.validUntil, 'GTD offered in UI requires a concrete deadline').toBeTruthy()
 expect(sent.validUntil).toBe(new Date(deadline).toISOString())
})

it('five journal scopes resend stored intent with original key through real fetch',async()=>{
 const rows = [
  ['deposit',{currency:'USD',amount:'123.4567'},'/api/v1/accounts/A/deposits',{currency:'USD',amount:'123.4567'}],
  ['convert',{fromCurrency:'JPY',toCurrency:'USD',amount:'12345'},'/api/v1/conversions',{accountId:'A',fromCurrency:'JPY',toCurrency:'USD',amount:'12345'}],
  ['remainder',{instrumentId:'US:AAPL',quantity:'0.123456',price:'100.13',expectedVersion:7},'/api/v1/accounts/A/holdings/US%3AAAPL/sell-remainder',{quantity:'0.123456',price:'100.13',expectedVersion:7}],
  ['transfer',{command:{fromAccountId:'A',toAccountId:'B',cash:[{currency:'USD',amount:'1.0001'}]}},'/api/v1/transfers',{fromAccountId:'A',toAccountId:'B',cash:[{currency:'USD',amount:'1.0001'}]}],
  ['order',{accountId:'A',instrumentId:'US:AAPL',side:'SELL',type:'easy',sellAll:true,settlementCurrency:'USD',expectedVersion:7},'/api/v1/orders/easy',{accountId:'A',instrumentId:'US:AAPL',side:'SELL',type:'easy',sellAll:true,settlementCurrency:'USD',expectedVersion:7}],
 ] as const
 const receipts: Record<string, object> = {
   deposit: { account: { id: 'A' } },
   convert: { fromCurrency: 'JPY', toCurrency: 'USD', fromAmount: '12345', rate: '150.25' },
   remainder: { order: { id: 'accepted' } },
   transfer: { id: 'accepted' },
   order: { order: { id: 'accepted' } },
 }
 const fetcher=vi.fn()
 for (const [scope] of rows) fetcher.mockImplementationOnce(async () => new Response(JSON.stringify(receipts[scope]), { status: 200 }))
 vi.stubGlobal('fetch',fetcher)
 for (const [scope,payload,url,body] of rows) {
  const op=beginOperation(scope,'A',payload,7);markOperationUnknown(op)
  const stored=listUnresolved('A').find(x=>x.scope===scope)!
  expect(listUnresolved('B')).toHaveLength(0)
  expect(await retryOperation(stored)).toEqual({ok:true})
  const [actualUrl,opts]=fetcher.mock.calls.at(-1)!
  expect(actualUrl).toBe(url);expect(JSON.parse(opts.body)).toEqual(body)
  expect(opts.headers['Idempotency-Key']).toBe(op.key)
  expect(opts.method).toBe('POST');expect(listUnresolved('A')).toHaveLength(0)
 }
})
