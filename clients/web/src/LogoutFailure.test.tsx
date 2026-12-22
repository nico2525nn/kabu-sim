import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { AppProvider, useApp } from './state'
import * as api from './api'

afterEach(() => { cleanup(); vi.restoreAllMocks(); localStorage.clear() })

function Harness() {
  const app = useApp()
  return <>
    <span data-testid="user">{app.user?.email ?? 'none'}</span>
    <span data-testid="toast">{app.toast}</span>
    <button onClick={() => void app.logout()}>logout</button>
  </>
}

async function signedIn(failure: Error) {
  vi.spyOn(api.auth, 'me').mockResolvedValue({ user: { id: 'A', email: 'a@test.invalid' }, settings: {} } as never)
  vi.spyOn(api.auth, 'logout').mockRejectedValue(failure)
  vi.spyOn(api.accounts, 'list').mockResolvedValue({ accounts: [] } as never)
  vi.spyOn(api.notifications, 'list').mockResolvedValue({ notifications: [] })
  vi.spyOn(api.system, 'capabilities').mockResolvedValue({} as never)
  vi.spyOn(api, 'connectEvents').mockImplementation(() => () => undefined)
  render(<AppProvider><Harness /></AppProvider>)
  await waitFor(() => expect(screen.getByTestId('user')).toHaveTextContent('a@test.invalid'))
  fireEvent.click(screen.getByText('logout'))
}

it('keeps the viewer signed in when the server session could not be ended', async () => {
  await signedIn(new TypeError('network'))
  await waitFor(() => expect(screen.getByTestId('toast')).toHaveTextContent('ログアウトできませんでした'))
  expect(screen.getByTestId('user')).toHaveTextContent('a@test.invalid')
})

it('signs out when the session is already gone', async () => {
  await signedIn(new api.ApiError(401, 'UNAUTHENTICATED', 'expired'))
  await waitFor(() => expect(screen.getByTestId('user')).toHaveTextContent('none'))
})
