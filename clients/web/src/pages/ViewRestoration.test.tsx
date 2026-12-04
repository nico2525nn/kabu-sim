import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { HomePage } from './HomePage'
import { MarketPage } from './MarketPage'
import { OrdersPage } from './OrdersPage'
import * as api from '../api'
import { viewKey } from '../viewStorage'
import type { AccountSummary, Instrument, Order, PortfolioAnalytics, SearchRow } from '../types'

const account: AccountSummary = {
  id: 'acc1', name: 'Main', mode: 'EASY', initialCurrency: 'JPY', ruleProfile: 'r', ruleVersion: 'v', version: 1,
  createdAt: '', updatedAt: '', cash: [], holdingsCount: 2, holdingsValueJpy: '500000', holdingsPnlJpy: '10000', marginEquityJpy: '0',
  marginGroups: [], totalAssetsJpy: '2000000', fundingJpy: '1800000', investmentPnlJpy: '200000', returnPercent: '11.11',
  negativeEquityJpy: '0', marginCall: { accountId: 'acc1', callStatus: 'NONE', callReason: '', callMarket: '', negativeEquityJpy: '0', updatedAt: '' },
  valuation: { asOf: '2026-12-02T09:00:00+09:00', fallbackUsed: false, quoteSource: 'test' },
}

const analytics: PortfolioAnalytics = {
  asOf: '2026-12-02T09:00:00+09:00',
  lastCompleteDay: '2026-12-01',
  history: [
    { date: '2026-09-01', totalAssetsJpy: '1800000', fundingJpy: '1800000', investmentPnlJpy: '0', quality: 'MARKET' },
    { date: '2026-10-15', totalAssetsJpy: '1950000', fundingJpy: '1800000', investmentPnlJpy: '150000', quality: 'MARKET' },
    { date: '2026-12-01', totalAssetsJpy: '2000000', fundingJpy: '1800000', investmentPnlJpy: '200000', quality: 'MARKET' },
  ],
  activity: [
    { date: '2026-11-01', buyFills: 2, sellFills: 0 },
    { date: '2026-11-02', buyFills: 0, sellFills: 1 },
    { date: '2026-12-01', buyFills: 1, sellFills: 3 },
  ],
  allocation: [
    { id: 'cash', label: '現金', valueJpy: '900000' },
    { id: 'spot', label: '現物', valueJpy: '1200000' },
    { id: 'margin', label: '信用', valueJpy: '-100000' },
  ],
}

const aapl: Instrument = {
  id: 'US:AAPL', market: 'US', exchange: 'NASDAQ', localSymbol: 'AAPL', name: 'Apple',
  currency: 'USD', quoteType: 'EQUITY', lotSize: '1', active: true, updatedAt: '',
}
const searchResults: SearchRow[] = [{ instrument: aapl }]

const marketView = {
  market: 'US', tab: 'rank', preset: 'gainers', query: 'AAPL',
  custom: { minPrice: '', maxPrice: '', minChange: '', minVolume: '', sector: '', sort: 'dayvolume' },
  customApplied: { minPrice: '', maxPrice: '', minChange: '', minVolume: '', sector: '', sort: 'dayvolume' },
  scrollY: 640,
}

const appState = vi.hoisted(() => ({
  accounts: [] as Array<Record<string, unknown>>,
  ordersRevision: 0,
  userId: 'u1',
}))

vi.mock('../state', () => ({
  useApp: () => ({
    accounts: appState.accounts,
    selectedAccount: appState.accounts[0] ?? null,
    selectAccount: () => undefined,
    refreshAccounts: async () => undefined,
    booting: false,
    ordersRevision: appState.ordersRevision,
    user: { id: appState.userId, email: `${appState.userId}@example.test`, createdAt: '' },
  }),
}))

