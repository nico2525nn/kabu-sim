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
import { cleanup, within } from '@testing-library/react'
import { MemoryRouter, Routes, Route, useNavigate } from 'react-router-dom'
import { AccountPage } from '../pages/AccountPage'
import { TransferPage } from '../pages/TransferPage'
vi.mock('../state',()=>({useApp:()=>({accounts:[account,{...account,id:'acc2',name:'Other'}],selectedAccount:account, selectAccount:()=>undefined,refreshAccounts:async()=>undefined,settings:{density:'DETAIL'},showToast:()=>undefined})}))
afterEach(()=>{cleanup();vi.restoreAllMocks()})
beforeEach(()=>{ localStorage.clear(); vi.spyOn(api.accounts,'get').mockImplementation(async(id)=>({...detail,id,name:id==='acc1'?'Main':'Other'})) })


function SwitchAccount(){ const navigate=useNavigate(); return <button onClick={()=>navigate('/accounts/acc2')}>Switch B</button> }
it('FX review must invalidate when the routed account changes',async()=>{
 vi.spyOn(api.conversions,'quote').mockResolvedValue({toAmount:'66.55',toCurrency:'USD',rate:'150.25',spreadJpy:'16.64'} as never)
 const send=vi.spyOn(api.conversions,'commit').mockRejectedValue(new TypeError('lost after commit'))
 render(<MemoryRouter initialEntries={['/accounts/acc1']}><SwitchAccount/><Routes><Route path="/accounts/:accountId" element={<AccountPage/>}/></Routes></MemoryRouter>)
 fireEvent.click(await screen.findByRole('button',{name:'両替'}))
 fireEvent.click(within(screen.getByRole('dialog',{name:'両替'})).getByRole('button',{name:'確認'}))
 await screen.findByText('確定対象')
 fireEvent.click(screen.getByRole('button',{name:'Switch B'}))
 await screen.findByRole('heading',{name:'Other'})
 const confirm=screen.queryByRole('button',{name:'両替する'})
 if(confirm) fireEvent.click(confirm)
 await new Promise(r=>setTimeout(r,10))
 expect(send).not.toHaveBeenCalled()
})
it('old estimate must not remain executable after changing form side',async()=>{
 vi.spyOn(api.orders,'estimate').mockResolvedValue(estimate)
 const send=vi.spyOn(api.orders,'easy').mockResolvedValue({order:{id:'o',status:'FILLED'}} as never)
 render(<OrderTicket open onClose={()=>{}} account={account} detail={detail} instrument={instrument} quote={quote} onDone={()=>{}}/>)
 await waitFor(()=>expect(screen.getByRole('button',{name:'確認へ'})).toBeEnabled())
 fireEvent.click(screen.getByRole('tab',{name:'売る'}))
 const review=screen.getByRole('button',{name:'確認へ'})
 if(!review.hasAttribute('disabled')) fireEvent.click(review)
 const confirm=screen.queryByRole('button',{name:/注文を確定$/})
 if(confirm) fireEvent.click(confirm)
 await new Promise(r=>setTimeout(r,10))
 expect(send).not.toHaveBeenCalled()
})
