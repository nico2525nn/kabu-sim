import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { accounts as accountsApi, transfers as transfersApi } from '../api'
import { beginTransferOperation, completeOperation, markOperationUnknown } from '../operations'
import { formatMoney, formatQuantity, formatTime } from '../format'
import { useApp } from '../state'
import type { Currency, TransferInput, TransferPreview, TransferResult } from '../types'
import { Button, Card, Empty, ErrorNote, Input, Select, Spinner, useResource } from '../components/ui'
import { Checkbox } from '@fluentui/react-components'

function transferKindLabel(kind: string): string {
  const map: Record<string, string> = { CASH: '現金', SPOT: '現物', MARGIN: '信用', POSITION: '建玉' }
  return map[kind] ?? kind
}

export function TransferPage() {
  const { accountId = '' } = useParams()
  const navigate = useNavigate()
  const { accounts, refreshAccounts, showToast } = useApp()
  const { data: detail, loading, error } = useResource(() => accountsApi.get(accountId), [accountId])
  const destinations = accounts.filter((a) => a.id !== accountId)
  const [to, setTo] = useState(destinations[0]?.id ?? '')
  const [cash, setCash] = useState('')
  const [currency, setCurrency] = useState<Currency>('JPY')
  const [spot, setSpot] = useState<Record<string, { checked: boolean; quantity: string }>>({})
  const [margin, setMargin] = useState<Record<string, { checked: boolean; quantity: string }>>({})
  const [preview, setPreview] = useState<TransferPreview | null>(null)
  const [previewSignature, setPreviewSignature] = useState<string | null>(null)
  const [frozenInput, setFrozenInput] = useState<TransferInput | null>(null)
  const [frozenTarget, setFrozenTarget] = useState<{ fromName: string; toName: string; toMode: string } | null>(null)
  const [result, setResult] = useState<TransferResult | null>(null)
  const [resultDestination, setResultDestination] = useState('')
  const [busy, setBusy] = useState(false)
  const [actionError, setActionError] = useState<string | null>(null)
  const previewSeq = useRef(0)

  useEffect(() => {
    setCash(''); setSpot({}); setMargin({}); setPreview(null); setFrozenInput(null)
    setResult(null); setResultDestination('')
  }, [accountId])

  const input: TransferInput = useMemo(() => ({
    fromAccountId: accountId,
    toAccountId: to,
    cash: cash && Number(cash) > 0 ? [{ currency, amount: cash }] : [],
    spot: Object.entries(spot).filter(([, v]) => v.checked).map(([instrumentId, v]) => ({ instrumentId, quantity: v.quantity })),
    margin: Object.entries(margin).filter(([, v]) => v.checked).map(([positionId, v]) => ({ positionId, quantity: v.quantity })),
    note: '',
  }), [accountId, to, cash, currency, spot, margin])

  const hasAssets = input.cash.length + input.spot.length + input.margin.length > 0
  const inputSignature = JSON.stringify(input)
  const inputRef = useRef(input)
  inputRef.current = input
  const activePreview = preview && previewSignature === inputSignature && frozenInput &&
    frozenInput.fromAccountId === accountId && frozenInput.toAccountId === to ? preview : null
  useEffect(() => {
    // A preview is a frozen command. Any destination/cash/asset/quantity edit
    // invalidates it immediately, including a response that arrives late.
    previewSeq.current++
    setPreview(null)
    setPreviewSignature(null)
    setFrozenInput(null)
    setFrozenTarget(null)
  }, [inputSignature, accountId])

  const previewTransfer = async () => {
    const snapshot = input
    const signature = JSON.stringify(snapshot)
    const seq = ++previewSeq.current
    setBusy(true); setActionError(null)
    setPreview(null); setPreviewSignature(null); setFrozenInput(null); setFrozenTarget(null)
    try {
      const next = await transfersApi.preview(snapshot)
      if (seq !== previewSeq.current || JSON.stringify(inputRef.current) !== signature) return
      const target = accounts.find((a) => a.id === snapshot.toAccountId)
      setPreview(next); setPreviewSignature(signature); setFrozenInput(snapshot)
      setFrozenTarget({ fromName: detail?.name ?? snapshot.fromAccountId, toName: target?.name ?? snapshot.toAccountId, toMode: target?.mode === 'EASY' ? 'かんたん' : '本格' })
    } catch (err) {
      if (seq === previewSeq.current) setActionError(err instanceof Error ? err.message : '移行を確認できません')
    } finally {
      setBusy(false)
    }
  }

  const commit = async () => {
    if (!activePreview?.canSubmit || !frozenInput) return
    const command = frozenInput
    const destinationId = command.toAccountId
    setBusy(true); setActionError(null)
    const op = beginTransferOperation(command.fromAccountId, command)
    try {
      const r = await transfersApi.commit(command, op.key)
      completeOperation(op)
      setResultDestination(destinationId)
      setResult(r); setPreview(null); setPreviewSignature(null); setFrozenInput(null); setFrozenTarget(null); showToast('移行しました'); void refreshAccounts()
    } catch (err) {
      markOperationUnknown(op)
      setActionError(err instanceof Error ? err.message : '移行できません')
    }
    finally { setBusy(false) }
  }

  if (loading && !detail) return <Spinner />
  if (error && !detail) return <ErrorNote>{error}</ErrorNote>
  if (!detail) return null

  if (!destinations.length) return (
    <div className="page"><header className="page-head"><div><Link className="back-link" to={`/accounts/${accountId}`}>口座</Link><h1>移行</h1></div></header>
      <Card><Empty>移行先の口座がありません。<Link to="/">ホームで追加</Link></Empty></Card></div>
  )

  return (
    <div className="page transfer-page">
      <header className="page-head">
        <div><Link className="back-link" to={`/accounts/${accountId}`}>{detail.name}</Link><h1>口座間移行</h1></div>
      </header>
      {actionError ? <ErrorNote>{actionError}</ErrorNote> : null}
      {result ? (
        <Card>
          <h2>移行しました</h2>
          <dl className="summary-list">
            <div><dt>評価額</dt><dd>{formatMoney(result.valueJpy, 'JPY')}</dd></div>
            <div><dt>移行ID</dt><dd className="mono">{result.id}</dd></div>
            <div><dt>日時</dt><dd>{formatTime(result.createdAt)}</dd></div>
          </dl>
          <div className="ticket-actions"><Button onClick={() => navigate(`/accounts/${resultDestination || frozenInput?.toAccountId || to}`)}>移行先へ</Button></div>
        </Card>
      ) : (
        <>
          <Card>
            <div className="card-head"><h2>移行先</h2></div>
            <Select aria-label="移行先" value={to} onChange={(e) => setTo(e.target.value)}>
              {destinations.map((a) => <option key={a.id} value={a.id}>{a.name} · {a.mode}</option>)}
            </Select>
            <p className="fine-print">未約定の注文・予約がある資産は、関連注文ごと全数量を移行します。部分移行は関連注文がない場合のみです。</p>
          </Card>

          <Card>
            <div className="card-head"><h2>現金</h2></div>
            <div className="inline-form">
              <Select value={currency} onChange={(e) => setCurrency(e.target.value as Currency)}><option value="JPY">円</option><option value="USD">USD</option></Select>
              <Input inputMode="decimal" value={cash} onChange={(e) => setCash(e.target.value)} placeholder="金額" />
            </div>
            <div className="cash-hint">{detail.cash.map((c) => <span key={c.currency}>{c.currency} {formatMoney(c.amount, c.currency)}</span>)}</div>
          </Card>

          <Card>
            <div className="card-head"><h2>現物</h2><span className="muted">{detail.holdings.length}</span></div>
            {detail.holdings.length ? detail.holdings.map((h) => {
              const state = spot[h.instrumentId] ?? { checked: false, quantity: h.quantity }
              return (
                <div className="transfer-row" key={h.id}>
                  <Checkbox checked={state.checked} onChange={(_, data) => setSpot({ ...spot, [h.instrumentId]: { checked: data.checked === true, quantity: state.quantity } })} label={`${h.symbol} ${formatQuantity(h.quantity)}株`} />
                  <Input inputMode="decimal" value={state.quantity} disabled={!state.checked} onChange={(e) => setSpot({ ...spot, [h.instrumentId]: { checked: true, quantity: e.target.value } })} />
                </div>
              )
            }) : <Empty>現物なし</Empty>}
          </Card>

          <Card>
            <div className="card-head"><h2>信用建玉</h2><span className="muted">{detail.marginPositions.length}</span></div>
            {detail.marginPositions.length ? detail.marginPositions.map((p) => {
              const state = margin[p.id] ?? { checked: false, quantity: p.quantity }
              return (
                <div className="transfer-row" key={p.id}>
                  <Checkbox checked={state.checked} onChange={(_, data) => setMargin({ ...margin, [p.id]: { checked: data.checked === true, quantity: state.quantity } })} label={`${p.symbol} ${p.side === 'SHORT' ? '売建' : '買建'} ${formatQuantity(p.quantity)}`} />
                  <Input inputMode="decimal" value={state.quantity} disabled={!state.checked} onChange={(e) => setMargin({ ...margin, [p.id]: { checked: true, quantity: e.target.value } })} />
                </div>
              )
            }) : <Empty>建玉なし</Empty>}
          </Card>

          {activePreview ? (
            <Card>
              <div className="card-head"><h2>移行確認</h2><span className="muted">{formatMoney(activePreview.valueJpy, 'JPY')}</span></div>
              <div className="row-line"><span>移行元</span><strong>{frozenTarget?.fromName ?? frozenInput?.fromAccountId ?? ''}</strong></div>
              <div className="row-line"><span>移行先</span><strong>{frozenTarget?.toName ?? frozenInput?.toAccountId ?? ''}{frozenTarget ? ` · ${frozenTarget.toMode}` : ''}</strong></div>
              {activePreview.items.map((item, i) => (
                <div className="row-line" key={i}>
                  <span>{transferKindLabel(String(item.kind ?? ''))} {String(item.symbol ?? item.instrumentId ?? item.currency ?? '')}</span>
                  <span>{item.quantity ? `${formatQuantity(item.quantity)}` : ''}</span>
                  <span>{formatMoney(item.valueJpy ?? '0', 'JPY')}</span>
                </div>
              ))}
              {activePreview.warnings.map((w, i) => <div className="danger-text" key={i}>{w}</div>)}
              {!activePreview.canSubmit ? <div className="danger-text">この内容では移行できません。</div> : null}
            </Card>
          ) : null}

          <div className="ticket-actions">
            <Button variant="secondary" onClick={() => navigate(`/accounts/${accountId}`)}>戻る</Button>
            {!activePreview ? <Button onClick={() => void previewTransfer()} disabled={busy || !hasAssets || !to}>{busy ? '確認中…' : '確認'}</Button>
              : <Button onClick={() => void commit()} disabled={busy || !activePreview.canSubmit}>{busy ? '移行中…' : '移行する'}</Button>}
          </div>
        </>
      )}
    </div>
  )
}
