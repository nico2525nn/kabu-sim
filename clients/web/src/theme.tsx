import { createContext, useCallback, useContext, useEffect, useState } from 'react'
import type { ReactNode } from 'react'

export type ThemePreference = 'system' | 'light' | 'dark'
export type ResolvedTheme = 'light' | 'dark'

const THEME_KEY = 'kabu.theme'
const DARK_QUERY = '(prefers-color-scheme: dark)'

export function getThemePreference(): ThemePreference {
  const stored = localStorage.getItem(THEME_KEY)
  return stored === 'light' || stored === 'dark' ? stored : 'system'
}

export function resolveTheme(preference: ThemePreference): ResolvedTheme {
  if (preference === 'light' || preference === 'dark') return preference
  return window.matchMedia?.(DARK_QUERY).matches ? 'dark' : 'light'
}

type ThemeState = {
  preference: ThemePreference
  resolved: ResolvedTheme
  setPreference: (preference: ThemePreference) => void
}

const ThemeContext = createContext<ThemeState | null>(null)

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [preference, setPreferenceState] = useState<ThemePreference>(getThemePreference)
  const [resolved, setResolved] = useState<ResolvedTheme>(() => resolveTheme(getThemePreference()))

  const setPreference = useCallback((next: ThemePreference) => {
    if (next === 'system') localStorage.removeItem(THEME_KEY)
    else localStorage.setItem(THEME_KEY, next)
    setPreferenceState(next)
    setResolved(resolveTheme(next))
  }, [])

  useEffect(() => {
    const media = window.matchMedia?.(DARK_QUERY)
    const sync = () => setResolved(resolveTheme(preference))
    sync()
    media?.addEventListener?.('change', sync)
    window.addEventListener('storage', sync)
    return () => {
      media?.removeEventListener?.('change', sync)
      window.removeEventListener('storage', sync)
    }
  }, [preference])

  useEffect(() => {
    document.documentElement.dataset.theme = resolved
    document.documentElement.style.colorScheme = resolved
  }, [resolved])

  return <ThemeContext.Provider value={{ preference, resolved, setPreference }}>{children}</ThemeContext.Provider>
}

export function useColorTheme(): ThemeState {
  const value = useContext(ThemeContext)
  if (!value) throw new Error('useColorTheme must be used inside ThemeProvider')
  return value
}
