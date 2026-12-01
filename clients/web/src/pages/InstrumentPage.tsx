import { useEffect, useMemo, useState } from 'react'
import { Link, useParams, useSearchParams } from 'react-router-dom'
import { accounts as accountsApi, alerts as alertsApi, journal as journalApi, market as marketApi } from '../api'
import { changeClass, formatMoney, formatNumber, formatPercent, formatQuantity, formatTime, marketStateLabel, mergeStreamQuote, priceBasisLabel } from '../format'
import { useApp } from '../state'
import type { Alert, BarsResult, ChartPrefs, CompanyResult, EventsResult, Instrument, JournalNote, Quote } from '../types'
import { Button, Card, Empty, ErrorNote, Input, Select, Spinner } from '../components/ui'
import { StarFilled, StarRegular } from '@fluentui/react-icons'
import { Button as FButton } from '@fluentui/react-components'
import { PriceChart } from '../components/PriceChart'
import { OrderTicket } from '../components/OrderTicket'

export function InstrumentPage() {
  const { instrumentId = '' } = useParams()
  return <InstrumentDetails key={instrumentId} instrumentId={instrumentId} />
}

function InstrumentDetails({ instrumentId }: { instrumentId: string }) {
  const [params, setParams] = useSearchParams()
  const { selectedAccount, lastQuotes, refreshAccounts, settings } = useApp()
  const [quote, setQuote] = useState<Quote | null>(null)
  const [instrument, setInstrument] = useState<Instrument | null>(null)
  const [detailError, setDetailError] = useState<string | null>(null)
  const [bars, setBars] = useState<BarsResult | null>(null)
  const [barsError, setBarsError] = useState<string | null>(null)
  const [barsLoading, setBarsLoading] = useState(false)
  const [accountDetail, setAccountDetail] = useState<import('../types').AccountDetail | null>(null)
  const [range, setRange] = useState('3mo')
  const [interval, setInterval] = useState('1d')
  const [prefs, setPrefs] = useState<ChartPrefs>({})
  const [watch, setWatch] = useState(false)
  const [ticket, setTicket] = useState<{ open: boolean; side: 'BUY' | 'SELL'; positionId?: string }>({ open: false, side: 'BUY' })
  const [company, setCompany] = useState<CompanyResult | null>(null)
  const [companyInstrumentId, setCompanyInstrumentId] = useState<string | null>(null)
  const [events, setEvents] = useState<EventsResult | null>(null)
  const [infoLoading, setInfoLoading] = useState(false)
  const [showInfo, setShowInfo] = useState(false)
  const [instrumentAlerts, setInstrumentAlerts] = useState<Alert[]>([])
  const [notes, setNotes] = useState<JournalNote[]>([])
  const [note, setNote] = useState('')
  const [alertPrice, setAlertPrice] = useState('')
  const [alertCondition, setAlertCondition] = useState<'ABOVE' | 'BELOW'>('ABOVE')
  const [actionError, setActionError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [prefsReady, setPrefsReady] = useState(false)

  const isDetail = settings?.density === 'DETAIL'
  const scopedDetail = accountDetail?.id === selectedAccount?.id ? accountDetail : null
  const marginPositions = useMemo(() => (scopedDetail?.marginPositions ?? []).filter((p) => p.instrumentId === instrumentId && p.status === 'OPEN'), [scopedDetail, instrumentId])
  const holding = scopedDetail?.holdings.find((h) => h.instrumentId === instrumentId)
  const streamed = lastQuotes[instrumentId]
  const liveQuote = useMemo(() => {
    if (!streamed?.price) return quote
    return mergeStreamQuote(quote, streamed)
  }, [quote, streamed])

  useEffect(() => {
    // Route reuse must not show the previous company/events/bars/prefs.
    setInstrument(null); setQuote(null); setBars(null); setBarsError(null)
    setCompany(null); setCompanyInstrumentId(null); setEvents(null); setInfoLoading(false)
    setInstrumentAlerts([]); setNotes([]); setPrefs({}); setPrefsReady(false)
    setNote(''); setAlertPrice(''); setActionError(null)
  }, [instrumentId])

  useEffect(() => {
    let alive = true
    setDetailError(null)
    marketApi.instrument(instrumentId)
      .then((r) => { if (!alive) return; setInstrument(r.instrument); setQuote(r.quote); setAlertPrice(r.quote?.price ?? '') })
      .catch((err: unknown) => { if (alive) setDetailError(err instanceof Error ? err.message : '銘柄を取得できません') })
    return () => { alive = false }
  }, [instrumentId])

  useEffect(() => {
    setAccountDetail(null)
    if (!selectedAccount) return
    let alive = true
    accountsApi.get(selectedAccount.id).then((d) => { if (alive) setAccountDetail(d) }).catch(() => undefined)
    return () => { alive = false }
  }, [selectedAccount?.id, selectedAccount?.version])

  useEffect(() => {
    let alive = true
    setNotes([])
    marketApi.watchlist().then((r) => { if (alive) setWatch(r.items.some((w) => w.instrument.id === instrumentId)) }).catch(() => undefined)
    alertsApi.list().then((r) => { if (alive) setInstrumentAlerts(r.alerts.filter((a) => a.instrumentId === instrumentId)) }).catch(() => undefined)
    if (selectedAccount) journalApi.list(selectedAccount.id).then((r) => { if (alive) setNotes(r.notes.filter((n) => n.instrumentId === instrumentId)) }).catch(() => undefined)
    return () => { alive = false }
  }, [instrumentId, selectedAccount?.id])

  useEffect(() => {
    if (!selectedAccount || prefsReady) return
    let alive = true
    accountsApi.chartPrefs(selectedAccount.id, instrumentId).then((p) => {
      if (!alive) return
      setPrefs(p ?? {})
      if (p?.range) setRange(p.range)
      if (p?.interval) setInterval(p.interval)
      setPrefsReady(true)
    }).catch(() => setPrefsReady(true))
    return () => { alive = false }
  }, [selectedAccount?.id, instrumentId, prefsReady])

  useEffect(() => { setPrefsReady(false) }, [instrumentId, selectedAccount?.id])

  useEffect(() => {
    let alive = true
    setBarsLoading(true); setBarsError(null)
    marketApi.bars(instrumentId, range, interval)
      .then((r) => { if (alive) setBars(r) })
      .catch((err: unknown) => { if (alive) setBarsError(err instanceof Error ? err.message : 'チャートを取得できません') })
      .finally(() => { if (alive) setBarsLoading(false) })
    return () => { alive = false }
  }, [instrumentId, range, interval])

  useEffect(() => {
    if (!showInfo || (company && companyInstrumentId === instrumentId)) return
    let alive = true
    setInfoLoading(true)
    Promise.all([
      marketApi.company(instrumentId),
      marketApi.events(instrumentId),
    ]).then(([c, e]) => { if (alive) { setCompany(c); setCompanyInstrumentId(instrumentId); setEvents(e) } }).catch((err: unknown) => { if (alive) setActionError(err instanceof Error ? err.message : '企業情報を取得できません') })
      .finally(() => { if (alive) setInfoLoading(false) })
    return () => { alive = false }
  }, [showInfo, company, companyInstrumentId, instrumentId])

  useEffect(() => {
    const repay = params.get('repay')
    if (repay && marginPositions.some((p) => p.id === repay) && !ticket.open) {
      setTicket({ open: true, side: 'BUY', positionId: repay })
      setParams({}, { replace: true })
    }
  }, [params, marginPositions, ticket.open, setParams])

  const reloadAll = async () => {
    const [d, a] = await Promise.all([marketApi.instrument(instrumentId), accountsApi.get(accountDetail?.id ?? '')].map((p) => p.catch(() => null)) as [Promise<{ instrument: Instrument; quote: Quote | null } | null>, Promise<import('../types').AccountDetail | null>])
    if (d) { setInstrument(d.instrument); setQuote(d.quote) }
    if (a) setAccountDetail(a)
    void refreshAccounts()
  }

  const savePrefs = (next: ChartPrefs) => {
    setPrefs(next)
    if (selectedAccount) void accountsApi.saveChartPrefs(selectedAccount.id, instrumentId, next).catch(() => undefined)
  }

  const changeQuery = (r: string, i: string) => {
    setRange(r); setInterval(i)
    savePrefs({ ...prefs, range: r, interval: i })
  }

  const refreshQuote = async () => {
    setBusy(true); setActionError(null)
    try { const r = await marketApi.refreshQuote(instrumentId); setQuote(r.quote) } catch (err) { setActionError(err instanceof Error ? err.message : '価格を更新できません') }
    finally { setBusy(false) }
  }

  const toggleWatch = async () => {
    try {
      if (watch) await marketApi.removeWatch(instrumentId); else await marketApi.addWatch(instrumentId)
      setWatch(!watch)
    } catch (err) { setActionError(err instanceof Error ? err.message : 'お気に入りを変更できません') }
  }

  const createAlert = async () => {
    if (!alertPrice) return
    try {
      const a = await alertsApi.create({ instrumentId, condition: alertCondition, price: alertPrice })
      setInstrumentAlerts((prev) => [a, ...prev])
    } catch (err) { setActionError(err instanceof Error ? err.message : 'アラートを作成できません') }
  }

  const addNote = async () => {
    if (!selectedAccount || !note.trim()) return
    setBusy(true); setActionError(null)
    try {
      const n = await journalApi.add({ accountId: selectedAccount.id, instrumentId, body: note.trim() })
      setNotes((prev) => [n, ...prev]); setNote('')
    } catch (err) { setActionError(err instanceof Error ? err.message : 'メモを保存できません') }
    finally { setBusy(false) }
  }

  const change = useMemo(() => {
    if (!liveQuote) return null
    const p = Number(liveQuote.price), prev = Number(liveQuote.previousClose)
    if (!Number.isFinite(p) || !Number.isFinite(prev) || prev <= 0) return null
    return (p / prev - 1) * 100
  }, [liveQuote])

  if (detailError) return <div className="page"><ErrorNote>{detailError}</ErrorNote><Link to="/market">マーケット</Link></div>
  if (!instrument) return <Spinner />
  if (!selectedAccount) return <div className="page"><ErrorNote>口座を作成してください。</ErrorNote></div>

  return (
    <div className="page instrument-page">
      <header className="page-head instrument-head">
        <div>
          <Link to="/market" className="back-link">マーケット</Link>
          <h1>{instrument.localSymbol} <span className="muted name">{instrument.name}</span></h1>
          <div className="badges"><span className="badge">{instrument.market === 'JP' ? '日本' : '米国'}</span><span className="badge">{instrument.exchange}</span><span className="badge">{instrument.quoteType}</span></div>
        </div>
        <div className="head-actions">
          <FButton appearance="subtle" icon={watch ? <StarFilled /> : <StarRegular />} aria-label={watch ? 'お気に入り解除' : 'お気に入り'} style={{ minWidth: 44, minHeight: 44 }} onClick={() => void toggleWatch()} />
          <Button variant="ghost" onClick={() => void refreshQuote()} disabled={busy}>更新</Button>
        </div>
      </header>

      <Card className="quote-card">
        {liveQuote ? (
          <>
            <div className="quote-main">
              <strong className="quote-price">{formatMoney(liveQuote.price, liveQuote.currency)}</strong>
              <span className={`pill ${changeClass(change)}`}>{change === null ? '—' : formatPercent(change)}</span>
            </div>
            <div className="quote-meta">
              <span>前日 {formatMoney(liveQuote.previousClose, liveQuote.currency)}</span>
              <span>高 {formatMoney(liveQuote.dayHigh, liveQuote.currency)}</span>
              <span>安 {formatMoney(liveQuote.dayLow, liveQuote.currency)}</span>
              <span>{formatTime(liveQuote.marketTime)}</span>
              <span>{marketStateLabel(liveQuote.marketState)}</span>
              {liveQuote.stale ? <span className="warn">古い</span> : null}
            </div>
            {isDetail ? <div className="fine-print">{liveQuote.source} · {priceBasisLabel(liveQuote.priceBasis)} · {formatTime(liveQuote.receivedAt)}</div> : null}
          </>
        ) : <div className="empty">価格を取得できません。<button className="link-button" onClick={() => void refreshQuote()}>再取得</button></div>}
      </Card>

      <div className="trade-actions">
        <Button className="buy" onClick={() => setTicket({ open: true, side: 'BUY' })}>買う</Button>
        <Button className="sell" variant="sell" onClick={() => setTicket({ open: true, side: 'SELL' })}>売る</Button>
      </div>
      <Card className="chart-card">
        <PriceChart data={bars} prefs={{ ...prefs, range, interval }} mode={selectedAccount.mode} loading={barsLoading} error={barsError}
          range={range} interval={interval} onQuery={changeQuery} onPrefs={savePrefs} />
      </Card>


      {holding || marginPositions.length ? (
        <Card>
          <div className="card-head"><h2>保有</h2><span className="muted">{selectedAccount.name}</span></div>
          {holding ? (
            <div className="position-row">
              <div><strong>現物 {formatQuantity(holding.quantity)}</strong><span className="muted"> 平均 {formatNumber(holding.avgCost)}</span></div>
              <div className={changeClass(holding.unrealizedJpy)}>{formatMoney(holding.unrealizedJpy, 'JPY')}</div>
              <div className="muted">{formatMoney(holding.marketValueJpy, 'JPY')}</div>
              {holding.fractionalRemainder !== '0' ? <span className="badge">端株 {holding.fractionalRemainder}</span> : null}
            </div>
          ) : null}
          {marginPositions.map((p) => (
            <div className="position-row" key={p.id}>
              <div><strong>{p.side === 'SHORT' ? '売建' : '買建'} {formatQuantity(p.quantity)}</strong><span className="muted"> @ {formatNumber(p.entryPrice)}</span></div>
              <div className={changeClass(p.unrealizedJpy)}>{formatMoney(p.unrealizedJpy, 'JPY')}</div>
              <div className="muted">維持 {p.maintenanceRatio ?? '—'}%</div>
              <Button variant="secondary" className="small" onClick={() => setTicket({ open: true, side: p.side === 'SHORT' ? 'BUY' : 'SELL', positionId: p.id })}>返済</Button>
            </div>
          ))}
        </Card>
      ) : null}

      <div className="two-col">
        <Card>
          <div className="card-head"><h2>アラート</h2><span className="muted">{instrumentAlerts.length}</span></div>
          <div className="inline-form">
            <Select value={alertCondition} onChange={(e) => setAlertCondition(e.target.value as 'ABOVE' | 'BELOW')} aria-label="条件"><option value="ABOVE">以上</option><option value="BELOW">以下</option></Select>
            <Input inputMode="decimal" value={alertPrice} onChange={(e) => setAlertPrice(e.target.value)} placeholder="価格" aria-label="アラート価格" />
            <Button variant="secondary" onClick={() => void createAlert()}>追加</Button>
          </div>
          {instrumentAlerts.map((a) => <div className="row-line" key={a.id}><span>{a.condition === 'ABOVE' ? '≥' : '≤'} {formatNumber(a.price)}</span><span className="muted">{a.triggeredAt ? '到達' : '待機'}</span><button className="link-button" onClick={() => void alertsApi.remove(a.id).then(() => setInstrumentAlerts((prev) => prev.filter((x) => x.id !== a.id)))}>削除</button></div>)}
        </Card>
        <Card>
          <div className="card-head"><h2>メモ</h2><Link to="/journal" className="link-button">すべて</Link></div>
          <div className="inline-form"><Input value={note} onChange={(e) => setNote(e.target.value)} placeholder="短いメモ" maxLength={140} /><Button variant="secondary" onClick={() => void addNote()} disabled={busy || !note.trim()}>保存</Button></div>
          {notes.slice(0, 3).map((n) => <div className="note-row" key={n.id}><span>{n.body}</span><span className="muted">{formatTime(n.createdAt)}</span></div>)}
          {!notes.length ? <Empty>メモなし</Empty> : null}
        </Card>
      </div>

      <Card>
        <div className="card-head"><h2>企業・予定</h2><button className="link-button" onClick={() => setShowInfo(!showInfo)}>{showInfo ? '閉じる' : '表示'}</button></div>
        {showInfo ? infoLoading ? <Spinner /> : (
          <div className="two-col">
            <div>
              {company?.available ? (
                <dl className="summary-list">
                  {Object.entries(company.data ?? {}).filter(([, v]) => v !== null && v !== undefined && v !== '').slice(0, isDetail ? 14 : 7).map(([k, v]) => <div key={k}><dt>{k}</dt><dd>{String(v)}</dd></div>)}
                </dl>
              ) : <Empty>{company?.warning ?? '企業情報なし'}</Empty>}
            </div>
            <div>
              <h3 className="subhead">決算</h3>
              {events?.earnings?.length ? events.earnings.slice(0, 4).map((e, i) => <div className="row-line" key={`e-${i}`}><span>{e.date ?? '—'}</span><span className="muted">{e.type}</span></div>) : <Empty>予定なし</Empty>}
              <h3 className="subhead">配当</h3>
              {events?.dividends?.length ? events.dividends.slice(0, 4).map((d, i) => <div className="row-line" key={`d-${i}`}><span>{d.exDate ?? d.date ?? '—'}</span><span className="muted">{d.amount ? formatNumber(d.amount) : '予定'}</span></div>) : <Empty>予定なし</Empty>}
              <p className="fine-print">{events?.note ?? ''}</p>
            </div>
          </div>
        ) : null}
      </Card>

      {actionError ? <ErrorNote>{actionError}</ErrorNote> : null}

      <OrderTicket open={ticket.open} onClose={() => setTicket({ ...ticket, open: false })} account={selectedAccount} detail={scopedDetail}
        instrument={instrument} quote={liveQuote} initialSide={ticket.side} initialPositionId={ticket.positionId} onDone={() => void reloadAll()} />
    </div>
  )
}
