import { useEffect, useMemo, useRef, useState } from 'react'
import { commandRejected, orders as ordersApi } from '../api'
import { beginOperation, completeOperation, markOperationFailed, markOperationUnknown, unresolvedOrder, type StoredOperation } from '../operations'
import type { AccountDetail, AccountSummary, Currency, Fill, Instrument, MarginPosition, Mode, Order, OrderEstimate, OrderInput, OrderType, Product, Quote, Side, TIF } from '../types'
import { formatFillAmount, formatMoney, formatNumber, formatPrice, formatQuantity, formatTime, modeLabel, orderIntentLabel, orderTypeLabel, statusLabel, storedOrderDetails, tifLabel } from '../format'
import { Button, Dialog, ErrorNote, Field, Input, Segmented, Select } from './ui'
import { Checkbox } from '@fluentui/react-components'
import { readView, viewKey, writeView } from '../viewStorage'

type Step = 'form' | 'review' | 'retry' | 'done'
type Intent = 'cash-buy' | 'cash-sell' | 'margin-long' | 'margin-short' | 'repay'

function settlementEstimate(estimate: OrderEstimate) {
  if (estimate.product === 'CASH') {
    return {
      label: estimate.side === 'SELL' ? '受取概算' : '支払概算',
      value: estimate.settlementCurrency === 'USD'
        ? formatPrice(estimate.totalNative, 'USD')
        : formatMoney(estimate.totalJpy, 'JPY'),
    }
  }
  return { label: estimate.effect === 'CLOSE' ? '概算精算額（保証金の返還を含む）' : '約定概算', value: formatMoney(estimate.totalJpy, 'JPY') }
}

type Draft = {
  side: Side; product: Product; effect: 'OPEN' | 'CLOSE'; type: OrderType; tif: TIF; validUntil: string
  amount: string; sellAll: boolean; quantity: string; limit: string; stop: string; takeProfit: string
  stopLoss: string; bracket: boolean; settlement: Currency; memo: string; positionId: string
}

const positiveDecimal = (value: string) => /^\d+(?:\.\d+)?$/.test(value) && Number.isFinite(Number(value)) && Number(value) > 0

