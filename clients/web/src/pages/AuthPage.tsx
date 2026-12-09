import { useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router-dom'
import { returnPath } from '../authRedirect'
import { ApiError } from '../api'
import { useApp } from '../state'
import type { Mode } from '../types'
import { Button, ErrorNote, Field, Input, Segmented } from '../components/ui'

export function AuthPage({ mode: page }: { mode: 'login' | 'register' }) {
  const { login, register } = useApp()
  const navigate = useNavigate()
  const location = useLocation()
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [mode, setMode] = useState<Mode>('EASY')
  const [funds, setFunds] = useState('2000000')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError(null)
    try {
      if (page === 'login') await login(email, password)
      else await register({ email, password, mode, initialFunds: funds })
      navigate(returnPath(location.state), { replace: true })
    } catch (err) {
      setError(err instanceof ApiError ? err.message : err instanceof Error ? err.message : 'ログインできません')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="auth-page">
      <form className="card auth-card" onSubmit={submit}>
        <div className="auth-brand"><img className="brand-mark" src="/apple-touch-icon.png" alt="" />kabu-sim</div>
        <div>
          <h1>{page === 'login' ? 'ログイン' : 'アカウントを作成'}</h1>
          <p className="muted">実際の日米株価で売買を練習する仮想口座</p>
        </div>
        <Field label="メールアドレス">
          <Input type="email" autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} required />
        </Field>
        <Field label="パスワード" hint={page === 'register' ? '10文字以上' : undefined}>
          <Input type="password" autoComplete={page === 'login' ? 'current-password' : 'new-password'} value={password}
            onChange={(e) => setPassword(e.target.value)} required minLength={page === 'register' ? 10 : undefined} />
        </Field>
        {page === 'register' ? (
          <div className="form-grid two">
            <Field label="はじめのモード">
              <Segmented value={mode} onChange={setMode} options={[{ value: 'EASY', label: 'かんたん' }, { value: 'FULL', label: '本格' }]} />
            </Field>
            <Field label="初期資金（円）" hint="あとから追加できます">
              <Input inputMode="decimal" value={funds} onChange={(e) => setFunds(e.target.value)} required />
            </Field>
          </div>
        ) : null}
        {error ? <ErrorNote>{error}</ErrorNote> : null}
        <Button type="submit" disabled={busy}>{busy ? '処理中…' : page === 'login' ? 'ログイン' : '口座を作成'}</Button>
        <p className="muted">
          {page === 'login' ? <>アカウントがない場合は <Link className="text-link" to="/register">作成</Link></> : <>登録済みの場合は <Link className="text-link" to="/login">ログイン</Link></>}
        </p>
        {page === 'register' ? <p className="fine-print">確認メールは送信しません。パスワード再設定・復旧コードはありません。</p> : null}
      </form>
    </div>
  )
}
