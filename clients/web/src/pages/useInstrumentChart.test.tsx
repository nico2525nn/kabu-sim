import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { accounts, market } from '../api'
import type { BarsResult, ChartPrefs } from '../types'
import { useInstrumentChart } from './useInstrumentChart'

const bars = { instrumentId: 'JP:7203', interval: '1d', range: '3mo', bars: [] } as unknown as BarsResult

beforeEach(() => localStorage.clear())
afterEach(() => vi.restoreAllMocks())

it('keeps the public bars through an account switch and isolates private drawings', async () => {
  let release: (p: ChartPrefs) => void = () => undefined
  const blocked = new Promise<ChartPrefs>((resolve) => { release = resolve })
  vi.spyOn(accounts, 'chartPrefs').mockImplementation((id) => id === 'a'
    ? Promise.resolve({ drawings: [{ type: 'horizontal', price: 34 }] }) : blocked)
  const publicBars = vi.spyOn(market, 'bars').mockResolvedValue(bars)
  const { result, rerender } = renderHook(({ id }) => useInstrumentChart('JP:7203', id, 'user'), { initialProps: { id: 'a' } })
  await waitFor(() => expect(result.current.bars).toBe(bars))
  expect(result.current.prefs.drawings).toHaveLength(1)
  rerender({ id: 'b' })
  expect(result.current.bars).toBe(bars)
  expect(result.current.prefs.drawings).toBeUndefined()
  expect(result.current.prefsPending).toBe(true)
  act(() => release({ rsi: true }))
  await waitFor(() => expect(result.current.prefs.rsi).toBe(true))
  expect(publicBars).toHaveBeenCalledTimes(1)
})

it('preserves edits made during a retrieval failure and merges only the edited settings on retry', async () => {
  const read = vi.spyOn(accounts, 'chartPrefs').mockRejectedValueOnce(Error('offline'))
    .mockResolvedValue({ ma: [25], display: 'line' })
  const write = vi.spyOn(accounts, 'saveChartPrefs').mockResolvedValue({})
  vi.spyOn(market, 'bars').mockResolvedValue(bars)
  const props = () => useInstrumentChart('JP:7203', 'a', 'user')
  const { result, unmount } = renderHook(props)
  await waitFor(() => expect(result.current.status).toBe('設定を取得できません'))
  act(() => result.current.save({ display: 'candles' }))
  expect(write).not.toHaveBeenCalled()
  unmount()
  const fresh = renderHook(props)
  await waitFor(() => expect(fresh.result.current.prefs).toEqual({ display: 'candles', ma: [25] }))
  expect(read).toHaveBeenCalledTimes(2)
  act(() => fresh.result.current.retryPrefs())
  await waitFor(() => expect(write).toHaveBeenCalledWith('a', 'JP:7203', { display: 'candles', ma: [25] }))
})
