import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { ApiError, auth, accounts as accountsApi, notifications as notificationsApi, settings as settingsApi, system, connectEvents, onSessionExpired } from './api'
import type { AccountSummary, AuthPayload, Capabilities, Density, Notification, Settings, User, Quote } from './types'
import { mergeStreamQuote } from './format'
import { readView, viewKey, writeView } from './viewStorage'

type AppContextValue = {
  booting: boolean
  /** Whether the viewer is signed in could not be asked; this is not the same as signed out. */
  bootError: string | null
  retryBoot: () => void
  user: User | null
  settings: Settings | null
  accounts: AccountSummary[]
  accountsStatus: 'loading' | 'ready' | 'error'
  selectedAccountId: string | null
  selectedAccount: AccountSummary | null
  notifications: Notification[]
  unread: number
  capabilities: Capabilities | null
  sseStatus: 'connecting' | 'open' | 'error'
  ordersRevision: number
  lastQuotes: Record<string, Quote>
  observeInstrument: (instrumentId: string) => () => void
  login: (email: string, password: string) => Promise<void>
  register: (input: { email: string; password: string; mode: 'EASY' | 'FULL'; initialFunds: string; accountName?: string }) => Promise<void>
  /** Resolves to false when the server session could not be ended; the viewer stays signed in. */
  logout: () => Promise<boolean>
  refreshAccounts: () => Promise<void>
  refreshNotifications: () => Promise<void>
  selectAccount: (id: string) => void
  updateSettings: (patch: Partial<Pick<Settings, 'density' | 'notifications' | 'dailySummary' | 'timezone'>>) => Promise<void>
  setDensity: (density: Density) => Promise<void>
  toast: string | null
  showToast: (message: string) => void
}

const AppContext = createContext<AppContextValue | null>(null)

