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
import { MemoryRouter, Routes, Route, useParams } from 'react-router-dom'
import { AccountPage } from '../pages/AccountPage'
import { TransferPage } from '../pages/TransferPage'
vi.mock('../state',()=>({useApp:()=>({accounts:[account,{...account,id:'acc2',name:'Other'},{...account,id:'acc3',name:'Third'}],selectedAccount:account, selectAccount:()=>undefined,refreshAccounts:async()=>undefined,settings:{density:'DETAIL'},showToast:()=>undefined})}))
afterEach(()=>{cleanup();vi.restoreAllMocks()})
beforeEach(()=>{vi.spyOn(api.accounts,'get').mockResolvedValue(detail)})

it('deposit retry must reuse same command key after response loss',async()=>{
  const deposit=vi.spyOn(api.accounts,'deposit').mockRejectedValueOnce(new TypeError('network lost after commit')).mockResolvedValue({account:detail})
  render(<MemoryRouter initialEntries={['/accounts/acc1']}><Routes><Route path="/accounts/:accountId" element={<AccountPage/>}/></Routes></MemoryRouter>)
  fireEvent.click(await screen.findByRole('button',{name:'入金'}))
  fireEvent.click(within(screen.getByRole('dialog',{name:'入金'})).getByRole('button',{name:'入金'}))
  await screen.findByText('network lost after commit')
  fireEvent.click(within(screen.getByRole('dialog',{name:'入金'})).getByRole('button',{name:'入金'}))
  await waitFor(()=>expect(deposit).toHaveBeenCalledTimes(2))
  expect(deposit.mock.calls[1][2]).toBe(deposit.mock.calls[0][2])
})

function TransferDestination(){ const {accountId=''}=useParams(); return <div>DEST-{accountId}</div> }

it('transfer invalidates the prior preview and commits only the re-estimated amount',async()=>{
  const preview=vi.spyOn(api.transfers,'preview').mockImplementation(async (input)=>({
    fromAccountId:input.fromAccountId,toAccountId:input.toAccountId,valueJpy:input.cash[0]?.amount ?? '0',
    items:[{kind:'CASH',currency:'JPY',quantity:'',valueJpy:input.cash[0]?.amount ?? '0'}],warnings:[],canSubmit:true,
  }) as never)
  const commit=vi.spyOn(api.transfers,'commit').mockResolvedValue({id:'t1',valueJpy:'20000',createdAt:''} as never)
  render(<MemoryRouter initialEntries={['/accounts/acc1/transfer']}><Routes><Route path="/accounts/:accountId/transfer" element={<TransferPage/>}/><Route path="/accounts/:accountId" element={<TransferDestination/>}/></Routes></MemoryRouter>)
  const amount=await screen.findByPlaceholderText('金額')
  fireEvent.change(amount,{target:{value:'10000'}})
  fireEvent.click(screen.getByRole('button',{name:'確認'}))
  await screen.findByText('移行確認')
  expect(screen.getByText('Other · かんたん', { selector: 'strong' })).toBeInTheDocument()
  fireEvent.change(amount,{target:{value:'20000'}})
  await waitFor(()=>expect(screen.queryByText('移行確認')).not.toBeInTheDocument())
  expect(screen.queryByRole('button',{name:'移行する'})).not.toBeInTheDocument()
  expect(commit).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button',{name:'確認'}))
  await screen.findByText('移行確認')
  expect(preview.mock.calls.at(-1)?.[0].cash[0].amount).toBe('20000')
  fireEvent.click(screen.getByRole('button',{name:'移行する'}))
  await waitFor(()=>expect(commit).toHaveBeenCalledTimes(1))
  expect(commit.mock.calls[0][0].cash[0].amount).toBe('20000')
})

it('transfer destination edit clears preview and navigation follows the frozen destination',async()=>{
  const preview=vi.spyOn(api.transfers,'preview').mockImplementation(async (input)=>({
    fromAccountId:input.fromAccountId,toAccountId:input.toAccountId,valueJpy:'10000',
    items:[{kind:'CASH',currency:'JPY',quantity:'',valueJpy:'10000'}],warnings:[],canSubmit:true,
  }) as never)
  const commit=vi.spyOn(api.transfers,'commit').mockResolvedValue({id:'t2',valueJpy:'10000',createdAt:''} as never)
  render(<MemoryRouter initialEntries={['/accounts/acc1/transfer']}><Routes><Route path="/accounts/:accountId/transfer" element={<TransferPage/>}/><Route path="/accounts/:accountId" element={<TransferDestination/>}/></Routes></MemoryRouter>)
  const amount=await screen.findByPlaceholderText('金額')
  fireEvent.change(amount,{target:{value:'10000'}})
  fireEvent.click(screen.getByRole('button',{name:'確認'}))
  await screen.findByText('移行確認')
  expect(screen.getByText('Other · かんたん', { selector: 'strong' })).toBeInTheDocument()
  fireEvent.change(screen.getByRole('combobox',{name:'移行先'}),{target:{value:'acc3'}})
  await waitFor(()=>expect(screen.queryByText('移行確認')).not.toBeInTheDocument())
  expect(commit).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button',{name:'確認'}))
  await screen.findByText('移行確認')
  expect(screen.getByText('Third · かんたん', { selector: 'strong' })).toBeInTheDocument()
  expect(preview.mock.calls.at(-1)?.[0].toAccountId).toBe('acc3')
  fireEvent.click(screen.getByRole('button',{name:'移行する'}))
  await waitFor(()=>expect(commit).toHaveBeenCalledTimes(1))
  expect(commit.mock.calls[0][0].toAccountId).toBe('acc3')
  fireEvent.click(await screen.findByRole('button',{name:'移行先へ'}))
  await screen.findByText('DEST-acc3')
})
