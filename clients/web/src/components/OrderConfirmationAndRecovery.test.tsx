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
import { pendingCommandKey } from '../pending'
afterEach(() => { cleanup(); vi.restoreAllMocks(); sessionStorage.clear(); localStorage.clear() })
beforeEach(() => {
  sessionStorage.clear(); localStorage.clear();
  vi.spyOn(api.orders,'estimate').mockImplementation(async (i) => ({...estimate,accountId:i.accountId,mode:'EASY',totalJpy:'10000',quantity:'10',availableCash:i.accountId==='acc1'?'2000000':'0'}));
})
it('switching account during review cannot reuse A estimate to execute B', async () => {
 const send=vi.spyOn(api.orders,'easy').mockResolvedValue({order:{id:'o',status:'FILLED'} as never});
 const props={open:true,onClose:()=>undefined,account,detail,instrument,quote,onDone:()=>undefined};
 const view=render(<OrderTicket {...props}/>);
 await waitFor(()=>expect(screen.getByRole('button',{name:'確認へ'})).toBeEnabled());
 fireEvent.click(screen.getByRole('button',{name:'確認へ'}));
 view.rerender(<OrderTicket {...props} account={{...account,id:'accB',name:'Account B',version:2}}/>);
 const confirm=screen.queryByRole('button',{name:/注文を確定$/});
 if(confirm && !confirm.hasAttribute('disabled')) fireEvent.click(confirm);
 await new Promise(r=>setTimeout(r,10));
 expect(send).not.toHaveBeenCalled();
})
it('changing account mode during review must invalidate old easy confirmation', async () => {
 const send=vi.spyOn(api.orders,'easy').mockResolvedValue({order:{id:'o',status:'FILLED'} as never});
 const props={open:true,onClose:()=>undefined,account,detail,instrument,quote,onDone:()=>undefined};
 const view=render(<OrderTicket {...props}/>);
 await waitFor(()=>expect(screen.getByRole('button',{name:'確認へ'})).toBeEnabled());
 fireEvent.click(screen.getByRole('button',{name:'確認へ'}));
 view.rerender(<OrderTicket {...props} account={{...account,mode:'FULL',version:2}}/>);
 const confirm=screen.queryByRole('button',{name:/注文を確定$/});
 if(confirm && !confirm.hasAttribute('disabled')) fireEvent.click(confirm);
 await new Promise(r=>setTimeout(r,10));
 expect(send).not.toHaveBeenCalled();
})
it('browser-session loss cannot create a different key for unknown operation', () => {
 const first=pendingCommandKey('deposit','acc1|JPY|100000');
 sessionStorage.clear();
 const retried=pendingCommandKey('deposit','acc1|JPY|100000');
 expect(retried).toBe(first);
})
it('uncertain order key survives account-version refresh', async () => {
 const send=vi.spyOn(api.orders,'easy').mockRejectedValue(new TypeError('response lost after commit'));
 const props={open:true,onClose:()=>undefined,account,detail,instrument,quote,onDone:()=>undefined};
 const view=render(<OrderTicket {...props}/>);
 await waitFor(()=>expect(screen.getByRole('button',{name:'確認へ'})).toBeEnabled());
 fireEvent.click(screen.getByRole('button',{name:'確認へ'})); fireEvent.click(screen.getByRole('button',{name:/注文を確定$/}));
 await screen.findByText('response lost after commit');
 const first=send.mock.calls[0];
 view.rerender(<OrderTicket {...props} account={{...account,version:2}}/>);
 fireEvent.click(screen.getByRole('button',{name:'同じ注文を再送'}));
 await waitFor(()=>expect(send).toHaveBeenCalledTimes(2));
 expect(send.mock.calls[1][1]).toBe(first[1]);
 expect(send.mock.calls[1][0]).toEqual(first[0]);
})
