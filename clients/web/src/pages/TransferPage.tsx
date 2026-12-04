import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { accounts as accountsApi, transfers as transfersApi } from '../api'
import { beginTransferOperation, completeOperation } from '../operations'
import { settleFailedOperation } from '../retryOperation'
import { formatMoney, formatQuantity, formatTime, modeLabel } from '../format'
import { useApp } from '../state'
import type { Currency, TransferInput, TransferPreview, TransferResult } from '../types'
import { Button, Empty, ErrorNote, Input, PageHeader, Section, Select, Spinner, useResource } from '../components/ui'
import { Checkbox } from '@fluentui/react-components'
import { readView, viewKey, writeView } from '../viewStorage'

type AssetSelection = Record<string, { checked: boolean; quantity: string }>
type TransferDraft = { to: string; cash: string; currency: Currency; spot: AssetSelection; margin: AssetSelection }

function transferKindLabel(kind: string): string {
  const map: Record<string, string> = { CASH: '現金', SPOT: '現物', MARGIN: '信用', POSITION: '建玉' }
  return map[kind] ?? kind
}

export function TransferPage() {
  const { accountId = '' } = useParams()
  const { user } = useApp()
  return <TransferDetails key={JSON.stringify([user?.id, accountId])} accountId={accountId} userId={user?.id} />
}

