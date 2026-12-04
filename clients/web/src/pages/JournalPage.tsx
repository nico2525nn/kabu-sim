import { useState } from 'react'
import { Link } from 'react-router-dom'
import { journal as journalApi } from '../api'
import { formatTime } from '../format'
import { useApp } from '../state'
import type { JournalNote } from '../types'
import { Button, Empty, ErrorNote, Input, PageHeader, useResource } from '../components/ui'
import { readView, viewKey, writeView } from '../viewStorage'

export function JournalPage() {
  const { selectedAccount, user } = useApp()
  if (!selectedAccount) return <div className="page"><PageHeader title="メモ" /><Empty>口座を選択してください</Empty></div>
  return <AccountJournal key={JSON.stringify([user?.id, selectedAccount.id])} accountId={selectedAccount.id}
    userId={user?.id} name={selectedAccount.name} />
}

function AccountJournal({ accountId, userId, name }: { accountId: string; userId?: string; name: string }) {
  const key = viewKey(userId, 'account-note', accountId)
  const { data, loading, error, reload } = useResource(() => journalApi.list(accountId), [accountId])
  const [added, setAdded] = useState<JournalNote[]>([])
  const [body, setBody] = useState(() => readView(key, ''))
  const [busy, setBusy] = useState(false)
  const [actionError, setActionError] = useState<string | null>(null)
  const notes = [...added, ...(data?.notes ?? []).filter((n) => !added.some((local) => local.id === n.id))]

  const add = async () => {
    if (!body.trim() || busy) return
    const submitted = body
    setBusy(true); setActionError(null)
    try {
      const n = await journalApi.add({ accountId, body: submitted.trim() })
      setAdded((current) => [n, ...current])
      setBody((current) => current === submitted ? '' : current)
      if (readView(key, '') === submitted) writeView(key, null)
    } catch (err) { setActionError(err instanceof Error ? err.message : '保存できません') }
    finally { setBusy(false) }
  }

  return (
    <div className="page journal-page">
      <PageHeader title="メモ" meta={<span>{name} · {notes.length}件</span>} />
      {(error || actionError) ? <ErrorNote>{error ?? actionError}{error ? <Button variant="ghost" onClick={reload}>再試行</Button> : null}</ErrorNote> : null}
      <section className="card section flush" aria-label="メモ一覧">
        <form className="inline-form" style={{ padding: '12px 16px', borderBottom: '1px solid var(--colorNeutralStroke3)' }} onSubmit={(e) => { e.preventDefault(); void add() }}>
          <Input value={body} onChange={(e) => { setBody(e.target.value); writeView(key, e.target.value) }} aria-label="メモ" maxLength={140} placeholder="相場観・反省点など（140文字まで）" />
          <Button type="submit" disabled={busy || !body.trim()}>保存</Button>
        </form>
        {notes.length ? <div className="list">{notes.map((n) => (
          <article key={n.id} className="journal-note">
            <p>{n.body}</p>
            <div className="journal-meta">
              <span>{formatTime(n.createdAt)}</span>
              {n.orderId ? <Link to={`/orders/${encodeURIComponent(n.orderId)}`}>注文</Link> : null}
              {n.instrumentId ? <Link to={`/instruments/${encodeURIComponent(n.instrumentId)}`}>銘柄</Link> : null}
            </div>
          </article>
        ))}</div> : !loading && !error ? <Empty>メモはありません。銘柄や注文の画面からも残せます</Empty> : null}
      </section>
    </div>
  )
}
