import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { market as marketApi } from '../api'
import { changeClass, formatPercent, formatPrice, formatTime } from '../format'
import { useApp } from '../state'
import { readView, viewKey, writeView } from '../viewStorage'
import type { Instrument, Market, RankingResult, SearchRow, WatchRow } from '../types'
import { Button, Empty, ErrorNote, Field, Input, PageHeader, Segmented, Select, Spinner } from '../components/ui'
import { DismissRegular, StarFilled, StarRegular } from '@fluentui/react-icons'
import { Button as FButton } from '@fluentui/react-components'

const presets = [
  { value: 'gainers', label: '値上がり' },
  { value: 'losers', label: '値下がり' },
  { value: 'volume', label: '出来高' },
  { value: 'active', label: '売買代金' },
  { value: 'custom', label: '条件' },
] as const

type Preset = typeof presets[number]['value']

type MarketFilters = { minPrice: string; maxPrice: string; minChange: string; minVolume: string; sector: string; sort: string }
type MarketView = {
  market: Market
  tab: 'rank' | 'watch'
  preset: Preset
  query: string
  custom: MarketFilters
  customApplied: MarketFilters
  scrollY: number
}

const emptyFilters: MarketFilters = { minPrice: '', maxPrice: '', minChange: '', minVolume: '', sector: '', sort: 'dayvolume' }
const marketViewDefault: MarketView = {
  market: 'JP', tab: 'rank', preset: 'gainers', query: '', custom: emptyFilters, customApplied: emptyFilters, scrollY: 0,
}

function quoteChange(price?: string, previousClose?: string): number | undefined {
  const p = Number(price)
  const prev = Number(previousClose)
  if (!Number.isFinite(p) || !Number.isFinite(prev) || p <= 0 || prev <= 0) return undefined
  return (p / prev - 1) * 100
}

