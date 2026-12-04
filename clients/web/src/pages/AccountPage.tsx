import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { accounts as accountsApi, conversions } from '../api'
import { beginOperation, completeOperation } from '../operations'
import { settleFailedOperation } from '../retryOperation'
import { changeClass, formatMoney, formatPrice, formatNumber, formatPercent, formatQuantity, formatTime, ledgerKindLabel, modeLabel } from '../format'
import { useApp } from '../state'
import { Button, Dialog, Empty, ErrorNote, Field, Input, Kpi, PageHeader, Section, Select, Spinner, useResource } from '../components/ui'
import { AccountOpenOrders } from './AccountOpenOrders'
import { Button as FButton, Radio, RadioGroup } from '@fluentui/react-components'
import { ArrowExportLtrRegular, ArrowSwapRegular, MoneyRegular, NotebookRegular, OptionsRegular } from '@fluentui/react-icons'
import { UnresolvedOperations } from '../components/UnresolvedOperations'
import type { ConversionQuote, Currency, Mode } from '../types'

export function AccountPage() {
  const { accountId = '' } = useParams()
  return <AccountDetails key={accountId} accountId={accountId} />
}

function AccountDetails({ accountId }: { accountId: string }) {
  const navigate = useNavigate()
  const { selectAccount, refreshAccounts, settings, accounts, showToast } = useApp()
  const summary = accounts?.find((account) => account.id === accountId)
  const refreshKey = summary ? JSON.stringify(summary) : undefined
  const { data, loading, error, reload } = useResource(() => accountsApi.get(accountId), [accountId], refreshKey)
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
  const [convertQuoting, setConvertQuoting] = useState(false)
  const [converting, setConverting] = useState(false)
  const convertSeq = useRef(0)
  const [convertFrozen, setConvertFrozen] = useState<{
    input: { accountId: string; fromCurrency: Currency; toCurrency: Currency; amount: string }
    expectedVersion?: number
  } | null>(null)

  useEffect(() => {
    selectAccount(accountId)
  }, [accountId, selectAccount])

  const detail = data
  const detailVersion = summary?.version ?? detail?.version
  const resetConversionQuote = () => {
    convertSeq.current++
    setConvertQuoting(false)
    setConvertQuote(null)
    setConvertFrozen(null)
  }

  const closeConversion = () => {
    if (converting) return
    resetConversionQuote()
    setConvertOpen(false)
  }
  // The four dialogs share one error slot; a message from one must not greet the next.
  const remainderOpen = remainder !== null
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
      settleFailedOperation(op, err)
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
    } catch (err) { showToast(err instanceof Error ? err.message : '端株を確認できません') } // no dialog is open yet to show it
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
    } catch (err) { settleFailedOperation(op, err); setActionError(err instanceof Error ? err.message : '売却できません') }
    finally { setBusy(false) }
  }

  if (loading && !detail) return <Spinner />
  if (error && !detail) return <ErrorNote>{error}</ErrorNote>
  if (!detail) return null

  const showMargin = detail.mode === 'FULL' || detail.marginPositions.length > 0

  const cashJpy = detail.cash.reduce((sum, c) => sum + Number(c.valueJpy), 0)
  const holdingsCost = (h: typeof detail.holdings[number]) => Number(h.marketValueJpy) - Number(h.unrealizedJpy)
  const showSinceTransfer = detail.holdings.some((h) => Boolean(h.sinceTransferPnlJpy))
  const totalUnrealized = detail.holdings.reduce((sum, h) => sum + Number(h.unrealizedJpy), 0)

  return (
    <div className="page account-page">
      <PageHeader
        back={{ to: '/', label: 'ホーム' }}
        title={detail.name}
        badges={<span className="badge brand">{modeLabel(detail.mode)}</span>}
        meta={<><span>評価 {formatTime(detail.valuation.asOf)}</span>{detail.valuation.fxRate ? <span>USD/JPY {detail.valuation.fxRate}</span> : null}</>}
        actions={<div className="toolbar" role="toolbar" aria-label="口座の操作">
          <FButton appearance="subtle" icon={<MoneyRegular />} onClick={() => { setActionError(null); setDepositOpen(true) }}>入金</FButton>
          <FButton appearance="subtle" icon={<ArrowSwapRegular />} onClick={() => { setActionError(null); setConvertOpen(true) }}>両替</FButton>
          <FButton appearance="subtle" icon={<ArrowExportLtrRegular />} onClick={() => navigate(`/accounts/${accountId}/transfer`)}>移行</FButton>
          <FButton appearance="subtle" icon={<OptionsRegular />} onClick={() => { setActionError(null); setModeOpen(true) }}>モード</FButton>
          <span className="toolbar-sep" aria-hidden="true" />
          <FButton appearance="subtle" icon={<NotebookRegular />} onClick={() => navigate('/journal')}>メモ</FButton>
        </div>}
      />

      <UnresolvedOperations accountId={accountId} accounts={accounts} onDone={() => { reload(); void refreshAccounts() }} />
      {detail.marginCall.callStatus === 'CALL' ? (
        <ErrorNote>追証。期限 {formatTime(detail.marginCall.callDeadline)}。返済または入金してください。</ErrorNote>
      ) : null}
      {Number(detail.negativeEquityJpy) > 0 ? <ErrorNote>不足金 {formatMoney(detail.negativeEquityJpy, 'JPY')}</ErrorNote> : null}
      {detail.valuation.fallbackUsed ? <div className="info-note">{detail.valuation.fallbackNote ?? '一部の評価に取得原価を使用しています。'}</div> : null}

      <section className="card kpi-strip" aria-label="口座サマリー">
        <Kpi large label="総資産" value={formatMoney(detail.totalAssetsJpy, 'JPY')} />
        <Kpi label="損益（入出金除く）" tone={changeClass(detail.investmentPnlJpy)}
          value={`${Number(detail.investmentPnlJpy) > 0 ? '+' : ''}${formatMoney(detail.investmentPnlJpy, 'JPY')}`}
          sub={<span className={changeClass(detail.returnPercent ?? '0')}>{formatPercent(detail.returnPercent)}</span>} />
        <Kpi label="株式評価額" value={formatMoney(detail.holdingsValueJpy, 'JPY')} sub={`評価損益 ${totalUnrealized > 0 ? '+' : ''}${formatMoney(totalUnrealized, 'JPY')}`} />
        <Kpi label="現金残高" value={formatMoney(cashJpy, 'JPY')} sub={Number(detail.reservedCashJpy) !== 0 ? `うち注文拘束 ${formatMoney(detail.reservedCashJpy, 'JPY')}` : '円換算'} />
        {Number(detail.marginEquityJpy) !== 0 ? <Kpi label="信用純資産" value={formatMoney(detail.marginEquityJpy, 'JPY')} /> : null}
        <Kpi label="元本" value={formatMoney(detail.fundingJpy, 'JPY')} sub="入金・移行の合計" />
      </section>

      <div className="grid grid-main-side">
        <div className="stack">
          <Section title="保有銘柄" meta={detail.holdings.length ? `${detail.holdings.length}銘柄` : '保有なし'} flush label="現物">
            {detail.holdings.length ? (
              <div className="table-wrap">
                <table className="data-grid">
                  <thead><tr>
                    <th>銘柄</th><th className="num col-opt">数量</th><th className="num col-opt">平均取得</th><th className="num col-opt">現在値</th>
                    <th className="num">評価額</th><th className="num">損益</th>{showSinceTransfer ? <th className="num col-wide">移行後</th> : null}<th className="act"><span className="visually-hidden">操作</span></th>
                  </tr></thead>
                  <tbody>
                    {detail.holdings.map((h) => {
                      const cost = holdingsCost(h)
                      const rate = cost > 0 ? Number(h.unrealizedJpy) / cost * 100 : null
                      return (
                        <tr key={h.id}>
                          <td className="name">
                            <Link className="cell-link" to={`/instruments/${encodeURIComponent(h.instrumentId)}`} state={{ fromAccountId: accountId }}>
                              <span className="cell-title">{h.name || h.symbol}</span>
                              <span className="cell-sub">{h.symbol} · {formatQuantity(h.quantity)}株</span>
                            </Link>
                          </td>
                          <td className="num col-opt">{formatQuantity(h.quantity)}</td>
                          <td className="num col-opt">{formatPrice(h.avgCost, h.currency, 4)}</td>
                          <td className="num col-opt">{formatPrice(h.price, h.currency)}</td>
                          <td className="num"><strong>{formatMoney(h.marketValueJpy, 'JPY')}</strong></td>
                          <td className="num">
                            <span className={`block ${changeClass(h.unrealizedJpy)}`}>{Number(h.unrealizedJpy) > 0 ? '+' : ''}{formatMoney(h.unrealizedJpy, 'JPY')}</span>
                            <span className={`cell-sub ${changeClass(rate)}`}>{rate === null ? '' : formatPercent(rate)}</span>
                          </td>
                          {showSinceTransfer ? <td className={`num col-wide ${changeClass(h.sinceTransferPnlJpy)}`}>{h.sinceTransferPnlJpy ? formatMoney(h.sinceTransferPnlJpy, 'JPY') : '—'}</td> : null}
                          <td className="act">{h.fractionalRemainder !== '0'
                            ? <FButton size="small" appearance="subtle" title={`端株 ${formatQuantity(h.fractionalRemainder)}株`} aria-label="端株を売却" onClick={() => void openRemainder(h.instrumentId)}><span className="lbl-long">端株を売却</span><span className="lbl-short">端株</span></FButton> : null}</td>
                        </tr>
                      )
                    })}
                  </tbody>
                </table>
              </div>
            ) : <Empty>マーケットで銘柄を選ぶと、ここに保有が並びます</Empty>}
          </Section>
          {showMargin ? (
            <Section title="信用建玉" flush label="信用"
              meta={detail.marginGroups.length ? detail.marginGroups.map((g) => `${g.market === 'JP' ? '日本' : '米国'} 維持率 ${g.maintenanceRatio ?? '—'}%`).join(' · ') : '建玉なし'}>
              {detail.marginPositions.length ? (
                <div className="table-wrap">
                  <table className="data-grid">
                    <thead><tr><th>銘柄</th><th>区分</th><th className="num">数量</th><th className="num col-opt">建値</th><th className="num">評価損益</th><th className="num col-opt">保証金</th><th className="act"><span className="visually-hidden">操作</span></th></tr></thead>
                    <tbody>
                      {detail.marginPositions.map((p) => (
                        <tr key={p.id}>
                          <td className="name"><Link className="cell-link" to={`/instruments/${encodeURIComponent(p.instrumentId)}`} state={{ fromAccountId: accountId }}>
                            <span className="cell-title">{p.name || p.symbol}</span><span className="cell-sub">{p.symbol}{p.sinceTransferPnlJpy ? ` · 移行後 ${formatMoney(p.sinceTransferPnlJpy, 'JPY')}` : ''}</span>
                          </Link></td>
                          <td><span className={`side-tag ${p.side === 'SHORT' ? 'sell' : 'buy'}`}>{p.side === 'SHORT' ? '売建' : '買建'}</span></td>
                          <td className="num">{formatQuantity(p.quantity)}</td>
                          <td className="num col-opt">{formatNumber(p.entryPrice)}</td>
                          <td className={`num ${changeClass(p.unrealizedJpy)}`}>{formatMoney(p.unrealizedJpy, 'JPY')}</td>
                          <td className="num col-opt">{formatMoney(p.depositJpy, 'JPY')}</td>
                          <td className="act"><Link className="text-link" to={`/instruments/${encodeURIComponent(p.instrumentId)}?repay=${encodeURIComponent(p.id)}`} state={{ fromAccountId: accountId }}>返済</Link></td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              ) : <Empty>建玉はありません</Empty>}
            </Section>
          ) : null}
        </div>
        <div className="stack">
          <Section title="現金" label="現金">
            {detail.cash.length ? <dl className="kv">
              {detail.cash.map((c) => <div key={c.currency} style={{ display: 'contents' }}>
                <dt>{c.currency === 'JPY' ? '円' : 'USドル'}</dt>
                <dd><strong>{formatMoney(c.amount, c.currency)}</strong>{c.currency === 'USD' ? <span className="cell-sub">{formatMoney(c.valueJpy, 'JPY')}相当</span> : null}</dd>
              </div>)}
              {Number(detail.reservedCashJpy) !== 0 ? <><dt>注文拘束（円）</dt><dd>{formatMoney(detail.reservedCashJpy, 'JPY')}</dd></> : null}
              {Number(detail.reservedCashUsd ?? 0) !== 0 ? <><dt>注文拘束（USD）</dt><dd>{formatMoney(detail.reservedCashUsd, 'USD')}</dd></> : null}
            </dl> : <Empty>現金なし</Empty>}
          </Section>
          <AccountOpenOrders accountId={accountId} />
          <Section title="入出金・取引" flush label="履歴" meta={isDetail ? detail.ruleVersion : undefined}>
            {detail.recentLedger.length ? <div className="list">
              {detail.recentLedger.slice(0, isDetail ? 20 : 8).map((e, i) => (
                <div className="list-row" key={`${e.createdAt}-${i}`}>
                  <span className="cell-link"><span className="cell-title">{ledgerKindLabel(e.kind)}</span><span className="cell-sub">{formatTime(e.createdAt)}</span></span>
                  <span className={`end ${changeClass(e.amount)}`}>{formatMoney(e.amount, e.currency === 'USD' ? 'USD' : 'JPY', { signed: true })}</span>
                </div>
              ))}
            </div> : <Empty>履歴はありません</Empty>}
            {isDetail ? <div className="section-foot">評価基準 {detail.valuation.quoteSource} · FX {detail.valuation.fxRate ?? '—'} · {formatTime(detail.valuation.fxAsOf)}</div> : null}
          </Section>
        </div>
      </div>

      <Dialog open={convertOpen} onClose={closeConversion} title="両替" busy={converting}>
        <div className="form-grid">
          <Field label="両替元">
            <Select disabled={converting} value={convertFrom} onChange={(e) => { const v = e.target.value as Currency; setConvertFrom(v); setConvertTo(v === 'JPY' ? 'USD' : 'JPY'); resetConversionQuote() }}>
              <option value="JPY">JPY</option><option value="USD">USD</option>
            </Select>
          </Field>
          <Field label="両替先"><Input value={convertTo} readOnly /></Field>
          <Field label="金額"><Input disabled={converting} inputMode="decimal" value={convertAmount} onChange={(e) => { setConvertAmount(e.target.value); resetConversionQuote() }} /></Field>
        </div>
        {convertQuote ? (
          <dl className="summary-list">
            {convertFrozen ? <div><dt>確定対象</dt><dd>{convertFrozen.input.fromCurrency} {formatNumber(convertFrozen.input.amount, 2)} → {convertFrozen.input.toCurrency}</dd></div> : <div><dt>確定対象</dt><dd className="danger-text">見積が古いため再確認してください</dd></div>}
            <div><dt>概算受取（確定時レート）</dt><dd>{formatMoney(convertQuote.toAmount, convertQuote.toCurrency as Currency)}</dd></div>
            <div><dt>レート</dt><dd>{usdJpyRate(convertQuote)}</dd></div>
            <div><dt>スプレッド</dt><dd>{formatMoney(convertQuote.spreadJpy, 'JPY')}</dd></div>
          </dl>
        ) : null}
        {actionError ? <ErrorNote>{actionError}</ErrorNote> : null}
        <div className="dialog-actions">
          <Button variant="secondary" disabled={converting} onClick={closeConversion}>閉じる</Button>
          {!convertFrozen && !converting ? <Button onClick={() => void (async () => {
            setConvertQuoting(true); setActionError(null)
            const requested = { accountId, fromCurrency: convertFrom, toCurrency: convertTo, amount: convertAmount }
            const seq = ++convertSeq.current
            try {
              const q = await conversions.quote({ fromCurrency: requested.fromCurrency, toCurrency: requested.toCurrency, amount: requested.amount })
              if (seq !== convertSeq.current || requested.accountId !== accountId || requested.fromCurrency !== convertFrom ||
                  requested.toCurrency !== convertTo || requested.amount !== convertAmount) {
                return
              }
              setConvertQuote(q)
              setConvertFrozen({ input: requested, expectedVersion: detailVersion })
            } catch (err) { if (seq === convertSeq.current) setActionError(err instanceof Error ? err.message : '両替できません') }
            finally { if (seq === convertSeq.current) setConvertQuoting(false) }
          })()} disabled={convertQuoting || busy}>{convertQuoting ? '確認中…' : '確認'}</Button> : <Button onClick={() => void (async () => {
            if (!convertFrozen || convertFrozen.input.accountId !== accountId || convertFrozen.expectedVersion !== detailVersion) {
              resetConversionQuote()
              setActionError('口座が更新されました。もう一度確認してください。')
              return
            }
            setConverting(true); setBusy(true); setActionError(null)
            const op = beginOperation('convert', accountId, { ...convertFrozen.input, expectedVersion: convertFrozen.expectedVersion }, convertFrozen.expectedVersion)
            try {
              await conversions.commit(convertFrozen.input, op.key)
              completeOperation(op)
              setConvertOpen(false); setConvertQuote(null); setConvertFrozen(null); reload(); void refreshAccounts()
            } catch (err) { settleFailedOperation(op, err); setActionError(err instanceof Error ? err.message : '両替できません') }
            finally { setConverting(false); setBusy(false) }
          })()} disabled={busy || !convertFrozen}>{converting ? '両替中…' : '両替する'}</Button>}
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

/** A conversion rate as people read it, always yen per dollar (1ドル=160.82円), whichever way the money moves. */
function usdJpyRate(q: ConversionQuote): string {
  const rate = Number(q.rate)
  if (!Number.isFinite(rate) || rate <= 0) return '—'
  const yenPerDollar = q.fromCurrency === 'JPY' ? 1 / rate : rate
  return `1ドル = ${yenPerDollar.toLocaleString('ja-JP', { minimumFractionDigits: 2, maximumFractionDigits: 2 })}円`
}
