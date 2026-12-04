import { act, cleanup, render } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import * as api from './api'
import { AppProvider } from './state'

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.restoreAllMocks()
  localStorage.clear()
})

it('leaves a healthy portfolio stream idle and refreshes only the changed resource', async () => {
  vi.useFakeTimers()
  vi.spyOn(api.auth, 'me').mockResolvedValue({ user: { id: 'u1' }, settings: {} } as never)
  vi.spyOn(api.system, 'capabilities').mockResolvedValue({} as never)
  const accounts = vi.spyOn(api.accounts, 'list').mockResolvedValue({ accounts: [] } as never)
  const notifications = vi.spyOn(api.notifications, 'list').mockResolvedValue({ notifications: [] })
  const settings = vi.spyOn(api.settings, 'get').mockResolvedValue({} as never)
  let receive!: Parameters<typeof api.connectEvents>[0]
  let status!: NonNullable<Parameters<typeof api.connectEvents>[1]>
  vi.spyOn(api, 'connectEvents').mockImplementation((onEvent, onStatus, scope) => {
    expect(scope).toBe('portfolio')
    receive = onEvent
    status = onStatus!
    return () => {}
  })

  await act(async () => { render(<AppProvider><div /></AppProvider>) })
  act(() => status('open'))
  expect(accounts).toHaveBeenCalledTimes(1)
  expect(notifications).toHaveBeenCalledTimes(1)
  await act(async () => { await vi.advanceTimersByTimeAsync(300) })
  expect(accounts).toHaveBeenCalledTimes(2)
  expect(notifications).toHaveBeenCalledTimes(2)
  expect(settings).toHaveBeenCalledTimes(1)
  await act(async () => { await vi.advanceTimersByTimeAsync(3_600_000) })
  expect(accounts).toHaveBeenCalledTimes(2)
  expect(notifications).toHaveBeenCalledTimes(2)
  expect(settings).toHaveBeenCalledTimes(1)

  act(() => {
    receive({ type: 'order.updated', data: {}, at: '' })
    receive({ type: 'account.updated', data: {}, at: '' })
  })
  await act(async () => { await vi.advanceTimersByTimeAsync(300) })
  expect(accounts).toHaveBeenCalledTimes(3)
  expect(notifications).toHaveBeenCalledTimes(2)

  act(() => receive({ type: 'notification', data: {}, at: '' }))
  await act(async () => { await vi.advanceTimersByTimeAsync(300) })
  expect(accounts).toHaveBeenCalledTimes(3)
  expect(notifications).toHaveBeenCalledTimes(3)

  act(() => {
    status('error')
    status('open')
  })
  await act(async () => { await vi.advanceTimersByTimeAsync(300) })
  expect(accounts).toHaveBeenCalledTimes(4)
  expect(notifications).toHaveBeenCalledTimes(4)
  expect(settings).toHaveBeenCalledTimes(2)
})
