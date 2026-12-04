import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { orders as ordersApi } from '../api'
import { formatMoney, formatPrice, formatQuantity, formatTime, orderIntentLabel, orderTypeLabel, sideLabel, statusLabel, tifLabel } from '../format'
import { useApp } from '../state'
import { readView, viewKey, writeView } from '../viewStorage'
import { Button, Dialog, Empty, ErrorNote, PageHeader, Segmented, Spinner, useResource } from '../components/ui'
import { Button as FButton } from '@fluentui/react-components'
import { UnresolvedOperations } from '../components/UnresolvedOperations'
import type { Order } from '../types'

type OrdersView = { accountId: string; scope: 'open' | 'all'; scrollY: number; cursors?: string[] }
const ordersViewDefault: OrdersView = { accountId: '', scope: 'open', scrollY: 0 }
const noCursors: string[] = []

export function OrdersPage() {
  const { selectedAccount, refreshAccounts, ordersRevision, user, accounts } = useApp()
  const accountId = selectedAccount?.id ?? ''
  const initialOrdersView = useRef<OrdersView>({ ...ordersViewDefault, accountId })
  const [scope, setScope] = useState<'open' | 'all'>(() => readView(viewKey(user?.id, 'orders', accountId), { ...ordersViewDefault, accountId }).scope)
  const restoredScroll = useRef(false)
  const scrollTarget = useRef(0)
  const [viewAccount, setViewAccount] = useState('')
  const [pagination, setPagination] = useState<{ accountId: string; scope: typeof scope; cursors: string[] } | null>(null)
  const cursors = pagination?.accountId === accountId && pagination.scope === scope ? pagination.cursors : noCursors
  const cursor = cursors.at(-1)
  const [busyId, setBusyId] = useState<string | null>(null)
  const [cancelTarget, setCancelTarget] = useState<Order | null>(null)
  const [error, setError] = useState<string | null>(null)
  const { data, loading, error: loadError, reload } = useResource(
    () => selectedAccount ? ordersApi.list(selectedAccount.id, scope === 'open' ? 'PENDING,ACTIVE' : undefined, undefined, cursor) : Promise.resolve({ orders: [], nextCursor: undefined }),
    [selectedAccount?.id, scope, cursor], ordersRevision,
  )

  useEffect(() => {
    setViewAccount('')
    setPagination(null)
    setCancelTarget(null)
    if (!accountId) return
    initialOrdersView.current = readView(viewKey(user?.id, 'orders', accountId), { ...ordersViewDefault, accountId })
    scrollTarget.current = initialOrdersView.current.scrollY
    restoredScroll.current = false
    setScope(initialOrdersView.current.scope)
    if (initialOrdersView.current.cursors?.length) {
      setPagination({ accountId, scope: initialOrdersView.current.scope, cursors: initialOrdersView.current.cursors })
    }
    setViewAccount(accountId)
  }, [user?.id, accountId])

  useEffect(() => {
    if (!accountId || viewAccount !== accountId) return
    let timer = 0
    const persist = (y?: number) => writeView(viewKey(user?.id, 'orders', accountId), {
      accountId, scope, cursors, scrollY: restoredScroll.current ? (y ?? window.scrollY) : scrollTarget.current,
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
  }, [user?.id, accountId, scope, viewAccount, cursors])

  useEffect(() => {
    if (viewAccount !== accountId || !data || loading || restoredScroll.current) return
    if (scrollTarget.current > 0) requestAnimationFrame(() => window.scrollTo({ top: scrollTarget.current, behavior: 'auto' }))
    restoredScroll.current = true
  }, [viewAccount, accountId, data, loading])

  const cancel = async (id: string, accountId: string) => {
    if (!selectedAccount || accountId !== selectedAccount.id) return
    const target = selectedAccount.id
    setBusyId(id); setError(null)
    try {
      await ordersApi.cancel(id)
      setCancelTarget(null)
      if (selectedAccount?.id === target) { reload(); void refreshAccounts() }
    } catch (err) { setError(err instanceof Error ? err.message : '取消できません') }
    finally { setBusyId(null) }
  }

  const changePage = (next?: string) => {
    setPagination({ accountId, scope, cursors: next ? [...cursors, next] : cursors.slice(0, -1) })
    window.scrollTo({ top: 0, behavior: 'auto' })
  }

  if (!selectedAccount) return <div className="page"><ErrorNote>口座が必要です。</ErrorNote></div>
  const condition = (o: Order) => o.type === 'OCO'
    ? `指値 ${formatPrice(o.limitPrice, o.currency)} / 逆指値 ${formatPrice(o.stopPrice, o.currency)}`
    : o.type === 'LIMIT' ? `指値 ${formatPrice(o.limitPrice, o.currency)}`
      : o.type === 'STOP' ? `逆指値 ${formatPrice(o.stopPrice, o.currency)}` : o.mode === 'EASY' && Number(o.amountJpy) > 0 ? `金額 ${formatMoney(o.amountJpy, 'JPY')}` : '成行'
  const statusTone = (status: string) => status === 'FILLED' ? 'success' : status === 'ACTIVE' || status === 'PENDING' ? 'brand' : status === 'REJECTED' ? 'danger' : ''
  return (
    <div className="page orders-page">
      <PageHeader title="注文" meta={<span>{selectedAccount.name}（{selectedAccount.mode === 'EASY' ? 'かんたん' : '本格'}）</span>} />
      <UnresolvedOperations accountId={selectedAccount.id} accounts={accounts} onDone={() => { reload(); void refreshAccounts() }} />
      {(loadError || error) ? <ErrorNote>{loadError ?? error}{loadError ? (cursor
        // A saved page cursor can stop existing (reset data); retrying it would fail forever.
        ? <Button variant="ghost" onClick={() => setPagination(null)}>最初のページから開く</Button>
        : <Button variant="ghost" onClick={reload}>再試行</Button>) : null}</ErrorNote> : null}
      <section className="card section flush" aria-label="注文一覧">
        <div className="order-filters">
          <Segmented value={scope} onChange={(value) => { setPagination(null); setScope(value) }} options={[{ value: 'open', label: '未約定' }, { value: 'all', label: 'すべて' }]} />
          <span className="section-meta" style={{ marginLeft: 'auto' }}>{data ? `${data.orders.length}件${data.nextCursor ? '（続きあり）' : ''}` : ''}</span>
        </div>
        {loading && !data ? <Spinner /> : null}
        {data?.orders.length ? (
          <div className="table-wrap">
            <table className="data-grid">
              <thead><tr>
                <th className="col-opt">発注日時</th><th>銘柄</th><th>売買</th><th className="col-opt">種別</th><th className="num">数量</th>
                <th className="col-wide">条件</th><th className="col-wide">期間</th><th>状態</th><th className="act"><span className="visually-hidden">操作</span></th>
              </tr></thead>
              <tbody>
                {data.orders.map((o) => (
                  <tr key={o.id}>
                    <td className="col-opt muted" style={{ whiteSpace: 'nowrap' }}>{formatTime(o.createdAt)}</td>
                    <td className="name">
                      <Link className="cell-link order-name-link" to={`/orders/${encodeURIComponent(o.id)}`}>
                        <span className="cell-title">{o.name || o.symbol}</span>
                        <span className="cell-sub">{o.symbol}{o.ocoGroup ? ` · OCO${o.exitKind === 'TP' ? '（利確）' : o.exitKind === 'SL' ? '（損切り）' : ''}` : ''}{Number(o.takeProfitPrice) > 0 ? ` · 利確 ${formatPrice(o.takeProfitPrice, o.currency)}` : ''}{Number(o.stopLossPrice) > 0 ? ` · 損切 ${formatPrice(o.stopLossPrice, o.currency)}` : ''}</span>
                      </Link>
                    </td>
                    <td><span className={`side-tag ${o.side === 'BUY' ? 'buy' : 'sell'}`}>{orderIntentLabel(o.product, o.side, o.effect)}</span></td>
                    <td className="col-opt">{orderTypeLabel(o.type)}</td>
                    <td className="num">{o.status === 'FILLED' ? formatQuantity(o.filledQuantity) : formatQuantity(o.quantity)}</td>
                    <td className="col-wide">{condition(o)}</td>
                    <td className="col-wide">{tifLabel(o.tif)}{o.tif === 'GTD' && o.validUntil ? ` ${formatTime(o.validUntil)}` : ''}</td>
                    <td><span className={`badge ${statusTone(o.status)}`}>{statusLabel(o.status)}</span>{o.rejectReason ? <span className="cell-sub danger-text" title={o.rejectReason}>{o.rejectReason}</span> : null}</td>
                    <td className="act">{o.status === 'ACTIVE' || o.status === 'PENDING'
                      ? <FButton size="small" appearance="subtle" disabled={busyId !== null} onClick={() => { setError(null); setCancelTarget(o) }}>取消</FButton> : null}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (!loading && !loadError ? <Empty>{scope === 'open' ? '未約定の注文はありません' : '注文履歴はありません'}</Empty> : null)}
        {cursor || data?.nextCursor ? <nav className="pager" aria-label="注文一覧のページ">
          {cursor ? <Button variant="secondary" onClick={() => changePage()} disabled={loading}>前へ</Button> : null}
          {data?.nextCursor ? <Button variant="secondary" onClick={() => changePage(data.nextCursor)} disabled={loading}>次へ</Button> : null}
        </nav> : null}
      </section>
      <Dialog open={cancelTarget?.accountId === accountId} onClose={() => setCancelTarget(null)} title="注文を取り消す" busy={busyId !== null}>
        {cancelTarget ? <>
          <p>{selectedAccount.name} · {cancelTarget.symbol} · {sideLabel(cancelTarget.side)} {formatQuantity(cancelTarget.quantity)}株</p>
          {cancelTarget.ocoGroup ? <p className="muted">OCO注文のため、組になっているもう一方の注文も同時に取り消されます。</p> : null}
          {error ? <ErrorNote>{error}</ErrorNote> : null}
          <div className="dialog-actions"><Button variant="secondary" disabled={busyId !== null} onClick={() => setCancelTarget(null)}>戻る</Button>
            <Button variant="danger" disabled={busyId !== null} onClick={() => void cancel(cancelTarget.id, cancelTarget.accountId)}>取り消す</Button></div>
        </> : null}
      </Dialog>
    </div>
  )
}
