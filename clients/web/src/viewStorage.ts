import { apiIdentity } from './api'

export function viewKey(userId: string | undefined, area: string, ...parts: string[]): string | undefined {
  return userId ? `kabu.view.${JSON.stringify([apiIdentity(), userId, area, ...parts])}` : undefined
}

export function readView<T>(key: string | undefined, fallback: T): T {
  if (!key) return fallback
  try {
    const raw = localStorage.getItem(key)
    return raw === null ? fallback : JSON.parse(raw) as T
  } catch {
    return fallback
  }
}

export function writeView(key: string | undefined, value: unknown): void {
  if (!key) return
  try {
    if (value === null || value === '') localStorage.removeItem(key)
    else localStorage.setItem(key, JSON.stringify(value))
  } catch {
    // A storage restriction must not prevent navigation or market reads.
  }
}
