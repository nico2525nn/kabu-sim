import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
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
import { cleanup, within } from '@testing-library/react'
import { MemoryRouter, Routes, Route, useNavigate } from 'react-router-dom'
import { AccountPage } from '../pages/AccountPage'
import { TransferPage } from '../pages/TransferPage'
vi.mock('../state',()=>({useApp:()=>({accounts:[account,{...account,id:'acc2',name:'Other'}],selectedAccount:account, selectAccount:()=>undefined,refreshAccounts:async()=>undefined,settings:{density:'DETAIL'},showToast:()=>undefined})}))
afterEach(()=>{cleanup();vi.restoreAllMocks()})
beforeEach(()=>{ localStorage.clear(); vi.spyOn(api.accounts,'get').mockImplementation(async(id)=>({...detail,id,name:id==='acc1'?'Main':'Other'})) })



import { listUnresolved } from '../operations'
import { retryOperation } from '../retryOperation'
afterEach(()=>vi.unstubAllGlobals())
it('real request serializer sends identical remainder command and key after remount',async()=>{
 vi.mocked(api.accounts.get).mockResolvedValue({...detail,holdings:[{id:'h1',instrumentId:'JP:7203',symbol:'7203',name:'Toyota',quantity:'1.2',avgCost:'100',price:'100',marketValueJpy:'120',unrealizedJpy:'0',fractionalRemainder:'0.2'} as never]})
 vi.spyOn(api.accounts,'remainderEstimate').mockResolvedValue({accountId:'acc1',instrumentId:'JP:7203',quantity:'0.2',price:'100',amountJpy:'20',feesNative:'0',currency:'JPY',proceedsJpy:'20',canSubmit:true,reasons:[],expectedVersion:1} as never)
 const requests:Array<{url:string,init:RequestInit}>=[]
 vi.stubGlobal('fetch',vi.fn(async(url:string,init:RequestInit)=>{if((init?.method??'GET')==='GET')return new Response('{"orders":[]}',{status:200});requests.push({url,init});if(requests.length===1)throw new TypeError('response lost');return new Response('{"order":{"id":"remainder-order"}}',{status:200})}))
 const mounted=render(<MemoryRouter initialEntries={['/accounts/acc1']}><Routes><Route path="/accounts/:accountId" element={<AccountPage/>}/></Routes></MemoryRouter>)
 fireEvent.click(await within(await screen.findByRole('table')).findByRole('button',{name:'端株を売却'}))
 fireEvent.click(await screen.findByRole('button',{name:'売却'}))
 await screen.findByText('response lost')
 mounted.unmount()
 const stored=listUnresolved('acc1');expect(stored).toHaveLength(1)
 expect(await retryOperation(stored[0])).toEqual({ok:true})
 expect(requests).toHaveLength(2)
 expect(requests[1]).toEqual(requests[0])
 expect(JSON.parse(requests[0].init.body as string)).toEqual({quantity:'0.2',price:'100',expectedVersion:1})
 expect(listUnresolved('acc1')).toHaveLength(0)
})
it('FX review labels the receipt as an estimate using the execution rate',async()=>{
 vi.spyOn(api.conversions,'quote').mockResolvedValue({toAmount:'66.5557',toCurrency:'USD',rate:'0.00665557',fxMid:'150.0000',spreadJpy:'17',asOf:'2026-11-30T01:00:00Z'} as never)
 const requests:Array<{url:string,init:RequestInit}>=[]
 vi.stubGlobal('fetch',vi.fn(async(url:string,init:RequestInit)=>{if((init?.method??'GET')==='GET')return new Response('{"orders":[]}',{status:200});requests.push({url,init});throw new TypeError('inspect final financial command')}))
 render(<MemoryRouter initialEntries={['/accounts/acc1']}><Routes><Route path="/accounts/:accountId" element={<AccountPage/>}/></Routes></MemoryRouter>)
 fireEvent.click(await screen.findByRole('button',{name:'両替'}))
 fireEvent.click(within(screen.getByRole('dialog',{name:'両替'})).getByRole('button',{name:'確認'}))
 await screen.findByText('確定対象')
 const dialog=screen.getByRole('dialog',{name:'両替'})
 expect(dialog.textContent).toContain('受取')
 expect(dialog.textContent).toContain('概算受取（確定時レート）')
 fireEvent.click(within(dialog).getByRole('button',{name:'両替する'}))
 await screen.findByText('inspect final financial command')
 expect(JSON.parse(requests[0].init.body as string)).toEqual({accountId:'acc1',fromCurrency:'JPY',toCurrency:'USD',amount:'10000'})
})
