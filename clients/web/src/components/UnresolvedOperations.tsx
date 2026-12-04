import { useEffect, useState } from 'react'
import { listUnresolved, OPERATIONS_CHANGED, type StoredOperation } from '../operations'
import { retryOperation } from '../retryOperation'
import { Button, Dialog, ErrorNote, Section } from './ui'
import { storedOrderDetails } from '../format'
import type { OrderInput } from '../types'

const labels: Record<string, string> = {
  deposit: '入金', remainder: '端株売却', order: '注文', convert: '両替', transfer: '口座移行',
}

export function UnresolvedOperations({ accountId, onDone, accounts }: { accountId: string; onDone: () => void; accounts?: Array<{ id: string; name: string }> }) {
  const [ops, setOps] = useState<StoredOperation[]>(() => listUnresolved(accountId))
  const [busy, setBusy] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [confirmation, setConfirmation] = useState<StoredOperation | null>(null)
  useEffect(() => {
    setOps(listUnresolved(accountId))
    const refresh = () => setOps(listUnresolved(accountId))
    window.addEventListener(OPERATIONS_CHANGED, refresh)
    window.addEventListener('storage', refresh)
    return () => { window.removeEventListener(OPERATIONS_CHANGED, refresh); window.removeEventListener('storage', refresh) }
  }, [accountId])
  const visible = ops.filter((op) => op.owner === accountId && (!op.origin || op.origin === window.location.origin))
  if (!visible.length) return null
  const summary = (op: StoredOperation) => {
    const p = op.payload as Record<string, any>
    if (op.scope === 'deposit') return `${p.currency} ${p.amount}`
    if (op.scope === 'order') {
      const details = storedOrderDetails(p as OrderInput)
      const primary = details.filter(([label]) => ['売買', '金額', '数量', '指値', '逆指値'].includes(label))
      return [p.symbol ?? p.instrumentId, ...primary.map(([, value]) => value)].join(' · ')
    }
    if (op.scope === 'transfer') {
      const name = (id?: string) => accounts?.find((a) => a.id === id)?.name ?? '口座'
      return `${name(p.command?.fromAccountId)} → ${name(p.command?.toAccountId)}`
    }
    return op.scope
  }
  const retry = async (op: StoredOperation) => {
    if (op.owner !== accountId || (op.origin && op.origin !== window.location.origin)) {
      setError('別の口座または接続先の操作は再試行できません')
      setOps(listUnresolved(accountId))
      return
    }
    setBusy(op.id); setError(null)
    const result = await retryOperation(op)
    if (!result.ok && result.message) setError(result.message)
    setOps(listUnresolved(accountId))
    setBusy(null)
    if (result.ok) onDone()
  }
  return (
    <Section title="未完了の操作" meta={`${visible.length}件 · 通信が途切れ、受付を確認できていません`} className="unresolved" label="未完了の操作">
      {visible.map((op) => (
        <div className="note-row row-line" key={op.id}>
          <span>{labels[op.scope] ?? op.scope}<span className="muted"> {summary(op)}</span></span>
          <Button variant="ghost" disabled={busy !== null} onClick={() => {
            if (op.scope === 'order') { setConfirmation(op); setError(null) }
            else void retry(op)
          }}>
            {busy === op.id ? '送信中…' : op.scope === 'order' ? '注文を見る' : '再試行'}
          </Button>
        </div>
      ))}
      {error ? <ErrorNote>{error}</ErrorNote> : null}
      <Dialog open={confirmation?.owner === accountId && visible.some((op) => op.id === confirmation.id)}
        title="未確認の注文" onClose={() => setConfirmation(null)} busy={busy !== null}>
        {confirmation ? <>
          <p>{(confirmation.payload as OrderInput).instrumentId}</p>
          <dl className="summary-list">
            {storedOrderDetails(confirmation.payload as OrderInput).map(([label, value]) =>
              <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}
          </dl>
          <p className="muted">未受付の場合は注文が実行されます。</p>
          <div className="dialog-actions">
            <Button variant="secondary" disabled={busy !== null} onClick={() => setConfirmation(null)}>戻る</Button>
            <Button disabled={busy !== null} onClick={() => { void retry(confirmation).then(() => setConfirmation(null)) }}>
              {busy ? '送信中…' : '同じ注文を再送'}
            </Button>
          </div>
        </> : null}
      </Dialog>
    </Section>
  )
}
