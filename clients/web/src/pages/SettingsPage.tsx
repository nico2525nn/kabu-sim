import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { auth } from '../api'
import { formatDateTime } from '../format'
import { useApp } from '../state'
import { useColorTheme, type ThemePreference } from '../theme'
import type { Density } from '../types'
import { Button, ErrorNote, Field, Input, PageHeader, Section, Segmented, Select, Spinner, useResource } from '../components/ui'
import { Checkbox } from '@fluentui/react-components'

function deviceLabel(ua: string): string {
  if (!ua) return '不明な端末'
  if (/kabu-sim-android|okhttp/i.test(ua)) return 'Androidアプリ'
  const os = /Android/.test(ua) ? 'Android' : /iPhone|iPad/.test(ua) ? 'iOS' : /Windows/.test(ua) ? 'Windows' : /Mac OS X/.test(ua) ? 'macOS' : /Linux/.test(ua) ? 'Linux' : ''
  const browser = /Edg\//.test(ua) ? 'Edge' : /Chrome\//.test(ua) ? 'Chrome' : /Firefox\//.test(ua) ? 'Firefox' : /Safari\//.test(ua) ? 'Safari' : /python|curl/i.test(ua) ? 'APIクライアント' : 'ブラウザ'
  return os ? `${browser}（${os}）` : browser
}

const timezones = ['Asia/Tokyo', 'UTC', 'America/New_York', 'Europe/London']

export function SettingsPage() {
  const { user, settings, capabilities, sseStatus, updateSettings, setDensity, logout, showToast } = useApp()
  const navigate = useNavigate()
  const { data: sessions, error: sessionsError, reload: reloadSessions } = useResource(() => auth.sessions(), [])
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [allSessions, setAllSessions] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const { preference: theme, setPreference: setTheme } = useColorTheme()

  const save = async (update: () => Promise<void>) => {
    setError(null)
    try { await update() } catch (err) { setError(err instanceof Error ? err.message : '保存できません') }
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

  // This device first, then the most recently used; revoked sessions are history, not devices.
  const activeSessions = (sessions?.sessions ?? []).filter((x) => !x.revokedAt)
    .sort((a, b) => Number(b.id === sessions?.currentSessionId) - Number(a.id === sessions?.currentSessionId) || Date.parse(b.lastSeenAt) - Date.parse(a.lastSeenAt))
  const shownSessions = allSessions ? activeSessions : activeSessions.slice(0, 4)
  return (
    <div className="page settings-page">
      <PageHeader title="設定" meta={<span>{user?.email}</span>} />
      {error ? <ErrorNote>{error}</ErrorNote> : null}
      <div className="grid grid-halves">
        <div className="stack">
          <Section title="表示" label="表示">
            <div className="form-grid two">
              <Field label="情報量">
                <Segmented value={(settings?.density ?? 'BEGINNER') as Density} onChange={(d) => void save(() => setDensity(d))}
                  options={[{ value: 'BEGINNER', label: 'ひかえめ' }, { value: 'DETAIL', label: '詳細' }]} />
              </Field>
              <Field label="配色">
                <Select value={theme} onChange={(e) => setTheme(e.target.value as ThemePreference)}><option value="system">端末に合わせる</option><option value="light">ライト</option><option value="dark">ダーク</option></Select>
              </Field>
            </div>
          </Section>
          <Section title="通知" label="通知">
            <div className="stack" style={{ gap: 4 }}>
              {[['executions', '約定・失効'], ['alerts', '価格アラート'], ['events', '決算・配当予定']].map(([key, label]) => (
                <Checkbox key={key} checked={settings?.notifications[key] !== false} onChange={(_, data) => void save(() => updateSettings({ notifications: { [key]: data.checked === true } }))} label={label} />
              ))}
              <Checkbox checked={settings?.dailySummary ?? false} onChange={(_, data) => void save(() => updateSettings({ dailySummary: data.checked === true }))} label="日次サマリー" />
              {settings?.dailySummary ? <Field label="日次サマリーのタイムゾーン">
                <Select value={settings.timezone} onChange={(e) => { const timezone = e.target.value; void save(() => updateSettings({ timezone })) }}>
                  {timezones.map((tz) => <option key={tz} value={tz}>{tz}</option>)}
                </Select>
              </Field> : null}
            </div>
          </Section>
          <Section title="接続" label="接続" actions={<span className={`status-dot ${sseStatus}`}>{sseStatus === 'open' ? 'リアルタイム更新中' : sseStatus === 'error' ? '再接続中' : '接続中'}</span>}>
            <dl className="kv">
              <dt>価格の更新</dt><dd>{capabilities?.provider.quoteStream ? '提供元ストリーム' : '定期取得'}</dd>
              <dt>取得元</dt><dd>{capabilities?.provider.provider} {capabilities?.provider.providerVersion}</dd>
              <dt>取引ルール</dt><dd>{capabilities?.ruleSet.version}</dd>
            </dl>
          </Section>
        </div>
        <div className="stack">
          <Section title="パスワード" label="認証">
            <div className="form-grid two">
              <Field label="現在のパスワード"><Input type="password" value={current} onChange={(e) => setCurrent(e.target.value)} autoComplete="current-password" /></Field>
              <Field label="新しいパスワード" hint="10文字以上"><Input type="password" value={next} onChange={(e) => setNext(e.target.value)} autoComplete="new-password" /></Field>
            </div>
            <div className="dialog-actions" style={{ marginTop: 4 }}><Button variant="secondary" onClick={() => void changePassword()} disabled={busy || !current || next.length < 10}>変更</Button></div>
            <p className="fine-print">ログイン中の端末からのみ変更できます。メールでの再設定や復旧コードはありません。</p>
          </Section>
          <Section title="ログイン中の端末" meta={`${activeSessions.length}`} flush label="端末">
            {sessionsError ? <div style={{ padding: '0 16px 12px' }}><ErrorNote>{sessionsError}</ErrorNote></div> : !sessions ? <Spinner /> : <div className="list">{shownSessions.map((s) => (
              <div className="list-row" key={s.id}>
                <span className="cell-link"><span className="cell-title">{s.id === sessions.currentSessionId ? 'この端末' : deviceLabel(s.userAgent)}</span><span className="cell-sub" title={s.userAgent}>{s.id === sessions.currentSessionId ? `${deviceLabel(s.userAgent)} · ` : ''}最終 {formatDateTime(s.lastSeenAt)}{s.ip ? ` · ${s.ip}` : ''}</span></span>
                <span className="end">{s.id === sessions.currentSessionId ? null : <Button variant="ghost" onClick={() => void revoke(s.id)}>失効</Button>}</span>
              </div>
            ))}
            {activeSessions.length > shownSessions.length || allSessions ? <div className="list-row"><Button variant="ghost" onClick={() => setAllSessions(!allSessions)}>{allSessions ? '折りたたむ' : `ほかの端末をすべて表示（${activeSessions.length - shownSessions.length}）`}</Button></div> : null}
            </div>}
          </Section>
          <Section title="データ" label="データ">
            <div className="toolbar">
              <Link className="fui-Button-like" to="/journal">メモを開く</Link>
              <Button variant="danger" onClick={() => void logout().then((done) => { if (done) navigate('/login') })}>ログアウト</Button>
            </div>
          </Section>
        </div>
      </div>
    </div>
  )
}