beforeEach(() => {
  localStorage.clear()
  vi.restoreAllMocks()
  appState.accounts = [account as unknown as Record<string, unknown>]
  appState.ordersRevision = 0
  appState.userId = 'u1'
  vi.stubGlobal('scrollTo', vi.fn())
  vi.spyOn(api.accounts, 'create').mockResolvedValue({ account: { id: 'acc2' } } as never)
  vi.spyOn(api.portfolio, 'analytics').mockResolvedValue(analytics)
  vi.spyOn(api.market, 'watchlist').mockResolvedValue({ items: [] })
  vi.spyOn(api.market, 'search').mockResolvedValue({ results: searchResults })
  vi.spyOn(api.market, 'rankings').mockResolvedValue({
    market: 'JP', preset: 'gainers', universe: '', provider: '', fetchedAt: '', asOf: '', total: 0, items: [], stale: false,
  })
  vi.spyOn(api.orders, 'list').mockResolvedValue({ orders: [] })
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

const renderHome = () => render(<MemoryRouter><HomePage /></MemoryRouter>)
const renderMarket = (entry = '/market') => render(<MemoryRouter initialEntries={[entry]}><MarketPage /></MemoryRouter>)

describe('Home analysis', () => {
  it('restores tab and range, then persists a changed range', async () => {
    const key = viewKey('u1', 'home-analysis')!
    localStorage.setItem(key, JSON.stringify({ tab: 'activity', range: '1y' }))
    const request = vi.spyOn(api.portfolio, 'analytics').mockResolvedValue(analytics)
    renderHome()

    await screen.findByText('買付')
    expect(request).toHaveBeenCalledWith('1y', expect.any(AbortSignal))
    expect(screen.getByText('売付')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('tab', { name: '推移' }))
    fireEvent.change(screen.getByRole('combobox', { name: '期間' }), { target: { value: '1m' } })
    await waitFor(() => expect(request).toHaveBeenCalledWith('1m', expect.any(AbortSignal)))
    await waitFor(() => expect(JSON.parse(localStorage.getItem(key)!)).toMatchObject({ tab: 'history', range: '1m' }))
  })

  it('draws one observed point per series in the selected period without a fabricated line', async () => {
    vi.spyOn(api.portfolio, 'analytics').mockResolvedValue({
      ...analytics,
      history: [{ date: '2026-12-01', totalAssetsJpy: '2000000', fundingJpy: '1800000', investmentPnlJpy: '200000', quality: 'MARKET' }],
    })
    const { container } = renderHome()

    await screen.findByText('推移は記録が増えると表示')
    const chart = screen.getByRole('img', { name: /資産推移 1件/ })
    expect(chart.querySelectorAll('line[data-series]')).toHaveLength(0)
    expect(chart.querySelectorAll('[data-point]')).toHaveLength(2)
    expect(container.querySelector('[data-axis="history-x"]')?.textContent).toBe('12/01')
    expect(container.querySelector('[data-axis="history-y"]')?.textContent).toBe('201万179万')
  })

  it('uses the real period midpoint and breaks lines across missing days', async () => {
    vi.spyOn(api.portfolio, 'analytics').mockResolvedValue({
      ...analytics,
      history: [
        { date: '2026-09-01', totalAssetsJpy: '1800000', fundingJpy: '1800000', investmentPnlJpy: '0', quality: 'MARKET' },
        { date: '2026-09-10', totalAssetsJpy: '1900000', fundingJpy: '1800000', investmentPnlJpy: '100000', quality: 'ESTIMATE' },
        { date: '2026-09-21', totalAssetsJpy: '2000000', fundingJpy: '1800000', investmentPnlJpy: '200000', quality: 'MARKET' },
      ],
    })
    const { container } = renderHome()

    await screen.findByText('○ 推定評価')
    const chart = screen.getByRole('img', { name: /資産推移 3件/ })
    expect(chart.querySelectorAll('line[data-series]')).toHaveLength(0)
    expect(chart.querySelectorAll('[data-point]')).toHaveLength(6)
    expect(chart.querySelector('[data-estimate="true"]')).not.toBeNull()
    const historyAxis = container.querySelector('[data-axis="history-x"]')?.textContent
    expect(historyAxis).toBe('09/0109/1109/21')
    fireEvent.click(screen.getByRole('tab', { name: '取引' }))
    expect(container.querySelector('[data-axis="activity-x"]')?.textContent).toBe('09/0110/1712/02')
  })

  it('compares allocation horizontally and marks negative values left of zero', async () => {
    const { container } = renderHome()
    fireEvent.click(await screen.findByRole('tab', { name: '構成' }))

    await screen.findByText('縦線より左がマイナス')
    expect(screen.getByText('現金')).toBeInTheDocument()
    expect(screen.getByText('現物')).toBeInTheDocument()
    expect(screen.getByText('-¥100,000')).toBeInTheDocument()
    expect(container.querySelector('.home-donut')).toBeNull()
    const bars = [...container.querySelectorAll<HTMLElement>('[role="img"]')].filter((node) => node.getAttribute('aria-label')?.startsWith('現金'))
    expect(bars).toHaveLength(1)
  })

  it('does not paint a bar for a zero-yen allocation', async () => {
    vi.spyOn(api.portfolio, 'analytics').mockResolvedValue({
      ...analytics,
      allocation: [
        { id: 'cash', label: '現金', valueJpy: '900000' },
        { id: 'spot', label: '現物', valueJpy: '0' },
        { id: 'margin', label: '信用', valueJpy: '-100000' },
      ],
    })
    const { container } = renderHome()
    await screen.findByText('元本')
    fireEvent.click(screen.getByRole('tab', { name: '構成' }))

    await screen.findByText('縦線より左がマイナス')
    expect(container.querySelector('[data-bar="cash"]')).not.toBeNull()
    expect(container.querySelector('[data-bar="margin"]')).not.toBeNull()
    expect(container.querySelector('[data-bar="spot"]')).toBeNull()
  })

  it('does not present an empty account set as a zero balance', async () => {
    appState.accounts = []
    const request = vi.spyOn(api.portfolio, 'analytics')
    renderHome()

    expect(screen.getByText('—')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '口座を追加' })).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: '資産分析' })).not.toBeInTheDocument()
    expect(request).not.toHaveBeenCalled()
  })

  it('refetches once per account-summary or order-revision change, keeping the current route data', async () => {
    let resolveRefresh: (value: PortfolioAnalytics) => void = () => undefined
    const pendingRefresh = new Promise<PortfolioAnalytics>((resolve) => { resolveRefresh = resolve })
    const request = vi.spyOn(api.portfolio, 'analytics')
      .mockResolvedValueOnce(analytics)
      .mockReturnValueOnce(pendingRefresh)
      .mockResolvedValue(analytics)
    const view = renderHome()
    await screen.findByText('元本')
    expect(request).toHaveBeenCalledTimes(1)

    appState.accounts = [{ ...account, totalAssetsJpy: '2100000' } as unknown as Record<string, unknown>]
    view.rerender(<MemoryRouter><HomePage /></MemoryRouter>)
    await waitFor(() => expect(request).toHaveBeenCalledTimes(2))
    const chart = screen.getByRole('img', { name: /資産推移 3件/ })
    expect(Array.from(chart.querySelectorAll('[data-point="assets"]')).at(-1)?.getAttribute('title')).toContain('¥2,000,000')

    await act(async () => {
      resolveRefresh({ ...analytics, history: [{ date: '2026-12-01', totalAssetsJpy: '2100000', fundingJpy: '1800000', investmentPnlJpy: '300000', quality: 'MARKET' }] })
      await pendingRefresh
    })

    appState.ordersRevision = 7
    view.rerender(<MemoryRouter><HomePage /></MemoryRouter>)
    await waitFor(() => expect(request).toHaveBeenCalledTimes(3))

    view.rerender(<MemoryRouter><HomePage /></MemoryRouter>)
    await act(async () => { await Promise.resolve() })
    expect(request).toHaveBeenCalledTimes(3)
  })

  it('survives a remount with the selected tab and range', async () => {
    const view = renderHome()
    await screen.findByText('元本')
    fireEvent.change(screen.getByRole('combobox', { name: '期間' }), { target: { value: '1y' } })
    fireEvent.click(screen.getByRole('tab', { name: '構成' }))
    await screen.findByText('縦線より左がマイナス')

    view.unmount()
    renderHome()
    await screen.findByText('縦線より左がマイナス')
    expect(screen.getByRole('tab', { name: '構成' })).toHaveAttribute('aria-selected', 'true')
    expect(vi.mocked(api.portfolio.analytics).mock.calls.at(-1)?.[0]).toBe('1y')
  })

  it('switches the restored analysis selection with the signed-in user', async () => {
    localStorage.setItem(viewKey('u2', 'home-analysis')!, JSON.stringify({ tab: 'allocation', range: '1y' }))
    const request = vi.spyOn(api.portfolio, 'analytics').mockResolvedValue(analytics)
    const view = renderHome()
    await screen.findByText('元本')

    appState.userId = 'u2'
    view.rerender(<MemoryRouter><HomePage /></MemoryRouter>)
    await waitFor(() => expect(request.mock.calls.at(-1)?.[0]).toBe('1y'))
    await waitFor(() => expect(screen.getByRole('tab', { name: '構成' })).toHaveAttribute('aria-selected', 'true'))
    expect(await screen.findByText('縦線より左がマイナス')).toBeInTheDocument()
  })

  it('reports a failed preference save instead of accepting the previous value', async () => {
    const key = viewKey('u1', 'home-analysis')!
    localStorage.setItem(key, JSON.stringify({ tab: 'history', range: '3m' }))
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('quota') })
    renderHome()
    await screen.findByText('元本')

    fireEvent.click(screen.getByRole('tab', { name: '構成' }))
    expect(await screen.findByRole('status')).toHaveTextContent('表示設定を保存できません')
    expect(JSON.parse(localStorage.getItem(key)!)).toMatchObject({ tab: 'history', range: '3m' })
  })

  it('keeps holiday gaps at their real date positions without fabricating days', async () => {
    vi.spyOn(api.portfolio, 'analytics').mockResolvedValue({
      ...analytics,
      activity: [
        { date: '2026-11-01', buyFills: 1, sellFills: 0 },
        { date: '2026-11-05', buyFills: 0, sellFills: 2 },
      ],
    })
    localStorage.setItem(viewKey('u1', 'home-analysis')!, JSON.stringify({ tab: 'history', range: '1m' }))
    const { container } = renderHome()
    await screen.findByText('元本')
    fireEvent.click(screen.getByRole('tab', { name: '取引' }))

    const first = container.querySelector<HTMLElement>('[data-date="2026-11-01"]')
    const second = container.querySelector<HTMLElement>('[data-date="2026-11-05"]')
    expect(first).not.toBeNull()
    expect(second).not.toBeNull()
    expect(parseFloat(second!.style.left) - parseFloat(first!.style.left)).toBeCloseTo(4 / 93 * 100)
    expect(container.querySelector('[data-date="2026-11-03"]')).toBeNull()
    expect(container.querySelector('[data-axis="activity-x"]')?.textContent).toBe('09/0110/1712/02')
  })

  it('ignores a late analytics response after the range changed', async () => {
    let resolveSlow: (value: PortfolioAnalytics) => void = () => undefined
    const slow = new Promise<PortfolioAnalytics>((resolve) => { resolveSlow = resolve })
    vi.spyOn(api.portfolio, 'analytics').mockImplementation((range) => {
      if (range === '1y') return slow
      return Promise.resolve({
        ...analytics,
        history: [{ date: '2026-12-01', totalAssetsJpy: '1111111', fundingJpy: '1000000', investmentPnlJpy: '0', quality: 'MARKET' }],
      })
    })
    localStorage.setItem(viewKey('u1', 'home-analysis')!, JSON.stringify({ tab: 'history', range: '1y' }))
    renderHome()

    fireEvent.change(await screen.findByRole('combobox', { name: '期間' }), { target: { value: '1m' } })
    await screen.findByText('推移は記録が増えると表示')
    await act(async () => { resolveSlow({ ...analytics, asOf: '2026-01-01T00:00:00+09:00' }); await slow })
    expect(screen.getByText('推移は記録が増えると表示')).toBeInTheDocument()
  })
})

