import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { ApiError, auth, accounts as accountsApi, notifications as notificationsApi, settings as settingsApi, system, connectEvents } from './api'
import type { AccountSummary, AuthPayload, Capabilities, Density, Notification, Settings, User, Quote } from './types'
import { mergeStreamQuote } from './format'

type AppContextValue = {
  booting: boolean
  user: User | null
  settings: Settings | null
  accounts: AccountSummary[]
  selectedAccountId: string | null
  selectedAccount: AccountSummary | null
  notifications: Notification[]
  unread: number
  capabilities: Capabilities | null
  sseStatus: 'connecting' | 'open' | 'error'
  lastQuotes: Record<string, Quote>
  login: (email: string, password: string) => Promise<void>
  register: (input: { email: string; password: string; mode: 'EASY' | 'FULL'; initialFunds: string; accountName?: string }) => Promise<void>
  logout: () => Promise<void>
  refreshAccounts: () => Promise<void>
  refreshNotifications: () => Promise<void>
  selectAccount: (id: string) => void
  updateSettings: (patch: Partial<Pick<Settings, 'density' | 'notifications' | 'dailySummary' | 'timezone'>>) => Promise<void>
  setDensity: (density: Density) => Promise<void>
  toast: string | null
  showToast: (message: string) => void
}

const AppContext = createContext<AppContextValue | null>(null)

const SELECTED = 'kabu.account'

export function AppProvider({ children }: { children: ReactNode }) {
  const [booting, setBooting] = useState(true)
  const [user, setUser] = useState<User | null>(null)
  const [settings, setSettings] = useState<Settings | null>(null)
  const [accounts, setAccounts] = useState<AccountSummary[]>([])
  const [selectedAccountId, setSelectedAccountId] = useState<string | null>(() => localStorage.getItem(SELECTED))
  const [notifications, setNotifications] = useState<Notification[]>([])
  const [capabilities, setCapabilities] = useState<Capabilities | null>(null)
  const [sseStatus, setSseStatus] = useState<'connecting' | 'open' | 'error'>('connecting')
  const [lastQuotes, setLastQuotes] = useState<Record<string, Quote>>({})
  const [toast, setToast] = useState<string | null>(null)
  const toastTimer = useRef<number | null>(null)
  // Every credential/identity transition invalidates all private in-flight
  // responses. A stale A response must never repopulate B's session.
  const sessionEpoch = useRef(0)

  const showToast = useCallback((message: string) => {
    setToast(message)
    if (toastTimer.current) window.clearTimeout(toastTimer.current)
    toastTimer.current = window.setTimeout(() => setToast(null), 2600)
  }, [])

  const refreshAccounts = useCallback(async () => {
    const epoch = sessionEpoch.current
    const overview = await accountsApi.list()
    if (epoch !== sessionEpoch.current) return
    setAccounts(overview.accounts)
    setSelectedAccountId((current) => {
      const valid = current && overview.accounts.some((a) => a.id === current)
      const next = valid ? current : overview.accounts[0]?.id ?? null
      if (next) localStorage.setItem(SELECTED, next)
      else localStorage.removeItem(SELECTED)
      return next
    })
  }, [])

  const refreshNotifications = useCallback(async () => {
    const epoch = sessionEpoch.current
    const result = await notificationsApi.list(false)
    if (epoch !== sessionEpoch.current) return
    setNotifications(result.notifications)
  }, [])

  useEffect(() => {
    let cancelled = false
    const epoch = sessionEpoch.current
    ;(async () => {
      try {
        const me = await auth.me()
        if (cancelled || epoch !== sessionEpoch.current) return
        setUser(me.user)
        setSettings(me.settings)
        await Promise.all([refreshAccounts(), refreshNotifications()])
        try {
          const caps = await system.capabilities()
          if (!cancelled && epoch === sessionEpoch.current) setCapabilities(caps)
        } catch { /* optional */ }
      } catch {
        // Unauthenticated is a normal boot state.
      } finally {
        if (!cancelled && epoch === sessionEpoch.current) setBooting(false)
      }
    })()
    return () => { cancelled = true }
  }, [refreshAccounts, refreshNotifications])

  useEffect(() => {
    if (!user) return
    const close = connectEvents((event) => {
      if (event.type === 'quote') {
        const id = typeof event.data.instrumentId === 'string' ? event.data.instrumentId : null
        const currency = event.data.currency
        if (id && (currency === 'JPY' || currency === 'USD')) {
          const quote: Quote = {
              instrumentId: id,
              price: String(event.data.price ?? ''),
              previousClose: String(event.data.previousClose ?? ''),
              dayHigh: '', dayLow: '', volume: '', currency,
              marketTime: String(event.data.marketTime ?? ''),
              providerTime: '', receivedAt: String(event.data.receivedAt ?? ''),
              source: String(event.data.source ?? ''), priceBasis: String(event.data.priceBasis ?? ''),
              marketState: String(event.data.marketState ?? ''), stale: Boolean(event.data.stale),
          }
          setLastQuotes((prev) => ({ ...prev, [id]: mergeStreamQuote(prev[id], quote) }))
        }
        return
      }
      // These events mean authoritative state changed. GET is the source of truth.
      void refreshAccounts()
      void refreshNotifications()
      if (event.type === 'notification') showToast('通知があります')
    }, setSseStatus)
    const accountTimer = window.setInterval(() => void refreshAccounts(), 30000)
    const noticeTimer = window.setInterval(() => void refreshNotifications(), 60000)
    return () => { close(); window.clearInterval(accountTimer); window.clearInterval(noticeTimer) }
  }, [user, refreshAccounts, refreshNotifications, showToast])

  const finishAuth = useCallback(async (payload: AuthPayload, epoch: number) => {
    if (epoch !== sessionEpoch.current) return
    setUser(payload.user)
    setBooting(false)
    try {
      const me = await auth.me()
      if (epoch === sessionEpoch.current) setSettings(me.settings)
    } catch { /* settings are optional */ }
    await Promise.all([refreshAccounts(), refreshNotifications()])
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

  const logout = useCallback(async () => {
    ++sessionEpoch.current
    try { await auth.logout() } catch { /* session may already be gone */ }
    setUser(null)
    setSettings(null)
    setAccounts([])
    setNotifications([])
    setSelectedAccountId(null)
    setLastQuotes({})
    setCapabilities(null)
    localStorage.removeItem(SELECTED)
  }, [])

  const selectAccount = useCallback((id: string) => {
    localStorage.setItem(SELECTED, id)
    setSelectedAccountId(id)
  }, [])

  const updateSettings = useCallback(async (patch: Partial<Pick<Settings, 'density' | 'notifications' | 'dailySummary' | 'timezone'>>) => {
    const epoch = sessionEpoch.current
    const next = await settingsApi.patch(patch)
    if (epoch === sessionEpoch.current) setSettings(next)
  }, [])

  const setDensity = useCallback(async (density: Density) => {
    const epoch = sessionEpoch.current
    const next = await settingsApi.patch({ density })
    if (epoch === sessionEpoch.current) setSettings(next)
  }, [])

  const selectedAccount = useMemo(
    () => accounts.find((a) => a.id === selectedAccountId) ?? accounts[0] ?? null,
    [accounts, selectedAccountId],
  )

  const unread = useMemo(() => notifications.filter((n) => !n.readAt).length, [notifications])

  const value: AppContextValue = {
    booting, user, settings, accounts, selectedAccountId: selectedAccount?.id ?? null, selectedAccount,
    notifications, unread, capabilities, sseStatus, lastQuotes,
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
