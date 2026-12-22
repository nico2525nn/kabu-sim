import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useLocation, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { accounts as accountsApi, alerts as alertsApi, journal as journalApi, market as marketApi, newIdempotencyKey } from '../api'
import { changeClass, exchangeLabel, formatMoney, formatNumber, formatPercent, formatPrice, formatQuantity, formatTime, marketStateLabel, mergeStreamQuote, priceBasisLabel } from '../format'
import { useApp } from '../state'
import type { Alert, CompanyResult, EventsResult, Instrument, JournalNote, Quote } from '../types'
import { Button, Empty, ErrorNote, Input, PageHeader, Section, Select, Spinner, useResource } from '../components/ui'
import { AddRegular, ArrowClockwiseRegular, DeleteRegular, DismissRegular, StarFilled, StarRegular } from '@fluentui/react-icons'
import { Button as FButton } from '@fluentui/react-components'
import { PriceChart } from '../components/PriceChart'
import { OrderTicket } from '../components/OrderTicket'
import { readView, viewKey, writeView } from '../viewStorage'

import { useInstrumentChart } from './useInstrumentChart'

function signedJpy(value: string | number): string {
  const n = Number(value)
  if (!Number.isFinite(n)) return '—'
  return `${n > 0 ? '+' : n < 0 ? '-' : ''}${formatMoney(Math.abs(n), 'JPY')}`
}

export function InstrumentPage() {
  const { instrumentId = '' } = useParams()
  const { user } = useApp()
  return <InstrumentDetails key={JSON.stringify([user?.id, instrumentId])} instrumentId={instrumentId} />
}

