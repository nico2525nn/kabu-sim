import { useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { journal as journalApi, orders as ordersApi } from '../api'
import { formatFillAmount, formatMoney, formatPrice, formatQuantity, formatTime, orderIntentLabel, orderTypeLabel, sideLabel, statusLabel, tifLabel } from '../format'
import { useApp } from '../state'
import { Button, Dialog, Empty, ErrorNote, Input, PageHeader, Section, Spinner, useResource } from '../components/ui'
import { readView, viewKey, writeView } from '../viewStorage'

export function OrderDetailPage() {
  const { orderId = '' } = useParams()
  const { user } = useApp()
  return <OrderDetail key={JSON.stringify([user?.id, orderId])} orderId={orderId} userId={user?.id} />
}

function OrderDetail({ orderId, userId }: { orderId: string; userId?: string }) {
  const { accounts, selectAccount, refreshAccounts, ordersRevision } = useApp()
  const { data, loading, error, reload } = useResource(() => ordersApi.get(orderId), [orderId], ordersRevision)
  const accountId = data?.order.accountId
  const notesResult = useResource(
    () => accountId ? journalApi.list(accountId, { orderId }) : Promise.resolve({ notes: [] }), [orderId, accountId],
  )
  const key = viewKey(userId, 'order-note', orderId)
  const [note, setNote] = useState(() => readView(key, ''))
  const [busy, setBusy] = useState(false)
  const [cancelOpen, setCancelOpen] = useState(false)
  const [actionError, setActionError] = useState<string | null>(null)
  const [added, setAdded] = useState<import('../types').JournalNote[]>([])
  const notes = [...added, ...(notesResult.data?.notes ?? []).filter((n) => !added.some((local) => local.id === n.id))]

  if (loading && !data) return <Spinner />
  if (error && !data) return <ErrorNote>{error}</ErrorNote>
  if (!data) return null
  const o = data.order

  const cancel = async () => {
    setBusy(true); setActionError(null)
    try { await ordersApi.cancel(o.id); setCancelOpen(false); reload(); void refreshAccounts().catch(() => {}) }
    catch (err) { setActionError(err instanceof Error ? err.message : '取消できません') }
    finally { setBusy(false) }
  }

  const orderAccount = accounts.find((a) => a.id === o.accountId)
  const addNote = async () => {
    if (!note.trim() || busy) return
    const submitted = note
    setBusy(true); setActionError(null)
    try {
      const n = await journalApi.add({ accountId: o.accountId, instrumentId: o.instrumentId, orderId: o.id, body: submitted.trim() })
      setAdded((prev) => [n, ...prev])
      setNote((current) => current === submitted ? '' : current)
      if (readView(key, '') === submitted) writeView(key, null)
    } catch (err) { setActionError(err instanceof Error ? err.message : 'メモを保存できません') }
    finally { setBusy(false) }
  }

  const open = o.status === 'ACTIVE' || o.status === 'PENDING'
  return (
    <div className="page order-detail-page">
      <PageHeader back={{ to: '/orders', label: '注文' }} title={o.name || o.symbol}
        badges={<><span className={`side-tag ${o.side === 'BUY' ? 'buy' : 'sell'}`}>{orderIntentLabel(o.product, o.side, o.effect)}</span><span className={`badge ${o.status === 'FILLED' ? 'success' : open ? 'brand' : ''}`}>{statusLabel(o.status)}</span></>}
        meta={<><span>{o.symbol}</span>{orderAccount ? <span>{orderAccount.name}</span> : null}<span>発注 {formatTime(o.createdAt)}</span></>}
        actions={<div className="toolbar">
          <Link className="fui-Button-like" onClick={() => selectAccount(o.accountId)} to={`/instruments/${encodeURIComponent(o.instrumentId)}`}>銘柄を見る</Link>
          {open ? <Button variant="secondary" onClick={() => setCancelOpen(true)} disabled={busy || loading}>取消</Button> : null}
        </div>}
      />
      {actionError ? <ErrorNote>{actionError}</ErrorNote> : null}
      <div className="grid grid-main-side">
        <div className="stack">
          <Section title="注文内容" label="注文内容">
            <dl className="summary-list two-col-list">
              <div><dt>取引</dt><dd>{orderIntentLabel(o.product, o.side, o.effect)}{o.mode !== 'EASY' || o.product === 'MARGIN' ? ` · ${orderTypeLabel(o.type)}` : ' · かんたん'}</dd></div>
              <div><dt>数量</dt><dd>{formatQuantity(o.quantity)}株{Number(o.filledQuantity) > 0 && o.status !== 'FILLED' ? `（約定 ${formatQuantity(o.filledQuantity)}株）` : ''}</dd></div>
              {o.mode === 'EASY' && Number(o.amountJpy) > 0 ? <div><dt>金額</dt><dd>{formatMoney(o.amountJpy, 'JPY')}</dd></div> : null}
              {Number(o.limitPrice) > 0 ? <div><dt>指値</dt><dd>{formatPrice(o.limitPrice, o.currency)}</dd></div> : null}
              {Number(o.stopPrice) > 0 ? <div><dt>逆指値</dt><dd>{formatPrice(o.stopPrice, o.currency)}</dd></div> : null}
              {Number(o.takeProfitPrice) > 0 ? <div><dt>利益確定</dt><dd>{formatPrice(o.takeProfitPrice, o.currency)}</dd></div> : null}
              {Number(o.stopLossPrice) > 0 ? <div><dt>損切り</dt><dd>{formatPrice(o.stopLossPrice, o.currency)}</dd></div> : null}
              {o.mode !== 'EASY' ? <div><dt>期間</dt><dd>{tifLabel(o.tif)}</dd></div> : null}
              <div><dt>決済通貨</dt><dd>{o.settlementCurrency === 'USD' ? '米ドル' : '円'}</dd></div>
              {open && (Number(o.reservedCashAmount) > 0 || Number(o.reservedQuantity) > 0) ? <div><dt>拘束</dt><dd>
                {Number(o.reservedCashAmount) > 0 ? formatMoney(o.reservedCashAmount, o.reservedCashCurrency) : ''}
                {Number(o.reservedQuantity) > 0 ? ` ${formatQuantity(o.reservedQuantity)}株` : ''}
              </dd></div> : null}
              <div><dt>発注</dt><dd>{formatTime(o.createdAt)}</dd></div>
              {o.expiresAt && open ? <div><dt>期限</dt><dd>{formatTime(o.expiresAt)}</dd></div> : null}
              {o.rejectReason ? <div><dt>理由</dt><dd className="danger-text">{o.rejectReason}</dd></div> : null}
            </dl>
            {o.memo ? <p className="muted">「{o.memo}」</p> : null}
            <details className="technical-details">
              <summary>技術情報</summary>
              <dl className="summary-list">
                <div><dt>注文ID</dt><dd className="mono">{o.id}</dd></div>
                <div><dt>適用ルール</dt><dd>{o.ruleProfile}@{o.ruleVersion}</dd></div>
                {o.determination ? <div><dt>判定</dt><dd>{o.determination}</dd></div> : null}
                {data.fills.filter((f) => f.determination && f.determination !== o.determination).map((f) => <div key={f.id}><dt>約定判定</dt><dd>{f.determination}</dd></div>)}
              </dl>
            </details>
          </Section>
          <Section title="約定" meta={`${data.fills.length}件`} flush label="約定">
            {data.fills.length ? <div className="table-wrap"><table className="data-grid">
              <thead><tr><th>約定日時</th><th className="num">数量</th><th className="num">約定価格</th><th className="num">受渡金額</th><th className="num col-opt">手数料</th></tr></thead>
              <tbody>{data.fills.map((f) => {
                const amount = formatFillAmount(f)
                return <tr key={f.id}>
                  <td>{formatTime(f.filledAt)}</td><td className="num">{formatQuantity(f.quantity)}株</td>
                  <td className="num">{formatPrice(f.price, f.currency)}</td>
                  <td className="num"><span className="cell-sub">{amount.label}</span><strong>{amount.value}</strong></td>
                  <td className="num col-opt">{formatMoney(f.feeNative, f.currency)}</td>
                </tr>
              })}</tbody>
            </table></div> : <Empty>{open ? '条件成立を待っています' : '約定なし'}</Empty>}
          </Section>
        </div>
        <Section title="メモ" meta={notes.length ? `${notes.length}` : undefined} label="メモ">
          <div className="inline-form"><Input value={note} onChange={(e) => { setNote(e.target.value); writeView(key, e.target.value) }} aria-label="メモ" maxLength={140} placeholder="この注文の理由・振り返り" /><Button onClick={() => void addNote()} disabled={busy || !note.trim()}>保存</Button></div>
          {notesResult.error ? <Button variant="ghost" onClick={notesResult.reload}>メモを再取得</Button> : null}
          <div>{notes.map((n) => <div className="note-row" key={n.id}><span>{n.body}</span><span>{formatTime(n.createdAt)}</span></div>)}</div>
        </Section>
      </div>
      <Dialog open={cancelOpen} onClose={() => { if (!busy) setCancelOpen(false) }} title="注文を取り消す">
        <p>{o.symbol} {sideLabel(o.side)} {formatQuantity(o.quantity)}株{orderAccount ? ` · ${orderAccount.name}` : ''}</p>
        {o.ocoGroup ? <p className="muted">OCO注文のため、組になっているもう一方の注文も同時に取り消されます。</p> : null}
        {actionError ? <ErrorNote>{actionError}</ErrorNote> : null}
        <div className="dialog-actions">
          <Button variant="ghost" onClick={() => setCancelOpen(false)} disabled={busy}>戻る</Button>
          <Button variant="danger" onClick={() => void cancel()} disabled={busy || loading || (o.status !== 'ACTIVE' && o.status !== 'PENDING')}>取消を確定</Button>
        </div>
      </Dialog>
    </div>
  )
}