describe('Market view restoration', () => {
  it('reads the stored market/query and restores scroll only after search results arrive', async () => {
    localStorage.setItem(viewKey('u1', 'market')!, JSON.stringify(marketView))
    let resolveSearch: (value: { results: SearchRow[] }) => void = () => undefined
    const pending = new Promise<{ results: SearchRow[] }>((resolve) => { resolveSearch = resolve })
    const search = vi.spyOn(api.market, 'search').mockReturnValue(pending)
    renderMarket()

    expect(screen.getByRole('textbox', { name: '検索' })).toHaveValue('AAPL')
    expect(screen.getByRole('tab', { name: '米国' })).toHaveAttribute('aria-selected', 'true')
    await waitFor(() => expect(search).toHaveBeenCalledWith('AAPL', 'US', expect.any(AbortSignal)), { timeout: 3000 })
    expect(window.scrollTo).not.toHaveBeenCalled()

    await act(async () => { resolveSearch({ results: searchResults }); await pending })
    await screen.findByText('Apple')
    await waitFor(() => expect(window.scrollTo).toHaveBeenCalledWith({ top: 640, behavior: 'auto' }))
  })

  it('does not carry the restored position into a new search or filter', async () => {
    localStorage.setItem(viewKey('u1', 'market')!, JSON.stringify(marketView))
    renderMarket()
    await screen.findByText('Apple')
    const scroll = window.scrollTo as unknown as ReturnType<typeof vi.fn>
    await waitFor(() => expect(scroll).toHaveBeenCalledWith({ top: 640, behavior: 'auto' }))

    scroll.mockClear()
    fireEvent.change(screen.getByRole('textbox', { name: '検索' }), { target: { value: 'MSFT' } })
    await waitFor(() => expect(scroll).toHaveBeenCalledWith({ top: 0, behavior: 'auto' }))

    scroll.mockClear()
    fireEvent.click(screen.getByRole('tab', { name: '日本' }))
    await waitFor(() => expect(scroll).toHaveBeenCalledWith({ top: 0, behavior: 'auto' }))
  })

  it('accepts /market?market=US&q=... as an explicit deep link', async () => {
    const search = vi.spyOn(api.market, 'search')
    renderMarket('/market?market=US&q=MSFT')

    expect(screen.getByRole('textbox', { name: '検索' })).toHaveValue('MSFT')
    expect(screen.getByRole('tab', { name: '米国' })).toHaveAttribute('aria-selected', 'true')
    await waitFor(() => expect(search).toHaveBeenCalledWith('MSFT', 'US', expect.any(AbortSignal)))
  })

  it('does not inherit a stored scroll position for a different deep-linked search', async () => {
    localStorage.setItem(viewKey('u1', 'market')!, JSON.stringify(marketView))
    const search = vi.spyOn(api.market, 'search')
    renderMarket('/market?market=US&q=MSFT')

    expect(screen.getByRole('textbox', { name: '検索' })).toHaveValue('MSFT')
    await waitFor(() => expect(search).toHaveBeenCalledWith('MSFT', 'US', expect.any(AbortSignal)))
    await screen.findByText('Apple')
    expect(window.scrollTo).not.toHaveBeenCalledWith({ top: 640, behavior: 'auto' })
  })

  it('keeps the typed query when the market changes, so JP to US stays searchable', async () => {
    localStorage.setItem(viewKey('u1', 'market')!, JSON.stringify({ ...marketView, market: 'JP', scrollY: 0 }))
    const search = vi.spyOn(api.market, 'search')
    renderMarket()

    await waitFor(() => expect(search).toHaveBeenCalledWith('AAPL', 'JP', expect.any(AbortSignal)))
    fireEvent.click(screen.getByRole('tab', { name: '米国' }))

    expect(screen.getByRole('textbox', { name: '検索' })).toHaveValue('AAPL')
    await waitFor(() => expect(search).toHaveBeenCalledWith('AAPL', 'US', expect.any(AbortSignal)))
    await waitFor(() => expect(JSON.parse(localStorage.getItem(viewKey('u1', 'market')!)!)).toMatchObject({ market: 'US', query: 'AAPL' }))
  })
})

