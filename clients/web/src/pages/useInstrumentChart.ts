import { useEffect, useState } from 'react'
import { accounts, market } from '../api'
import type { BarsResult, ChartPrefs } from '../types'
import { validChartInterval } from '../chart'
import { readView, viewKey, writeView } from '../viewStorage'

const writes = new Map<string, Promise<void>>()
const initialQuery = { range: '3mo', interval: '1d' }

type Preferences = {
  key: string | undefined
  prefs: ChartPrefs
  status: 'ready' | 'unavailable'
  unsaved: boolean
}

function chartQuery(prefs: ChartPrefs) {
  const range = prefs.range ?? initialQuery.range
  const interval = prefs.interval ?? initialQuery.interval
  return { range, interval: validChartInterval(range, interval) ? interval : '1d' }
}

export function useInstrumentChart(instrumentId: string, accountId?: string, viewerId?: string) {
  const key = accountId ? viewKey(viewerId, 'unsaved-chart', accountId, instrumentId)  : undefined
  const overridesKey = accountId ? viewKey(viewerId, 'chart-edits-before-read', accountId, instrumentId) : undefined
  const [preferences, setPreferences] = useState<Preferences | null>(null)
  const [query, setQuery] = useState(initialQuery)
  const [start, setStart] = useState(!accountId)
  const [cache, setCache] = useState<Record<string, BarsResult>>({})
  const [failure, setFailure] = useState<{ key: string; message: string } | null>(null)
  const [prefsRetry, setPrefsRetry] = useState(0)
  const [barsRetry, setBarsRetry] = useState(0)
  const current = preferences?.key === key ? preferences : null
  const { range, interval } = query
  const barsKey = `${range}:${interval}`

  useEffect(() => {
    if (!accountId) { setStart(true); return }
    let active = true
    const pending = () => readView<ChartPrefs | null>(key, null)
    const overrides = () => readView<ChartPrefs | null>(overridesKey, null)
    const publish = (base: ChartPrefs, status: Preferences['status']) => {
      if (!active) return
      const draft = pending()
      const partial = overrides()
      const prefs = { ...(draft ?? base), ...partial }
      // An account with no stored range can keep the working time window.
      if (prefs.range || prefs.interval) setQuery(chartQuery(prefs))
      setPreferences({ key, prefs, status, unsaved: draft !== null || partial !== null })
      setStart(true)
    }
    void (async () => {
      try {
        if (key) await writes.get(key)
        if (active) publish(await accounts.chartPrefs(accountId, instrumentId), 'ready')
      } catch {
        publish({}, 'unavailable')
      }
    })()
    return () => { active = false }
  }, [instrumentId, accountId, key, overridesKey, prefsRetry])

  const cached = cache[barsKey]
  useEffect(() => {
    if (!start || cached) return
    let active = true
    setFailure(null)
    market.bars(instrumentId, range, interval).then((result) => {
      if (!active) return
      setCache((previous) => {
        const entries = Object.entries(previous).slice(-7)
        return Object.fromEntries([...entries, [barsKey, result]])
      })
    }).catch(() => {
      if (active) setFailure({ key: barsKey, message: 'チャートを取得できません' })
    })
    return () => { active = false }
  }, [instrumentId, start, range, interval, barsKey, barsRetry, cached])

  const save = (changes: ChartPrefs, resave = false) => {
    if (accountId && !current) return
    const next = { ...current?.prefs, ...changes }
    if (changes.range || changes.interval) {
      const acceptedQuery = chartQuery({ range, interval, ...changes })
      setQuery(acceptedQuery)
      Object.assign(next, acceptedQuery)
    }
    if (!accountId || !current || !key) {
      setPreferences({ key, prefs: next, status: 'ready', unsaved: false })
      return
    }
    if (current.status === 'unavailable') {
      const overrides = readView<ChartPrefs>(overridesKey, {})
      const edits = { ...changes }
      if (changes.range || changes.interval) Object.assign(edits, chartQuery({ range, interval, ...changes }))
      writeView(overridesKey, { ...overrides, ...edits })
      setPreferences({ ...current, prefs: next, unsaved: true })
      return
    }
    if (!resave && !current.unsaved && JSON.stringify(current.prefs) === JSON.stringify(next)) return
    writeView(key, next)
    writeView(overridesKey, null)
    setPreferences({ ...current, prefs: next, unsaved: false })
    const write = (writes.get(key) ?? Promise.resolve()).then(async () => {
      try {
        await accounts.saveChartPrefs(accountId, instrumentId, next)
        if (writes.get(key) === write) writeView(key, null)
      } catch {
        if (writes.get(key) === write) {
          setPreferences((previous) => previous?.key === key ? { ...previous, unsaved: true } : previous)
        }
      } finally {
        if (writes.get(key) === write) writes.delete(key)
      }
    })
    writes.set(key, write)
  }

  const error = failure?.key === barsKey ? failure.message : null
  const status = current?.status === 'unavailable' ? '設定を取得できません'
    : current?.unsaved ? '未保存の設定があります' : null
  return {
    bars: cached ?? null, range, interval, prefs: current?.prefs ?? {}, loading: !cached && !error, error, status,
    prefsPending: Boolean(accountId) && !current, save,
    retryBars: () => { setFailure(null); setBarsRetry((n) => n + 1) },
    retryPrefs: () => {
      if (current?.status === 'unavailable') setPrefsRetry((n) => n + 1)
      else if (current?.unsaved) save({}, true)
    },
    retryLabel: current?.status === 'unavailable' ? '再取得' : '再保存',
  }
}
