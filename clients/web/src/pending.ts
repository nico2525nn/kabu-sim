// Compatibility wrapper for older imports. The real journal is
// operations.ts (localStorage, exact payload); this key-only helper remains
// durable across tab/browser restart for callers that only have a fingerprint.
import { beginOperation } from './operations'

export function pendingCommandKey(scope: string, fingerprint: string): string {
  return beginOperation(`key:${scope}`, fingerprint, { fingerprint }).key
}
