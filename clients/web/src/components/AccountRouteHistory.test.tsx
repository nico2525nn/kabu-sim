import { fireEvent, render, screen } from '@testing-library/react'
import { FluentProvider, webLightTheme } from '@fluentui/react-components'
import { MemoryRouter, Routes, Route, useNavigate } from 'react-router-dom'
import { expect, test, vi } from 'vitest'
import { AccountPage } from '../pages/AccountPage'

const fake = vi.hoisted(() => ({
  get: vi.fn(async(id: string) => ({id, name:id === 'a' ? 'A口座' : 'B口座', version:1, mode:'EASY', cash:[], holdings:[], marginPositions:[], marginGroups:[], recentLedger:[], modeHistory:[], valuation:{}, marginCall:{}, performance:{}})),
  deposit: vi.fn(),
}))
vi.mock('../api', () => ({
  accounts: { get:fake.get, deposit:fake.deposit },
  newIdempotencyKey: () => crypto.randomUUID(),
}))
vi.mock('../state', () => ({
  useApp: () => ({selectAccount: () => {}, refreshAccounts: async () => {}, settings: {density:'DETAIL'}}),
}))
function HistoryBack() {
  const nav = useNavigate()
  return <button onClick={() => nav(-1)}>履歴で前へ</button>
}
test('history changes account without carrying the financial form', async () => {
  render(<FluentProvider theme={webLightTheme}><MemoryRouter initialEntries={['/accounts/b','/accounts/a']}><HistoryBack/><Routes><Route path="/accounts/:accountId" element={<AccountPage/>}/></Routes></MemoryRouter></FluentProvider>)
  await screen.findByRole('heading', {name:'A口座'})
  fireEvent.click(screen.getByRole('button', {name:'入金'}))
  expect(screen.getByRole('dialog', {name:'入金'}).textContent).toContain('A口座')
  fireEvent.click(screen.getByRole('button', {name:'履歴で前へ', hidden:true}))
  await screen.findByRole('heading', {name:'B口座'})
  expect(screen.queryByRole('dialog', {name:'入金'})).toBeNull()
  expect(fake.deposit).not.toHaveBeenCalled()
})
