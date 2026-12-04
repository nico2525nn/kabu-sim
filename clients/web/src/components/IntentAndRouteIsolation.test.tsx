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


import {afterEach} from 'vitest'
import {act,cleanup,within} from '@testing-library/react'
import {MemoryRouter,Routes,Route,Link} from 'react-router-dom'
import {AccountPage} from '../pages/AccountPage'
import {InstrumentPage} from '../pages/InstrumentPage'
vi.mock('../state',()=>({useApp:()=>({accounts:[account],selectedAccount:account,lastQuotes:{},selectAccount:()=>undefined,refreshAccounts:async()=>undefined,settings:{density:'DETAIL'},showToast:()=>undefined})}))
afterEach(()=>{cleanup();vi.restoreAllMocks()})
beforeEach(()=>{vi.spyOn(api.accounts,'get').mockResolvedValue(detail);vi.spyOn(api.orders,'estimate').mockImplementation(async(i)=>({...estimate,accountId:i.accountId,instrumentId:i.instrumentId,totalJpy:i.amountJpy??'10000',quantity:'10'}))})
it('confirmation identity change invalidates instead of retargeting frozen A',async()=>{
 const send=vi.spyOn(api.orders,'easy').mockResolvedValue({order:{id:'o',status:'FILLED'} as never});const p={open:true,onClose:()=>undefined,account,detail,instrument,quote,onDone:()=>undefined};const v=render(<OrderTicket {...p}/>);
 await waitFor(()=>expect(screen.getByRole('button',{name:'確認へ'})).toBeEnabled());fireEvent.click(screen.getByRole('button',{name:'確認へ'}));
 await waitFor(()=>expect(screen.getByRole('button',{name:/注文を確定$/})).toBeInTheDocument());
 v.rerender(<OrderTicket {...p} account={{...account,id:'accB',name:'Account B',mode:'FULL'}}/>);
 await waitFor(()=>expect(screen.queryByRole('button',{name:/注文を確定$/})).not.toBeInTheDocument());
 expect(send).not.toHaveBeenCalled();
 // The old A command/key remains durable for resolution, but cannot be
 // submitted against B just by relabelling the review: the review is gone,
 // and B only appears as the account of a fresh, unconfirmed form.
 expect(screen.queryByText('注文確認')).not.toBeInTheDocument()
 expect(screen.getByRole('dialog',{name:'注文'})).toHaveTextContent('Account B')
})
it('a late quote after amount edit must not execute the old amount',async()=>{
 let done!:(x:any)=>void;vi.spyOn(api.conversions,'quote').mockImplementation(()=>new Promise(r=>{done=r}));const send=vi.spyOn(api.conversions,'commit').mockResolvedValue({} as never);
 render(<MemoryRouter initialEntries={['/accounts/acc1']}><Routes><Route path='/accounts/:accountId' element={<AccountPage/>}/></Routes></MemoryRouter>);fireEvent.click(await screen.findByRole('button',{name:'両替'}));const d=screen.getByRole('dialog',{name:'両替'});const amount=within(d).getByRole('textbox',{name:'金額'});fireEvent.click(within(d).getByRole('button',{name:'確認'}));await waitFor(()=>expect(api.conversions.quote).toHaveBeenCalled());fireEvent.change(amount,{target:{value:'900000'}});await act(async()=>done({fromCurrency:'JPY',toCurrency:'USD',fromAmount:'10000',toAmount:'66.5',rate:'150.25',spreadJpy:'17'}));const confirm=within(d).queryByRole('button',{name:'両替する'});if(confirm) fireEvent.click(confirm);await new Promise(r=>setTimeout(r,10));expect(send).not.toHaveBeenCalled()
})
it('closing uncertain deposit must not make retry new command',async()=>{
 const send=vi.spyOn(api.accounts,'deposit').mockRejectedValueOnce(new TypeError('lost after commit')).mockResolvedValue({account:detail});render(<MemoryRouter initialEntries={['/accounts/acc1']}><Routes><Route path='/accounts/:accountId' element={<AccountPage/>}/></Routes></MemoryRouter>);fireEvent.click(await screen.findByRole('button',{name:'入金'}));fireEvent.click(within(screen.getByRole('dialog',{name:'入金'})).getByRole('button',{name:'入金'}));await screen.findByText('lost after commit');fireEvent.click(within(screen.getByRole('dialog',{name:'入金'})).getAllByRole('button',{name:'閉じる'})[0]);fireEvent.click(screen.getByRole('button',{name:'入金'}));fireEvent.click(within(screen.getByRole('dialog',{name:'入金'})).getByRole('button',{name:'入金'}));await waitFor(()=>expect(send).toHaveBeenCalledTimes(2));expect(send.mock.calls[1][2]).toBe(send.mock.calls[0][2])
})
it('company data must change with route instrument',async()=>{
 vi.spyOn(api.market,'instrument').mockImplementation(async(id)=>({instrument:{...instrument,id,localSymbol:id,name:id},quote}));vi.spyOn(api.market,'bars').mockResolvedValue({bars:[],currency:'JPY'} as never);vi.spyOn(api.market,'watchlist').mockResolvedValue({items:[]});vi.spyOn(api.market,'company').mockImplementation(async(id)=>({available:true,data:{name:'company-'+id}} as never));vi.spyOn(api.market,'events').mockResolvedValue({earnings:[],dividends:[]} as never);vi.spyOn(api.alerts,'list').mockResolvedValue({alerts:[]});vi.spyOn(api.journal,'list').mockResolvedValue({notes:[]});vi.spyOn(api.accounts,'chartPrefs').mockResolvedValue({});render(<MemoryRouter initialEntries={['/instruments/AAA']}><Link to='/instruments/BBB'>next instrument</Link><Routes><Route path='/instruments/:instrumentId' element={<InstrumentPage/>}/></Routes></MemoryRouter>);fireEvent.click(await screen.findByRole('button',{name:'表示'}));await screen.findByText('company-AAA');fireEvent.click(screen.getByText('next instrument'));await waitFor(()=>expect(api.market.instrument).toHaveBeenCalledWith('BBB'));await waitFor(()=>expect(screen.queryByText('company-AAA')).not.toBeInTheDocument());const show=screen.queryByRole('button',{name:'表示'});if(show) fireEvent.click(show);await waitFor(()=>expect(api.market.company).toHaveBeenCalledWith('BBB'))
})