export function AppProvider({ children }: { children: ReactNode }) {
  const [booting, setBooting] = useState(true)
  const [bootError, setBootError] = useState<string | null>(null)
  const [bootAttempt, setBootAttempt] = useState(0)
  const [user, setUser] = useState<User | null>(null)
  const [settings, setSettings] = useState<Settings | null>(null)
  const [accounts, setAccounts] = useState<AccountSummary[]>([])
  const [accountsStatus, setAccountsStatus] = useState<AppContextValue['accountsStatus']>('loading')
  const [selectedAccountId, setSelectedAccountId] = useState<string | null>(null)
  const viewer = useRef<string | undefined>(undefined)
  const [notifications, setNotifications] = useState<Notification[]>([])
  const [capabilities, setCapabilities] = useState<Capabilities | null>(null)
  const [sseStatus, setSseStatus] = useState<'connecting' | 'open' | 'error'>('connecting')
  const [ordersRevision, setOrdersRevision] = useState(0)
  const [lastQuotes, setLastQuotes] = useState<Record<string, Quote>>({})
  const [toast, setToast] = useState<string | null>(null)
  const toastTimer = useRef<number | null>(null)
  // Every credential/identity transition invalidates all private in-flight
  // responses. A stale A response must never repopulate B's session.
  const sessionEpoch = useRef(0)
  const loggingOut = useRef(false)
  const accountRead = useRef(0)
  const notificationRead = useRef(0)
  const settingsRead = useRef(0)
  const settingsWrites = useRef(Promise.resolve())

  const refreshSettings = useCallback(async () => {
    const epoch = sessionEpoch.current
    const read = ++settingsRead.current
    const next = await settingsApi.get()
    if (epoch === sessionEpoch.current && read === settingsRead.current) setSettings(next)
  }, [])

  const showToast = useCallback((message: string) => {
    setToast(message)
    if (toastTimer.current) window.clearTimeout(toastTimer.current)
    toastTimer.current = window.setTimeout(() => setToast(null), 2600)
  }, [])

  const refreshAccounts = useCallback(async () => {
    const epoch = sessionEpoch.current
    const read = ++accountRead.current
    const currentRead = () => epoch === sessionEpoch.current && read === accountRead.current
    setAccountsStatus((status) => status === 'error' ? 'loading' : status)
    let overview
    try {
      overview = await accountsApi.list()
    } catch (error) {
      if (currentRead()) setAccountsStatus('error')
      throw error
    }
    if (!currentRead()) return
    setAccountsStatus('ready')
    setAccounts(overview.accounts)
    setSelectedAccountId((current) => {
      const key = viewKey(viewer.current, 'selected-account')
      const stored = current ?? readView<string | null>(key, null)
      const next = overview.accounts.some((a) => a.id === stored) ? stored : overview.accounts[0]?.id ?? null
      writeView(key, next)
      return next
    })
  }, [])

  const refreshNotifications = useCallback(async () => {
    const epoch = sessionEpoch.current
    const read = ++notificationRead.current
    const result = await notificationsApi.list(false)
    if (epoch !== sessionEpoch.current || read !== notificationRead.current) return
    setNotifications(result.notifications)
  }, [])

  useEffect(() => {
    let cancelled = false
    const epoch = sessionEpoch.current
    ;(async () => {
      try {
        const me = await auth.me()
        if (cancelled || epoch !== sessionEpoch.current) return
        viewer.current = me.user.id
        setUser(me.user)
        setSettings(me.settings)
        await Promise.allSettled([refreshAccounts(), refreshNotifications()])
        try {
          const caps = await system.capabilities()
          if (!cancelled && epoch === sessionEpoch.current) setCapabilities(caps)
        } catch { /* optional */ }
      } catch (err) {
        // Only a 401 says that nobody is signed in. After any other failure the
        // session may be fine, and a login screen would hide what is wrong.
        if (cancelled || epoch !== sessionEpoch.current || (err instanceof ApiError && err.status === 401)) return
        setBootError(err instanceof ApiError ? err.message : 'サーバーに接続できません')
      } finally {
        if (!cancelled && epoch === sessionEpoch.current) setBooting(false)
      }
    })()
    return () => { cancelled = true }
  }, [refreshAccounts, refreshNotifications, bootAttempt])

  const retryBoot = useCallback(() => {
    setBootError(null)
    setBooting(true)
    setBootAttempt((n) => n + 1)
  }, [])

  const observeInstrument = useCallback((instrument: string) => {
    const epoch = sessionEpoch.current
    return connectEvents((event) => {
      if (event.type !== 'quote' || epoch !== sessionEpoch.current) return
      const { instrumentId, currency } = event.data
      if (instrumentId !== instrument || (currency !== 'JPY' && currency !== 'USD')) return
      const quote: Quote = {
        instrumentId, price: String(event.data.price ?? ''), previousClose: String(event.data.previousClose ?? ''),
        dayHigh: '', dayLow: '', volume: '', currency,
        marketTime: String(event.data.marketTime ?? ''), providerTime: '', receivedAt: String(event.data.receivedAt ?? ''),
        source: String(event.data.source ?? ''), priceBasis: String(event.data.priceBasis ?? ''),
        marketState: String(event.data.marketState ?? ''), stale: Boolean(event.data.stale),
      }
      setLastQuotes((prev) => ({ ...prev, [instrument]: mergeStreamQuote(prev[instrument], quote) }))
    }, undefined, { instrument })
  }, [])

  useEffect(() => {
    if (!user) return
    const epoch = sessionEpoch.current
    type Resource = 'accounts' | 'notifications' | 'settings' | 'orders'
    const resync: Resource[] = ['accounts', 'notifications', 'settings', 'orders']
    const dirty = new Set<Resource>()
    let timer: number | undefined
    let valuationTimer: number | undefined
    let disconnected = false
    const sync = (resources: Resource[]) => {
      resources.forEach((resource) => dirty.add(resource))
      if (timer !== undefined || document.visibilityState === 'hidden') return
      timer = window.setTimeout(() => {
        timer = undefined
        if (epoch !== sessionEpoch.current || document.visibilityState === 'hidden') return
        const due = [...dirty]
        dirty.clear()
        for (const resource of due) {
          if (resource === 'orders') { setOrdersRevision((n) => n + 1); continue }
          const job = resource === 'accounts' ? refreshAccounts()
            : resource === 'notifications' ? refreshNotifications()
              : refreshSettings()
          void job.catch(() => { dirty.add(resource) })
        }
      }, 250)
    }
    const close = connectEvents((event) => {
      if (epoch !== sessionEpoch.current) return
      if (event.type === 'valuation') {
        if (valuationTimer === undefined) {
          valuationTimer = window.setTimeout(() => {
            valuationTimer = undefined
            sync(['accounts'])
          }, 30000)
        }
        return
      }
      if (event.type === 'notification' || event.type === 'notification.read') {
        sync(['notifications'])
        if (event.type === 'notification' && document.visibilityState !== 'hidden') showToast('通知があります')
        return
      }
      if (event.type === 'settings.updated') sync(['settings'])
      if (event.type?.startsWith('order.') || event.type === 'transfer' || event.type === 'margin.liquidated') sync(['orders'])
      if (event.type?.startsWith('account.') || event.type?.startsWith('order.') ||
          event.type?.startsWith('margin.') || event.type === 'transfer') sync(['accounts'])
    }, (status) => {
      if (epoch !== sessionEpoch.current) return
      setSseStatus(status)
      if (status === 'error') {
        disconnected = true
      } else {
        sync(resync)
        disconnected = false
      }
    }, 'portfolio')
    const onVisible = () => {
      if (document.visibilityState === 'visible') sync(resync)
    }
    document.addEventListener('visibilitychange', onVisible)
    const recovery = window.setInterval(() => {
      if (disconnected) sync(['accounts', 'notifications', 'orders'])
      else if (dirty.size) sync([])
    }, 60000)
    return () => {
      close()
      document.removeEventListener('visibilitychange', onVisible)
      window.clearInterval(recovery)
      window.clearTimeout(timer)
      window.clearTimeout(valuationTimer)
    }
  }, [user, refreshAccounts, refreshNotifications, refreshSettings, showToast])

  const finishAuth = useCallback(async (payload: AuthPayload, epoch: number) => {
    if (epoch !== sessionEpoch.current) return
    if (viewer.current !== payload.user.id) {
      setSelectedAccountId(null)
      setAccounts([])
      setAccountsStatus('loading')
      setNotifications([])
      setLastQuotes({})
    }
    viewer.current = payload.user.id
    setUser(payload.user)
    setBooting(false)
    try {
      const me = await auth.me()
      if (epoch === sessionEpoch.current) setSettings(me.settings)
    } catch { /* settings are optional */ }
    await Promise.allSettled([refreshAccounts(), refreshNotifications()])
  }, [refreshAccounts, refreshNotifications])

  const login = useCallback(async (email: string, password: string) => {
    const epoch = ++sessionEpoch.current
    const payload = await auth.login({ email, password })
    await finishAuth(payload, epoch)
  }, [finishAuth])

  const register = useCallback(async (input: { email: string; password: string; mode: 'EASY' | 'FULL'; initialFunds: string; accountName?: string }) => {
    const epoch = ++sessionEpoch.current
    const payload = await auth.register(input)
    await finishAuth(payload, epoch)
  }, [finishAuth])

  const clearSession = useCallback(() => {
    viewer.current = undefined
    setUser(null)
    setSettings(null)
    setAccounts([])
    setAccountsStatus('loading')
    setNotifications([])
    setSelectedAccountId(null)
    setLastQuotes({})
    setCapabilities(null)
  }, [])

  const logout = useCallback(async () => {
    const epoch = sessionEpoch.current
    loggingOut.current = true
    try {
      await auth.logout()
    } catch (err) {
      // 401 means the session is already gone. After any other failure the HttpOnly
      // cookie still works, so showing the login screen would be a false sign-out.
      if (!(err instanceof ApiError && err.status === 401)) {
        showToast('ログアウトできませんでした。もう一度お試しください')
        return false
      }
    } finally { loggingOut.current = false }
    if (epoch !== sessionEpoch.current) return true
    ++sessionEpoch.current
    clearSession()
    return true
  }, [clearSession, showToast])

  useEffect(() => {
    // A session revoked elsewhere or expired: drop cached account data and let the
    // route guard send the viewer to the login screen instead of showing stale figures.
    onSessionExpired({
      generation: () => sessionEpoch.current,
      expired: (generation) => {
        // A 401 that races the viewer's own logout is that logout, not an expiry.
        if (!viewer.current || loggingOut.current || generation !== sessionEpoch.current) return
        ++sessionEpoch.current
        clearSession()
        showToast('ログインの有効期限が切れました。もう一度ログインしてください')
      },
    })
    return () => onSessionExpired(null)
  }, [clearSession, showToast])

  const selectAccount = useCallback((id: string) => {
    writeView(viewKey(viewer.current, 'selected-account'), id)
    setSelectedAccountId(id)
  }, [])

  const updateSettings = useCallback((patch: Partial<Pick<Settings, 'density' | 'notifications' | 'dailySummary' | 'timezone'>>) => {
    const epoch = sessionEpoch.current
    const write = settingsWrites.current.then(async () => {
      if (epoch !== sessionEpoch.current) return
      const next = await settingsApi.patch(patch)
      if (epoch === sessionEpoch.current) {
        settingsRead.current++
        setSettings(next)
      }
    })
    settingsWrites.current = write.catch(() => undefined)
    return write
  }, [])

  const setDensity = useCallback((density: Density) => updateSettings({ density }), [updateSettings])

  const selectedAccount = useMemo(
    () => accounts.find((a) => a.id === selectedAccountId) ?? accounts[0] ?? null,
    [accounts, selectedAccountId],
  )

  const unread = useMemo(() => notifications.filter((n) => !n.readAt).length, [notifications])

  const value: AppContextValue = {
    booting, bootError, retryBoot, user, settings, accounts, accountsStatus, selectedAccountId: selectedAccount?.id ?? null, selectedAccount,
    notifications, unread, capabilities, sseStatus, ordersRevision, lastQuotes, observeInstrument,
    login, register, logout, refreshAccounts, refreshNotifications, selectAccount,
    updateSettings, setDensity, toast, showToast,
  }

  return <AppContext.Provider value={value}>{children}</AppContext.Provider>
}

export function useApp(): AppContextValue {
  const ctx = useContext(AppContext)
  if (!ctx) throw new Error('AppProvider missing')
  return ctx
}

export function isApiError(error: unknown): error is ApiError {
  return error instanceof ApiError
}

export async function safe<T>(fn: () => Promise<T>): Promise<{ data?: T; error?: string; code?: string }> {
  try {
    return { data: await fn() }
  } catch (error) {
    return { error: error instanceof Error ? error.message : '取得できません', code: error instanceof ApiError ? error.code : 'ERROR' }
  }
}
