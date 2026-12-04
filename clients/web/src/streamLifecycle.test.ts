import { afterEach, describe, expect, it, vi } from 'vitest'
import { connectEvents } from './api'

class FakeEventSource {
  static open: FakeEventSource[] = []
  closed = false
  onopen: (() => void) | null = null
  onerror: (() => void) | null = null
  constructor(public url: string) { FakeEventSource.open.push(this) }
  addEventListener() {}
  close() { this.closed = true }
}

function pageEvent(type: 'pagehide' | 'pageshow', persisted: boolean) {
  const event = new Event(type) as PageTransitionEvent
  Object.defineProperty(event, 'persisted', { value: persisted })
  window.dispatchEvent(event)
}

describe('event stream lifecycle', () => {
  afterEach(() => { FakeEventSource.open = []; vi.unstubAllGlobals() })

  it('releases the connection while the page sits in the back/forward cache', () => {
    vi.stubGlobal('EventSource', FakeEventSource)
    const stop = connectEvents(() => {}, undefined, 'portfolio')
    expect(FakeEventSource.open).toHaveLength(1)

    pageEvent('pagehide', true)
    expect(FakeEventSource.open[0].closed).toBe(true)

    pageEvent('pageshow', true)
    expect(FakeEventSource.open).toHaveLength(2)
    expect(FakeEventSource.open[1].closed).toBe(false)

    stop()
    expect(FakeEventSource.open[1].closed).toBe(true)
    pageEvent('pageshow', true)
    expect(FakeEventSource.open).toHaveLength(2)
  })
})
