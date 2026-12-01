import { useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { market as marketApi } from '../api'
import { changeClass, formatMoney, formatNumber, formatPercent, formatTime } from '../format'
import { useApp } from '../state'
import type { Market, RankingResult, SearchRow, WatchRow } from '../types'
import { Button, Card, Chips, Empty, ErrorNote, Field, Input, Select, Segmented, Spinner } from '../components/ui'
import { StarFilled, StarRegular } from '@fluentui/react-icons'
import { Button as FButton } from '@fluentui/react-components'

const presets = [
  { value: 'gainers', label: '値上がり' },
  { value: 'losers', label: '値下がり' },
  { value: 'volume', label: '出来高' },
  { value: 'active', label: '売買代金' },
  { value: 'custom', label: '条件' },
] as const

type Preset = typeof presets[number]['value']

export function MarketPage() {
  const { selectedAccount } = useApp()
  const [market, setMarket] = useState<Market>('JP')
  const [tab, setTab] = useState<'rank' | 'watch'>('rank')
  const [preset, setPreset] = useState<Preset>('gainers')
  const [query, setQuery] = useState('')
  const [searchRows, setSearchRows] = useState<SearchRow[] | null>(null)
  const [searchError, setSearchError] = useState<string | null>(null)
  const [ranking, setRanking] = useState<RankingResult | null>(null)
  const [rankingError, setRankingError] = useState<string | null>(null)
  const [watch, setWatch] = useState<WatchRow[]>([])
  const [loading, setLoading] = useState(false)
  const [custom, setCustom] = useState({ minPrice: '', maxPrice: '', minChange: '', minVolume: '', sector: '', sort: 'dayvolume' })
  const [customOpen, setCustomOpen] = useState(false)

  const watchIds = useMemo(() => new Set(watch.map((w) => w.instrument.id)), [watch])

  const loadWatch = () => marketApi.watchlist().then((r) => setWatch(r.items)).catch(() => undefined)

  useEffect(() => { void loadWatch() }, [])

  useEffect(() => {
    if (!query.trim()) { setSearchRows(null); setSearchError(null); return }
    const controller = new AbortController()
    const timer = window.setTimeout(() => {
      setLoading(true); setSearchError(null)
      marketApi.search(query.trim(), market)
        .then((r) => { if (!controller.signal.aborted) setSearchRows(r.results) })
        .catch((err: unknown) => { if (!controller.signal.aborted) setSearchError(err instanceof Error ? err.message : '検索できません') })
        .finally(() => { if (!controller.signal.aborted) setLoading(false) })
    }, 300)
    return () => { controller.abort(); window.clearTimeout(timer) }
  }, [query, market])

  useEffect(() => {
    if (tab !== 'rank' || query.trim()) return
    let alive = true
    setLoading(true); setRankingError(null)
    marketApi.rankings({
      market, preset, limit: 60,
      minPrice: preset === 'custom' ? custom.minPrice : undefined,
      maxPrice: preset === 'custom' ? custom.maxPrice : undefined,
      minChange: preset === 'custom' ? custom.minChange : undefined,
      minVolume: preset === 'custom' ? custom.minVolume : undefined,
      sector: preset === 'custom' ? custom.sector : undefined,
      sort: preset === 'custom' ? custom.sort : undefined,
    }).then((r) => { if (alive) setRanking(r) })
      .catch((err: unknown) => { if (alive) setRankingError(err instanceof Error ? err.message : 'ランキングを取得できません') })
      .finally(() => { if (alive) setLoading(false) })
    return () => { alive = false }
  }, [market, preset, tab, query, custom])

  const addWatch = async (id: string) => {
    try { await marketApi.addWatch(id); await loadWatch() } catch { /* display stays authoritative */ }
  }
  const removeWatch = async (id: string) => {
    try { await marketApi.removeWatch(id); await loadWatch() } catch { /* ignore */ }
  }

  const renderRow = (instrumentId: string, symbol: string, name: string, price: string, change: string | undefined, currency: 'JPY' | 'USD', marketTime?: string) => (
    <div className="market-row" key={instrumentId}>
      <Link to={`/instruments/${encodeURIComponent(instrumentId)}`} className="market-row-main">
        <div><strong>{symbol}</strong><span className="muted block">{name}</span></div>
        <div className="market-price"><strong>{formatMoney(price, currency)}</strong><span className={changeClass(change)}>{change ? formatPercent(change) : '—'}</span></div>
        <div className="market-time muted">{marketTime ? formatTime(marketTime) : ''}</div>
      </Link>
      <FButton appearance="subtle" size="small" icon={watchIds.has(instrumentId) ? <StarFilled /> : <StarRegular />} aria-label={watchIds.has(instrumentId) ? 'お気に入り解除' : 'お気に入り'} style={{ minWidth: 44, minHeight: 44 }} onClick={() => watchIds.has(instrumentId) ? void removeWatch(instrumentId) : void addWatch(instrumentId)} />
    </div>
  )

  return (
    <div className="page market-page">
      <header className="page-head">
        <div><p className="eyebrow">マーケット</p><h1>銘柄</h1></div>
        <Segmented value={market} onChange={(m) => { setMarket(m); setQuery(''); setSearchRows(null) }} options={[{ value: 'JP', label: '日本' }, { value: 'US', label: '米国' }]} />
      </header>
      {!selectedAccount ? <div className="info-note">口座を作成すると注文できます。</div> : null}

      <div className="market-search">
        <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="コード・企業名" aria-label="検索" />
        {query ? <Button variant="ghost" onClick={() => setQuery('')}>取消</Button> : null}
      </div>

      {query ? (
        <Card>
          <div className="card-head"><h2>検索</h2><span className="muted">{loading ? '取得中' : `${searchRows?.length ?? 0}件`}</span></div>
          {searchError ? <ErrorNote>{searchError}</ErrorNote> : null}
          {searchRows?.length ? searchRows.map((r) => renderRow(r.instrument.id, r.instrument.localSymbol, r.instrument.name,
            r.quote?.price ?? '', r.quote ? String((Number(r.quote.price) / Number(r.quote.previousClose || 1) - 1) * 100) : undefined,
            r.instrument.currency, r.quote?.marketTime))
            : !loading ? <Empty>該当なし</Empty> : <Spinner />}
        </Card>
      ) : (
        <>
          <div className="market-tabs">
            <Chips value={tab} onChange={setTab} options={[{ value: 'rank', label: 'ランキング' }, { value: 'watch', label: `お気に入り ${watch.length || ''}` }]} />
            {tab === 'rank' ? <Chips value={preset} onChange={(p) => { setPreset(p); if (p === 'custom') setCustomOpen(true) }} options={presets.map((p) => ({ value: p.value, label: p.label }))} /> : null}
          </div>
          {tab === 'rank' ? (
            <>
              {ranking?.warning ? <div className="info-note">{ranking.warning}</div> : null}
              <Card>
                <div className="card-head"><h2>{presets.find((p) => p.value === preset)?.label}</h2><span className="muted">{ranking ? `${ranking.market === 'JP' ? '日本' : '米国'} · ${ranking.total}件 · ${formatTime(ranking.asOf)}` : ''}</span></div>
                {rankingError ? <ErrorNote>{rankingError}</ErrorNote> : null}
                {loading && !ranking ? <Spinner /> : null}
                {ranking?.items.length ? ranking.items.map((it) => renderRow(it.instrumentId, it.symbol, it.name, it.price, it.changePercent, it.currency, it.marketTime))
                  : !loading ? <Empty>ランキングなし</Empty> : null}
                {ranking ? <p className="fine-print">{ranking.market === 'JP' ? '日本' : '米国'} · {ranking.total}件</p> : null}
              </Card>
              {preset === 'custom' ? (
                <Card>
                  <div className="card-head"><h2>条件</h2><button className="link-button" onClick={() => setCustomOpen(!customOpen)}>{customOpen ? '閉じる' : '編集'}</button></div>
                  {customOpen ? <div className="form-grid">
                    <Field label="最低価格"><Input inputMode="decimal" value={custom.minPrice} onChange={(e) => setCustom({ ...custom, minPrice: e.target.value })} /></Field>
                    <Field label="最高価格"><Input inputMode="decimal" value={custom.maxPrice} onChange={(e) => setCustom({ ...custom, maxPrice: e.target.value })} /></Field>
                    <Field label="最低変化率"><Input inputMode="decimal" value={custom.minChange} onChange={(e) => setCustom({ ...custom, minChange: e.target.value })} /></Field>
                    <Field label="最低出来高"><Input inputMode="decimal" value={custom.minVolume} onChange={(e) => setCustom({ ...custom, minVolume: e.target.value })} /></Field>
                    <Field label="セクター"><Input value={custom.sector} onChange={(e) => setCustom({ ...custom, sector: e.target.value })} placeholder="Technology" /></Field>
                    <Field label="並び"><Select value={custom.sort} onChange={(e) => setCustom({ ...custom, sort: e.target.value })}><option value="dayvolume">出来高</option><option value="percentchange">変化率</option><option value="intradayprice">価格</option></Select></Field>
                  </div> : null}
                </Card>
              ) : null}
            </>
          ) : (
            <Card>
              <div className="card-head"><h2>お気に入り</h2><span className="muted">{watch.length}件</span></div>
              {watch.length ? watch.map((w) => renderRow(w.instrument.id, w.instrument.localSymbol, w.instrument.name, w.quote?.price ?? '', undefined, w.instrument.currency, w.quote?.marketTime))
                : <Empty>まだありません</Empty>}
            </Card>
          )}
        </>
      )}
      <div className="market-foot">
        <span>{market === 'JP' ? 'JPX' : 'US'} · 価格は提供元</span>
        <span>{formatNumber(ranking?.items.length ?? 0)} 表示</span>
      </div>
    </div>
  )
}
