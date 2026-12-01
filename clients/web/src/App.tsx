import { useEffect, useMemo } from 'react'
import { Link, Navigate, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import {
  Button, FluentProvider, Menu, MenuItem, MenuList, MenuPopover, MenuTrigger,
  Select, Tab, TabList, Tooltip, makeStyles, tokens, webDarkTheme, webLightTheme,
} from '@fluentui/react-components'
import {
  AlertRegular, HomeRegular, MoreHorizontalRegular, SearchRegular, SettingsRegular, ReceiptRegular,
} from '@fluentui/react-icons'
import { AppProvider, useApp } from './state'
import { HomePage } from './pages/HomePage'
import { AccountPage } from './pages/AccountPage'
import { MarketPage } from './pages/MarketPage'
import { InstrumentPage } from './pages/InstrumentPage'
import { OrdersPage } from './pages/OrdersPage'
import { OrderDetailPage } from './pages/OrderDetailPage'
import { TransferPage } from './pages/TransferPage'
import { SettingsPage } from './pages/SettingsPage'
import { NotificationsPage } from './pages/NotificationsPage'
import { AuthPage } from './pages/AuthPage'
import { JournalPage } from './pages/JournalPage'
import { modeLabel } from './format'
import { ThemeProvider, useColorTheme } from './theme'

const useStyles = makeStyles({
  root: { minHeight: '100vh', backgroundColor: tokens.colorNeutralBackground2, color: tokens.colorNeutralForeground1 },
  header: {
    position: 'sticky', top: 0, zIndex: 20, display: 'flex', alignItems: 'center', gap: '16px',
    minHeight: '56px', backgroundColor: tokens.colorNeutralBackground1,
    paddingTop: 'env(safe-area-inset-top, 0px)',
    paddingLeft: 'max(24px, env(safe-area-inset-left, 0px))',
    paddingRight: 'max(24px, env(safe-area-inset-right, 0px))',
    borderBottom: `1px solid ${tokens.colorNeutralStroke2}`,
    '@media (max-width: 720px)': {
      gap: '8px', flexWrap: 'wrap', paddingBottom: '8px',
      paddingTop: 'calc(8px + env(safe-area-inset-top, 0px))',
      paddingLeft: 'max(12px, env(safe-area-inset-left, 0px))',
      paddingRight: 'max(12px, env(safe-area-inset-right, 0px))',
    },
  },
  brand: { display: 'flex', alignItems: 'center', gap: '8px', minHeight: '44px', color: tokens.colorNeutralForeground1, textDecoration: 'none', fontWeight: 600, whiteSpace: 'nowrap' },
  brandMark: { width: '24px', height: '24px', borderRadius: '6px', display: 'grid', placeItems: 'center', backgroundColor: tokens.colorBrandBackground, color: tokens.colorNeutralForegroundOnBrand, fontSize: '14px', fontWeight: 600 },
  brandText: { '@media (max-width: 420px)': { display: 'none' } },
  spacer: { flex: 1 },
  headerActions: { display: 'flex', alignItems: 'center', justifyContent: 'flex-end', gap: '8px', minWidth: 0, maxWidth: '100%' },
  accountSelect: {
    minWidth: 0, width: 'clamp(132px, 18vw, 220px)',
    '@media (max-width: 720px)': { width: 'clamp(96px, 42vw, 150px)' },
  },
  body: {
    maxWidth: '1120px', margin: '0 auto', boxSizing: 'border-box', width: '100%',
    paddingTop: '24px', paddingBottom: 'max(24px, env(safe-area-inset-bottom, 0px))',
    paddingLeft: 'max(24px, env(safe-area-inset-left, 0px))',
    paddingRight: 'max(24px, env(safe-area-inset-right, 0px))',
    '@media (max-width: 720px)': {
      paddingTop: '16px', paddingBottom: 'calc(80px + env(safe-area-inset-bottom, 0px))',
      paddingLeft: 'max(12px, env(safe-area-inset-left, 0px))',
      paddingRight: 'max(12px, env(safe-area-inset-right, 0px))',
    },
  },
  desktopNav: {
    display: 'flex', marginLeft: '8px',
    '@media (max-width: 720px)': { display: 'none' },
  },
  main: { minWidth: 0 },
  mobileNav: {
    display: 'none', position: 'fixed', left: 0, right: 0, bottom: 0, zIndex: 20, width: '100%',
    justifyContent: 'center', backgroundColor: tokens.colorNeutralBackground1,
    borderTop: `1px solid ${tokens.colorNeutralStroke2}`, boxSizing: 'border-box',
    paddingBottom: 'env(safe-area-inset-bottom, 0px)',
    paddingLeft: 'env(safe-area-inset-left, 0px)',
    paddingRight: 'env(safe-area-inset-right, 0px)',
    overflowX: 'hidden',
    '@media (max-width: 720px)': { display: 'flex' },
  },
  mobileTab: { flex: '1 1 0', minWidth: 0, minHeight: '56px', flexDirection: 'column', gap: '4px', whiteSpace: 'nowrap' },
  mobileTabIcon: { marginLeft: 0, marginRight: 0 },
  foot: { display: 'flex', alignItems: 'center', justifyContent: 'space-between', padding: '16px 0 0', color: tokens.colorNeutralForeground3, fontSize: '12px' },
})

function Shell({ children }: { children: React.ReactNode }) {
  const { accounts, selectedAccount, selectAccount, unread, user, logout } = useApp()
  const location = useLocation()
  const navigate = useNavigate()
  const s = useStyles()
  useEffect(() => { window.scrollTo({ top: 0 }) }, [location.pathname])
  const selected = location.pathname.startsWith('/market') || location.pathname.startsWith('/instruments') ? 'market'
    : location.pathname.startsWith('/orders') ? 'orders' : 'home'
  const tabs = useMemo(() => [
    { value: 'home', label: 'ホーム', icon: <HomeRegular />, to: '/' },
    { value: 'market', label: 'マーケット', icon: <SearchRegular />, to: '/market' },
    { value: 'orders', label: '注文', icon: <ReceiptRegular />, to: '/orders' },
  ], [])
  const go = (value: string) => navigate(tabs.find((t) => t.value === value)?.to ?? '/')
  const switchAccount = (id: string) => {
    selectAccount(id)
    if (/^\/accounts\/[^/]+\/?$/.test(location.pathname)) navigate(`/accounts/${id}`)
  }

  return (
    <div className={s.root}>
      <header className={s.header}>
        <Link to="/" className={s.brand} aria-label="ホーム"><span className={s.brandMark}>k</span><span className={s.brandText}>kabu-sim</span></Link>
        <div className={s.desktopNav}>
          <TabList selectedValue={selected} onTabSelect={(_, d) => go(String(d.value))}>
            {tabs.map((t) => <Tab key={t.value} value={t.value} icon={t.icon}>{t.label}</Tab>)}
          </TabList>
        </div>
        <div className={s.spacer} />
        <div className={s.headerActions}>
          {accounts.length ? (
            <Select className={s.accountSelect} aria-label="口座" value={selectedAccount?.id ?? ''} onChange={(e) => switchAccount(e.target.value)}>
              {accounts.map((a) => <option key={a.id} value={a.id}>{a.name} · {modeLabel(a.mode)}</option>)}
            </Select>
          ) : null}
          <Tooltip content={unread ? `通知 ${unread}` : '通知'} relationship="label"><Button appearance="subtle" icon={<AlertRegular />} style={{ minWidth: 44, minHeight: 44 }} onClick={() => navigate('/notifications')} aria-label={unread ? `通知 ${unread}` : '通知'}>{unread ? (unread > 9 ? '9+' : String(unread)) : null}</Button></Tooltip>
          <Menu>
            <MenuTrigger disableButtonEnhancement><Button appearance="subtle" icon={<MoreHorizontalRegular />} aria-label="メニュー" style={{ minWidth: 44, minHeight: 44 }} /></MenuTrigger>
            <MenuPopover><MenuList>
              <MenuItem icon={<SettingsRegular />} onClick={() => navigate('/settings')}>設定</MenuItem>
              {user ? <MenuItem onClick={() => { void logout().then(() => navigate('/login')) }}>ログアウト</MenuItem> : null}
            </MenuList></MenuPopover>
          </Menu>
        </div>
      </header>
      <div className={s.body}><main className={s.main}>{children}</main></div>
      <nav className={s.mobileNav} aria-label="主要">
        <TabList selectedValue={selected} onTabSelect={(_, d) => go(String(d.value))} style={{ width: '100%', justifyContent: 'space-around' }}>
          {tabs.map((t) => <Tab key={t.value} value={t.value} icon={{ children: t.icon, className: s.mobileTabIcon }} className={s.mobileTab}>{t.label}</Tab>)}
        </TabList>
      </nav>
    </div>
  )
}

function RequireAuth({ children }: { children: React.ReactNode }) {
  const { user, booting } = useApp()
  if (booting) return <div className="boot">kabu-sim</div>
  if (!user) return <Navigate to="/login" replace />
  return <>{children}</>
}
function PublicOnly({ children }: { children: React.ReactNode }) {
  const { user, booting } = useApp()
  if (booting) return <div className="boot">kabu-sim</div>
  if (user) return <Navigate to="/" replace />
  return <>{children}</>
}
function Toaster() {
  const { toast } = useApp()
  return toast ? <div className="toast" role="status">{toast}</div> : null
}
function AppRoutes() {
  return (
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
  )
}
function ThemedApp() {
  const { resolved } = useColorTheme()
  return (
    <FluentProvider theme={resolved === 'dark' ? webDarkTheme : webLightTheme} style={{ minHeight: '100vh', width: '100%' }}>
      <AppProvider><AppRoutes /><Toaster /></AppProvider>
    </FluentProvider>
  )
}

export default function App() {
  return <ThemeProvider><ThemedApp /></ThemeProvider>
}
