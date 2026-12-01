import { act, cleanup, render } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { useResource } from './ui'

afterEach(cleanup)

function Probe({ account, request }: { account: string; request: () => Promise<string> }) {
  const result = useResource(request, [account])
  return <div>{account}|{result.loading ? 'loading' : 'ready'}|{result.data ?? ''}</div>
}

describe('useResource account identity', () => {
  it('does not expose the previous account data while the next account loads', async () => {
    let resolveA: (value: string) => void = () => {}
    let resolveB: (value: string) => void = () => {}
    const a = new Promise<string>((resolve) => { resolveA = resolve })
    const b = new Promise<string>((resolve) => { resolveB = resolve })
    const view = render(<Probe account="A" request={() => a} />)
    await act(async () => { resolveA('A order'); await a })
    expect(view.container.textContent).toBe('A|ready|A order')

    view.rerender(<Probe account="B" request={() => b} />)
    expect(view.container.textContent).toBe('B|loading|')

    await act(async () => { resolveB('B order'); await b })
    expect(view.container.textContent).toBe('B|ready|B order')
  })

  it('ignores a late response for the previous account', async () => {
    let resolveA: (value: string) => void = () => {}
    const a = new Promise<string>((resolve) => { resolveA = resolve })
    const view = render(<Probe account="A" request={() => a} />)
    view.rerender(<Probe account="B" request={() => Promise.resolve('B order')} />)
    await act(async () => {})
    expect(view.container.textContent).toBe('B|ready|B order')

    await act(async () => { resolveA('A late'); await a })
    expect(view.container.textContent).toBe('B|ready|B order')
  })
})
