import { useEffect, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { Button } from '@fluentui/react-components'
import { market as marketApi } from '../api'
import { changeClass, formatDateTime, formatPercent, formatPrice, formatTime, mergeStreamQuote } from '../format'
import { useApp } from '../state'
import { Empty, Section, Spinner } from '../components/ui'
import type { WatchRow } from '../types'

function changeOf(row: WatchRow): number | null {
  const p = Number(row.quote?.price)
  const prev = Number(row.quote?.previousClose)
  return Number.isFinite(p) && Number.isFinite(prev) && p > 0 && prev > 0 ? (p / prev - 1) * 100 : null
}

/** The market page's watchlist, shown on Home so prices are one glance away. */
export function HomeWatchlist() {
  const navigate = useNavigate()
  const { lastQuotes } = useApp()
  const [rows, setRows] = useState<WatchRow[] | null>(null)
  const [error, setError] = useState(false)
  const [retry, setRetry] = useState(0)
  useEffect(() => {
    let alive = true
    setError(false)
    marketApi.watchlist().then((r) => { if (alive) setRows(r.items) }).catch(() => { if (alive) setError(true) })
    return () => { alive = false }
  }, [retry])
  const live = (rows ?? []).map((row) => {
    const streamed = lastQuotes?.[row.instrument.id]
    // The newer observation wins: a quote kept from an earlier instrument visit must not hide a fresher fetch.
    return streamed?.price && row.quote ? { ...row, quote: mergeStreamQuote(row.quote, streamed) } : row
  })
  return (
    <Section title="お気に入り" meta={rows ? `${rows.length}` : undefined} flush label="お気に入り"
      actions={<Link className="text-link" to="/market">マーケット</Link>}>
      {error ? <div className="empty">取得できません <Button appearance="subtle" size="small" onClick={() => setRetry((n) => n + 1)}>再試行</Button></div>
        : !rows ? <Spinner />
          : !rows.length ? <Empty>マーケットで☆を付けた銘柄がここに並びます</Empty>
            : (
              <div className="table-wrap">
                <table className="data-grid compact">
                  <thead><tr><th>銘柄</th><th className="num">現在値</th><th className="num">前日比</th><th className="num col-opt">時刻</th></tr></thead>
                  <tbody>
                    {live.slice(0, 8).map((row) => {
                      const change = changeOf(row)
                      return (
                        <tr key={row.instrument.id} className="clickable" onClick={() => navigate(`/instruments/${encodeURIComponent(row.instrument.id)}`)}>
                          <td className="name">
                            <Link className="cell-link" to={`/instruments/${encodeURIComponent(row.instrument.id)}`} onClick={(e) => e.stopPropagation()}>
                              <span className="cell-title">{row.instrument.name}</span>
                              <span className="cell-sub">{row.instrument.localSymbol} · {row.instrument.market === 'JP' ? '日本' : '米国'}</span>
                            </Link>
                          </td>
                          <td className="num"><strong>{row.quote ? formatPrice(row.quote.price, row.instrument.currency) : '—'}</strong></td>
                          <td className={`num ${changeClass(change)}`}>{change === null ? '—' : formatPercent(change)}</td>
                          <td className="num muted col-opt">{row.quote ? formatTime(row.quote.marketTime) : ''}</td>
                        </tr>
                      )
                    })}
                  </tbody>
                </table>
              </div>
            )}
    </Section>
  )
}

const kindLabel: Record<string, string> = {
  EXECUTION: '約定', ORDER_EXPIRED: '失効', PRICE_ALERT: '価格', MARGIN_CALL: '追証',
  FORCED_LIQUIDATION: '強制返済', TRANSFER: '移行', DAILY_SUMMARY: '日次', EARNINGS_SCHEDULE: '決算', DIVIDEND_SCHEDULE: '配当',
}

/** Latest notices (already loaded for the header badge). */
export function HomeNotifications() {
  const { notifications } = useApp()
  const list = (notifications ?? []).slice(0, 6)
  return (
    <Section title="最近の通知" flush label="最近の通知" actions={<Link className="text-link" to="/notifications">すべて表示</Link>}>
      {list.length ? (
        <div className="list">
          {list.map((n) => (
            <Link key={n.id} to="/notifications" className="list-row">
              <span className="cell-link">
                <span className="cell-title">{!n.readAt ? <span className="badge brand" style={{ marginRight: 6 }}>{kindLabel[n.kind] ?? n.kind}</span> : <span className="badge" style={{ marginRight: 6 }}>{kindLabel[n.kind] ?? n.kind}</span>}{n.title}</span>
                <span className="cell-sub">{n.body}</span>
              </span>
              <span className="end muted">{formatDateTime(n.createdAt)}</span>
            </Link>
          ))}
        </div>
      ) : <Empty>通知はありません</Empty>}
    </Section>
  )
}
