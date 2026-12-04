import { Link } from 'react-router-dom'
import { Button } from '@fluentui/react-components'
import { orders as ordersApi } from '../api'
import { formatPrice, formatQuantity, formatTime, orderIntentLabel, orderTypeLabel, statusLabel } from '../format'
import { useApp } from '../state'
import { Empty, Section, Spinner, useResource } from '../components/ui'

/** Waiting orders of this account, next to its holdings and cash. */
export function AccountOpenOrders({ accountId }: { accountId: string }) {
  const { ordersRevision } = useApp()
  const { data, loading, error, reload } = useResource(() => Promise.resolve().then(() => ordersApi.list(accountId, 'PENDING,ACTIVE', 6)), [accountId], ordersRevision)
  const orders = data?.orders ?? []
  return (
    <Section title="未約定の注文" meta={data ? `${orders.length}${data.nextCursor ? '+' : ''}` : undefined} flush label="未約定の注文"
      actions={<Link className="text-link" to="/orders">注文一覧</Link>}>
      {error ? <div className="empty">取得できません <Button appearance="subtle" size="small" onClick={reload}>再試行</Button></div>
        : loading && !data ? <Spinner />
          : !orders.length ? <Empty>待機中の注文はありません</Empty>
            : <div className="list">
              {orders.map((o) => (
                <Link key={o.id} to={`/orders/${encodeURIComponent(o.id)}`} className="list-row">
                  <span className="cell-link">
                    <span className="cell-title"><span className={`side-tag ${o.side === 'BUY' ? 'buy' : 'sell'}`} style={{ marginRight: 6 }}>{orderIntentLabel(o.product, o.side, o.effect)}</span>{o.name || o.symbol}</span>
                    <span className="cell-sub">{orderTypeLabel(o.type)}{o.type === 'LIMIT' || o.type === 'OCO' ? ` ${formatPrice(o.limitPrice, o.currency)}` : ''}{o.type === 'STOP' ? ` ${formatPrice(o.stopPrice, o.currency)}` : ''} · {formatTime(o.createdAt)}</span>
                  </span>
                  <span className="end"><span className="block">{formatQuantity(o.quantity)}株</span><span className="cell-sub">{statusLabel(o.status)}</span></span>
                </Link>
              ))}
            </div>}
    </Section>
  )
}