function TransferDetails({ accountId, userId }: { accountId: string; userId?: string }) {
  const navigate = useNavigate()
  const { accounts, refreshAccounts, showToast } = useApp()
  const { data: detail, loading, error } = useResource(() => accountsApi.get(accountId), [accountId])
  const destinations = accounts.filter((a) => a.id !== accountId)
  const draftKey = viewKey(userId, 'transfer-draft', accountId)
  const [initial] = useState(() => readView<TransferDraft>(draftKey, { to: '', cash: '', currency: 'JPY', spot: {}, margin: {} }))
  const [to, setTo] = useState(initial.to || destinations[0]?.id || '')
  const [cash, setCash] = useState(initial.cash)
  const [currency, setCurrency] = useState<Currency>(initial.currency)
  const [spot, setSpot] = useState<AssetSelection>(initial.spot)
  const [margin, setMargin] = useState<AssetSelection>(initial.margin)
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
    if (!result) writeView(draftKey, { to, cash, currency, spot, margin } satisfies TransferDraft)
  }, [draftKey, to, cash, currency, spot, margin, result])

  const input: TransferInput = useMemo(() => ({
    fromAccountId: accountId,
    toAccountId: to,
    cash: cash && Number(cash) > 0 ? [{ currency, amount: cash }] : [],
    spot: Object.entries(spot).filter(([, v]) => v.checked).map(([instrumentId, v]) => ({ instrumentId, quantity: v.quantity })),
    margin: Object.entries(margin).filter(([, v]) => v.checked).map(([positionId, v]) => ({ positionId, quantity: v.quantity })),
    note: '',
  }), [accountId, to, cash, currency, spot, margin])

  const hasAssets = input.cash.length + input.spot.length + input.margin.length > 0
  const staleAssets = !!detail && (input.spot.some((item) => !detail.holdings.some((holding) => holding.instrumentId === item.instrumentId)) ||
    input.margin.some((item) => !detail.marginPositions.some((position) => position.id === item.positionId && position.status === 'OPEN')))
  useEffect(() => {
    if (to && accounts.some((a) => a.id === to) && to !== accountId) return
    setTo(accounts.find((a) => a.id !== accountId)?.id ?? '')
  }, [accountId, accounts, to])
  const validationError = (snapshot: TransferInput): string | null => {
    if (!snapshot.toAccountId || snapshot.toAccountId === snapshot.fromAccountId) return '移行先の口座を選択してください'
    if (staleAssets) return '移行する資産を選び直してください'
    if (cash.trim() && (!Number.isFinite(Number(cash)) || Number(cash) <= 0)) return '現金の金額は0より大きい値を入力してください'
    if (snapshot.spot.some((x) => !Number.isFinite(Number(x.quantity)) || Number(x.quantity) <= 0)) return '現物の移行株数を確認してください'
    if (snapshot.margin.some((x) => !Number.isFinite(Number(x.quantity)) || Number(x.quantity) <= 0)) return '信用建玉の移行数量を確認してください'
    if (!snapshot.cash.length && !snapshot.spot.length && !snapshot.margin.length) return '移行する資産を選択してください'
    return null
  }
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
    const problem = validationError(snapshot)
    if (problem) { setActionError(problem); return }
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
    const problem = validationError(command)
    if (problem) { setActionError(problem); return }
    const destinationId = command.toAccountId
    setBusy(true); setActionError(null)
    const op = beginTransferOperation(command.fromAccountId, command)
    const draftAtSubmit = JSON.stringify(readView(draftKey, null))
    try {
      const r = await transfersApi.commit(command, op.key)
      completeOperation(op)
      if (JSON.stringify(readView(draftKey, null)) === draftAtSubmit) writeView(draftKey, null)
      setResultDestination(destinationId)
      setResult(r); setPreview(null); setPreviewSignature(null); setFrozenInput(null); setFrozenTarget(null); showToast('移行しました'); void refreshAccounts()
    } catch (err) {
      settleFailedOperation(op, err)
      setActionError(err instanceof Error ? err.message : '移行できません')
    }
    finally { setBusy(false) }
  }

  if (loading && !detail) return <Spinner />
  if (error && !detail) return <ErrorNote>{error}</ErrorNote>
  if (!detail) return null

  if (!destinations.length) return (
    <div className="page"><PageHeader back={{ to: `/accounts/${accountId}`, label: detail.name }} title="口座間移行" />
      <section className="card"><Empty>移行先の口座がありません。<Link className="text-link" to="/">ホームで口座を追加</Link></Empty></section></div>
  )

  return (
    <div className="page transfer-page">
      <PageHeader back={{ to: `/accounts/${accountId}`, label: detail.name }} title="口座間移行" meta={<span>現金・現物・信用建玉を別の口座へ移します（評価額で引き継ぎ）</span>} />
      {actionError ? <ErrorNote>{actionError}</ErrorNote> : null}
      {result ? (
        <Section title="移行しました" label="移行結果">
          <dl className="summary-list">
            <div><dt>評価額</dt><dd>{formatMoney(result.valueJpy, 'JPY')}</dd></div>
            <div><dt>日時</dt><dd>{formatTime(result.createdAt)}</dd></div>
          </dl>
          <div className="ticket-actions"><Button onClick={() => navigate(`/accounts/${resultDestination || frozenInput?.toAccountId || to}`)}>移行先へ</Button></div>
        </Section>
      ) : (
        <div className="grid grid-main-side">
          <div className="stack">
            <Section title="移行先" label="移行先">
              <Select aria-label="移行先" value={to} onChange={(e) => setTo(e.target.value)}>
                {destinations.map((a) => <option key={a.id} value={a.id}>{a.name} · {modeLabel(a.mode)}</option>)}
              </Select>
              {staleAssets ? <ErrorNote>保有が更新されました。<Button variant="ghost" onClick={() => { setSpot({}); setMargin({}) }}>資産を選び直す</Button></ErrorNote> : null}
            </Section>
            <Section title="現金" label="現金" meta={detail.cash.map((c) => `${c.currency === 'JPY' ? '円' : 'USD'} ${formatMoney(c.amount, c.currency)}`).join(' · ')}>
              <div className="inline-form" style={{ maxWidth: 420 }}>
                <Input inputMode="decimal" value={cash} onChange={(e) => setCash(e.target.value)} placeholder="金額" aria-label="移行する金額" />
                <Select aria-label="通貨" value={currency} onChange={(e) => setCurrency(e.target.value as Currency)}><option value="JPY">円</option><option value="USD">USD</option></Select>
              </div>
            </Section>
            <Section title="現物" meta={`${detail.holdings.length}銘柄`} label="現物">
              {detail.holdings.length ? <div>{detail.holdings.map((h) => {
                const state = spot[h.instrumentId] ?? { checked: false, quantity: h.quantity }
                return (
                  <div className="transfer-row" key={h.id}>
                    <Checkbox checked={state.checked} onChange={(_, data) => setSpot({ ...spot, [h.instrumentId]: { checked: data.checked === true, quantity: state.quantity } })} label={`${h.name || h.symbol}（${h.symbol}） ${formatQuantity(h.quantity)}株`} />
                    <Input inputMode="decimal" aria-label={`${h.symbol} 移行株数`} value={state.quantity} disabled={!state.checked} onChange={(e) => setSpot({ ...spot, [h.instrumentId]: { checked: true, quantity: e.target.value } })} />
                  </div>
                )
              })}</div> : <span className="muted">現物はありません</span>}
            </Section>
            <Section title="信用建玉" meta={`${detail.marginPositions.length}`} label="信用建玉">
              {detail.marginPositions.length ? <div>{detail.marginPositions.map((p) => {
                const state = margin[p.id] ?? { checked: false, quantity: p.quantity }
                return (
                  <div className="transfer-row" key={p.id}>
                    <Checkbox checked={state.checked} onChange={(_, data) => setMargin({ ...margin, [p.id]: { checked: data.checked === true, quantity: state.quantity } })} label={`${p.name || p.symbol} ${p.side === 'SHORT' ? '売建' : '買建'} ${formatQuantity(p.quantity)}`} />
                    <Input inputMode="decimal" aria-label={`${p.symbol} 移行数量`} value={state.quantity} disabled={!state.checked} onChange={(e) => setMargin({ ...margin, [p.id]: { checked: true, quantity: e.target.value } })} />
                  </div>
                )
              })}</div> : <span className="muted">建玉はありません</span>}
            </Section>
          </div>
          <div className="stack">
            {activePreview ? (
              <Section title="移行確認" meta={formatMoney(activePreview.valueJpy, 'JPY')} label="移行確認">
                <dl className="summary-list">
                  <div><dt>移行元</dt><dd>{frozenTarget?.fromName ?? frozenInput?.fromAccountId ?? ''}</dd></div>
                  <div><dt>移行先</dt><dd><strong>{frozenTarget?.toName ?? frozenInput?.toAccountId ?? ''}{frozenTarget ? ` · ${frozenTarget.toMode}` : ''}</strong></dd></div>
                  {activePreview.items.map((item, i) => (
                    <div key={i}>
                      <dt>{transferKindLabel(item.kind)} {item.symbol ?? item.instrumentId ?? ''}{item.side ? (item.side === 'SHORT' ? ' 売建' : ' 買建') : ''}</dt>
                      <dd>{item.kind === 'CASH' ? formatMoney(item.amount, item.currency === 'USD' ? 'USD' : 'JPY') :
                        `${formatQuantity(item.quantity)}株${item.entryPrice ? ` · 建値 ${formatMoney(item.entryPrice, item.currency === 'USD' ? 'USD' : 'JPY')}` : ''}`}
                        <span className="cell-sub">{formatMoney(item.valueJpy ?? '0', 'JPY')}</span></dd>
                    </div>
                  ))}
                </dl>
                {activePreview.warnings.map((w, i) => <div className="danger-text" key={i}>{w}</div>)}
                {!activePreview.canSubmit ? <div className="danger-text">この内容では移行できません。</div> : null}
              </Section>
            ) : <Section title="確認" label="確認"><span className="muted">移行先と資産を選んで「確認」を押すと、評価額と内訳を表示します。</span></Section>}
            <div className="ticket-actions" style={{ marginTop: 0 }}>
              <Button variant="secondary" onClick={() => navigate(`/accounts/${accountId}`)}>戻る</Button>
              {!activePreview ? <Button onClick={() => void previewTransfer()} disabled={busy || !hasAssets || !to}>{busy ? '確認中…' : '確認'}</Button>
                : <Button onClick={() => void commit()} disabled={busy || !activePreview.canSubmit}>{busy ? '移行中…' : '移行する'}</Button>}
            </div>
          </div>
        </div>
      )}
    </div>
  )
}