export function MarketPage() {
  const { user } = useApp()
  const [params, setParams] = useSearchParams()
  const initialView = useRef<MarketView>((() => {
    const stored = readView<Partial<MarketView>>(viewKey(user?.id, 'market'), {})
    const value: MarketView = {
      ...marketViewDefault,
      ...stored,
      custom: { ...emptyFilters, ...stored.custom },
      customApplied: { ...emptyFilters, ...stored.customApplied },
    }
    // A deep link is explicit intent and wins over the last local view.
    const linkMarket = params.get('market')
    if (linkMarket === 'JP' || linkMarket === 'US') value.market = linkMarket
    const linkQuery = params.get('q')
    if (linkQuery !== null) {
      if (value.query !== linkQuery) value.scrollY = 0
      value.query = linkQuery
    }
    return value
  })())
  const [market, setMarket] = useState<Market>(initialView.current.market)
  const [tab, setTab] = useState<'rank' | 'watch'>(initialView.current.tab)
  const [preset, setPreset] = useState<Preset>(initialView.current.preset)
  const [query, setQuery] = useState(initialView.current.query)
  const [searchState, setSearchState] = useState<{ key: string; rows: SearchRow[] } | null>(null)
  const [searchRetry, retrySearch] = useState(0)
  const [searchError, setSearchError] = useState<string | null>(null)
  const [searching, setSearching] = useState(false)
  const [rankingState, setRankingState] = useState<{ key: string; data: RankingResult } | null>(null)
  const [rankingRetry, retryRanking] = useState(0)
  const [rankingError, setRankingError] = useState<string | null>(null)
  const [ranking, setRanking] = useState(false)
  const [watch, setWatch] = useState<WatchRow[]>([])
  const [watchLoaded, setWatchLoaded] = useState(false)
  const [watchBusy, setWatchBusy] = useState<string | null>(null)
  const [watchError, setWatchError] = useState<string | null>(null)
  const [custom, setCustom] = useState(initialView.current.custom)
  const [customApplied, setCustomApplied] = useState(initialView.current.customApplied)
  const restoredScroll = useRef(false)
  const focusKey = viewKey(user?.id, 'market-focus')

  useEffect(() => {
    let timer = 0
    const persist = (y?: number) => writeView(viewKey(user?.id, 'market'), {
      market, tab, preset, query, custom, customApplied,
      scrollY: restoredScroll.current ? (y ?? window.scrollY) : initialView.current.scrollY,
    })
    // Unmount cleanup runs after the next page has replaced this one, when
    // window.scrollY already belongs to it; keep the last position seen here.
    let lastY = window.scrollY
    const onScroll = () => {
      lastY = window.scrollY
      if (!restoredScroll.current) return
      window.clearTimeout(timer)
      timer = window.setTimeout(() => persist(), 120)
    }
    persist()
    window.addEventListener('scroll', onScroll, { passive: true })
    return () => {
      window.removeEventListener('scroll', onScroll)
      window.clearTimeout(timer)
      if (restoredScroll.current) persist(lastY)
    }
  }, [user?.id, market, tab, preset, query, custom, customApplied])

  useEffect(() => {
    setParams((previous) => {
      const next = new URLSearchParams(previous)
      next.set('market', market)
      if (query) next.set('q', query)
      else next.delete('q')
      return next
    }, { replace: true })
  }, [market, query, setParams])

  const watchIds = useMemo(() => new Set(watch.map((w) => w.instrument.id)), [watch])
  const trimmedQuery = query.trim()

  // A new search or filter must not inherit the position restored for the
  // previous list. Changing either also cancels a not-yet-applied restore.
  const previousQuery = useRef(trimmedQuery)
  const previousFilter = useRef(`${market}\u0000${tab}\u0000${preset}\u0000${JSON.stringify(customApplied)}`)
  useEffect(() => {
    if (previousQuery.current === trimmedQuery) return
    previousQuery.current = trimmedQuery
    restoredScroll.current = true
    window.scrollTo({ top: 0, behavior: 'auto' })
  }, [trimmedQuery])
  useEffect(() => {
    const key = `${market}\u0000${tab}\u0000${preset}\u0000${JSON.stringify(customApplied)}`
    if (previousFilter.current === key) return
    previousFilter.current = key
    restoredScroll.current = true
    window.scrollTo({ top: 0, behavior: 'auto' })
  }, [market, tab, preset, customApplied])

  const searchKey = `${market}\u0000${trimmedQuery}`
  const rankingKey = `${market}\u0000${preset}\u0000${preset === 'custom' ? JSON.stringify(customApplied) : ''}`
  const searchRows = searchState?.key === searchKey ? searchState.rows : null
  const rankingData = rankingState?.key === rankingKey ? rankingState.data : null

  useEffect(() => {
    if (restoredScroll.current) return
    const settled = trimmedQuery
      ? !searching && (searchRows !== null || searchError !== null)
      : tab === 'watch'
        ? watchLoaded
        : !ranking && (rankingData !== null || rankingError !== null)
    if (!settled) return
    const target = initialView.current.scrollY
    const focused = readView<{ link: string; list: string } | null>(focusKey, null)
    const list = trimmedQuery ? searchKey : tab === 'watch' ? `watch:${market}` : rankingKey
    requestAnimationFrame(() => {
      if (target > 0) window.scrollTo({ top: target, behavior: 'auto' })
      if (focused?.list === list) {
        const link = Array.from(document.querySelectorAll<HTMLAnchorElement>('a.market-row-main'))
          .find((item) => item.getAttribute('href') === focused.link)
        link?.focus({ preventScroll: true })
      }
      if (focused) writeView(focusKey, null)
    })
    restoredScroll.current = true
  }, [searching, ranking, searchRows, rankingData, rankingError, searchError, tab, watchLoaded, trimmedQuery, focusKey, searchKey, market, rankingKey])

  const loadWatch = async () => {
    try { setWatch((await marketApi.watchlist()).items); setWatchError(null) }
    catch (err) { setWatchError('お気に入りを取得できません') }
    finally { setWatchLoaded(true) }
  }

  useEffect(() => { void loadWatch() }, [])

  useEffect(() => {
    if (!trimmedQuery) {
      setSearchState(null); setSearchError(null); setSearching(false)
      return
    }
    const controller = new AbortController()
    setSearchState(null); setSearchError(null); setSearching(true)
    const timer = window.setTimeout(() => {
      marketApi.search(trimmedQuery, market, controller.signal)
        .then((r) => { if (!controller.signal.aborted) setSearchState({ key: searchKey, rows: r.results }) })
        .catch((err: unknown) => { if (!controller.signal.aborted) setSearchError(err instanceof Error ? err.message : '検索できません') })
        .finally(() => { if (!controller.signal.aborted) setSearching(false) })
    }, 300)
    return () => { controller.abort(); window.clearTimeout(timer) }
  }, [searchKey, market, trimmedQuery, searchRetry])

  useEffect(() => {
    if (tab !== 'rank' || trimmedQuery) return
    let alive = true
    setRanking(true); setRankingError(null); setRankingState(null)
    marketApi.rankings({
      market, preset, limit: 60,
      minPrice: preset === 'custom' ? customApplied.minPrice : undefined,
      maxPrice: preset === 'custom' ? customApplied.maxPrice : undefined,
      minChange: preset === 'custom' ? customApplied.minChange : undefined,
      minVolume: preset === 'custom' ? customApplied.minVolume : undefined,
      sector: preset === 'custom' ? customApplied.sector : undefined,
      sort: preset === 'custom' ? customApplied.sort : undefined,
    }).then((r) => { if (alive) setRankingState({ key: rankingKey, data: r }) })
      .catch((err: unknown) => { if (alive) setRankingError(err instanceof Error ? err.message : 'ランキングを取得できません') })
      .finally(() => { if (alive) setRanking(false) })
    return () => { alive = false }
  }, [rankingKey, market, preset, tab, trimmedQuery, customApplied, rankingRetry])

  const toggleWatch = async (instrument: Instrument) => {
    if (watchBusy) return
    setWatchBusy(instrument.id); setWatchError(null)
    try {
      if (watchIds.has(instrument.id)) await marketApi.removeWatch(instrument.id)
      else await marketApi.addWatch(instrument.id)
      await loadWatch()
    } catch (err) {
      setWatchError(err instanceof Error ? err.message : 'お気に入りを更新できません')
    } finally { setWatchBusy(null) }
  }

  type Extra = { volume?: string; marketCap?: string; rank?: number }
  const compact = (value?: string) => {
    const n = Number(value)
    if (!value || !Number.isFinite(n) || n <= 0) return '—'
    if (n >= 1e12) return `${(n / 1e12).toFixed(1)}兆`
    if (n >= 1e8) return `${(n / 1e8).toFixed(n >= 1e10 ? 0 : 1)}億`
    if (n >= 1e4) return `${(n / 1e4).toFixed(n >= 1e6 ? 0 : 1)}万`
    return n.toLocaleString('ja-JP')
  }
  const showRanking = !trimmedQuery && tab === 'rank'
  const renderRow = (instrument: Instrument, price?: string, previousClose?: string, change?: string, marketTime?: string, extra: Extra = {}) => {
    const pct = change !== undefined ? Number(change) : quoteChange(price, previousClose)
    const href = `/instruments/${encodeURIComponent(instrument.id)}`
    return (
      <tr key={instrument.id}>
        {showRanking ? <td className="num rank">{extra.rank}</td> : null}
        <td className="name">
          <Link to={href} className="cell-link market-row-main"
            onClick={(event) => writeView(focusKey, event.detail === 0 ? {
              link: event.currentTarget.getAttribute('href'),
              list: trimmedQuery ? searchKey : tab === 'watch' ? `watch:${market}` : rankingKey,
            } : null)}>
            <span className="cell-title">{instrument.name}</span>
            <span className="cell-sub">{instrument.localSymbol}{instrument.segment ? ` · ${instrument.segment}` : ''}{instrument.sector ? ` · ${instrument.sector}` : ''}</span>
          </Link>
        </td>
        <td className="num"><strong>{price ? formatPrice(price, instrument.currency) : '—'}</strong></td>
        <td className={`num ${changeClass(Number.isFinite(pct) ? pct : null)}`}>{Number.isFinite(pct) ? formatPercent(pct) : '—'}</td>
        {showRanking ? <td className="num col-opt">{compact(extra.volume)}</td> : null}
        {showRanking ? <td className="num col-wide">{compact(extra.marketCap)}</td> : null}
        <td className="num muted col-opt">{marketTime ? formatTime(marketTime) : ''}</td>
        <td className="act">
          <FButton appearance="subtle" size="small"
            icon={watchIds.has(instrument.id) ? <StarFilled className="star-on" /> : <StarRegular />}
            aria-label={`${watchIds.has(instrument.id) ? 'お気に入り解除' : 'お気に入り'} ${instrument.localSymbol}`}
            disabled={watchBusy !== null} onClick={() => void toggleWatch(instrument)} />
        </td>
      </tr>
    )
  }
  const head = (
    <thead><tr>
      {showRanking ? <th className="num">#</th> : null}
      <th>銘柄</th><th className="num">現在値</th><th className="num">前日比</th>
      {showRanking ? <th className="num col-opt">出来高</th> : null}
      {showRanking ? <th className="num col-wide">時価総額</th> : null}
      <th className="num col-opt">時刻</th><th className="act"><span className="visually-hidden">お気に入り</span></th>
    </tr></thead>
  )
  const listMeta = trimmedQuery ? (searchRows ? `検索結果 ${searchRows.length}件` : '')
    : tab === 'watch' ? `${watch.length}件`
      : rankingData ? `${rankingData.total}件中 上位${rankingData.items.length}${rankingData.stale ? ' · 前回のデータ' : ''}` : ''

  return (
    <div className="page market-page">
      <PageHeader title="マーケット" meta={<span>{market === 'JP' ? '東証' : '米国市場'}{rankingData && showRanking ? ` · ${formatTime(rankingData.asOf || rankingData.fetchedAt)}時点` : ''}</span>} />
      <section className="card section flush" aria-label="銘柄一覧">
        <div className="market-toolbar">
          <div className="market-query">
            <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="コード・企業名で絞り込み" aria-label="検索" />
            {query ? <FButton appearance="subtle" size="small" className="clear-query" icon={<DismissRegular />} aria-label="検索語を消去" onClick={() => setQuery('')} /> : null}
          </div>
          <Segmented value={market} onChange={(m) => setMarket(m)} options={[{ value: 'JP', label: '日本' }, { value: 'US', label: '米国' }]} />
          {!trimmedQuery ? <>
            <span className="toolbar-sep" aria-hidden="true" />
            <Segmented value={tab} onChange={setTab} options={[{ value: 'rank', label: 'ランキング' }, { value: 'watch', label: 'お気に入り' }]} />
            {tab === 'rank' ? (
              <Select aria-label="ランキング種別" value={preset} onChange={(e) => setPreset(e.target.value as Preset)}>
                {presets.map((p) => <option key={p.value} value={p.value}>{p.label}</option>)}
              </Select>
            ) : null}
          </> : null}
          <span className="section-meta" style={{ marginLeft: 'auto' }}>{listMeta}</span>
        </div>
        {!trimmedQuery && tab === 'rank' && preset === 'custom' ? (
          <div className="filter-panel" aria-label="ランキング条件" role="region">
            <div className="form-grid">
              <Field label="最低価格"><Input inputMode="decimal" value={custom.minPrice} onChange={(e) => setCustom({ ...custom, minPrice: e.target.value })} /></Field>
              <Field label="最高価格"><Input inputMode="decimal" value={custom.maxPrice} onChange={(e) => setCustom({ ...custom, maxPrice: e.target.value })} /></Field>
              <Field label="最低変化率（%）"><Input inputMode="decimal" value={custom.minChange} onChange={(e) => setCustom({ ...custom, minChange: e.target.value })} /></Field>
              <Field label="最低出来高"><Input inputMode="decimal" value={custom.minVolume} onChange={(e) => setCustom({ ...custom, minVolume: e.target.value })} /></Field>
              <Field label="セクター"><Input value={custom.sector} onChange={(e) => setCustom({ ...custom, sector: e.target.value })} /></Field>
              <Field label="並び"><Select value={custom.sort} onChange={(e) => setCustom({ ...custom, sort: e.target.value })}><option value="dayvolume">出来高</option><option value="percentchange">変化率</option><option value="intradayprice">価格</option></Select></Field>
            </div>
            <div className="filter-actions"><Button variant="secondary" onClick={() => setPreset('gainers')}>閉じる</Button><Button onClick={() => setCustomApplied(custom)}>適用</Button></div>
          </div>
        ) : null}
        {watchError && (tab === 'rank' || trimmedQuery) ? <div style={{ padding: '8px 16px 0' }}><ErrorNote>{watchError}</ErrorNote></div> : null}
        {trimmedQuery ? (
          <>
            {searchError ? <div className="empty"><ErrorNote>検索できません <Button variant="ghost" onClick={() => retrySearch((n) => n + 1)}>再試行</Button></ErrorNote></div> : null}
            {searching && !searchRows ? <Spinner label="検索中" /> : null}
            {searchRows?.length ? <div className="table-wrap"><table className="data-grid">{head}<tbody>
              {searchRows.map((r) => renderRow(r.instrument, r.quote?.price, r.quote?.previousClose, undefined, r.quote?.marketTime))}
            </tbody></table></div> : null}
            {!searching && searchRows?.length === 0 ? <Empty>該当する銘柄がありません</Empty> : null}
          </>
        ) : tab === 'rank' ? (
          <>
            {rankingError ? <div className="empty"><ErrorNote>ランキングを取得できません <Button variant="ghost" onClick={() => retryRanking((n) => n + 1)}>再試行</Button></ErrorNote></div> : null}
            {ranking && !rankingData ? <Spinner /> : null}
            {rankingData?.items.length ? <div className="table-wrap"><table className="data-grid">{head}<tbody>
              {rankingData.items.map((it, index) => renderRow(
                { id: it.instrumentId, localSymbol: it.symbol, name: it.name, currency: it.currency, market, segment: it.segment, sector: it.sector } as Instrument,
                it.price, undefined, it.changePercent, it.marketTime, { volume: it.volume, marketCap: it.marketCap, rank: index + 1 },
              ))}
            </tbody></table></div> : null}
            {!ranking && !rankingData?.items.length && !rankingError ? <Empty>ランキングはありません</Empty> : null}
          </>
        ) : (
          <>
            {watchError ? <div className="empty"><ErrorNote>{watchError} <Button variant="ghost" onClick={() => void loadWatch()}>再試行</Button></ErrorNote></div> : !watchLoaded ? <Spinner /> : null}
            {watch.length ? <div className="table-wrap"><table className="data-grid">{head}<tbody>
              {watch.map((w) => renderRow(w.instrument, w.quote?.price, w.quote?.previousClose, undefined, w.quote?.marketTime))}
            </tbody></table></div> : null}
            {watchLoaded && !watchError && !watch.length ? <Empty>☆を付けた銘柄がここに並びます</Empty> : null}
          </>
        )}
      </section>
    </div>
  )
}
