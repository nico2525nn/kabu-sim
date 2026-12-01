import { useEffect, useState } from 'react'
import { listUnresolved, OPERATIONS_CHANGED, type StoredOperation } from '../operations'
import { retryOperation } from '../retryOperation'
import { Button, Card, ErrorNote } from './ui'

const labels: Record<string, string> = {
  deposit: '入金', remainder: '端株売却', order: '注文', convert: '両替', transfer: '口座移行',
}

export function UnresolvedOperations({ accountId, onDone }: { accountId: string; onDone: () => void }) {
  const [ops, setOps] = useState<StoredOperation[]>(() => listUnresolved(accountId))
  const [busy, setBusy] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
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
    if (op.scope === 'order') return `${p.symbol ?? p.instrumentId} ${p.quantity ?? p.amountJpy ?? ''}`
    if (op.scope === 'transfer') return `${p.command?.fromAccountId ?? ''} → ${p.command?.toAccountId ?? ''}`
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
    <Card>
      <div className="card-head"><h2>未完了の操作</h2><span className="muted">{visible.length}</span></div>
      {visible.map((op) => (
        <div className="row-line" key={op.id}>
          <span>{labels[op.scope] ?? op.scope}<span className="muted"> {summary(op)}</span></span>
          <Button variant="ghost" disabled={busy === op.id} onClick={() => void retry(op)}>
            {busy === op.id ? '確認中…' : '再試行'}
          </Button>
        </div>
      ))}
      {error ? <ErrorNote>{error}</ErrorNote> : null}
    </Card>
  )
}
