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
it('remainder confirmation identifies account, instrument and native price currency',async()=>{
 vi.mocked(api.accounts.get).mockResolvedValue({...detail,holdings:[{id:'h1',instrumentId:'US:AAPL',symbol:'AAPL',name:'Apple',quantity:'0.118063',avgCost:'100.13',price:'100.13',marketValueJpy:'1773',unrealizedJpy:'0',fractionalRemainder:'0.118063'} as never]})
 vi.spyOn(api.accounts,'remainderEstimate').mockResolvedValue({accountId:'acc1',instrumentId:'US:AAPL',symbol:'AAPL',quantity:'0.118063',price:'100.13',amountJpy:'1770',feesNative:'0.0587',feesJpy:'9',currency:'USD',proceedsJpy:'1761',canSubmit:true,reasons:[],expectedVersion:1} as never)
 render(<MemoryRouter initialEntries={['/accounts/acc1']}><Routes><Route path="/accounts/:accountId" element={<AccountPage/>}/></Routes></MemoryRouter>)
 fireEvent.click(await within(await screen.findByRole('table')).findByRole('button',{name:'端株を売却'}))
 const dialog=await screen.findByRole('dialog',{name:'端株を売却'})
 expect(dialog.textContent).toContain('Main')
 expect(dialog.textContent).toContain('AAPL')
 expect(dialog.textContent).toMatch(/\$100\.13|100\.13 USD/)
})
