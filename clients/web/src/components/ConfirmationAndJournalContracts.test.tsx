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
afterEach(() => {cleanup();vi.restoreAllMocks();vi.unstubAllGlobals()})
beforeEach(()=>localStorage.clear())

it('GTD deadline changes invalidate old estimate, and retry sends exact frozen command/key',async()=>{
 const full={...account,mode:'FULL' as const}
 vi.spyOn(api.orders,'estimate').mockImplementation(async input=>({...estimate,mode:'FULL',type:input.type,quantity:input.quantity??'100'}))
 const fetcher=vi.fn().mockRejectedValueOnce(new TypeError('offline')).mockResolvedValue(new Response('{"orders":[{"id":"accepted"}]}',{status:201}))
 vi.stubGlobal('fetch',fetcher)
 render(<OrderTicket open onClose={()=>{}} account={full} detail={{...detail,mode:'FULL'}} instrument={instrument} quote={quote} onDone={()=>{}} />)
 fireEvent.change(screen.getByPlaceholderText('100'),{target:{value:'100'}})
 fireEvent.change(screen.getByRole('option',{name:'日時指定'}).parentElement!,{target:{value:'GTD'}})
 const deadline='2099-12-31T12:30'
 fireEvent.change(screen.getByLabelText('期限'),{target:{value:deadline}})
 await waitFor(()=>expect(screen.getByRole('button',{name:'確認へ'})).toBeEnabled())
 fireEvent.change(screen.getByLabelText('期限'),{target:{value:''}})
 expect(screen.getByRole('button',{name:'確認へ'})).toBeDisabled()
 fireEvent.change(screen.getByLabelText('期限'),{target:{value:'2099-12-31T13:30'}})
 expect(screen.getByRole('button',{name:'確認へ'})).toBeDisabled()
 await waitFor(()=>expect(screen.getByRole('button',{name:'確認へ'})).toBeEnabled())
 fireEvent.click(screen.getByRole('button',{name:'確認へ'}))
 fireEvent.click(screen.getByRole('button',{name:/注文を確定$/}))
 await screen.findByText('サーバーと通信できませんでした')
 expect(listUnresolved('acc1')).toHaveLength(1)
 const stored=listUnresolved('acc1')[0]
 expect((stored.payload as any).validUntil).toBe(new Date('2099-12-31T13:30').toISOString())
 expect(await retryOperation(stored)).toEqual({ok:true})
 expect(fetcher.mock.calls[1][1].body).toBe(fetcher.mock.calls[0][1].body)
 expect(fetcher.mock.calls[1][1].headers['Idempotency-Key']).toBe(fetcher.mock.calls[0][1].headers['Idempotency-Key'])
 expect(listUnresolved('acc1')).toHaveLength(0)
})

it('persisted journal isolates origin/account, stale completion preserves other origin',()=>{
 vi.stubGlobal('location',{origin:'https://a.example'})
 const payload={accountId:'A',instrumentId:'US:AAPL',side:'BUY',type:'LIMIT',quantity:'1',limitPrice:'100',expectedVersion:4}
 const a=beginOperation('order','A',payload,4);markOperationUnknown(a)
 vi.stubGlobal('location',{origin:'https://b.example'})
 expect(listUnresolved('A')).toHaveLength(0)
 const b=beginOperation('order','A',payload,4)
 expect(b.key).not.toBe(a.key)
 expect(listUnresolved('B')).toHaveLength(0)
 vi.stubGlobal('location',{origin:'https://a.example'})
 expect(listUnresolved('A')[0].key).toBe(a.key)
 expect((listUnresolved('A')[0].payload as any).expectedVersion).toBe(4)
})

it('restores an order draft and requires explicit resend of the old command after an incomplete response', async () => {
  vi.spyOn(api.orders, 'estimate').mockResolvedValue(estimate)
  const fetcher = vi.fn()
    .mockResolvedValueOnce(new Response('<html>proxy</html>', { status: 200 }))
    .mockResolvedValueOnce(new Response('{"order":{"id":"accepted","status":"FILLED"}}', { status: 201 }))
  vi.stubGlobal('fetch', fetcher)
  const ticket = (version: number) => <OrderTicket open account={{ ...account, version }} detail={detail}
    viewerId="user1" instrument={instrument} quote={quote} onClose={() => {}} onDone={() => {}} />
  const firstView = render(ticket(1))
  fireEvent.change(screen.getByRole('textbox', { name: /金額/ }), { target: { value: '35000' } })
  await waitFor(() => expect(screen.getByRole('button', { name: '確認へ' })).toBeEnabled())
  fireEvent.click(screen.getByRole('button', { name: '確認へ' }))
  fireEvent.click(screen.getByRole('button', { name: /注文を確定$/ }))
  await screen.findByText('注文の受付結果を確認できません')
  expect(listUnresolved('acc1')).toHaveLength(1)
  firstView.unmount()

  render(ticket(2))
  expect(screen.getByRole('textbox', { name: /金額/ })).toHaveValue('35000')
  fireEvent.click(screen.getByRole('button', { name: '前の注文を確認' }))
  expect(fetcher).toHaveBeenCalledTimes(1)
  expect(screen.getByText('未受付の場合は注文が実行されます。')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: '同じ注文を再送' }))
  await screen.findByText('約定しました')
  expect(fetcher.mock.calls[1][1].body).toBe(fetcher.mock.calls[0][1].body)
  expect(fetcher.mock.calls[1][1].headers['Idempotency-Key']).toBe(fetcher.mock.calls[0][1].headers['Idempotency-Key'])
  expect(listUnresolved('acc1')).toHaveLength(0)
})

it('STOP confirmation must display the entered trigger',async()=>{
 const full={...account,mode:'FULL' as const}
 vi.spyOn(api.orders,'estimate').mockImplementation(async input=>({...estimate,mode:'FULL',type:input.type,quantity:input.quantity??'100'}))
 render(<OrderTicket open onClose={()=>{}} account={full} detail={{...detail,mode:'FULL'}} instrument={instrument} quote={quote} onDone={()=>{}} />)
 fireEvent.change(screen.getByPlaceholderText('100'),{target:{value:'100'}})
 fireEvent.change(screen.getByRole('option',{name:'逆指値'}).parentElement!,{target:{value:'STOP'}})
 fireEvent.change(screen.getByLabelText('逆指値'),{target:{value:'3700'}})
 await waitFor(()=>expect(screen.getByRole('button',{name:'確認へ'})).toBeEnabled())
 fireEvent.click(screen.getByRole('button',{name:'確認へ'}))
 expect(screen.getByRole('dialog',{name:'注文確認'}).textContent,'order review must show the trigger 3700 distinct from estimate price 3384').toContain('3,700')
})
