import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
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
import { Menu, MenuTrigger } from '@fluentui/react-components'
import { MemoryRouter, Routes, Route, useNavigate } from 'react-router-dom'
import { AccountPage } from '../pages/AccountPage'
import { TransferPage } from '../pages/TransferPage'
vi.mock('../state',()=>({useApp:()=>({accounts:[account,{...account,id:'acc2',name:'Other'}],selectedAccount:account, selectAccount:()=>undefined,refreshAccounts:async()=>undefined,settings:{density:'DETAIL'},showToast:()=>undefined})}))
afterEach(()=>{cleanup();vi.restoreAllMocks()})
beforeEach(()=>{ localStorage.clear(); vi.spyOn(api.accounts,'get').mockImplementation(async(id)=>({...detail,id,name:id==='acc1'?'Main':'Other'})) })


// The app's header menu outlives the page. Without any lasting Fluent control, focus
// management is torn down with the dialog and leaves the page hidden.
function SwitchAccount(){ const navigate=useNavigate(); return <><Menu><MenuTrigger><button>menu</button></MenuTrigger></Menu><button onClick={()=>navigate('/accounts/acc2')}>Switch B</button></> }
it('remainder confirmation must not retarget to a different account',async()=>{
 vi.mocked(api.accounts.get).mockImplementation(async(id)=>({...detail,id,name:id==='acc1'?'Main':'Other',holdings:[{id:'h1',instrumentId:'JP:7203',symbol:'7203',name:'Toyota',quantity:'1.2',avgCost:'100',price:'100',marketValueJpy:'120',unrealizedJpy:'0',fractionalRemainder:'0.2'} as never]}))
 vi.spyOn(api.accounts,'remainderEstimate').mockResolvedValue({accountId:'acc1',instrumentId:'JP:7203',quantity:'0.2',price:'100',amountJpy:'20',feesNative:'0',currency:'JPY',proceedsJpy:'20',canSubmit:true,reasons:[],expectedVersion:1} as never)
 const send=vi.spyOn(api.accounts,'sellRemainder').mockResolvedValue({} as never)
 render(<MemoryRouter initialEntries={['/accounts/acc1']}><SwitchAccount/><Routes><Route path="/accounts/:accountId" element={<AccountPage/>}/></Routes></MemoryRouter>)
 fireEvent.click(await within(await screen.findByRole('table')).findByRole('button',{name:'端株を売却'}))
 await screen.findByRole('dialog',{name:'端株を売却'})
 // The route changes behind the open dialog, as the browser's back button does.
 fireEvent.click(screen.getByRole('button',{name:'Switch B',hidden:true}))
 await screen.findByRole('heading',{name:'Other'})
 const confirm=screen.queryByRole('button',{name:'売却',hidden:true})
 if(confirm) fireEvent.click(confirm)
 await new Promise(r=>setTimeout(r,10))
 expect(send).not.toHaveBeenCalled()
})
it('an in-flight FX quote must not become executable after changing amount',async()=>{
 let resolve!: (v:never)=>void
 const quoteRequest = vi.spyOn(api.conversions,'quote').mockImplementation(()=>new Promise(r=>{resolve=r}))
 const send=vi.spyOn(api.conversions,'commit').mockResolvedValue({} as never)
 render(<MemoryRouter initialEntries={['/accounts/acc1']}><Routes><Route path="/accounts/:accountId" element={<AccountPage/>}/></Routes></MemoryRouter>)
 fireEvent.click(await screen.findByRole('button',{name:'両替'}))
 const dialog=screen.getByRole('dialog',{name:'両替'})
 fireEvent.click(within(dialog).getByRole('button',{name:'確認'}))
 fireEvent.change(within(dialog).getByDisplayValue('10000'),{target:{value:'20000'}})
 await act(async () => resolve({toAmount:'66.55',toCurrency:'USD',rate:'150.25',spreadJpy:'16.64'} as never))
 expect(within(dialog).queryByText('確定対象')).toBeNull()
 expect(within(dialog).queryByRole('button',{name:'両替する'})).toBeNull()
 expect(send).not.toHaveBeenCalled()
 fireEvent.click(within(dialog).getByRole('button',{name:'確認'}))
 expect(quoteRequest).toHaveBeenLastCalledWith({fromCurrency:'JPY',toCurrency:'USD',amount:'20000'})
 await act(async () => resolve({toAmount:'133.11',toCurrency:'USD',rate:'150.25',spreadJpy:'33.27'} as never))
 fireEvent.click(await screen.findByRole('button',{name:'両替する'}))
 await waitFor(() => expect(send).toHaveBeenCalledWith(expect.objectContaining({accountId:'acc1',amount:'20000'}),expect.any(String)))
})
