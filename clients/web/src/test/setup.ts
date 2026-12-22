import '@testing-library/jest-dom/vitest'
import { configure } from '@testing-library/react'

// Only a limit: a passing test does not wait longer. The default of 1 s fails on a busy machine.
configure({ asyncUtilTimeout: 15_000 })

// jsdom lays nothing out, so every element looks invisible. Fluent then focuses
// an open dialog's frame instead of its first control, and 250 ms later hides
// the dialog as if it were in the background. Any size makes it behave.
Object.defineProperty(HTMLElement.prototype, 'offsetParent', { configurable: true, get(this: HTMLElement) { return this.parentElement } })
Element.prototype.getBoundingClientRect = () => new DOMRect(0, 0, 100, 20)
