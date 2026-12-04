import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { notifications as notificationsApi } from '../api'
import { formatDateTime } from '../format'
import { useApp } from '../state'
import { Button, Empty, ErrorNote, PageHeader, Segmented } from '../components/ui'
import { Button as FButton } from '@fluentui/react-components'
import { CheckmarkCircleRegular } from '@fluentui/react-icons'

const kindLabel: Record<string, string> = {
  EXECUTION: '約定', ORDER_EXPIRED: '失効', PRICE_ALERT: '価格', MARGIN_CALL: '追証',
  FORCED_LIQUIDATION: '強制返済', TRANSFER: '移行', DAILY_SUMMARY: '日次', EARNINGS_SCHEDULE: '決算',
  DIVIDEND_SCHEDULE: '配当',
}

/** Server default page size for GET /notifications. */
const NOTIFICATION_PAGE = 100

export function NotificationsPage() {
  const { notifications, refreshNotifications, showToast } = useApp()
  const [filter, setFilter] = useState<'all' | 'unread'>('all')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [older, setOlder] = useState<typeof notifications>([])
  // The first page holds up to PAGE items; a shorter page means there is nothing older to load.
  const firstPageFull = notifications.length >= NOTIFICATION_PAGE
  const [hasMore, setHasMore] = useState(firstPageFull)
  // Bumped on every filter change so a page requested under the other filter is dropped.
  const pageRequest = useRef(0)
  useEffect(() => { pageRequest.current++; setOlder([]); setHasMore(firstPageFull) }, [filter, firstPageFull])

  const markAll = async () => {
    setBusy(true); setError(null)
    try {
      await notificationsApi.read([])
      const readAt = new Date().toISOString()
      setOlder((current) => current.map((item) => item.readAt ? item : { ...item, readAt }))
      await refreshNotifications()
      showToast('既読にしました')
    }
    catch (err) { setError(err instanceof Error ? err.message : '更新できません') }
    finally { setBusy(false) }
  }
  const mark = async (id: string) => {
    try {
      await notificationsApi.read([id])
      setOlder((current) => current.map((item) => item.id === id ? { ...item, readAt: new Date().toISOString() } : item))
      await refreshNotifications()
    } catch (err) { setError(err instanceof Error ? err.message : '既読にできませんでした') }
  }
  const all = [...notifications, ...older.filter((o) => !notifications.some((n) => n.id === o.id))]
  const list = all.filter((n) => filter === 'all' || !n.readAt)
  const loadMore = async () => {
    // Page from the oldest notification seen in either filter: the unread view may be empty
    // even though older unread notifications are still on the server.
    const last = all[all.length - 1]
    if (!last) { setHasMore(false); return }
    setBusy(true); setError(null)
    const request = pageRequest.current
    try {
      const page = await notificationsApi.list(filter === 'unread', last.createdAt, last.id)
      if (request !== pageRequest.current) return
      const seen = new Set(all.map((n) => n.id))
      const next = page.notifications.filter((n) => !seen.has(n.id))
      setOlder((current) => [...current, ...next])
      setHasMore(next.length > 0 && Boolean(page.nextBefore))
    } catch (err) { setError(err instanceof Error ? err.message : '更新できません') }
    finally { setBusy(false) }
  }

  return (
    <div className="page notifications-page">
      <PageHeader title="通知" meta={<span>未読 {all.filter((n) => !n.readAt).length}件</span>}
        actions={<FButton appearance="subtle" icon={<CheckmarkCircleRegular />} onClick={() => void markAll()} disabled={busy}>すべて既読</FButton>} />
      {error ? <ErrorNote>{error}</ErrorNote> : null}
      <section className="card section flush" aria-label="通知一覧">
        <div className="order-filters">
          <Segmented value={filter} onChange={setFilter} options={[{ value: 'all', label: 'すべて' }, { value: 'unread', label: '未読' }]} />
        </div>
        {list.length ? <div className="list">{list.map((n) => {
          const orderId = typeof n.data.orderId === 'string' ? n.data.orderId : null
          const instrumentId = typeof n.data.instrumentId === 'string' ? n.data.instrumentId : null
          const accountId = typeof n.data.accountId === 'string' ? n.data.accountId : null
          const target = orderId ? `/orders/${encodeURIComponent(orderId)}` : instrumentId ? `/instruments/${encodeURIComponent(instrumentId)}` : accountId ? `/accounts/${encodeURIComponent(accountId)}` : null
          const body = <>
            <span className={`badge ${n.readAt ? '' : 'brand'}`}>{kindLabel[n.kind] ?? n.kind}</span>
            <span className="notice-main"><strong>{n.title}</strong><span>{n.body}</span></span>
            <time dateTime={n.createdAt}>{formatDateTime(n.createdAt)}</time>
          </>
          return target ? <Link key={n.id} to={target} onClick={() => void mark(n.id)} className={`notification-row ${n.readAt ? '' : 'unread'}`}>{body}</Link>
            : <button type="button" key={n.id} className={`notification-row ${n.readAt ? '' : 'unread'}`} onClick={() => void mark(n.id)}>{body}</button>
        })}</div> : <Empty>{filter === 'unread' ? '未読の通知はありません' : '通知はありません'}</Empty>}
        {all.length && hasMore ? <div className="pager"><Button variant="secondary" onClick={() => void loadMore()} disabled={busy}>さらに読み込む</Button></div> : null}
      </section>
    </div>
  )
}
