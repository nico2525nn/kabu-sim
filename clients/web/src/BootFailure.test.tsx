import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, expect, it, vi } from 'vitest'
import App from './App'
import * as api from './api'

afterEach(() => { cleanup(); vi.restoreAllMocks(); localStorage.clear() })

function open() {
  vi.spyOn(api.accounts, 'list').mockResolvedValue({ accounts: [] } as never)
  vi.spyOn(api.notifications, 'list').mockResolvedValue({ notifications: [] })
  vi.spyOn(api.system, 'capabilities').mockResolvedValue({} as never)
  vi.spyOn(api, 'connectEvents').mockImplementation(() => () => undefined)
  render(<MemoryRouter><App /></MemoryRouter>)
}

it.each([
  ['a network failure', new TypeError('Failed to fetch'), 'サーバーに接続できません'],
  ['a server error', new api.ApiError(503, 'HTTP_ERROR', 'サーバーで問題が発生しました'), 'サーバーで問題が発生しました'],
])('offers a retry instead of the login screen after %s', async (_name, failure, message) => {
  const me = vi.spyOn(api.auth, 'me').mockRejectedValueOnce(failure)
    .mockResolvedValue({ user: { id: 'A', email: 'a@test.invalid' }, settings: {} } as never)
  open()
  expect(await screen.findByRole('alert')).toHaveTextContent(message)
  expect(screen.queryByLabelText('メールアドレス')).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: '再試行' }))
  expect(await screen.findByRole('heading', { name: 'ホーム' })).toBeInTheDocument()
  expect(me).toHaveBeenCalledTimes(2)
})

it('shows the login screen when nobody is signed in', async () => {
  vi.spyOn(api.auth, 'me').mockRejectedValue(new api.ApiError(401, 'UNAUTHENTICATED', 'ログインし直してください'))
  open()
  expect(await screen.findByRole('button', { name: 'ログイン' })).toBeInTheDocument()
  expect(screen.queryByRole('alert')).toBeNull()
})

it('resends a lost account creation with the same key and a changed one with a new key', async () => {
  vi.spyOn(api.auth, 'me').mockResolvedValue({ user: { id: 'A', email: 'a@test.invalid' }, settings: {} } as never)
  const create = vi.spyOn(api.accounts, 'create').mockRejectedValue(new Error('サーバーに接続できません'))
  open()
  fireEvent.click((await screen.findAllByRole('button', { name: '口座を追加' }))[0])
  const dialog = await screen.findByRole('dialog')
  const submit = () => fireEvent.click(Array.from(dialog.querySelectorAll('button')).find((b) => b.textContent === '作成')!)
  submit()
  await waitFor(() => expect(create).toHaveBeenCalledTimes(1))
  await waitFor(() => expect(dialog).toHaveTextContent('サーバーに接続できません'))
  submit()
  await waitFor(() => expect(create).toHaveBeenCalledTimes(2))
  expect(create.mock.calls[1][1]).toBe(create.mock.calls[0][1])
  await waitFor(() => expect(Array.from(dialog.querySelectorAll('button')).find((b) => b.textContent === '作成')).toBeEnabled())
  fireEvent.change(screen.getByLabelText('名前'), { target: { value: '別の口座' } })
  submit()
  await waitFor(() => expect(create).toHaveBeenCalledTimes(3))
  expect(create.mock.calls[2][1]).not.toBe(create.mock.calls[0][1])
})
