import { lazy, Suspense, useEffect } from 'react'
import { Link, Navigate, Route, Routes, useLocation, useNavigate, useNavigationType } from 'react-router-dom'
import { returnPath } from './authRedirect'
import {
  Avatar, Button, CounterBadge, FluentProvider, Menu, MenuDivider, MenuItem, MenuList, MenuPopover, MenuTrigger,
  Tooltip, webDarkTheme, webLightTheme,
} from '@fluentui/react-components'
import type { Theme } from '@fluentui/react-components'
import {
  AlertRegular, ArrowTrendingLinesFilled, ArrowTrendingLinesRegular, DocumentBulletListFilled, DocumentBulletListRegular,
  HomeFilled, HomeRegular, NotebookFilled, NotebookRegular, SearchRegular, SettingsRegular, SignOutRegular,
} from '@fluentui/react-icons'
import { AppProvider, useApp } from './state'
import { HomePage } from './pages/HomePage'
import { AccountPage } from './pages/AccountPage'
import { MarketPage } from './pages/MarketPage'
import { InstrumentPage } from './pages/InstrumentPage'
import { OrdersPage } from './pages/OrdersPage'
import { AuthPage } from './pages/AuthPage'
import { HeaderSearch } from './components/HeaderSearch'
import { ThemeProvider, useColorTheme } from './theme'
const OrderDetailPage = lazy(() => import('./pages/OrderDetailPage').then((m) => ({ default: m.OrderDetailPage })))
const TransferPage = lazy(() => import('./pages/TransferPage').then((m) => ({ default: m.TransferPage })))
const SettingsPage = lazy(() => import('./pages/SettingsPage').then((m) => ({ default: m.SettingsPage })))
const NotificationsPage = lazy(() => import('./pages/NotificationsPage').then((m) => ({ default: m.NotificationsPage })))
const JournalPage = lazy(() => import('./pages/JournalPage').then((m) => ({ default: m.JournalPage })))

type Section = 'home' | 'market' | 'orders' | 'journal'

function sectionFor(pathname: string, fromAccount: boolean): Section | undefined {
  if (pathname.startsWith('/instruments/')) return fromAccount ? 'home' : 'market'
  if (pathname.startsWith('/market')) return 'market'
  if (pathname.startsWith('/orders')) return 'orders'
  if (pathname.startsWith('/journal')) return 'journal'
  if (pathname === '/' || pathname.startsWith('/accounts/')) return 'home'
  return undefined
}

const nav: Array<{ value: Section; label: string; to: string; icon: React.ReactElement; active: React.ReactElement }> = [
  { value: 'home', label: 'ホーム', to: '/', icon: <HomeRegular />, active: <HomeFilled /> },
  { value: 'market', label: 'マーケット', to: '/market', icon: <ArrowTrendingLinesRegular />, active: <ArrowTrendingLinesFilled /> },
  { value: 'orders', label: '注文', to: '/orders', icon: <DocumentBulletListRegular />, active: <DocumentBulletListFilled /> },
  { value: 'journal', label: 'メモ', to: '/journal', icon: <NotebookRegular />, active: <NotebookFilled /> },
]

function Shell({ children }: { children: React.ReactNode }) {
  const { accounts, selectedAccount, selectAccount, unread, user, logout } = useApp()
  const location = useLocation()
  const navigate = useNavigate()
  const navigationType = useNavigationType()
  useEffect(() => {
    if (navigationType !== 'POP') window.scrollTo({ top: 0 })
  }, [location.pathname, navigationType])
  const selected = sectionFor(location.pathname, typeof location.state?.fromAccountId === 'string')
  const accountRoute = /^\/accounts\/[^/]+\/?$/.test(location.pathname)
  // Pages scoped to one account show the switch here; the instrument page
  // keeps its order-account picker beside buy/sell instead.
  const showAccountSwitch = accounts.length > 0 && (accountRoute || location.pathname.startsWith('/orders') || location.pathname === '/journal')
  const switchAccount = (id: string) => {
    selectAccount(id)
    if (accountRoute) navigate(`/accounts/${id}`)
  }
  const tradeDock = location.pathname.startsWith('/instruments/')
  const initial = (user?.email ?? 'k').slice(0, 1).toUpperCase()
  const links = (variant: 'rail' | 'bar') => nav.map((item) => (
    <Link key={item.value} to={item.to} className={`nav-item nav-${variant}`} aria-current={selected === item.value ? 'page' : undefined}>
      <span className="nav-icon" aria-hidden="true">{selected === item.value ? item.active : item.icon}</span>
      <span className="nav-label">{item.label}</span>
    </Link>
  ))
  return (
    <div className={`app-shell${tradeDock ? ' has-trade-dock' : ''}`}>
      <a className="skip-link" href="#main-content">本文へ</a>
      <header className="app-header">
        <Link to="/" className="app-brand" aria-label="ホーム">
          <img className="brand-mark" src="/apple-touch-icon.png" alt="" />
          <span className="brand-name">kabu-sim</span>
        </Link>
        <div className={`header-search${showAccountSwitch ? ' has-account' : ''}`}><HeaderSearch /></div>
        <div className="header-actions">
          {showAccountSwitch ? <Tooltip content="銘柄を検索" relationship="label">
            <Button appearance="transparent" className="header-icon header-search-icon" icon={<SearchRegular />} aria-label="銘柄を検索" onClick={() => navigate('/market')} />
          </Tooltip> : null}
          {showAccountSwitch ? (
            <label className="header-account">
              <span className="visually-hidden">口座</span>
              <select aria-label="口座" value={selectedAccount?.id ?? ''} onChange={(e) => switchAccount(e.target.value)}>
                {accounts.map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}
              </select>
            </label>
          ) : null}
          <Tooltip content={unread ? `通知 ${unread}件` : '通知'} relationship="label">
            <Button appearance="transparent" className="header-icon" icon={<AlertRegular />} onClick={() => navigate('/notifications')}
              aria-label={unread ? `通知 ${unread}` : '通知'}>
              {unread ? <CounterBadge className="header-badge" count={unread} overflowCount={9} size="small" color="danger" /> : null}
            </Button>
          </Tooltip>
          <Tooltip content="設定" relationship="label">
            <Button appearance="transparent" className="header-icon header-settings" icon={<SettingsRegular />} aria-label="設定" onClick={() => navigate('/settings')} />
          </Tooltip>
          <Menu>
            <MenuTrigger disableButtonEnhancement>
              <Button appearance="transparent" className="header-icon" aria-label="メニュー" icon={<Avatar size={28} name={user?.email} initials={initial} color="neutral" />} />
            </MenuTrigger>
            <MenuPopover><MenuList>
              {user ? <MenuItem disabled>{user.email}</MenuItem> : null}
              <MenuDivider />
              <MenuItem icon={<SettingsRegular />} onClick={() => navigate('/settings')}>設定</MenuItem>
              {user ? <MenuItem icon={<SignOutRegular />} onClick={() => { void logout().then((done) => { if (done) navigate('/login') }) }}>ログアウト</MenuItem> : null}
            </MenuList></MenuPopover>
          </Menu>
        </div>
      </header>
      <div className="app-body">
        <nav className="app-rail" aria-label="主要">{links('rail')}</nav>
        <main className="app-main" id="main-content">{children}</main>
      </div>
      {tradeDock ? null : <nav className="app-bottom-nav" aria-label="主要">{links('bar')}</nav>}
    </div>
  )
}