function InstrumentDetails({ instrumentId }: { instrumentId: string }) {
  const [params, setParams] = useSearchParams()
  const navigate = useNavigate()
  const { state } = useLocation()
  const fromAccount = typeof state?.fromAccountId === 'string' && state.fromAccountId
  const { accounts, selectAccount, selectedAccount, lastQuotes, observeInstrument, refreshAccounts, settings, user } = useApp()
  const accountId = selectedAccount?.id
  const [quote, setQuote] = useState<Quote | null>(null)
  const publicDetail = useResource(() => marketApi.instrument(instrumentId), [instrumentId])
  const instrument: Instrument | undefined = publicDetail.data?.instrument
  const chart = useInstrumentChart(instrumentId, accountId, user?.id)
  const accountDetail = useResource(() => accountId ? accountsApi.get(accountId) : Promise.resolve(null), [accountId], selectedAccount?.version)
  const [watch, setWatch] = useState<boolean | null>(null)
  const [watchBusy, setWatchBusy] = useState(false)
  const [ticket, setTicket] = useState<{ accountId?: string; side: 'BUY' | 'SELL'; positionId?: string } | null>(null)
  const activeTicket = accountId && ticket?.accountId === accountId ? ticket : null
  const [company, setCompany] = useState<CompanyResult | null>(null)
  const [companyInstrumentId, setCompanyInstrumentId] = useState<string | null>(null)
  const [events, setEvents] = useState<EventsResult | null>(null)
  const [infoLoading, setInfoLoading] = useState(false)
  const [showInfo, setShowInfo] = useState(false)
  const [instrumentAlerts, setInstrumentAlerts] = useState<Alert[]>([])
  const [alertPrice, setAlertPrice] = useState('')
  const [alertCondition, setAlertCondition] = useState<'ABOVE' | 'BELOW'>('ABOVE')
  const [alertOpen, setAlertOpen] = useState(false)
  const [alertError, setAlertError] = useState<string | null>(null)
  const [alertBusy, setAlertBusy] = useState(false)
  const [actionError, setActionError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  const isDetail = settings?.density === 'DETAIL'
  const scopedDetail = accountDetail.data?.id === accountId ? accountDetail.data : null
  const marginPositions = useMemo(() => (scopedDetail?.marginPositions ?? []).filter((p) => p.instrumentId === instrumentId && p.status === 'OPEN'), [scopedDetail, instrumentId])
  const holding = scopedDetail?.holdings.find((h) => h.instrumentId === instrumentId)
  const streamed = lastQuotes[instrumentId]
  const liveQuote = useMemo(() => {
    const latest = quote ?? publicDetail.data?.quote ?? null
    return streamed?.price ? mergeStreamQuote(latest, streamed) : latest
  }, [quote, streamed, publicDetail.data])

  useEffect(() => observeInstrument?.(instrumentId), [observeInstrument, instrumentId])

  useEffect(() => {
    let alive = true
    marketApi.watchlist().then((r) => { if (alive) setWatch(r.items.some((w) => w.instrument.id === instrumentId)) })
      .catch(() => { if (alive) setActionError('お気に入りを取得できません') })
    alertsApi.list().then((r) => { if (alive) setInstrumentAlerts(r.alerts.filter((a) => a.instrumentId === instrumentId)) })
      .catch(() => { if (alive) setAlertError('アラートを取得できません') })
    return () => { alive = false }
  }, [instrumentId])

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

  useEffect(() => { setTicket(null) }, [accountId])

  useEffect(() => {
    const repay = params.get('repay')
    const position = marginPositions.find((p) => p.id === repay)
    if (position && !activeTicket) {
      setTicket({ accountId, side: position.side === 'SHORT' ? 'BUY' : 'SELL', positionId: position.id })
      setParams((current) => {
        const next = new URLSearchParams(current)
        next.delete('repay')
        return next
      }, { replace: true, state })
    }
  }, [params, marginPositions, activeTicket, accountId, setParams, state])

  const refreshQuote = async () => {
    setBusy(true); setActionError(null)
    try { const r = await marketApi.refreshQuote(instrumentId); setQuote(r.quote) } catch (err) { setActionError(err instanceof Error ? err.message : '価格を更新できません') }
    finally { setBusy(false) }
  }

  const toggleWatch = async () => {
    if (watchBusy) return
    setWatchBusy(true); setActionError(null)
    try {
      if (watch === null) {
        const list = await marketApi.watchlist()
        setWatch(list.items.some((row) => row.instrument.id === instrumentId))
        return
      }
      if (watch) await marketApi.removeWatch(instrumentId); else await marketApi.addWatch(instrumentId)
      setWatch(!watch)
    } catch { setActionError('お気に入りを変更できません') }
    finally { setWatchBusy(false) }
  }

  const alertAttempt = useRef<{ content: string; key: string } | null>(null)
  const createAlert = async () => {
    if (!(Number(alertPrice) > 0) || alertBusy) return
    setAlertBusy(true); setAlertError(null)
    const body = { instrumentId, condition: alertCondition, price: alertPrice }
    const content = JSON.stringify(body)
    // The same input after a lost response is the same request, not a second alert.
    if (alertAttempt.current?.content !== content) alertAttempt.current = { content, key: newIdempotencyKey() }
    const reload = async () => {
      const rows = (await alertsApi.list()).alerts.filter((a) => a.instrumentId === instrumentId)
      setInstrumentAlerts(rows)
      return rows
    }
    try {
      const saved = await alertsApi.create(body, alertAttempt.current.key).catch(async (error: unknown) => {
        // The alert may have been saved although the response was lost.
        const arrived = (await reload()).find((a) => !a.triggeredAt && a.condition === alertCondition && Number(a.price) === Number(alertPrice))
        if (!arrived) throw error
        return arrived
      })
      alertAttempt.current = null
      // The server checks a new alert against the current price at once, and a retry returns
      // the first alert even if it is gone by now. Show what exists, not what was answered.
      const rows = await reload().catch(() => null)
      if (rows && !rows.some((a) => a.id === saved.id)) {
        setAlertError('このアラートは削除されています。もう一度保存してください')
        return
      }
      if (!rows) setInstrumentAlerts((prev) => [saved, ...prev.filter((a) => a.id !== saved.id)])
      setAlertOpen(false)
    } catch { setAlertError('アラートを作成できません') }
    finally { setAlertBusy(false) }
  }

  const removeAlert = async (id: string) => {
    if (alertBusy) return
    setAlertBusy(true); setAlertError(null)
    try {
      await alertsApi.remove(id)
      alertAttempt.current = null
      setInstrumentAlerts((prev) => prev.filter((alert) => alert.id !== id))
    } catch { setAlertError('アラートを削除できません') }
    finally { setAlertBusy(false) }
  }

  const openTrade = (side: 'BUY' | 'SELL', positionId?: string) => setTicket({ accountId, side, positionId })
  const canTrade = Boolean(accountId && Number(liveQuote?.price) > 0)

  const change = useMemo(() => {
    if (!liveQuote) return null
    const p = Number(liveQuote.price), prev = Number(liveQuote.previousClose)
    if (!Number.isFinite(p) || !Number.isFinite(prev) || prev <= 0) return null
    return (p / prev - 1) * 100
  }, [liveQuote])

  if (publicDetail.error && !instrument) return <div className="page"><ErrorNote>銘柄を取得できません <Button variant="ghost" onClick={publicDetail.reload}>再試行</Button></ErrorNote></div>
  if (!instrument) return <Spinner />
  const ccy = instrument.currency
  // Cash that new orders can actually use: balance minus what open orders already reserve.
  const spendable = (currency: 'JPY' | 'USD') => {
    // Read balance and reservations from the same snapshot when the detail is loaded.
    const balance = (scopedDetail ?? selectedAccount)?.cash.find((c) => c.currency === currency)
    if (!balance) return null
    const reserved = scopedDetail ? Number(currency === 'JPY' ? scopedDetail.reservedCashJpy : scopedDetail.reservedCashUsd ?? 0) || 0 : 0
    return Math.max(0, Number(balance.amount) - reserved)
  }
  const spendableJpy = spendable('JPY')
  const spendableUsd = ccy === 'USD' ? spendable('USD') : null
  const tradePanel = (
    <section className="card trade-panel" aria-label="売買">
      <div className="section-head"><h2>注文</h2>{spendableJpy !== null ? <span className="section-meta" style={{ marginLeft: 'auto' }} title="注文で拘束中の金額を除いた現金">
        使える現金 {formatMoney(spendableJpy, 'JPY')}{spendableUsd ? ` · ${formatMoney(spendableUsd, 'USD')}` : ''}</span> : null}</div>
      {accountId ? <>
        {accounts?.length > 1 ? <Select className="trade-account" aria-label="注文口座" value={accountId} onChange={(event) => selectAccount(event.target.value)}>
          {accounts.map((account) => <option key={account.id} value={account.id}>{account.name}（{account.mode === 'EASY' ? 'かんたん' : '本格'}）</option>)}
        </Select> : <span className="trade-account-name" title={selectedAccount?.name}>{selectedAccount?.name}</span>}
        <div className="trade-buttons">
          <Button className="buy" disabled={!canTrade} onClick={() => openTrade('BUY')}>買う</Button>
          <Button className="sell" variant="sell" disabled={!canTrade} onClick={() => openTrade('SELL')}>売る</Button>
        </div>
        <span className="fine-print">{selectedAccount?.mode === 'EASY' ? 'かんたん：金額を指定して表示価格で即時に約定' : '本格：成行・指値・逆指値・信用・OCO'}</span>
      </> : <Link className="text-link" to="/">口座を選ぶ</Link>}
    </section>
  )

  return (
    <div className="page instrument-page">
      <PageHeader
        back={{ to: fromAccount ? `/accounts/${encodeURIComponent(fromAccount)}` : '/market', label: fromAccount ? '口座に戻る' : 'マーケット' }}
        title={instrument.name || instrument.localSymbol}
        badges={<span className="badge">{instrument.localSymbol}</span>}
        meta={<>
          <span>{instrument.market === 'JP' ? '東証' : '米国'}{instrument.segment ? ` ${instrument.segment}` : instrument.exchange ? ` ${exchangeLabel(instrument.exchange)}` : ''}</span>
          {instrument.sector ? <span>{instrument.sector}</span> : null}
          {instrument.nameEn && instrument.nameEn !== instrument.name ? <span>{instrument.nameEn}</span> : null}
          <span>{instrument.market === 'JP' ? `単元 ${formatQuantity(instrument.lotSize)}株` : 'USD建て'}</span>
        </>}
        actions={<div className="toolbar">
          <FButton appearance="subtle" icon={watch ? <StarFilled className="star-on" /> : <StarRegular />} aria-label={watch ? 'お気に入り解除' : 'お気に入り'}
            onClick={() => void toggleWatch()} disabled={watchBusy} aria-pressed={watch ?? undefined}>{watch ? 'お気に入り済み' : 'お気に入り'}</FButton>
          <FButton appearance="subtle" icon={<ArrowClockwiseRegular />} aria-label="価格を更新" title="価格を更新" onClick={() => void refreshQuote()} disabled={busy}>更新</FButton>
        </div>}
      />
      {actionError ? <ErrorNote>{actionError}</ErrorNote> : null}
      <div className="grid grid-main-side">
        <div className="stack">
          <section className="card chart-card" aria-label="チャート">
            <PriceChart data={chart.bars} prefs={chart.prefs} mode={selectedAccount?.mode ?? 'EASY'} loading={chart.loading} error={chart.error}
              range={chart.range} interval={chart.interval} onQuery={(range, interval) => chart.save({ range, interval })}
              onPrefs={chart.save} onRetry={chart.retryBars} settingsBusy={chart.prefsPending} scope={accountId} />
            {chart.status ? <div className="chart-status" role="status">
              <span>{chart.status}</span><Button variant="ghost" onClick={chart.retryPrefs}>{chart.retryLabel}</Button>
            </div> : null}
          </section>
          <div className="grid grid-halves">
            <Section title="価格アラート" meta={instrumentAlerts.length ? `${instrumentAlerts.length}` : undefined} label="アラート"
              actions={<FButton appearance="subtle" size="small" icon={alertOpen ? <DismissRegular /> : <AddRegular />} aria-expanded={alertOpen} onClick={() => {
                setAlertOpen(!alertOpen)
                if (!alertPrice) setAlertPrice(liveQuote?.price ?? '')
              }}>{alertOpen ? '閉じる' : '追加'}</FButton>}>
              {alertOpen ? <div className="inline-form alert-form">
                <Select value={alertCondition} onChange={(e) => setAlertCondition(e.target.value as 'ABOVE' | 'BELOW')} aria-label="条件"><option value="ABOVE">以上</option><option value="BELOW">以下</option></Select>
                <Input inputMode="decimal" value={alertPrice} onChange={(e) => setAlertPrice(e.target.value)} placeholder="価格" aria-label="アラート価格" />
                <Button disabled={alertBusy || !(Number(alertPrice) > 0)} onClick={() => void createAlert()}>保存</Button>
              </div> : null}
              {instrumentAlerts.length ? instrumentAlerts.map((a) => <div className="note-row" key={a.id}>
                <span>{formatPrice(a.price, ccy)} {a.condition === 'ABOVE' ? '以上' : '以下'}</span>
                <span className="inline-actions"><span className={`badge ${a.triggeredAt ? 'success' : ''}`}>{a.triggeredAt ? '到達' : '待機中'}</span>
                  <FButton appearance="subtle" size="small" icon={<DeleteRegular />} aria-label="削除" disabled={alertBusy} onClick={() => void removeAlert(a.id)} /></span>
              </div>) : !alertOpen ? <span className="muted">指定した価格に達すると通知します</span> : null}
              {alertError ? <ErrorNote>{alertError}</ErrorNote> : null}
            </Section>
            {accountId ? <InstrumentNotes key={accountId} accountId={accountId} instrumentId={instrumentId} viewerId={user?.id} /> : null}
          </div>
          <Section title="企業情報・予定" label="企業・予定"
            actions={<FButton appearance="subtle" size="small" onClick={() => setShowInfo(!showInfo)}>{showInfo ? '閉じる' : '表示'}</FButton>}>
            {showInfo ? infoLoading ? <Spinner /> : (
              <div className="grid grid-halves">
                <div>
                  {company?.available ? <CompanyFacts data={company.data ?? {}} currency={ccy} detail={isDetail} />
                    : <Empty>{company?.warning ?? '企業情報なし'}</Empty>}
                </div>
                <div className="stack" style={{ gap: 8 }}>
                  <h3>決算</h3>
                  {events?.earnings?.length ? events.earnings.slice(0, 4).map((e, i) => <div className="note-row" key={`e-${i}`}><span>{e.date ?? '—'}</span><span>{e.type}</span></div>) : <span className="muted">予定なし</span>}
                  <h3>配当</h3>
                  {events?.dividends?.length ? events.dividends.slice(0, 4).map((d, i) => <div className="note-row" key={`d-${i}`}><span>{d.exDate ?? d.date ?? '—'}</span><span>{d.amount ? formatNumber(d.amount) : '予定'}</span></div>) : <span className="muted">予定なし</span>}
                  {events?.note ? <p className="fine-print">{events.note}</p> : null}
                </div>
              </div>
            ) : <span className="muted">指標（時価総額・PER・PBRなど）と決算・配当予定</span>}
          </Section>
        </div>
        <div className="stack">
          <section className="card section" aria-label="表示価格">
            {liveQuote ? <>
              <div className="quote-head">
                <strong className="quote-price">{formatPrice(liveQuote.price, liveQuote.currency)}</strong>
                {change !== null ? <span className={`quote-change ${changeClass(change)}`}>
                  {Number(liveQuote.price) - Number(liveQuote.previousClose) > 0 ? '+' : ''}{formatNumber(Number(liveQuote.price) - Number(liveQuote.previousClose))} ({formatPercent(change)})
                </span> : null}
              </div>
              <div className="quote-meta">
                <span>{formatTime(liveQuote.marketTime)}</span>
                <span>{marketStateLabel(liveQuote.marketState)}</span>
                {liveQuote.stale ? <span className="warn">更新遅れ</span> : null}
              </div>
              <dl className="ohlc">
                <div><dt>前日終値</dt><dd>{formatPrice(liveQuote.previousClose, liveQuote.currency)}</dd></div>
                <div><dt>出来高</dt><dd>{Number(liveQuote.volume) > 0 ? Number(liveQuote.volume).toLocaleString('ja-JP') : '—'}</dd></div>
                <div><dt>高値</dt><dd>{formatPrice(liveQuote.dayHigh, liveQuote.currency)}</dd></div>
                <div><dt>安値</dt><dd>{formatPrice(liveQuote.dayLow, liveQuote.currency)}</dd></div>
              </dl>
              {isDetail ? <div className="fine-print">{liveQuote.source} · {priceBasisLabel(liveQuote.priceBasis)} · 受信 {formatTime(liveQuote.receivedAt)}</div> : null}
            </> : <div className="empty">価格を取得できません <button className="link-button" onClick={() => void refreshQuote()}>再取得</button></div>}
          </section>
          <div className="trade-desktop">{tradePanel}</div>
          {accountId && accountDetail.error ? <div className="error-note">保有を取得できません <Button variant="ghost" onClick={accountDetail.reload}>再試行</Button></div> : null}
          {holding || marginPositions.length ? (
            <Section title="保有" meta={selectedAccount?.name} label="保有">
              <div>
              {holding ? (
                <div className="position-line">
                  <div className="position-main">
                    <strong>現物 {formatQuantity(holding.quantity)}株</strong>
                    <span className="muted">平均 {formatPrice(holding.avgCost, holding.currency, 4)}{holding.fractionalRemainder !== '0' ? ` · 端株 ${formatQuantity(holding.fractionalRemainder)}` : ''}</span>
                  </div>
                  <div className="position-value">
                    <strong>{formatMoney(holding.marketValueJpy, 'JPY')}</strong>
                    <span className={changeClass(holding.unrealizedJpy)}>{signedJpy(holding.unrealizedJpy)}</span>
                  </div>
                </div>
              ) : null}
              {marginPositions.map((p) => (
                <div className="position-line has-action" key={p.id}>
                  <div className="position-main">
                    <strong>{p.side === 'SHORT' ? '売建' : '買建'} {formatQuantity(p.quantity)}株</strong>
                    <span className="muted">建値 {formatPrice(p.entryPrice, p.currency, 4)} · 維持 {p.maintenanceRatio ?? '—'}%</span>
                  </div>
                  <div className="position-value"><strong className={changeClass(p.unrealizedJpy)}>{signedJpy(p.unrealizedJpy)}</strong></div>
                  <Button variant="secondary" onClick={() => openTrade(p.side === 'SHORT' ? 'BUY' : 'SELL', p.id)}>返済</Button>
                </div>
              ))}
              </div>
            </Section>
          ) : null}
        </div>
      </div>
      <div className="trade-dock-host">{accountId ? <div className="trade-dock">
        {accounts?.length > 1 ? <Select className="trade-account" aria-label="注文口座（下部）" value={accountId} onChange={(event) => selectAccount(event.target.value)}>
          {accounts.map((account) => <option key={account.id} value={account.id}>{account.name}</option>)}
        </Select> : <span className="trade-account-name">{selectedAccount?.name}</span>}
        <div className="trade-buttons">
          <Button className="buy" disabled={!canTrade} onClick={() => openTrade('BUY')}>買う</Button>
          <Button className="sell" variant="sell" disabled={!canTrade} onClick={() => openTrade('SELL')}>売る</Button>
        </div>
      </div> : null}</div>
      {activeTicket && selectedAccount ? <OrderTicket key={accountId} open onClose={() => setTicket(null)}
        account={selectedAccount} detail={scopedDetail} instrument={instrument} quote={liveQuote}
        initialSide={activeTicket.side} initialPositionId={activeTicket.positionId} viewerId={user?.id}
        onDone={() => { publicDetail.reload(); accountDetail.reload(); void refreshAccounts().catch(() => undefined) }}
        onViewOrder={(orderId) => { setTicket(null); navigate(`/orders/${encodeURIComponent(orderId)}`) }} /> : null}
    </div>
  )
}

const companyLabels: Array<[string, string, 'money' | 'ratio' | 'count' | 'price' | 'text' | 'link']> = [
  ['marketCap', '時価総額', 'money'], ['trailingPE', 'PER（実績）', 'ratio'], ['forwardPE', 'PER（予想）', 'ratio'],
  ['priceToBook', 'PBR', 'ratio'], ['trailingAnnualDividendRate', '年間配当', 'price'], ['beta', 'ベータ', 'ratio'],
  ['fiftyTwoWeekHigh', '52週高値', 'price'], ['fiftyTwoWeekLow', '52週安値', 'price'],
  ['fiftyDayAverage', '50日平均', 'price'], ['twoHundredDayAverage', '200日平均', 'price'],
  ['fullTimeEmployees', '従業員数', 'count'], ['website', 'Webサイト', 'link'],
]

function CompanyFacts({ data, currency, detail }: { data: Record<string, unknown>; currency: 'JPY' | 'USD'; detail: boolean }) {
  const value = (raw: unknown, kind: string) => {
    const n = Number(raw)
    if (kind === 'text') return String(raw)
    if (kind === 'link') return <a className="text-link" href={String(raw)} target="_blank" rel="noreferrer">{String(raw).replace(/^https?:\/\//, '')}</a>
    if (!Number.isFinite(n)) return String(raw)
    if (kind === 'money') return n >= 1e12 ? `${(n / 1e12).toFixed(2)}兆${currency === 'USD' ? 'ドル' : '円'}` : `${(n / 1e8).toFixed(0)}億${currency === 'USD' ? 'ドル' : '円'}`
    if (kind === 'ratio') return n.toFixed(2)
    if (kind === 'count') return `${n.toLocaleString('ja-JP')}人`
    return formatPrice(n, currency)
  }
  const price = Number(data.regularMarketPrice)
  const rate = Number(data.trailingAnnualDividendRate)
  const rows = companyLabels.filter(([key]) => data[key] !== undefined && data[key] !== null && data[key] !== '')
  return (
    <>
      <dl className="kv">
        {data.longName ?? data.name ? <><dt>正式名称</dt><dd>{String(data.longName ?? data.name)}</dd></> : null}
        {rows.map(([key, label, kind]) => <div key={key} style={{ display: 'contents' }}><dt>{label}</dt><dd>{value(data[key], kind)}</dd></div>)}
        {rate > 0 && price > 0 ? <><dt>配当利回り</dt><dd>{(rate / price * 100).toFixed(2)}%</dd></> : null}
      </dl>
      {detail && typeof data.longBusinessSummary === 'string' ? <details className="technical-details"><summary>事業概要（提供元の英文）</summary><p>{data.longBusinessSummary}</p></details> : null}
    </>
  )
}

function InstrumentNotes({ accountId, instrumentId, viewerId }: { accountId: string; instrumentId: string; viewerId?: string }) {
  const noteKey = viewKey(viewerId, 'instrument-note', accountId, instrumentId)
  const resource = useResource(() => journalApi.list(accountId, { instrumentId }), [accountId, instrumentId])
  const [saved, setSaved] = useState<JournalNote[]>([])
  const [note, setNote] = useState(() => readView(noteKey, ''))
  const [editing, setEditing] = useState(Boolean(note))
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const notes = [...saved, ...(resource.data?.notes ?? []).filter((entry) => !saved.some((item) => item.id === entry.id))]
  const addNote = async () => {
    if (!note.trim() || saving) return
    const submitted = note
    setSaving(true); setError(null)
    try {
      const n = await journalApi.add({ accountId, instrumentId, body: submitted.trim() })
      setSaved((previous) => [n, ...previous])
      setNote((current) => current === submitted ? '' : current)
      if (readView(noteKey, '') === submitted) writeView(noteKey, null)
      setEditing(false)
    } catch { setError('メモを保存できません') }
    finally { setSaving(false) }
  }
  return <Section title="メモ" meta={notes.length ? `${notes.length}` : undefined} label="メモ"
    actions={<FButton appearance="subtle" size="small" icon={editing ? <DismissRegular /> : <AddRegular />} aria-expanded={editing} onClick={() => setEditing(!editing)}>{editing ? '閉じる' : '追加'}</FButton>}>
    {editing ? <form className="inline-form" onSubmit={(event) => { event.preventDefault(); void addNote() }}>
      <Input value={note} onChange={(e) => { setNote(e.target.value); writeView(noteKey, e.target.value) }} aria-label="メモ" maxLength={140} disabled={saving} />
      <Button type="submit" disabled={saving || !note.trim()}>保存</Button>
    </form> : null}
    {notes.length ? <div>{notes.slice(0, 4).map((entry) => <div className="note-row" key={entry.id}><span>{entry.body}</span><span>{formatTime(entry.createdAt)}</span></div>)}</div>
      : !editing ? <span className="muted">売買の理由や振り返りを残せます</span> : null}
    {resource.error ? <Button variant="ghost" onClick={resource.reload}>メモを再取得</Button> : null}
    {error ? <ErrorNote>{error}</ErrorNote> : null}
  </Section>
}
