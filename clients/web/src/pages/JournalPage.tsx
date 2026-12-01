import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { journal as journalApi } from '../api'
import { formatTime } from '../format'
import { useApp } from '../state'
import type { JournalNote } from '../types'
import { Button, Card, Empty, ErrorNote, Input, useResource } from '../components/ui'

export function JournalPage() {
  const { selectedAccount } = useApp()
  const { data, error } = useResource(() => journalApi.list(selectedAccount?.id), [selectedAccount?.id])
  const [notesState, setNotesState] = useState<{ accountId?: string; notes: JournalNote[] }>({ notes: [] })
  const [body, setBody] = useState('')
  const [busy, setBusy] = useState(false)
  const [actionError, setActionError] = useState<string | null>(null)
  useEffect(() => { setNotesState({ accountId: selectedAccount?.id, notes: [] }) }, [selectedAccount?.id])
  useEffect(() => {
    if (data?.notes) setNotesState({ accountId: selectedAccount?.id, notes: data.notes })
  }, [data, selectedAccount?.id])
  const notes = notesState.accountId === selectedAccount?.id ? notesState.notes : []

  const add = async () => {
    if (!selectedAccount || !body.trim()) return
    setBusy(true); setActionError(null)
    try {
      const n = await journalApi.add({ accountId: selectedAccount.id, body: body.trim() })
      setNotesState({ accountId: selectedAccount.id, notes: [n, ...notes] }); setBody('')
    } catch (err) { setActionError(err instanceof Error ? err.message : '保存できません') }
    finally { setBusy(false) }
  }

  return (
    <div className="page journal-page">
      <header className="page-head"><div><p className="eyebrow">ジャーナル</p><h1>メモ</h1></div></header>
      {(error || actionError) ? <ErrorNote>{error ?? actionError}</ErrorNote> : null}
      <Card>
        <div className="inline-form">
          <Input value={body} onChange={(e) => setBody(e.target.value)} placeholder={selectedAccount ? `${selectedAccount.name} のメモ` : 'メモ'} maxLength={140} />
          <Button variant="secondary" onClick={() => void add()} disabled={busy || !body.trim() || !selectedAccount}>保存</Button>
        </div>
        <p className="fine-print">売買理由は注文メモにも残せます。ここでは後から振り返れます。</p>
      </Card>
      {notes.length ? notes.map((n) => (
        <Card key={n.id} className="journal-note">
          <p>{n.body}</p>
          <div className="journal-meta">
            <span className="muted">{formatTime(n.createdAt)}</span>
            {n.orderId ? <Link to={`/orders/${encodeURIComponent(n.orderId)}`}>注文</Link> : null}
            {n.instrumentId ? <Link to={`/instruments/${encodeURIComponent(n.instrumentId)}`}>銘柄</Link> : null}
          </div>
        </Card>
      )) : <Card><Empty>メモはありません</Empty></Card>}
    </div>
  )
}
