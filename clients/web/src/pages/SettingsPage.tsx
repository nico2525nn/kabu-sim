import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { auth } from '../api'
import { formatDateTime, densityLabel } from '../format'
import { useApp } from '../state'
import { useColorTheme, type ThemePreference } from '../theme'
import type { Density } from '../types'
import { Button, Card, ErrorNote, Field, Input, Segmented, Select, Spinner, useResource } from '../components/ui'
import { Checkbox } from '@fluentui/react-components'

const timezones = ['Asia/Tokyo', 'UTC', 'America/New_York', 'Europe/London']

export function SettingsPage() {
  const { user, settings, capabilities, sseStatus, updateSettings, setDensity, logout, showToast } = useApp()
  const navigate = useNavigate()
  const { data: sessions, error: sessionsError, reload: reloadSessions } = useResource(() => auth.sessions(), [])
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const { preference: theme, setPreference: setTheme } = useColorTheme()

  const saveDensity = async (density: Density) => {
    try { await setDensity(density) } catch (err) { setError(err instanceof Error ? err.message : '保存できません') }
  }
  const toggleNotification = async (key: string) => {
    if (!settings) return
    const notifications = { ...settings.notifications, [key]: !settings.notifications[key] }
    try { await updateSettings({ notifications }) } catch (err) { setError(err instanceof Error ? err.message : '保存できません') }
  }
  const changePassword = async () => {
    setBusy(true); setError(null)
    try {
      await auth.password({ currentPassword: current, newPassword: next })
      setCurrent(''); setNext(''); showToast('パスワードを変更しました')
      reloadSessions()
    } catch (err) { setError(err instanceof Error ? err.message : '変更できません') }
    finally { setBusy(false) }
  }
  const revoke = async (id: string) => {
    try { await auth.revokeSession(id); reloadSessions() } catch (err) { setError(err instanceof Error ? err.message : '失効できません') }
  }

  return (
    <div className="page settings-page">
      <header className="page-head"><div><p className="eyebrow">設定</p><h1>設定</h1></div></header>
      {error ? <ErrorNote>{error}</ErrorNote> : null}

      <Card>
        <div className="card-head"><h2>表示</h2><span className="muted">{settings ? densityLabel(settings.density) : ''}</span></div>
        <div className="form-grid">
          <Field label="情報量">
            <Segmented value={(settings?.density ?? 'BEGINNER') as Density} onChange={(d) => void saveDensity(d)}
              options={[{ value: 'BEGINNER', label: 'ひかえめ' }, { value: 'DETAIL', label: '詳細' }]} />
          </Field>
          <Field label="配色">
            <Select value={theme} onChange={(e) => setTheme(e.target.value as ThemePreference)}><option value="system">端末</option><option value="light">明るい</option><option value="dark">暗い</option></Select>
          </Field>
          <Field label="タイムゾーン">
            <Select value={settings?.timezone ?? 'Asia/Tokyo'} onChange={(e) => void updateSettings({ timezone: e.target.value })}>
              {timezones.map((tz) => <option key={tz} value={tz}>{tz}</option>)}
            </Select>
          </Field>
        </div>
        <p className="fine-print">表示密度は取引モードと独立です。</p>
      </Card>

      <Card>
        <div className="card-head"><h2>通知</h2><span className="muted">アプリ内</span></div>
        <div className="form-grid">
          {[['executions', '約定・失効'], ['alerts', '価格アラート'], ['events', '決算・配当予定']].map(([key, label]) => (
            <Checkbox key={key} checked={settings?.notifications[key] !== false} onChange={() => void toggleNotification(key)} label={label} />
          ))}
          <Checkbox checked={settings?.dailySummary ?? false} onChange={(_, data) => void updateSettings({ dailySummary: data.checked === true })} label="日次サマリー" />
        </div>
        <p className="fine-print">市場の開始・終了は通知しません。メール通知はありません。</p>
      </Card>

      <Card>
        <div className="card-head"><h2>接続</h2><span className={`status-dot ${sseStatus}`}>{sseStatus === 'open' ? '更新中' : sseStatus === 'error' ? '再接続' : '接続'}</span></div>
        <div className="row-line"><span>価格ストリーム</span><span className="muted">{capabilities?.provider.quoteStream ? '提供元ストリーム' : '制限付きポーリング'}</span></div>
        <div className="row-line"><span>取得元</span><span className="muted">{capabilities?.provider.provider} {capabilities?.provider.providerVersion}</span></div>
        <div className="row-line"><span>ルール</span><span className="muted">{capabilities?.ruleSet.version}</span></div>
      </Card>

      <Card>
        <div className="card-head"><h2>認証</h2><span className="muted">{user?.email}</span></div>
        <div className="form-grid">
          <Field label="現在のパスワード"><Input type="password" value={current} onChange={(e) => setCurrent(e.target.value)} autoComplete="current-password" /></Field>
          <Field label="新しいパスワード" hint="10文字以上"><Input type="password" value={next} onChange={(e) => setNext(e.target.value)} autoComplete="new-password" /></Field>
        </div>
        <Button variant="secondary" onClick={() => void changePassword()} disabled={busy || !current || next.length < 10}>変更</Button>
        <p className="fine-print">有効なログイン中の端末からのみ変更できます。メール・復旧コードによる再設定はありません。</p>
      </Card>

      <Card>
        <div className="card-head"><h2>端末</h2><span className="muted">{sessions?.sessions.length ?? 0}</span></div>
        {sessionsError ? <ErrorNote>{sessionsError}</ErrorNote> : !sessions ? <Spinner /> : sessions.sessions.map((s) => (
          <div className="session-row" key={s.id}>
            <div><strong>{s.id === sessions.currentSessionId ? 'この端末' : '別の端末'}</strong><span className="muted block">{s.userAgent || '—'}</span></div>
            <span className="muted">{formatDateTime(s.lastSeenAt)}</span>
            {s.revokedAt ? <span className="badge">失効</span> : <Button variant="ghost" onClick={() => void revoke(s.id)}>失効</Button>}
          </div>
        ))}
      </Card>

      <Card>
        <div className="card-head"><h2>データ</h2></div>
        <Link className="button secondary" to="/journal">ジャーナル</Link>
        <Button variant="danger" onClick={() => void logout().then(() => navigate('/login'))}>ログアウト</Button>
      </Card>
    </div>
  )
}
