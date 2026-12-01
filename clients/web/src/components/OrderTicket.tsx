import { useEffect, useMemo, useRef, useState } from 'react'
import { ApiError, orders as ordersApi } from '../api'
import { beginOperation, completeOperation, markOperationUnknown, type StoredOperation } from '../operations'
import type { AccountDetail, AccountSummary, Currency, Fill, Instrument, MarginPosition, Mode, Order, OrderEstimate, OrderInput, OrderType, Product, Quote, Side, TIF } from '../types'
import { effectLabel, formatMoney, formatNumber, formatQuantity, formatTime, modeLabel, orderTypeLabel, productLabel, sideLabel, statusLabel, tifLabel } from '../format'
import { Button, Dialog, ErrorNote, Field, Input, Segmented, Select } from './ui'
import { Checkbox } from '@fluentui/react-components'

type Step = 'form' | 'review' | 'done'

export function OrderTicket({
  open, onClose, account, detail, instrument, quote, initialSide = 'BUY', initialPositionId, onDone,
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
  const [settlement, setSettlement] = useState<Currency>(instrument.currency === 'USD' ? 'JPY' : 'JPY')
  const [memo, setMemo] = useState('')
  const [positionId, setPositionId] = useState(initialPositionId ?? positions[0]?.id ?? '')
  const [estimate, setEstimate] = useState<OrderEstimate | null>(null)
  const [estimatedInput, setEstimatedInput] = useState<OrderInput | null>(null)
  const [estimateError, setEstimateError] = useState<string | null>(null)
  const [estimating, setEstimating] = useState(false)
  const [frozen, setFrozen] = useState<{ input: OrderInput; estimate: OrderEstimate } | null>(null)
  const [frozenTarget, setFrozenTarget] = useState<{ accountId: string; accountName: string; mode: Mode; instrumentId: string; symbol: string; name: string } | null>(null)
  const [frozenOp, setFrozenOp] = useState<StoredOperation | null>(null)
  const estimateSeq = useRef(0)
  const [step, setStep] = useState<Step>('form')
  const [submitError, setSubmitError] = useState<string | null>(null)
  const [resultOrder, setResultOrder] = useState<Order | null>(null)
  const [resultFill, setResultFill] = useState<Fill | null>(null)
  const [submitting, setSubmitting] = useState(false)

  // A confirmation is immutable. If the account/instrument/mode/version
  // changes underneath a review, invalidate it and require a fresh estimate;
  // never rename/retarget the old command to the new identity.
  useEffect(() => {
    if (step !== 'review' || !frozen || !frozenTarget || submitError) return
    if (frozen.input.accountId === account.id && frozen.input.instrumentId === instrument.id &&
        frozen.input.expectedVersion === account.version && frozenTarget.mode === account.mode) return
    setStep('form')
    setFrozen(null); setFrozenTarget(null); setFrozenOp(null)
    setEstimate(null); setEstimateError(null)
  }, [step, frozen, frozenTarget, submitError, account.id, account.version, account.mode, instrument.id])

  const accountMode: Mode = account.mode
  const isEasyAccount = accountMode === 'EASY'
  const marginClose = product === 'MARGIN' && effect === 'CLOSE'
  const easy = isEasyAccount && !marginClose
  const selectedPosition: MarginPosition | undefined = positions.find((p) => p.id === positionId) ?? positions[0]
  const availableQty = marginClose ? selectedPosition?.sellableQuantity ?? '0' : holding?.sellableQuantity ?? '0'
	useEffect(() => {
		if (marginClose && selectedPosition) setSide(selectedPosition.side === 'SHORT' ? 'BUY' : 'SELL')
	}, [marginClose, selectedPosition?.id, selectedPosition?.side])

  useEffect(() => {
    if (!open) return
    setStep('form')
    setSubmitError(null)
    setResultFill(null)
    setResultOrder(null)
    setSide(initialSide)
    setPositionId(initialPositionId ?? positions[0]?.id ?? '')
    if (initialPositionId && positions.length) {
      const p = positions.find((x) => x.id === initialPositionId) ?? positions[0]
      setProduct('MARGIN')
      setEffect('CLOSE')
      setType('MARKET')
      setSide(p.side === 'SHORT' ? 'BUY' : 'SELL')
      setPositionId(p.id)
      setQuantity(String(p.sellableQuantity))
    } else {
      setProduct('CASH')
      setEffect(initialSide === 'SELL' ? 'CLOSE' : 'OPEN')
      setType('MARKET')
      setSellAll(initialSide === 'SELL')
    }
    setFrozen(null); setFrozenTarget(null); setFrozenOp(null)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, initialSide, initialPositionId, instrument.id, account.id])

  const chooseEffect = (next: 'OPEN' | 'CLOSE') => {
    setEffect(next)
    if (next === 'OPEN' && type === 'OCO') setType('MARKET')
  }
  const chooseSide = (next: Side) => {
    setSide(next)
    const nextEffect = product === 'MARGIN' ? 'OPEN' : next === 'SELL' ? 'CLOSE' : 'OPEN'
    setEffect(nextEffect)
    if (nextEffect === 'OPEN' && type === 'OCO') setType('MARKET')
  }
  const chooseProduct = (next: Product) => {
    setProduct(next)
    const nextEffect = next === 'MARGIN' ? 'OPEN' : side === 'SELL' ? 'CLOSE' : 'OPEN'
    setEffect(nextEffect)
    if (nextEffect === 'OPEN' && type === 'OCO') setType('MARKET')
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
    if (bracket) {
      if (takeProfit) base.takeProfitPrice = takeProfit
      if (stopLoss) base.stopLossPrice = stopLoss
    }
    return base
  }, [account, instrument, side, product, effect, type, tif, validUntil, easy, amount, sellAll, quantity, limit, stop, bracket, takeProfit, stopLoss, settlement, memo, marginClose, selectedPosition])

  const formReady = useMemo(() => {
    if (easy && side === 'BUY' && (!amount || Number(amount) < 1000)) return false
    if (easy && side === 'SELL' && !sellAll && (!amount || Number(amount) < 1000)) return false
    if (!easy && (!quantity || Number(quantity) <= 0)) return false
    if (!easy && tif === 'GTD' && !(Date.parse(validUntil) > Date.now())) return false
    if (!easy && (type === 'LIMIT' || type === 'OCO') && !limit) return false
    if (!easy && (type === 'STOP' || type === 'OCO') && !stop) return false
    if (bracket && !takeProfit && !stopLoss) return false
    if (instrument.currency === 'USD' && !settlement) return false
    return true
  }, [easy, side, amount, sellAll, quantity, type, tif, validUntil, limit, stop, bracket, takeProfit, stopLoss, instrument.currency, settlement])

  useEffect(() => {
    if (!open || step !== 'form' || !formReady) return
    const controller = new AbortController()
    const seq = ++estimateSeq.current
    const timer = window.setTimeout(() => {
      setEstimating(true)
      setEstimateError(null)
      ordersApi.estimate(input)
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
  }, [open, step, formReady, JSON.stringify(input)])

  const changeForm = () => {
    setStep('form'); setEstimate(null); setFrozen(null); setFrozenTarget(null); setFrozenOp(null); setSubmitError(null)
  }

  const inputSignature = JSON.stringify(input)
  const estimateFresh = Boolean(estimate && estimatedInput && estimate.canSubmit &&
    JSON.stringify(estimatedInput) === inputSignature &&
    estimate.accountId === account.id && estimate.instrumentId === instrument.id)

  const review = () => {
    if (!estimateFresh || !estimate || !estimatedInput) return
    const command = estimatedInput
    setFrozen({ input: command, estimate })
    setFrozenTarget({ accountId: account.id, accountName: account.name, mode: account.mode, instrumentId: instrument.id,
      symbol: instrument.localSymbol, name: instrument.name })
    setFrozenOp(null)
    setStep('review')
    setSubmitError(null)
  }

  const submit = async () => {
    if (!frozen?.estimate.canSubmit) return
    const command = frozen.input
    const op = frozenOp ?? beginOperation('order', command.accountId, command, command.expectedVersion)
    setFrozenOp(op)
    const key = op.key
    setSubmitting(true)
    setSubmitError(null)
    try {
      const response = command.type === 'easy' ? await ordersApi.easy(command, key) : await ordersApi.place(command, key)
      completeOperation(op)
      setResultOrder(response.order ?? response.orders?.[0] ?? null)
      setResultFill(response.fill ?? response.fills?.[0] ?? null)
      setStep('done')
      onDone()
    } catch (err) {
      markOperationUnknown(op)
      setSubmitError(err instanceof ApiError ? `${err.message}${err.code ? ` (${err.code})` : ''}` : err instanceof Error ? err.message : '注文できません')
    } finally {
      setSubmitting(false)
    }
  }

  const close = () => {
    setStep('form'); setEstimate(null); setFrozen(null); setFrozenTarget(null); setFrozenOp(null); setSubmitError(null); onClose()
  }

  return (
    <Dialog open={open} onClose={close} title={step === 'review' ? '注文確認' : step === 'done' ? '注文結果' : '注文'} wide>
      {step === 'form' ? (
        <div className="order-ticket">
          <div className="ticket-head">
            <div>
              <strong>{instrument.localSymbol}</strong>
              <span className="muted"> {instrument.name}</span>
            </div>
            <div className="quote-inline">
              {quote ? <><strong>{formatMoney(quote.price, quote.currency)}</strong><span className="muted"> {formatTime(quote.marketTime)}</span></> : <span className="muted">価格なし</span>}
            </div>
          </div>
          <Segmented value={side} onChange={chooseSide} options={[{ value: 'BUY', label: '買う' }, { value: 'SELL', label: '売る' }]} />
          {easy ? (
            <div className="form-grid">
              <Field label="金額" hint={side === 'BUY' ? '1,000円以上' : '売却額'}>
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
              <div className="inline-note">口座 {account.name} · {modeLabel(accountMode)} · 表示価格で確認</div>
            </div>
          ) : (
            <div className="form-grid">
              <Field label="商品">
                <Select aria-label="商品" value={product} onChange={(e) => chooseProduct(e.target.value as Product)}>
                  <option value="CASH">現物</option><option value="MARGIN">信用</option>
                </Select>
              </Field>
              <Field label="新規/返済">
                <Segmented value={effect} onChange={chooseEffect} options={[{ value: 'OPEN', label: '新規' }, { value: 'CLOSE', label: '返済' }]} />
              </Field>
              <Field label="決済">
                <Select value={instrument.currency === 'USD' ? settlement : 'JPY'} onChange={(e) => setSettlement(e.target.value as Currency)} disabled={instrument.currency === 'JPY'}>
                  <option value="JPY">円</option><option value="USD">USD</option>
                </Select>
              </Field>
              {marginClose ? (
                <Field label="返済建玉">
                  <Select value={selectedPosition?.id ?? ''} onChange={(e) => { setPositionId(e.target.value); const p = positions.find((x) => x.id === e.target.value); if (p) setQuantity(p.sellableQuantity) }}>
                    {positions.map((p) => <option key={p.id} value={p.id}>{p.side === 'SHORT' ? '売建' : '買建'} {formatQuantity(p.quantity)} @ {formatNumber(p.entryPrice)}</option>)}
                  </Select>
                </Field>
              ) : null}
              <Field label="数量" hint={`${product === 'MARGIN' ? '建玉' : '売買'}可能 ${formatQuantity(availableQty)}`}>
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
              {effect === 'OPEN' && (side === 'BUY' || (product === 'MARGIN' && side === 'SELL')) ? (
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
          <Field label="メモ（任意）"><Input value={memo} onChange={(e) => setMemo(e.target.value)} maxLength={140} placeholder="理由など" /></Field>
          {estimateError ? <ErrorNote>{estimateError}</ErrorNote> : null}
          {estimate ? (
            <div className={`estimate-box ${estimate.canSubmit ? '' : 'bad'}`}>
              <div><span>数量</span><strong>{formatQuantity(estimate.quantity)}</strong></div>
              <div><span>価格</span><strong>{formatNumber(estimate.price)}</strong></div>
              <div><span>{estimate.product === 'MARGIN' && estimate.effect === 'CLOSE' ? '概算精算額' : '約定概算'}</span><strong>{formatMoney(estimate.totalJpy, 'JPY')}</strong></div>
              <div><span>必要資金</span><strong>{formatMoney(estimate.requiredCash, estimate.reservationCurrency)}</strong></div>
              {estimate.marginDepositJpy && estimate.marginDepositJpy !== '0' ? <div><span>保証金</span><strong>{formatMoney(estimate.marginDepositJpy, 'JPY')}</strong></div> : null}
              {!estimate.canSubmit ? <div className="reasons">{estimate.reasons.join(' / ')}</div> : null}
              <div className="reasons">{easy
                ? '表示価格で即時'
                : !estimate.marketOpen
                  ? (estimate.type === 'MARKET'
                    ? `次の取引に予約${estimate.nextOpen ? `（${formatTime(estimate.nextOpen)}）` : ''}`
                    : '次の取引に予約（条件成立時）')
                  : (estimate.type === 'MARKET' ? '取引時間内に成行' : '条件成立時に約定')}</div>
            </div>
          ) : null}
          <div className="ticket-actions">
            <Button variant="secondary" onClick={close}>閉じる</Button>
            <Button onClick={review} disabled={!estimateFresh || estimating}>{estimating ? '確認中…' : '確認へ'}</Button>
          </div>
        </div>
      ) : null}

      {step === 'review' && frozen ? (
        <div className="review">
          <div className="review-account">
            <span className="muted">口座</span><strong>{frozenTarget?.accountName ?? account.name}</strong><span className="badge">{modeLabel(frozenTarget?.mode ?? accountMode)}</span>
          </div>
          <dl className="summary-list">
            <div><dt>銘柄</dt><dd>{frozenTarget?.symbol ?? instrument.localSymbol} {frozenTarget?.name ?? instrument.name}</dd></div>
            <div><dt>売買</dt><dd>{sideLabel(frozen.estimate.side)} / {productLabel(frozen.estimate.product)} / {effectLabel(frozen.input.effect ?? frozen.estimate.effect)} / {orderTypeLabel(frozen.estimate.type)}</dd></div>
            <div><dt>数量</dt><dd>{formatQuantity(frozen.estimate.quantity)}</dd></div>
            {frozen.input.type !== 'easy' ? <div><dt>期間</dt><dd>{tifLabel(frozen.input.tif)}</dd></div> : null}
            {frozen.input.tif === 'GTD' && frozen.input.validUntil ? <div><dt>期限</dt><dd>{formatTime(frozen.input.validUntil)}</dd></div> : null}
            <div><dt>価格</dt><dd>{formatNumber(frozen.estimate.price)} <span className="muted">{frozen.estimate.priceTime ? formatTime(frozen.estimate.priceTime) : ''}</span></dd></div>
            {frozen.input.limitPrice ? <div><dt>指値</dt><dd>{formatNumber(frozen.input.limitPrice)} {frozen.estimate.currency}</dd></div> : null}
            {frozen.input.stopPrice ? <div><dt>逆指値</dt><dd>{formatNumber(frozen.input.stopPrice)} {frozen.estimate.currency}</dd></div> : null}
            <div><dt>{frozen.estimate.product === 'MARGIN' && frozen.estimate.effect === 'CLOSE' ? '概算精算額' : '約定金額'}</dt><dd>{formatMoney(frozen.estimate.totalJpy, 'JPY')}</dd></div>
            <div><dt>手数料</dt><dd>{formatMoney(frozen.estimate.feesNative, frozen.estimate.currency)}</dd></div>
            <div><dt>必要資金</dt><dd>{formatMoney(frozen.estimate.requiredCash, frozen.estimate.reservationCurrency)}</dd></div>
            {frozen.estimate.marginDepositJpy && frozen.estimate.marginDepositJpy !== '0' ? <div><dt>保証金</dt><dd>{formatMoney(frozen.estimate.marginDepositJpy, 'JPY')}</dd></div> : null}
            <div><dt>決済</dt><dd>{frozen.estimate.settlementCurrency}</dd></div>
            <div><dt>受付</dt><dd>{frozen.input.type === 'easy'
              ? '表示価格で即時'
              : !frozen.estimate.marketOpen
                ? (frozen.estimate.type === 'MARKET'
                  ? `次の取引に予約${frozen.estimate.nextOpen ? `（${formatTime(frozen.estimate.nextOpen)}）` : ''}`
                  : '次の取引に予約（条件成立時）')
                : (frozen.estimate.type === 'MARKET' ? '取引時間内に成行' : '条件成立時に約定')}</dd></div>
            {frozen.input.takeProfitPrice || frozen.input.stopLossPrice ? <div><dt>出口</dt><dd>利益確定 {frozen.input.takeProfitPrice || '—'} / 損切り {frozen.input.stopLossPrice || '—'}</dd></div> : null}
            {frozen.input.memo ? <div><dt>メモ</dt><dd>{frozen.input.memo}</dd></div> : null}
          </dl>
          {submitError ? <ErrorNote>{submitError}</ErrorNote> : null}
          <div className="ticket-actions">
            <Button variant="secondary" onClick={changeForm} disabled={submitting}>戻る</Button>
            <Button onClick={() => void submit()} disabled={submitting}>{submitting ? '送信中…' : '確定'}</Button>
          </div>
        </div>
      ) : null}

      {step === 'done' ? (
        <div className="done">
          <h3>{resultOrder?.status === 'FILLED' ? '約定しました' : '受け付けました'}</h3>
          <dl className="summary-list">
            {resultOrder ? <>
              <div><dt>状態</dt><dd>{statusLabel(resultOrder.status)}</dd></div>
              <div><dt>数量</dt><dd>{formatQuantity(resultOrder.filledQuantity || resultOrder.quantity)}</dd></div>
              <div><dt>注文ID</dt><dd className="mono">{resultOrder.id}</dd></div>
            </> : null}
            {resultFill ? <>
              <div><dt>約定価格</dt><dd>{formatNumber(resultFill.price)}</dd></div>
              <div><dt>{resultFill.product === 'MARGIN' && resultFill.effect === 'CLOSE' ? '精算額' : '約定金額'}</dt><dd>{formatMoney(resultFill.settledAmountJpy, 'JPY')}</dd></div>
            </> : null}
          </dl>
          <div className="ticket-actions"><Button onClick={close}>閉じる</Button></div>
        </div>
      ) : null}
    </Dialog>
  )
}
