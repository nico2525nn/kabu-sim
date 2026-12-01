import { useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { journal as journalApi, orders as ordersApi } from '../api'
import { effectLabel, formatMoney, formatNumber, formatQuantity, formatTime, orderTypeLabel, productLabel, sideLabel, statusLabel, tifLabel } from '../format'
import { useApp } from '../state'
import { Button, Card, ErrorNote, Input, Spinner, useResource } from '../components/ui'

export function OrderDetailPage() {
  const { orderId = '' } = useParams()
  const { selectedAccount, refreshAccounts } = useApp()
  const { data, loading, error, reload } = useResource(() => ordersApi.get(orderId), [orderId])
  const [note, setNote] = useState('')
  const [busy, setBusy] = useState(false)
  const [actionError, setActionError] = useState<string | null>(null)
  const [notes, setNotes] = useState<import('../types').JournalNote[]>([])

  if (loading && !data) return <Spinner />
  if (error && !data) return <ErrorNote>{error}</ErrorNote>
  if (!data) return null
  const o = data.order

  const cancel = async () => {
    setBusy(true); setActionError(null)
    try { await ordersApi.cancel(o.id); reload(); void refreshAccounts() }
    catch (err) { setActionError(err instanceof Error ? err.message : '取消できません') }
    finally { setBusy(false) }
  }

  const addNote = async () => {
    if (!note.trim() || !selectedAccount) return
    setBusy(true); setActionError(null)
    try {
      const n = await journalApi.add({ accountId: selectedAccount.id, instrumentId: o.instrumentId, orderId: o.id, body: note.trim() })
      setNotes((prev) => [n, ...prev]); setNote('')
    } catch (err) { setActionError(err instanceof Error ? err.message : 'メモを保存できません') }
    finally { setBusy(false) }
  }

  return (
    <div className="page order-detail-page">
      <header className="page-head">
        <div><Link to="/orders" className="back-link">注文</Link><h1>{o.symbol} <span className="muted name">{o.name}</span></h1></div>
        <span className="badge">{statusLabel(o.status)}</span>
      </header>
      {actionError ? <ErrorNote>{actionError}</ErrorNote> : null}
      <Card>
        <div className="order-detail-head">
          <span className={`side-tag ${o.side === 'BUY' ? 'buy' : 'sell'}`}>{sideLabel(o.side)}</span>
          <span>{productLabel(o.product)} / {effectLabel(o.effect)} / {orderTypeLabel(o.type)} / {tifLabel(o.tif)}</span>
        </div>
        <dl className="summary-list">
          <div><dt>数量</dt><dd>{formatQuantity(o.quantity)}（約定 {formatQuantity(o.filledQuantity)}）</dd></div>
          <div><dt>指値/逆指値</dt><dd>{formatNumber(o.limitPrice)} / {formatNumber(o.stopPrice)}</dd></div>
          <div><dt>出口</dt><dd>{formatNumber(o.takeProfitPrice)} / {formatNumber(o.stopLossPrice)}</dd></div>
          <div><dt>決済</dt><dd>{o.settlementCurrency}</dd></div>
          <div><dt>拘束</dt><dd>{formatMoney(o.reservedCashAmount, o.reservedCashCurrency)} {o.reservedQuantity !== '0' ? `${formatQuantity(o.reservedQuantity)}株` : ''}</dd></div>
          <div><dt>作成</dt><dd>{formatTime(o.createdAt)}</dd></div>
          <div><dt>期限</dt><dd>{formatTime(o.expiresAt)}</dd></div>
          {o.determination ? <div><dt>判定</dt><dd>{o.determination}</dd></div> : null}
          {o.rejectReason ? <div><dt>理由</dt><dd>{o.rejectReason}</dd></div> : null}
          <div><dt>ルール</dt><dd>{o.ruleProfile}@{o.ruleVersion}</dd></div>
          <div><dt>注文ID</dt><dd className="mono">{o.id}</dd></div>
        </dl>
        {o.memo ? <p className="quote-note">「{o.memo}」</p> : null}
        <div className="ticket-actions">
          <Link className="button secondary" to={`/instruments/${encodeURIComponent(o.instrumentId)}`}>銘柄</Link>
          {o.status === 'ACTIVE' || o.status === 'PENDING' ? <Button variant="danger" onClick={() => void cancel()} disabled={busy}>取消</Button> : null}
        </div>
      </Card>
      <Card>
        <div className="card-head"><h2>約定</h2><span className="muted">{data.fills.length}</span></div>
        {data.fills.length ? data.fills.map((f) => (
          <div className="fill-row" key={f.id}>
            <div><strong>{formatQuantity(f.quantity)} @ {formatNumber(f.price)}</strong><span className="muted"> {formatTime(f.filledAt)}</span></div>
            <div className="muted">手数料 {formatMoney(f.feeJpy, 'JPY')} · FX {f.fxRate}</div>
            {f.determination ? <div className="fine-print">{f.determination}</div> : null}
          </div>
        )) : <p className="empty">約定なし</p>}
      </Card>
      <Card>
        <div className="card-head"><h2>メモ</h2></div>
        <div className="inline-form"><Input value={note} onChange={(e) => setNote(e.target.value)} placeholder="振り返り" maxLength={140} /><Button variant="secondary" onClick={() => void addNote()} disabled={busy || !note.trim()}>保存</Button></div>
        {notes.map((n) => <div className="note-row" key={n.id}><span>{n.body}</span><span className="muted">{formatTime(n.createdAt)}</span></div>)}
      </Card>
    </div>
  )
}
