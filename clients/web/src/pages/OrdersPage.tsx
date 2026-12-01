import { useState } from 'react'
import { Link } from 'react-router-dom'
import { orders as ordersApi } from '../api'
import { effectLabel, formatMoney, formatNumber, formatQuantity, formatTime, orderTypeLabel, productLabel, sideLabel, statusLabel, tifLabel } from '../format'
import { useApp } from '../state'
import { Button, Card, Chips, Empty, ErrorNote, Spinner, useResource } from '../components/ui'
import { UnresolvedOperations } from '../components/UnresolvedOperations'

export function OrdersPage() {
  const { selectedAccount, refreshAccounts } = useApp()
  const [scope, setScope] = useState<'open' | 'all'>('open')
  const [busyId, setBusyId] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const { data, loading, error: loadError, reload } = useResource(
    () => selectedAccount ? ordersApi.list(selectedAccount.id, scope === 'open' ? 'PENDING,ACTIVE' : undefined) : Promise.resolve({ orders: [] }),
    [selectedAccount?.id, selectedAccount?.version, scope],
  )

  const cancel = async (id: string, accountId: string) => {
    if (!selectedAccount || accountId !== selectedAccount.id) return
    const target = selectedAccount.id
    setBusyId(id); setError(null)
    try {
      await ordersApi.cancel(id)
      if (selectedAccount?.id === target) { reload(); void refreshAccounts() }
    } catch (err) { setError(err instanceof Error ? err.message : '取消できません') }
    finally { setBusyId(null) }
  }

  if (!selectedAccount) return <div className="page"><ErrorNote>口座が必要です。</ErrorNote></div>

  return (
    <div className="page orders-page">
      <header className="page-head">
        <div><p className="eyebrow">注文</p><h1>{selectedAccount.name}</h1></div>
        <Chips value={scope} onChange={setScope} options={[{ value: 'open', label: '未約定' }, { value: 'all', label: 'すべて' }]} />
      </header>
      <UnresolvedOperations accountId={selectedAccount.id} onDone={() => { reload(); void refreshAccounts() }} />
      {(loadError || error) ? <ErrorNote>{loadError ?? error}</ErrorNote> : null}
      {loading && !data ? <Spinner /> : null}
      <div className="order-list">
        {data?.orders.length ? data.orders.map((o) => (
          <Card key={o.id} className={`order-card status-${o.status.toLowerCase()}`}>
            <div className="order-card-head">
              <div>
                <span className={`side-tag ${o.side === 'BUY' ? 'buy' : 'sell'}`}>{sideLabel(o.side)}</span>
                <Link to={`/instruments/${encodeURIComponent(o.instrumentId)}`}><strong>{o.symbol}</strong></Link>
                <span className="muted"> {o.name}</span>
              </div>
              <span className="badge">{statusLabel(o.status)}</span>
            </div>
            <div className="order-card-meta">
              <span>{productLabel(o.product)} · {effectLabel(o.effect)} · {orderTypeLabel(o.type)}</span>
              <span>{formatQuantity(o.quantity)}株</span>
              <span>{o.type === 'MARKET'
                ? '成行'
                : o.type === 'OCO'
                  ? `指値 ${formatNumber(o.limitPrice)} / 逆指値 ${formatNumber(o.stopPrice)}`
                  : o.type === 'LIMIT' ? `指値 ${formatNumber(o.limitPrice)}` : `逆指値 ${formatNumber(o.stopPrice)}`}</span>
              <span className="muted">{formatTime(o.createdAt)} · 期間 {tifLabel(o.tif)}{o.tif === 'GTD' && o.validUntil ? ` · 期限 ${formatTime(o.validUntil)}` : ''}</span>
            </div>
            {o.type === 'OCO' || o.exitKind ? <div className="fine-print">OCO {o.exitKind ?? ''} {o.determination ? `· ${o.determination}` : ''}</div> : null}
            {o.takeProfitPrice !== '0' || o.stopLossPrice !== '0' ? <div className="fine-print">出口 利益 {formatNumber(o.takeProfitPrice)} / 損切 {formatNumber(o.stopLossPrice)}</div> : null}
            {o.reservedCashAmount !== '0' ? <div className="fine-print">拘束 {formatMoney(o.reservedCashAmount, o.reservedCashCurrency)}</div> : null}
            {o.rejectReason ? <div className="danger-text">{o.rejectReason}</div> : null}
            <div className="order-card-actions">
              <Link className="button ghost small" to={`/orders/${encodeURIComponent(o.id)}`}>詳細</Link>
              {o.status === 'ACTIVE' || o.status === 'PENDING' ? <Button variant="danger" className="small" disabled={busyId === o.id} onClick={() => void cancel(o.id, o.accountId)}>{busyId === o.id ? '…' : '取消'}</Button> : null}
            </div>
          </Card>
        )) : (!loading ? <Empty>{scope === 'open' ? '未約定の注文はありません' : '注文履歴はありません'}</Empty> : null)}
      </div>
    </div>
  )
}
