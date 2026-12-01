import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import {
  Button, Dialog, DialogActions, DialogBody, DialogContent, DialogSurface, DialogTitle,
  Field, Input, Select, Spinner, makeStyles, tokens,
} from '@fluentui/react-components'
import { AddRegular } from '@fluentui/react-icons'
import { accounts as accountsApi } from '../api'
import { changeClass, formatMoney, formatPercent, modeLabel } from '../format'
import { useApp } from '../state'
import type { Currency, Mode } from '../types'

const useStyles = makeStyles({
  head: { display: 'flex', alignItems: 'flex-end', justifyContent: 'space-between', gap: '16px', marginBottom: '16px', flexWrap: 'wrap' },
  eyebrow: { margin: 0, fontSize: '12px', color: tokens.colorNeutralForeground3 },
  title: { margin: '4px 0 0', fontSize: '24px', lineHeight: '32px', fontWeight: 600 },
  summary: { display: 'flex', justifyContent: 'space-between', gap: '24px', padding: '16px 0', borderBottom: `1px solid ${tokens.colorNeutralStroke2}`, flexWrap: 'wrap' },
  totalLabel: { fontSize: '12px', color: tokens.colorNeutralForeground3 },
  total: { display: 'block', fontSize: 'clamp(20px, 6vw, 32px)', lineHeight: '40px', fontWeight: 600, fontVariantNumeric: 'tabular-nums', whiteSpace: 'nowrap' },
  meta: { display: 'flex', gap: '12px', marginTop: '4px', fontSize: '13px', color: tokens.colorNeutralForeground2, flexWrap: 'wrap', overflowWrap: 'anywhere' },
  accounts: { display: 'flex', flexDirection: 'column', minWidth: 0 },
  row: {
    display: 'grid', gridTemplateColumns: 'minmax(0,1fr) minmax(0,auto)', gap: '16px', alignItems: 'center',
    width: '100%', padding: '16px 0', border: 0, borderBottom: `1px solid ${tokens.colorNeutralStroke2}`,
    background: 'transparent', color: 'inherit', textAlign: 'left', cursor: 'pointer', minWidth: 0,
    ':hover': { backgroundColor: tokens.colorNeutralBackground1Hover },
    '@media (max-width: 320px)': { gridTemplateColumns: 'minmax(0,1fr)', rowGap: '8px' },
  },
  name: { display: 'block', fontSize: '16px', fontWeight: 600, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', minWidth: 0 },
  amount: { display: 'block', fontSize: '16px', fontWeight: 600, fontVariantNumeric: 'tabular-nums', whiteSpace: 'nowrap', textAlign: 'right', overflowWrap: 'anywhere' },
  sub: { display: 'flex', gap: '12px', marginTop: '4px', fontSize: '12px', color: tokens.colorNeutralForeground3, flexWrap: 'wrap', overflowWrap: 'anywhere' },
  value: { textAlign: 'right', fontVariantNumeric: 'tabular-nums', minWidth: 0, '@media (max-width: 320px)': { textAlign: 'left' } },
  form: { display: 'flex', flexDirection: 'column', gap: '12px' },
})

export function HomePage() {
  const { accounts, refreshAccounts, selectedAccount, selectAccount, booting } = useApp()
  const navigate = useNavigate()
  const s = useStyles()
  const [creating, setCreating] = useState(false)
  const [name, setName] = useState('')
  const [mode, setMode] = useState<Mode>('EASY')
  const [funds, setFunds] = useState('2000000')
  const [currency, setCurrency] = useState<Currency>('JPY')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const total = accounts.reduce((sum, a) => sum + Number(a.totalAssetsJpy), 0)
  const funding = accounts.reduce((sum, a) => sum + Number(a.fundingJpy), 0)
  const pnl = total - funding

  const create = async () => {
    setBusy(true); setError(null)
    try {
      const result = await accountsApi.create({ name: name.trim() || undefined, mode, initialFunds: funds, currency })
      await refreshAccounts(); selectAccount(result.account.id); setCreating(false); setName('')
      navigate(`/accounts/${result.account.id}`)
    } catch (err) { setError(err instanceof Error ? err.message : '口座を作成できません') }
    finally { setBusy(false) }
  }
  if (booting) return <Spinner label="読み込み中" />

  return (
    <div className="page">
      <header className={s.head}>
        <div><p className={s.eyebrow}>全口座</p><h1 className={s.title}>ホーム</h1></div>
        <Button appearance="subtle" icon={<AddRegular />} onClick={() => setCreating(true)}>口座を追加</Button>
      </header>
      {accounts.length ? (
        <section className={s.summary}>
          <div>
            <span className={s.totalLabel}>総資産</span>
            <strong className={s.total}>{formatMoney(total, 'JPY')}</strong>
            <div className={s.meta}><span className={changeClass(pnl)}>{pnl >= 0 ? '+' : ''}{formatMoney(pnl, 'JPY')}</span><span>入出金除く</span></div>
          </div>
          <div className={s.meta}>元本 {formatMoney(funding, 'JPY')} · {accounts.length}口座</div>
        </section>
      ) : null}
      <div className={s.accounts}>
        {accounts.map((a) => (
          <button key={a.id} className={s.row} onClick={() => { selectAccount(a.id); navigate(`/accounts/${a.id}`) }}>
            <span>
              <span className={s.name}>{a.name}</span>
              <span className={s.sub}>
                <span>{modeLabel(a.mode)}</span><span>{a.holdingsCount}銘柄</span>
                <span className={changeClass(a.investmentPnlJpy)}>損益 {Number(a.investmentPnlJpy) >= 0 ? '+' : ''}{formatMoney(a.investmentPnlJpy, 'JPY')}</span>
              </span>
              {a.marginCall.callStatus === 'CALL' ? <span className="danger-text">追証</span> : null}
            </span>
            <span className={s.value}>
              <span className={s.amount}>{formatMoney(a.totalAssetsJpy, 'JPY')}</span>
              <span className={s.sub}><span>収益 {formatPercent(a.returnPercent)}</span>{selectedAccount?.id === a.id ? <span>選択中</span> : null}</span>
            </span>
          </button>
        ))}
      </div>
      <Dialog open={creating} onOpenChange={(_, d) => setCreating(d.open)}>
        <DialogSurface>
          <DialogBody>
            <DialogTitle>口座を追加</DialogTitle>
            <DialogContent>
              <div className={s.form}>
                <Field label="名前"><Input value={name} onChange={(_, d) => setName(d.value)} placeholder="メイン口座" /></Field>
                <Field label="モード"><Select value={mode} onChange={(e) => setMode(e.target.value as Mode)}><option value="EASY">かんたん</option><option value="FULL">本格</option></Select></Field>
                <Field label="初期資金"><Input inputMode="decimal" value={funds} onChange={(_, d) => setFunds(d.value)} /></Field>
                <Field label="通貨"><Select value={currency} onChange={(e) => setCurrency(e.target.value as Currency)}><option value="JPY">円</option><option value="USD">USD</option></Select></Field>
                {error ? <div className="danger-text">{error}</div> : null}
              </div>
            </DialogContent>
            <DialogActions>
              <Button appearance="secondary" onClick={() => setCreating(false)}>閉じる</Button>
              <Button appearance="primary" onClick={() => void create()} disabled={busy}>{busy ? '作成中…' : '作成'}</Button>
            </DialogActions>
          </DialogBody>
        </DialogSurface>
      </Dialog>
    </div>
  )
}
