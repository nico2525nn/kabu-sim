import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { accounts as accountsApi, conversions } from '../api'
import { beginOperation, completeOperation, markOperationUnknown } from '../operations'
import { changeClass, formatMoney, formatNumber, formatPercent, formatQuantity, formatTime, ledgerKindLabel, modeLabel } from '../format'
import { useApp } from '../state'
import { Button, Card, Dialog, Empty, ErrorNote, Field, Input, Select, Spinner, Stat, useResource } from '../components/ui'
import { Radio, RadioGroup } from '@fluentui/react-components'
import { UnresolvedOperations } from '../components/UnresolvedOperations'
import type { Currency, Mode } from '../types'

export function AccountPage() {
  const { accountId = '' } = useParams()
  return <AccountDetails key={accountId} accountId={accountId} />
}

function AccountDetails({ accountId }: { accountId: string }) {
  const navigate = useNavigate()
  const { selectAccount, refreshAccounts, settings } = useApp()
  const { data, loading, error, reload } = useResource(() => accountsApi.get(accountId), [accountId])
  const [depositOpen, setDepositOpen] = useState(false)
  const [amount, setAmount] = useState('100000')
  const [currency, setCurrency] = useState<Currency>('JPY')
  const [busy, setBusy] = useState(false)
  const [actionError, setActionError] = useState<string | null>(null)
  const [modeOpen, setModeOpen] = useState(false)
  const [remainder, setRemainder] = useState<string | null>(null)
  const [remainderEstimate, setRemainderEstimate] = useState<import('../types').RemainderEstimate | null>(null)
  const [convertOpen, setConvertOpen] = useState(false)
  const [convertFrom, setConvertFrom] = useState<Currency>('JPY')
  const [convertTo, setConvertTo] = useState<Currency>('USD')
  const [convertAmount, setConvertAmount] = useState('10000')
  const [convertQuote, setConvertQuote] = useState<import('../types').ConversionQuote | null>(null)
  const convertSeq = useRef(0)
  const [convertFrozen, setConvertFrozen] = useState<{
    input: { accountId: string; fromCurrency: Currency; toCurrency: Currency; amount: string }
    expectedVersion?: number
  } | null>(null)

  useEffect(() => {
    selectAccount(accountId)
  }, [accountId, selectAccount])

  const detail = data
  const isDetail = settings?.density === 'DETAIL'

  const deposit = async () => {
    setBusy(true); setActionError(null)
    const payload = { currency, amount, expectedVersion: detail?.version }
    const op = beginOperation('deposit', accountId, payload, payload.expectedVersion)
    try {
      await accountsApi.deposit(accountId, { currency: payload.currency, amount: payload.amount }, op.key)
      completeOperation(op)
      setDepositOpen(false)
      reload(); void refreshAccounts()
    } catch (err) {
      markOperationUnknown(op)
      setActionError(err instanceof Error ? err.message : '入金できません')
    } finally { setBusy(false) }
  }

  const switchMode = async (mode: Mode) => {
    setBusy(true); setActionError(null)
    try {
      await accountsApi.patch(accountId, { mode })
      setModeOpen(false)
      reload(); void refreshAccounts()
    } catch (err) { setActionError(err instanceof Error ? err.message : '変更できません') }
    finally { setBusy(false) }
  }

  const openRemainder = async (instrumentId: string) => {
    setBusy(true); setActionError(null)
    try {
      const est = await accountsApi.remainderEstimate(accountId, instrumentId)
      setRemainder(instrumentId); setRemainderEstimate(est)
    } catch (err) { setActionError(err instanceof Error ? err.message : '端株を確認できません') }
    finally { setBusy(false) }
  }

  const sellRemainder = async () => {
    if (!remainder || !remainderEstimate?.canSubmit || remainderEstimate.accountId !== accountId || remainderEstimate.expectedVersion !== detail?.version) {
      setRemainder(null); setRemainderEstimate(null)
      return
    }
    setBusy(true); setActionError(null)
    const payload = { instrumentId: remainder, quantity: remainderEstimate.quantity, price: remainderEstimate.price, expectedVersion: remainderEstimate.expectedVersion }
    const op = beginOperation('remainder', accountId, payload, payload.expectedVersion)
    try {
      await accountsApi.sellRemainder(accountId, remainder, op.key, { quantity: payload.quantity, price: payload.price, expectedVersion: payload.expectedVersion })
      completeOperation(op)
      setRemainder(null); setRemainderEstimate(null); reload(); void refreshAccounts()
    } catch (err) { markOperationUnknown(op); setActionError(err instanceof Error ? err.message : '売却できません') }
    finally { setBusy(false) }
  }

  if (loading && !detail) return <Spinner />
  if (error && !detail) return <ErrorNote>{error}</ErrorNote>
  if (!detail) return null

  return (
    <div className="page account-page">
      <header className="page-head">
        <div>
          <Link to="/" className="back-link">ホーム</Link>
          <h1>{detail.name}</h1>
          <span className="badge">{modeLabel(detail.mode)}</span>
        </div>

      </header>

      <UnresolvedOperations accountId={accountId} onDone={() => { reload(); void refreshAccounts() }} />
      {detail.marginCall.callStatus === 'CALL' ? (
        <ErrorNote>追証。期限 {formatTime(detail.marginCall.callDeadline)}。返済または入金してください。</ErrorNote>
      ) : null}
      {Number(detail.negativeEquityJpy) > 0 ? <ErrorNote>不足金 {formatMoney(detail.negativeEquityJpy, 'JPY')}</ErrorNote> : null}
      {detail.valuation.fallbackUsed ? <div className="info-note">{detail.valuation.fallbackNote ?? '一部の評価に取得原価を使用しています。'}</div> : null}

      <Card className="account-hero">
        <div>
          <span className="stat-label">総資産</span>
          <strong className="hero-number">{formatMoney(detail.totalAssetsJpy, 'JPY')}</strong>
          <div className="account-meta">
            <span className={changeClass(detail.investmentPnlJpy)}>{Number(detail.investmentPnlJpy) >= 0 ? '+' : ''}{formatMoney(detail.investmentPnlJpy, 'JPY')}</span>
            <span className={changeClass(detail.returnPercent ?? '0')}>{formatPercent(detail.returnPercent)}</span>
            <span className="muted">入出金除く</span>
          </div>
        </div>
        <div className="hero-stats">
          <Stat label="現物" value={formatMoney(detail.holdingsValueJpy, 'JPY')} />
          <Stat label="信用純資産" value={formatMoney(detail.marginEquityJpy, 'JPY')} />
          <Stat label="元本" value={formatMoney(detail.fundingJpy, 'JPY')} />
          <Stat label="拘束" value={formatMoney(detail.reservedCashJpy, 'JPY')} />
        </div>
      </Card>

      <Card>
        <div className="card-head"><h2>現物</h2><span className="muted">{detail.holdings.length}銘柄</span></div>
        {detail.holdings.length ? (
          <div className="table-wrap">
            <table className="data-table">
              <thead><tr><th>銘柄</th><th className="num">数量</th><th className="num">平均</th><th className="num">現在</th><th className="num">評価額</th><th className="num">損益</th><th className="num">移行後</th><th /></tr></thead>
              <tbody>
                {detail.holdings.map((h) => (
                  <tr key={h.id}>
                    <td><Link to={`/instruments/${encodeURIComponent(h.instrumentId)}`}><strong>{h.symbol}</strong><span className="muted block">{h.name}</span></Link></td>
                    <td className="num">{formatQuantity(h.quantity)}</td>
                    <td className="num">{formatNumber(h.avgCost)}</td>
                    <td className="num">{formatNumber(h.price)}</td>
                    <td className="num">{formatMoney(h.marketValueJpy, 'JPY')}</td>
                    <td className={`num ${changeClass(h.unrealizedJpy)}`}>{formatMoney(h.unrealizedJpy, 'JPY')}</td>
                    <td className={`num ${changeClass(h.sinceTransferPnlJpy)}`}>{h.sinceTransferPnlJpy ? formatMoney(h.sinceTransferPnlJpy, 'JPY') : '—'}</td>
                    <td>{h.fractionalRemainder !== '0' ? <Button variant="ghost" onClick={() => void openRemainder(h.instrumentId)}>端株</Button> : null}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : <Empty>保有なし</Empty>}
      </Card>
      <div className="account-actions">
        <Button variant="ghost" onClick={() => setDepositOpen(true)}>入金</Button>
        <Button variant="ghost" onClick={() => setConvertOpen(true)}>両替</Button>
        <Button variant="ghost" onClick={() => navigate(`/accounts/${accountId}/transfer`)}>移行</Button>
        <Button variant="ghost" onClick={() => setModeOpen(true)}>モード</Button>
        <Link className="text-link" to="/journal">ジャーナル</Link>
      </div>
      <div className="two-col">
        <Card>
          <div className="card-head"><h2>現金</h2><span className="muted">評価 {formatTime(detail.valuation.asOf)}</span></div>
          {detail.cash.length ? detail.cash.map((c) => (
            <div className="row-line" key={c.currency}><span>{c.currency}</span><strong>{formatMoney(c.amount, c.currency)}</strong><span className="muted">{c.currency === 'USD' ? formatMoney(c.valueJpy, 'JPY') : ''}</span></div>
          )) : <Empty>現金なし</Empty>}
          {detail.reservedCashUsd !== '0' ? <div className="row-line"><span>USD拘束</span><strong>{formatMoney(detail.reservedCashUsd, 'USD')}</strong></div> : null}
        </Card>
        <Card>
          <div className="card-head"><h2>成績</h2><span className="muted">TWR</span></div>
          <div className="stat-row">
            <Stat label="運用損益" value={formatMoney(detail.investmentPnlJpy, 'JPY')} tone={Number(detail.investmentPnlJpy) >= 0 ? 'gain' : 'loss'} />
            <Stat label="収益率" value={formatPercent(detail.returnPercent)} tone={Number(detail.returnPercent ?? 0) >= 0 ? 'gain' : 'loss'} />
            <Stat label="保有損益" value={formatMoney(detail.holdingsPnlJpy, 'JPY')} />
          </div>
          <Link to="/journal" className="text-link">ジャーナル</Link>
        </Card>
      </div>


      <Card>
        <div className="card-head"><h2>信用</h2><span className="muted">{detail.marginGroups.length ? detail.marginGroups.map((g) => `${g.market === 'JP' ? '日本' : '米国'} 維持 ${g.maintenanceRatio ?? '—'}%`).join(' · ') : '建玉なし'}</span></div>
        {detail.marginPositions.length ? (
          <div className="position-list">
            {detail.marginPositions.map((p) => (
              <div className="position-row" key={p.id}>
                <div><Link to={`/instruments/${encodeURIComponent(p.instrumentId)}`}><strong>{p.symbol}</strong></Link><span className={`badge ${p.side === 'SHORT' ? 'sell' : ''}`}>{p.side === 'SHORT' ? '売建' : '買建'}</span></div>
                <div className="num">{formatQuantity(p.quantity)} @ {formatNumber(p.entryPrice)}</div>
                <div className={`num ${changeClass(p.unrealizedJpy)}`}>{formatMoney(p.unrealizedJpy, 'JPY')}</div>
                <div className="muted num">保証金 {formatMoney(p.depositJpy, 'JPY')}{p.sinceTransferPnlJpy ? ` · 移行後 ${formatMoney(p.sinceTransferPnlJpy, 'JPY')}` : ''}</div>
                <Link className="button secondary small" to={`/instruments/${encodeURIComponent(p.instrumentId)}?repay=${encodeURIComponent(p.id)}`}>返済</Link>
              </div>
            ))}
          </div>
        ) : <Empty>建玉なし</Empty>}
      </Card>

      {isDetail ? (
        <Card>
          <div className="card-head"><h2>履歴</h2><span className="muted">{detail.ruleVersion}</span></div>
          <div className="ledger">
            {detail.recentLedger.slice(0, 20).map((e, i) => (
              <div className="ledger-row" key={`${e.createdAt}-${i}`}>
                <span>{ledgerKindLabel(e.kind)}</span><span>{e.currency} {formatNumber(e.amount, 2)}</span><span className="muted">{formatTime(e.createdAt)}</span>
              </div>
            ))}
          </div>
          <div className="fine-print">評価基準 {detail.valuation.quoteSource} · FX {detail.valuation.fxRate ?? '—'} · {formatTime(detail.valuation.fxAsOf)}</div>
        </Card>
      ) : null}

      <Dialog open={convertOpen} onClose={() => { convertSeq.current++; setConvertOpen(false); setConvertQuote(null); setConvertFrozen(null) }} title="両替">
        <div className="form-grid">
          <Field label="From">
            <Select value={convertFrom} onChange={(e) => { const v = e.target.value as Currency; setConvertFrom(v); setConvertTo(v === 'JPY' ? 'USD' : 'JPY'); convertSeq.current++; setConvertQuote(null); setConvertFrozen(null) }}>
              <option value="JPY">JPY</option><option value="USD">USD</option>
            </Select>
          </Field>
          <Field label="To"><Input value={`${convertTo}（仲値±0.25円）`} readOnly /></Field>
          <Field label="金額"><Input inputMode="decimal" value={convertAmount} onChange={(e) => { setConvertAmount(e.target.value); convertSeq.current++; setConvertQuote(null); setConvertFrozen(null) }} /></Field>
        </div>
        {convertQuote ? (
          <dl className="summary-list">
            {convertFrozen ? <div><dt>確定対象</dt><dd>{convertFrozen.input.fromCurrency} {formatNumber(convertFrozen.input.amount, 2)} → {convertFrozen.input.toCurrency}</dd></div> : <div><dt>確定対象</dt><dd className="danger-text">見積が古いため再確認してください</dd></div>}
            <div><dt>概算受取（確定時レート）</dt><dd>{formatMoney(convertQuote.toAmount, convertQuote.toCurrency as Currency)}</dd></div>
            <div><dt>レート</dt><dd>{convertQuote.rate}</dd></div>
            <div><dt>スプレッド</dt><dd>{formatMoney(convertQuote.spreadJpy, 'JPY')}</dd></div>
          </dl>
        ) : null}
        {actionError ? <ErrorNote>{actionError}</ErrorNote> : null}
        <div className="dialog-actions">
          <Button variant="secondary" onClick={() => setConvertOpen(false)}>閉じる</Button>
          {!convertQuote ? <Button onClick={() => void (async () => {
            setBusy(true); setActionError(null)
            const requested = { accountId, fromCurrency: convertFrom, toCurrency: convertTo, amount: convertAmount }
            const seq = ++convertSeq.current
            try {
              const q = await conversions.quote({ fromCurrency: requested.fromCurrency, toCurrency: requested.toCurrency, amount: requested.amount })
              if (seq !== convertSeq.current || requested.accountId !== accountId || requested.fromCurrency !== convertFrom ||
                  requested.toCurrency !== convertTo || requested.amount !== convertAmount) {
                // A stale late quote may be shown only as non-executable
                // information; it never becomes a frozen confirmation.
                setConvertQuote(q); setConvertFrozen(null)
                return
              }
              setConvertQuote(q)
              setConvertFrozen({ input: requested, expectedVersion: detail?.version })
            } catch (err) { setActionError(err instanceof Error ? err.message : '両替できません') }
            finally { setBusy(false) }
          })()} disabled={busy}>{busy ? '確認中…' : '確認'}</Button> : <Button onClick={() => void (async () => {
            if (!convertFrozen || convertFrozen.input.accountId !== accountId) {
              setConvertQuote(null); setConvertFrozen(null)
              return
            }
            setBusy(true); setActionError(null)
            const op = beginOperation('convert', accountId, { ...convertFrozen.input, expectedVersion: convertFrozen.expectedVersion }, convertFrozen.expectedVersion)
            try {
              await conversions.commit(convertFrozen.input, op.key)
              completeOperation(op)
              setConvertOpen(false); setConvertQuote(null); setConvertFrozen(null); reload(); void refreshAccounts()
            } catch (err) { markOperationUnknown(op); setActionError(err instanceof Error ? err.message : '両替できません') }
            finally { setBusy(false) }
          })()} disabled={busy || !convertFrozen}>{busy ? '両替中…' : '両替する'}</Button>}
        </div>
      </Dialog>

      <Dialog open={depositOpen} onClose={() => setDepositOpen(false)} title="入金">
        <p className="review-account">{detail.name}</p>
        <div className="form-grid">
          <Field label="通貨"><Select value={currency} onChange={(e) => setCurrency(e.target.value as Currency)}><option value="JPY">円</option><option value="USD">USD</option></Select></Field>
          <Field label="金額"><Input inputMode="decimal" value={amount} onChange={(e) => setAmount(e.target.value)} /></Field>
        </div>
        {actionError ? <ErrorNote>{actionError}</ErrorNote> : null}
        <div className="dialog-actions"><Button variant="secondary" onClick={() => setDepositOpen(false)}>閉じる</Button><Button onClick={() => void deposit()} disabled={busy}>{busy ? '入金中…' : '入金'}</Button></div>
      </Dialog>

      <Dialog open={modeOpen} onClose={() => setModeOpen(false)} title="モード変更">
        <p className="review-account">{detail.name}</p>
        <p className="muted">既存の注文・建玉は発注時のルールを保ちます。新しい注文だけが変更後のルールになります。</p>
        <RadioGroup value={detail.mode} onChange={(_, data) => { if (data.value !== detail.mode) void switchMode(data.value as Mode) }}>
          <Radio value="EASY" label="かんたん（金額指定・即時）" disabled={busy} />
          <Radio value="FULL" label="本格（指値・信用・OCO）" disabled={busy} />
        </RadioGroup>
        {actionError ? <ErrorNote>{actionError}</ErrorNote> : null}
        <div className="dialog-actions"><Button variant="secondary" onClick={() => setModeOpen(false)}>閉じる</Button></div>
      </Dialog>

      <Dialog open={Boolean(remainder)} onClose={() => { setRemainder(null); setRemainderEstimate(null) }} title="端株を売却">
        {remainderEstimate ? <>
          <dl className="summary-list">
            <div><dt>口座</dt><dd>{remainderEstimate.accountId === detail.id ? detail.name : remainderEstimate.accountId}</dd></div>
            <div><dt>銘柄</dt><dd>{remainderEstimate.symbol || remainderEstimate.instrumentId}</dd></div>
            <div><dt>数量</dt><dd>{formatQuantity(remainderEstimate.quantity)}</dd></div>
            <div><dt>価格</dt><dd>{formatNumber(remainderEstimate.price)} {remainderEstimate.currency} <span className="muted">{formatTime(remainderEstimate.priceTime)}</span></dd></div>
            <div><dt>売却額</dt><dd>{formatMoney(remainderEstimate.amountJpy, 'JPY')}</dd></div>
            <div><dt>手数料</dt><dd>{formatMoney(remainderEstimate.feesNative, remainderEstimate.currency as Currency)}</dd></div>
            <div><dt>受取</dt><dd>{formatMoney(remainderEstimate.proceedsJpy, 'JPY')}</dd></div>
          </dl>
          {remainderEstimate.reasons.length ? <div className="danger-text">{remainderEstimate.reasons.join(' / ')}</div> : null}
        </> : <p>見積中…</p>}
        {actionError ? <ErrorNote>{actionError}</ErrorNote> : null}
        <div className="dialog-actions"><Button variant="secondary" onClick={() => { setRemainder(null); setRemainderEstimate(null) }}>閉じる</Button><Button onClick={() => void sellRemainder()} disabled={busy || !remainderEstimate?.canSubmit}>{busy ? '売却中…' : '売却'}</Button></div>
      </Dialog>
    </div>
  )
}
