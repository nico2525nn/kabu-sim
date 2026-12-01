import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { notifications as notificationsApi } from '../api'
import { formatDateTime } from '../format'
import { useApp } from '../state'
import { Button, Card, Chips, Empty, ErrorNote } from '../components/ui'

const kindLabel: Record<string, string> = {
  EXECUTION: '約定', ORDER_EXPIRED: '失効', PRICE_ALERT: '価格', MARGIN_CALL: '追証',
  FORCED_LIQUIDATION: '強制返済', TRANSFER: '移行', DAILY_SUMMARY: '日次', EARNINGS_SCHEDULE: '決算',
  DIVIDEND_SCHEDULE: '配当',
}

export function NotificationsPage() {
  const { notifications, refreshNotifications, showToast } = useApp()
  const [filter, setFilter] = useState<'all' | 'unread'>('all')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [older, setOlder] = useState<typeof notifications>([])
  const [hasMore, setHasMore] = useState(true)
  useEffect(() => { void refreshNotifications() }, [refreshNotifications])
  useEffect(() => { setOlder([]); setHasMore(true) }, [filter])

  const markAll = async () => {
    setBusy(true); setError(null)
    try { await notificationsApi.read([]); await refreshNotifications(); showToast('既読にしました') }
    catch (err) { setError(err instanceof Error ? err.message : '更新できません') }
    finally { setBusy(false) }
  }
  const mark = async (id: string) => {
    try { await notificationsApi.read([id]); await refreshNotifications() } catch { /* GET remains authoritative */ }
  }
  const all = [...notifications, ...older.filter((o) => !notifications.some((n) => n.id === o.id))]
  const list = all.filter((n) => filter === 'all' || !n.readAt)
  const loadMore = async () => {
    const last = list[list.length - 1]
    if (!last) { setHasMore(false); return }
    setBusy(true); setError(null)
    try {
      const page = await notificationsApi.list(filter === 'unread', last.createdAt, last.id)
      const seen = new Set(all.map((n) => n.id))
      const next = page.notifications.filter((n) => !seen.has(n.id))
      setOlder((current) => [...current, ...next])
      setHasMore(next.length > 0 && Boolean(page.nextBefore))
    } catch (err) { setError(err instanceof Error ? err.message : '更新できません') }
    finally { setBusy(false) }
  }

  return (
    <div className="page notifications-page">
      <header className="page-head">
        <div><p className="eyebrow">通知</p><h1>通知</h1></div>
        <div className="head-actions">
          <Chips value={filter} onChange={setFilter} options={[{ value: 'all', label: 'すべて' }, { value: 'unread', label: '未読' }]} />
          <Button variant="ghost" onClick={() => void markAll()} disabled={busy}>既読</Button>
        </div>
      </header>
      {error ? <ErrorNote>{error}</ErrorNote> : null}
      {list.length ? list.map((n) => {
        const orderId = typeof n.data.orderId === 'string' ? n.data.orderId : null
        const instrumentId = typeof n.data.instrumentId === 'string' ? n.data.instrumentId : null
        const accountId = typeof n.data.accountId === 'string' ? n.data.accountId : null
        const target = orderId ? `/orders/${encodeURIComponent(orderId)}` : instrumentId ? `/instruments/${encodeURIComponent(instrumentId)}` : accountId ? `/accounts/${encodeURIComponent(accountId)}` : null
        const body = (
          <div className={`notification-row ${n.readAt ? '' : 'unread'}`}>
            <div className="notice-kind">{kindLabel[n.kind] ?? n.kind}</div>
            <div className="notice-main"><strong>{n.title}</strong><span>{n.body}</span></div>
            <span className="muted">{formatDateTime(n.createdAt)}</span>
          </div>
        )
        return target ? <Link key={n.id} to={target} onClick={() => void mark(n.id)} className="card notification-link">{body}</Link>
          : <Card key={n.id} className="notification-link" onClick={() => void mark(n.id)}>{body}</Card>
      }) : <Card><Empty>通知はありません</Empty></Card>}
      {list.length && hasMore ? <Button variant="ghost" onClick={() => void loadMore()} disabled={busy}>さらに読み込む</Button> : null}
    </div>
  )
}