describe('Orders view restoration', () => {
  it('restores scope and scroll per account without overwriting them while reloading', async () => {
    const key = viewKey('u1', 'orders', 'acc1')!
    localStorage.setItem(key, JSON.stringify({ accountId: 'acc1', scope: 'all', scrollY: 420 }))
    let resolveOrders: (value: { orders: Order[] }) => void = () => undefined
    const pending = new Promise<{ orders: Order[] }>((resolve) => { resolveOrders = resolve })
    const list = vi.spyOn(api.orders, 'list').mockReturnValue(pending)

    render(<MemoryRouter><OrdersPage /></MemoryRouter>)

    await waitFor(() => expect(list).toHaveBeenCalledWith('acc1', undefined, undefined, undefined))
    expect(JSON.parse(localStorage.getItem(key)!)).toMatchObject({ scope: 'all', scrollY: 420 })

    await act(async () => { resolveOrders({ orders: [] }); await pending })
    await screen.findByText('注文履歴はありません')
    await waitFor(() => expect(window.scrollTo).toHaveBeenCalledWith({ top: 420, behavior: 'auto' }))
    expect(JSON.parse(localStorage.getItem(key)!)).toMatchObject({ scope: 'all', scrollY: 420 })
  })

  it('can open previous pages of pending orders and return to the newest', async () => {
    const list = vi.spyOn(api.orders, 'list').mockImplementation(async (_account, _status, _limit, cursor) => ({
      orders: [], nextCursor: cursor ? undefined : 'last-order',
    }))
    render(<MemoryRouter><OrdersPage /></MemoryRouter>)
    fireEvent.click(await screen.findByRole('button', { name: '次へ' }))
    await waitFor(() => expect(list).toHaveBeenLastCalledWith('acc1', 'PENDING,ACTIVE', undefined, 'last-order'))
    fireEvent.click(await screen.findByRole('button', { name: '前へ' }))
    await waitFor(() => expect(list).toHaveBeenLastCalledWith('acc1', 'PENDING,ACTIVE', undefined, undefined))
  })
})