/** Shown until it is known whether the viewer is signed in. */
function Boot() {
  const { bootError, retryBoot } = useApp()
  if (!bootError) return <div className="boot">kabu-sim</div>
  return (
    <div className="boot" role="alert">
      <p>{bootError}</p>
      <Button appearance="primary" onClick={retryBoot}>再試行</Button>
    </div>
  )
}
function RequireAuth({ children }: { children: React.ReactNode }) {
  const { user, booting, bootError } = useApp()
  const location = useLocation()
  if (booting || bootError) return <Boot />
  if (!user) return <Navigate to="/login" replace state={{ from: location.pathname + location.search }} />
  return <>{children}</>
}
function PublicOnly({ children }: { children: React.ReactNode }) {
  const { user, booting, bootError } = useApp()
  const location = useLocation()
  if (booting || bootError) return <Boot />
  if (user) return <Navigate to={returnPath(location.state)} replace />
  return <>{children}</>
}
function Toaster() {
  const { toast } = useApp()
  return toast ? <div className="toast" role="status">{toast}</div> : null
}
function AppRoutes() {
  return (
    <Suspense fallback={<div className="boot">kabu-sim</div>}>
      <Routes>
        <Route path="/login" element={<PublicOnly><AuthPage mode="login" /></PublicOnly>} />
        <Route path="/register" element={<PublicOnly><AuthPage mode="register" /></PublicOnly>} />
        <Route path="/" element={<RequireAuth><Shell><HomePage /></Shell></RequireAuth>} />
        <Route path="/accounts/:accountId" element={<RequireAuth><Shell><AccountPage /></Shell></RequireAuth>} />
        <Route path="/accounts/:accountId/transfer" element={<RequireAuth><Shell><TransferPage /></Shell></RequireAuth>} />
        <Route path="/market" element={<RequireAuth><Shell><MarketPage /></Shell></RequireAuth>} />
        <Route path="/instruments/:instrumentId" element={<RequireAuth><Shell><InstrumentPage /></Shell></RequireAuth>} />
        <Route path="/orders" element={<RequireAuth><Shell><OrdersPage /></Shell></RequireAuth>} />
        <Route path="/orders/:orderId" element={<RequireAuth><Shell><OrderDetailPage /></Shell></RequireAuth>} />
        <Route path="/notifications" element={<RequireAuth><Shell><NotificationsPage /></Shell></RequireAuth>} />
        <Route path="/settings" element={<RequireAuth><Shell><SettingsPage /></Shell></RequireAuth>} />
        <Route path="/journal" element={<RequireAuth><Shell><JournalPage /></Shell></RequireAuth>} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
    </Suspense>
  )
}

// Fluent 2 web themes with the font stack extended for Japanese text.
const fontFamily = '"Segoe UI Variable Text", "Segoe UI", "Noto Sans JP", "Hiragino Sans", "Yu Gothic UI", "Meiryo", system-ui, sans-serif'
const lightTheme: Theme = { ...webLightTheme, fontFamilyBase: fontFamily }
const darkTheme: Theme = { ...webDarkTheme, fontFamilyBase: fontFamily }

function ThemedApp() {
  const { resolved } = useColorTheme()
  return (
    <FluentProvider theme={resolved === 'dark' ? darkTheme : lightTheme} className="fluent-root">
      <AppProvider><AppRoutes /><Toaster /></AppProvider>
    </FluentProvider>
  )
}

export default function App() {
  return <ThemeProvider><ThemedApp /></ThemeProvider>
}