export function OrderTicket({
  open, onClose, account, detail, instrument, quote, initialSide = 'BUY', initialPositionId, onDone, onViewOrder, viewerId,
}: {
  open: boolean
  onClose: () => void
  account: AccountSummary
  detail: AccountDetail | null
  instrument: Instrument
  quote: Quote | null
  initialSide?: Side
  initialPositionId?: string
  onDone: () => void
  onViewOrder?: (orderId: string) => void
  viewerId?: string
}) {
  const positions = useMemo(
    () => (detail?.marginPositions ?? []).filter((p) => p.instrumentId === instrument.id && p.status === 'OPEN'),
    [detail, instrument.id],
  )
  const holding = detail?.holdings.find((h) => h.instrumentId === instrument.id)
  const [side, setSide] = useState<Side>(initialSide)
  const [product, setProduct] = useState<Product>('CASH')
  const [effect, setEffect] = useState<'OPEN' | 'CLOSE'>('OPEN')
  const [type, setType] = useState<OrderType>('MARKET')
  const [tif, setTif] = useState<TIF>('DAY')
  const [validUntil, setValidUntil] = useState('')
  const [amount, setAmount] = useState('10000')
  const [sellAll, setSellAll] = useState(false)
  const [quantity, setQuantity] = useState('')
  const [limit, setLimit] = useState('')
  const [stop, setStop] = useState('')
  const [takeProfit, setTakeProfit] = useState('')
  const [stopLoss, setStopLoss] = useState('')
  const [bracket, setBracket] = useState(false)
  const [settlement, setSettlement] = useState<Currency>('JPY')
  const [memo, setMemo] = useState('')
  const [positionId, setPositionId] = useState(initialPositionId ?? positions[0]?.id ?? '')
  const [estimate, setEstimate] = useState<OrderEstimate | null>(null)
  const [estimatedInput, setEstimatedInput] = useState<OrderInput | null>(null)
  const [estimateError, setEstimateError] = useState<string | null>(null)
  const [estimating, setEstimating] = useState(false)
  const [estimateAttempt, setEstimateAttempt] = useState(0)
  const amountsBySide = useRef<Partial<Record<Side, Pick<Draft, 'amount' | 'sellAll'>>>>({})
  const [frozen, setFrozen] = useState<{ input: OrderInput; estimate: OrderEstimate } | null>(null)
  const [frozenTarget, setFrozenTarget] = useState<{ accountId: string; accountName: string; mode: Mode; instrumentId: string; symbol: string; name: string } | null>(null)
  const [frozenOp, setFrozenOp] = useState<StoredOperation | null>(null)
  const estimateSeq = useRef(0)
  const [step, setStep] = useState<Step>('form')
  const [submitError, setSubmitError] = useState<string | null>(null)
  const [resultOrder, setResultOrder] = useState<Order | null>(null)
  const [resultFill, setResultFill] = useState<Fill | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const sending = useRef(false)
  const mounted = useRef(true)
  const draftIdentity = JSON.stringify([viewerId, account.id, account.mode, instrument.id, initialSide, initialPositionId])
  const draftKey = viewKey(viewerId, 'order-draft', account.id, account.mode, instrument.id, initialSide, initialPositionId ?? '')
  const [draftLoaded, setDraftLoaded] = useState('')
  useEffect(() => { mounted.current = true; return () => { mounted.current = false } }, [])

  // A confirmation is immutable. If the account/instrument/mode/version
  // changes underneath a review, invalidate it and require a fresh estimate;
  // never rename/retarget the old command to the new identity.
  useEffect(() => {
    if (step !== 'review' || !frozen || !frozenTarget || submitError || submitting) return
    const frozenPositionStillExists = !frozen.input.marginPositionId || positions.some((p) => p.id === frozen.input.marginPositionId)
    if (frozen.input.accountId === account.id && frozen.input.instrumentId === instrument.id &&
        frozen.input.expectedVersion === account.version && frozenTarget.mode === account.mode && frozenPositionStillExists) return
    setStep('form')
    setFrozen(null); setFrozenTarget(null); setFrozenOp(null)
    setEstimate(null); setEstimateError(null)
    setSubmitError('口座が更新されました。再確認してください')
  }, [step, frozen, frozenTarget, submitError, submitting, account.id, account.version, account.mode, instrument.id, positions])

  const accountMode: Mode = account.mode
  const isEasyAccount = accountMode === 'EASY'
  const marginClose = product === 'MARGIN' && effect === 'CLOSE'
  const easy = isEasyAccount && !marginClose
  const repaymentOnly = isEasyAccount && Boolean(initialPositionId)
  const bracketAllowed = effect === 'OPEN' && (side === 'BUY' || (product === 'MARGIN' && side === 'SELL'))
  const selectedPosition: MarginPosition | undefined = positions.find((p) => p.id === positionId)
  const specifiedPositionMissing = Boolean(initialPositionId) && !selectedPosition
  const availableQty = marginClose ? selectedPosition?.sellableQuantity ?? '0' : holding?.sellableQuantity ?? '0'
  useEffect(() => {
    if (marginClose && selectedPosition) setSide(selectedPosition.side === 'SHORT' ? 'BUY' : 'SELL')
  }, [marginClose, selectedPosition?.id, selectedPosition?.side])

  useEffect(() => {
    if (!bracketAllowed && bracket) {
      setBracket(false); setTakeProfit(''); setStopLoss('')
    }
  }, [bracketAllowed, bracket])

  useEffect(() => {
    if (!open) { setDraftLoaded(''); return }
    const position = positions.find((p) => p.id === initialPositionId)
    const baseline: Draft = {
      side: position ? (position.side === 'SHORT' ? 'BUY' : 'SELL') : initialSide,
      product: initialPositionId ? 'MARGIN' : 'CASH',
      effect: initialPositionId || initialSide === 'SELL' ? 'CLOSE' : 'OPEN',
      type: 'MARKET', tif: 'DAY', validUntil: '', amount: initialSide === 'BUY' ? '10000' : '',
      sellAll: false, quantity: position?.sellableQuantity ?? '', limit: '', stop: '', takeProfit: '', stopLoss: '',
      bracket: false, settlement: 'JPY', memo: '', positionId: initialPositionId ?? '',
    }
    const draft = readView(draftKey, baseline)
    amountsBySide.current = {}
    setStep('form')
    setSubmitError(null)
    setResultFill(null)
    setResultOrder(null)
    setSide(draft.side); setProduct(draft.product); setEffect(draft.effect); setType(draft.type); setTif(draft.tif)
    setValidUntil(draft.validUntil); setAmount(draft.amount); setSellAll(draft.sellAll); setQuantity(draft.quantity)
    setLimit(draft.limit); setStop(draft.stop); setTakeProfit(draft.takeProfit); setStopLoss(draft.stopLoss)
    setBracket(draft.bracket); setSettlement(draft.settlement); setMemo(draft.memo); setPositionId(draft.positionId)
    setFrozen(null); setFrozenTarget(null); setFrozenOp(null)
    setEstimate(null); setEstimatedInput(null); setEstimateError(null); setEstimating(false)
    setDraftLoaded(draftIdentity)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, draftIdentity])

  useEffect(() => {
    if (!open || step !== 'form' || draftLoaded !== draftIdentity) return
    writeView(draftKey, { side, product, effect, type, tif, validUntil, amount, sellAll, quantity, limit, stop,
      takeProfit, stopLoss, bracket, settlement, memo, positionId } satisfies Draft)
  }, [open, step, draftLoaded, draftIdentity, draftKey, side, product, effect, type, tif, validUntil,
    amount, sellAll, quantity, limit, stop, takeProfit, stopLoss, bracket, settlement, memo, positionId])

  const chooseSide = (next: Side) => {
    if (side === next) return
    amountsBySide.current[side] = { amount, sellAll }
    const nextDraft = amountsBySide.current[next]
    setSide(next)
    setEffect(next === 'SELL' ? 'CLOSE' : 'OPEN')
    setSellAll(nextDraft?.sellAll ?? false)
    setAmount(nextDraft?.amount ?? (next === 'BUY' ? '10000' : ''))
  }
  const intent: Intent = product === 'CASH' ? (side === 'BUY' ? 'cash-buy' : 'cash-sell')
    : effect === 'CLOSE' ? 'repay' : side === 'BUY' ? 'margin-long' : 'margin-short'
  const chooseIntent = (next: Intent) => {
    const repay = next === 'repay'
    const cash = next === 'cash-buy' || next === 'cash-sell'
    const nextPosition = repay ? positions.find((position) => position.id === positionId) ?? positions[0] : undefined
    setSide(repay ? (nextPosition?.side === 'SHORT' ? 'BUY' : 'SELL') : next === 'cash-sell' || next === 'margin-short' ? 'SELL' : 'BUY')
    setProduct(cash ? 'CASH' : 'MARGIN')
    setEffect(repay || next === 'cash-sell' ? 'CLOSE' : 'OPEN')
    setPositionId(nextPosition?.id ?? '')
    setQuantity(nextPosition?.sellableQuantity ?? '')
    setType('MARKET')
    setLimit(''); setStop(''); setSellAll(false)
  }

  const input: OrderInput = useMemo(() => {
    const base: OrderInput = {
      accountId: account.id,
      instrumentId: instrument.id,
      side,
      product: easy ? 'CASH' : product,
      effect: easy ? (side === 'SELL' ? 'CLOSE' : 'OPEN') : effect,
      type: easy ? 'easy' : type,
      tif,
      settlementCurrency: instrument.currency === 'USD' ? settlement : 'JPY',
      memo: memo.trim() || undefined,
      expectedVersion: account.version,
    }
    if (easy) {
      if (side === 'BUY') base.amountJpy = amount
      else if (sellAll) base.sellAll = true
      else base.amountJpy = amount
      return base
    }
    base.quantity = quantity
    if (tif === 'GTD' && Number.isFinite(Date.parse(validUntil))) base.validUntil = new Date(validUntil).toISOString()
    if (marginClose) base.marginPositionId = selectedPosition?.id
    if (type === 'LIMIT' || type === 'OCO') base.limitPrice = limit
    if (type === 'STOP' || type === 'OCO') base.stopPrice = stop
    if (bracketAllowed && bracket) {
      if (takeProfit) base.takeProfitPrice = takeProfit
      if (stopLoss) base.stopLossPrice = stopLoss
    }
    return base
  }, [account, instrument, side, product, effect, type, tif, validUntil, easy, amount, sellAll, quantity, limit, stop, bracket, bracketAllowed, takeProfit, stopLoss, settlement, memo, marginClose, selectedPosition])

  const formProblem = (() => {
    if (easy) {
      if (side === 'SELL' && sellAll) return null
      if (!positiveDecimal(amount) || Number(amount) < 1000) return '1,000円以上を入力'
      return null
    }
    if ((marginClose || initialPositionId) && !selectedPosition) return '返済する建玉を選択'
    if (!positiveDecimal(quantity)) return '数量を入力'
    if ((type === 'LIMIT' || type === 'OCO') && !positiveDecimal(limit)) return '指値を入力'
    if ((type === 'STOP' || type === 'OCO') && !positiveDecimal(stop)) return '逆指値を入力'
    if (tif === 'GTD' && !(Date.parse(validUntil) > Date.now())) return '将来の期限を指定'
    if (bracketAllowed && bracket && ((!takeProfit && !stopLoss) || (takeProfit && !positiveDecimal(takeProfit)) || (stopLoss && !positiveDecimal(stopLoss)))) return '利益確定か損切りの価格を入力'
    return null
  })()
  const inputSignature = JSON.stringify(input)
  const previous = useMemo(() => open ? unresolvedOrder(input) : undefined, [input, open, step, submitError])

  useEffect(() => {
    setEstimating(false)
    setEstimateError(null)
    if (!open || step !== 'form' || formProblem || previous || draftLoaded !== draftIdentity) return
    const controller = new AbortController()
    const seq = ++estimateSeq.current
    const timer = window.setTimeout(() => {
      setEstimating(true)
      setEstimateError(null)
      ordersApi.estimate(input, controller.signal)
        .then((e) => {
          if (controller.signal.aborted || seq !== estimateSeq.current) return
          setEstimate(e); setEstimatedInput(input)
        })
        .catch((err: unknown) => {
          if (controller.signal.aborted || seq !== estimateSeq.current) return
          setEstimate(null); setEstimatedInput(null)
          setEstimateError(err instanceof Error ? err.message : '見積できません')
        })
        .finally(() => { if (!controller.signal.aborted && seq === estimateSeq.current) setEstimating(false) })
    }, 280)
    return () => { controller.abort(); window.clearTimeout(timer) }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, step, formProblem, previous?.id, draftLoaded, draftIdentity, inputSignature, estimateAttempt])

  const changeForm = () => {
    setStep('form'); setEstimate(null); setFrozen(null); setFrozenTarget(null); setFrozenOp(null); setSubmitError(null)
  }

  const retryCommand = step === 'retry' ? frozenOp?.payload as OrderInput | undefined : undefined
  const currentEstimate = draftLoaded === draftIdentity && estimate && estimatedInput &&
    JSON.stringify(estimatedInput) === inputSignature &&
    estimate.accountId === account.id && estimate.instrumentId === instrument.id ? estimate : null
  const estimateFresh = Boolean(currentEstimate?.canSubmit && !formProblem && !estimateError)
  const indicative = currentEstimate ? settlementEstimate(currentEstimate) : null
  const filledAmount = resultFill ? formatFillAmount(resultFill) : null
  const confirmedAmount = frozen ? settlementEstimate(frozen.estimate) : null

  const review = () => {
    if (!estimateFresh || !estimate || !estimatedInput || previous) return
    // Easy orders fill at the confirmed price; the server rejects the
    // command with PRICE_CHANGED instead of silently using a newer quote.
    const command: OrderInput = estimatedInput.type === 'easy'
      ? { ...estimatedInput, expectedPrice: estimate.price,
        ...(estimate.currency === 'USD' && estimate.fxRate ? { expectedFxRate: estimate.fxRate } : {}) }
      : estimatedInput
    setFrozen({ input: command, estimate })
    setFrozenTarget({ accountId: account.id, accountName: account.name, mode: account.mode, instrumentId: instrument.id,
      symbol: instrument.localSymbol, name: instrument.name })
    setFrozenOp(null)
    setStep('review')
    setSubmitError(null)
  }

  const send = async (op: StoredOperation) => {
    if (sending.current || !open || op.owner !== account.id) return
    const command = op.payload as OrderInput
    if (command.accountId !== account.id || command.instrumentId !== instrument.id) return
    sending.current = true
    setFrozenOp(op)
    const key = op.key
    const draftAtSubmit = JSON.stringify(readView(draftKey, null))
    setSubmitting(true)
    setSubmitError(null)
    try {
      const response = command.type === 'easy' ? await ordersApi.easy(command, key) : await ordersApi.place(command, key)
      const fill = response.fill ?? response.fills?.[0] ?? null
      const candidates = response.orders ?? (response.order ? [response.order] : [])
      const order = candidates.find((entry) => entry.id === fill?.orderId)
        ?? candidates.find((entry) => entry.status === 'FILLED')
        ?? response.order ?? candidates[0] ?? null
      completeOperation(op)
      if (JSON.stringify(readView(draftKey, null)) === draftAtSubmit) writeView(draftKey, null)
      if (!mounted.current) return
      setResultOrder(order)
      setResultFill(fill)
      setStep('done')
      onDone()
    } catch (err) {
      const message = err instanceof Error ? err.message : '注文できません'
      if (commandRejected(err)) {
        markOperationFailed(op, message)
        if (mounted.current) changeForm()
      } else {
        markOperationUnknown(op)
      }
      if (mounted.current) setSubmitError(message)
    } finally {
      sending.current = false
      if (mounted.current) setSubmitting(false)
    }
  }

  const submit = () => {
    if (!frozen?.estimate.canSubmit || sending.current) return
    const command = frozen.input
    const pending = unresolvedOrder(command)
    if (!frozenOp && pending) {
      setStep('form')
      return
    }
    void send(frozenOp ?? pending ?? beginOperation('order', command.accountId, command, command.expectedVersion))
  }

  const close = () => {
    if (sending.current) return
    setStep('form'); setEstimate(null); setFrozen(null); setFrozenTarget(null); setFrozenOp(null); setSubmitError(null); onClose()
  }

  return (
    <Dialog open={open} onClose={close} title={step === 'review' ? '注文確認' : step === 'retry' ? '未確認の注文' : step === 'done' ? '注文結果' : '注文'} wide={!easy} busy={submitting}>
      {step === 'form' ? (
        <div className="order-ticket">
          <div className="ticket-head">
            <div className="ticket-instrument">
              <strong>{instrument.name}</strong>
              <span className="muted">{instrument.localSymbol}</span>
            </div>
            <div className="quote-inline">
              {quote ? <strong>{formatPrice(quote.price, quote.currency)}</strong> : null}
            </div>
          </div>
          <div className="review-account">
            <span className="muted">口座</span><strong>{account.name}</strong><span className="badge">{modeLabel(accountMode)}</span>
          </div>
          {easy ? <Segmented value={side} onChange={chooseSide} options={[{ value: 'BUY', label: '買う' }, { value: 'SELL', label: '売る' }]} /> : null}
          {specifiedPositionMissing ? <ErrorNote>指定した返済建玉を確認できません。銘柄画面から返済する建玉を選び直してください。</ErrorNote> : null}
          {easy ? (
            <div className="form-grid">
              <Field label={side === 'BUY' ? '金額（円）' : '売却額（円）'}>
                <Input inputMode="decimal" value={sellAll ? '' : amount} disabled={side === 'SELL' && sellAll}
                  onChange={(e) => { setAmount(e.target.value); setSellAll(false) }} placeholder="10000" />
              </Field>
              {side === 'SELL' ? (
                <Checkbox checked={sellAll} onChange={(_, data) => setSellAll(data.checked === true)} label="全部売る" />
              ) : null}
              {instrument.currency === 'USD' ? (
                <Field label="決済">
                  <Select aria-label="決済" value={settlement} onChange={(e) => setSettlement(e.target.value as Currency)}>
                    <option value="JPY">円</option><option value="USD">USD</option>
                  </Select>
                </Field>
              ) : null}
            </div>
          ) : (
            <div className="form-grid">
              {!repaymentOnly ? <Field label="売買">
                <Select aria-label="売買" value={intent} onChange={(event) => chooseIntent(event.target.value as Intent)}>
                  <option value="cash-buy">現物買い</option><option value="cash-sell">現物売り</option>
                  <option value="margin-long">買建</option><option value="margin-short">売建</option>
                  <option value="repay" disabled={positions.length === 0}>返済</option>
                </Select>
              </Field> : <div className="inline-note">信用返済</div>}
              {instrument.currency === 'USD' ? <Field label="決済">
                <Select value={settlement} onChange={(e) => setSettlement(e.target.value as Currency)}>
                  <option value="JPY">円</option><option value="USD">USD</option>
                </Select>
              </Field> : null}
              {marginClose ? (
                <Field label="返済建玉">
                  <Select value={selectedPosition?.id ?? ''} onChange={(e) => { setPositionId(e.target.value); const p = positions.find((x) => x.id === e.target.value); if (p) setQuantity(p.sellableQuantity) }}>
                    {positions.map((p) => <option key={p.id} value={p.id}>{p.side === 'SHORT' ? '売建' : '買建'} {formatQuantity(p.quantity)} @ {formatNumber(p.entryPrice)}</option>)}
                  </Select>
                </Field>
              ) : null}
              <Field label="数量" hint={marginClose ? `返済可能 ${formatQuantity(availableQty)}` : product === 'CASH' && side === 'SELL' ? `売却可能 ${formatQuantity(availableQty)}` : undefined}>
                <Input inputMode="decimal" value={quantity} onChange={(e) => setQuantity(e.target.value)} placeholder={instrument.market === 'JP' ? '100' : '1'} />
              </Field>
              <Field label="注文方法">
                <Select value={type} onChange={(e) => setType(e.target.value as OrderType)}>
                  <option value="MARKET">成行</option><option value="LIMIT">指値</option><option value="STOP">逆指値</option>
                  {effect === 'CLOSE' ? <option value="OCO">OCO</option> : null}
                </Select>
              </Field>
              <Field label="期間">
                <Select value={tif} onChange={(e) => setTif(e.target.value as TIF)}>
                  <option value="DAY">当日</option><option value="GTC">無期限</option><option value="GTD">日時指定</option>
                </Select>
              </Field>
              {tif === 'GTD' ? <Field label="期限"><Input type="datetime-local" value={validUntil} onChange={(e) => setValidUntil(e.target.value)} /></Field> : null}
              {type === 'LIMIT' || type === 'OCO' ? <Field label="指値"><Input inputMode="decimal" value={limit} onChange={(e) => setLimit(e.target.value)} /></Field> : null}
              {type === 'STOP' || type === 'OCO' ? <Field label="逆指値"><Input inputMode="decimal" value={stop} onChange={(e) => setStop(e.target.value)} /></Field> : null}
              {bracketAllowed ? (
                <>
                  <Checkbox checked={bracket} onChange={(_, data) => setBracket(data.checked === true)} label="出口を予約" />
                  {bracket ? <>
                    <Field label="利益確定"><Input inputMode="decimal" value={takeProfit} onChange={(e) => setTakeProfit(e.target.value)} /></Field>
                    <Field label="損切り"><Input inputMode="decimal" value={stopLoss} onChange={(e) => setStopLoss(e.target.value)} /></Field>
                  </> : null}
                </>
              ) : null}
            </div>
          )}
          <details className="ticket-memo" open={memo ? true : undefined}>
            <summary>メモを追加</summary>
            <Input aria-label="注文メモ" value={memo} onChange={(e) => setMemo(e.target.value)} maxLength={140} />
          </details>
          {submitError ? <ErrorNote>{submitError}</ErrorNote> : null}
          <div className="ticket-actions">
            <div className="ticket-status" role="status">
              {previous ? null : formProblem ? formProblem
                : estimateError ? <span className="danger-text">{estimateError}</span>
                  : !currentEstimate || estimating ? '見積中…'
                    : !currentEstimate.canSubmit ? <span className="danger-text">{currentEstimate.reasons[0] || 'この条件では注文できません'}</span>
                      : <><strong className="ticket-quantity">{formatQuantity(currentEstimate.quantity)}株</strong><span>{indicative?.label} {indicative?.value}</span></>}
            </div>
            {previous ? <Button onClick={() => { setFrozenOp(previous); setStep('retry'); setSubmitError(null) }}>
              前の注文を確認
            </Button> : estimateError ? <Button onClick={() => setEstimateAttempt((n) => n + 1)}>再見積</Button>
              : <Button onClick={review} disabled={!estimateFresh || estimating || submitting}>確認へ</Button>}
          </div>
        </div>
      ) : null}

      {step === 'review' && frozen ? (
        <div className="review">
          <div className="review-account">
            <span className="muted">口座</span><strong>{frozenTarget?.accountName ?? account.name}</strong><span className="badge">{modeLabel(frozenTarget?.mode ?? accountMode)}</span>
          </div>
          <dl className="summary-list review-list">
            <div><dt>銘柄</dt><dd>{frozenTarget?.symbol ?? instrument.localSymbol} {frozenTarget?.name ?? instrument.name}</dd></div>
            <div><dt>売買</dt><dd>{orderIntentLabel(frozen.estimate.product, frozen.estimate.side, frozen.input.effect ?? frozen.estimate.effect)}{frozen.input.type !== 'easy' ? ` · ${orderTypeLabel(frozen.estimate.type)}` : ''}</dd></div>
            <div><dt>受付</dt><dd>{frozen.input.type === 'easy'
              ? '表示価格で即時'
              : !frozen.estimate.marketOpen
                ? (frozen.estimate.type === 'MARKET'
                  ? `次の取引に予約${frozen.estimate.nextOpen ? `（${formatTime(frozen.estimate.nextOpen)}）` : ''}`
                  : '次の取引に予約（条件成立時）')
                : (frozen.estimate.type === 'MARKET' ? '取引時間内に成行' : '条件成立時に約定')}</dd></div>
            {frozen.input.type !== 'easy' ? <div><dt>期間</dt><dd>{tifLabel(frozen.input.tif)}</dd></div> : null}
            {frozen.input.tif === 'GTD' && frozen.input.validUntil ? <div><dt>期限</dt><dd>{formatTime(frozen.input.validUntil)}</dd></div> : null}
            <div><dt>価格</dt><dd>{formatPrice(frozen.estimate.price, frozen.estimate.currency)} <span className="muted">{frozen.estimate.priceTime ? formatTime(frozen.estimate.priceTime) : ''}</span></dd></div>
            {frozen.input.limitPrice ? <div><dt>指値</dt><dd>{formatPrice(frozen.input.limitPrice, frozen.estimate.currency)}</dd></div> : null}
            {frozen.input.stopPrice ? <div><dt>逆指値</dt><dd>{formatPrice(frozen.input.stopPrice, frozen.estimate.currency)}</dd></div> : null}
            {frozen.input.takeProfitPrice ? <div><dt>利益確定</dt><dd>{formatPrice(frozen.input.takeProfitPrice, frozen.estimate.currency)}</dd></div> : null}
            {frozen.input.stopLossPrice ? <div><dt>損切り</dt><dd>{formatPrice(frozen.input.stopLossPrice, frozen.estimate.currency)}</dd></div> : null}
            <div><dt>数量</dt><dd>{formatQuantity(frozen.estimate.quantity)}株</dd></div>
            {frozen.estimate.currency !== 'JPY' ? <div><dt>決済</dt><dd>{frozen.estimate.settlementCurrency}</dd></div> : null}
            <div><dt>手数料</dt><dd>{formatMoney(frozen.estimate.feesNative, frozen.estimate.currency)}</dd></div>
            {frozen.input.type !== 'easy' ? <div><dt>必要資金</dt><dd>{formatMoney(frozen.estimate.requiredCash, frozen.estimate.reservationCurrency)}</dd></div> : null}
            {frozen.estimate.marginDepositJpy && frozen.estimate.marginDepositJpy !== '0' ? <div><dt>保証金</dt><dd>{formatMoney(frozen.estimate.marginDepositJpy, 'JPY')}</dd></div> : null}
            <div className="summary-total"><dt>{confirmedAmount?.label}</dt><dd>{confirmedAmount?.value}</dd></div>
            {frozen.input.memo ? <div><dt>メモ</dt><dd>{frozen.input.memo}</dd></div> : null}
          </dl>
          {submitError ? <ErrorNote>{submitError}</ErrorNote> : null}
          {frozenOp ? <p className="muted">未受付の場合は注文が実行されます。</p> : null}
          <div className="ticket-actions">
            <Button variant="secondary" onClick={changeForm} disabled={submitting}>戻る</Button>
            <Button onClick={submit} disabled={submitting}>{submitting ? '送信中…' : frozenOp ? '同じ注文を再送' : frozen.input.side === 'SELL' ? '売り注文を確定' : '買い注文を確定'}</Button>
          </div>
        </div>
      ) : null}

      {retryCommand && frozenOp ? (
        <div className="review">
          <p>{account.name} · {instrument.localSymbol}</p>
          <dl className="summary-list">
            {storedOrderDetails(retryCommand).map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}
          </dl>
          <p className="muted">未受付の場合は注文が実行されます。</p>
          {submitError ? <ErrorNote>{submitError}</ErrorNote> : null}
          <div className="ticket-actions">
            <Button variant="secondary" onClick={changeForm} disabled={submitting}>戻る</Button>
            <Button onClick={() => void send(frozenOp)} disabled={submitting}>{submitting ? '送信中…' : '同じ注文を再送'}</Button>
          </div>
        </div>
      ) : null}

      {step === 'done' ? (
        <div className="done">
          <h3>{resultOrder?.status === 'FILLED' ? '約定しました' : resultOrder ? statusLabel(resultOrder.status) : '受け付けました'}</h3>
          <dl className="summary-list">
            {resultOrder ? <>
              <div><dt>数量</dt><dd>{formatQuantity(resultOrder.status === 'FILLED' ? resultOrder.filledQuantity : resultOrder.quantity)}株</dd></div>
            </> : null}
            {resultFill ? <>
              <div><dt>約定価格</dt><dd>{formatPrice(resultFill.price, resultFill.currency)}</dd></div>
              <div><dt>{filledAmount?.label}</dt><dd>{filledAmount?.value}</dd></div>
            </> : null}
          </dl>
          <div className="ticket-actions">
            <Button variant="secondary" onClick={close}>閉じる</Button>
            {resultOrder && onViewOrder ? <Button onClick={() => onViewOrder(resultOrder.id)}>注文詳細</Button> : null}
          </div>
        </div>
      ) : null}
    </Dialog>
  )
}
