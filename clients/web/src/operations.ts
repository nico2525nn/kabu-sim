// Durable operation journal. localStorage survives tab/browser close (unlike
// sessionStorage) and is scoped by origin+account. The exact command snapshot
// and expectedVersion are stored; completion only removes the very record that
// produced the response, so a stale A response cannot clear a newer intent.
import { newIdempotencyKey } from './api'
import type { OrderInput, TransferInput } from './types'

export type OperationStatus = 'pending' | 'unknown' | 'failed'

export type StoredOperation = {
  id: string
  scope: string
  owner: string
  origin: string
  fingerprint: string
  key: string
  payload: unknown
  expectedVersion?: number
  status: OperationStatus
  reason?: string
  createdAt: string
}

const PREFIX = 'kabu.operation.'
export const OPERATIONS_CHANGED = 'kabu-operations-changed'

function notify() {
  try { globalThis.dispatchEvent?.(new Event(OPERATIONS_CHANGED)) } catch { /* ignore */ }
}

function origin(): string {
  return globalThis.location?.origin ?? 'local'
}

function stable(value: unknown): string {
  if (value === null || typeof value !== 'object') return JSON.stringify(value)
  if (Array.isArray(value)) return `[${value.map(stable).join(',')}]`
  const obj = value as Record<string, unknown>
  return `{${Object.keys(obj).sort().map((k) => `${JSON.stringify(k)}:${stable(obj[k])}`).join(',')}}`
}

function storageKeyFor(storedOrigin: string, scope: string, owner: string, fingerprint: string): string {
  return `${PREFIX}${storedOrigin}.${scope}.${encodeURIComponent(owner)}.${encodeURIComponent(fingerprint)}`
}

function storageKey(scope: string, owner: string, fingerprint: string): string {
  return storageKeyFor(origin(), scope, owner, fingerprint)
}

const VERSIONLESS_WIRE_SCOPES = new Set(['deposit', 'convert', 'transfer'])

// The server wire body for these scopes has no expectedVersion. Keep the
// journal identity equal to that body so a response loss plus page re-entry
// (with a newer account version) cannot mint a second key. Legacy records that
// still store expectedVersion normalize to the same body.
function wirePayload(scope: string, payload: unknown): unknown {
  if (!VERSIONLESS_WIRE_SCOPES.has(scope)) return payload
  if (payload === null || typeof payload !== 'object' || Array.isArray(payload)) return payload
  const object = payload as Record<string, unknown>
  if (scope === 'transfer' && 'command' in object) return object.command
  const { expectedVersion: _version, ...body } = object
  return body
}

function fingerprintFor(scope: string, payload: unknown): string {
  return stable(wirePayload(scope, payload))
}

function readFor(storedOrigin: string, scope: string, owner: string, fingerprint: string): StoredOperation | undefined {
  try {
    const raw = globalThis.localStorage?.getItem(storageKeyFor(storedOrigin, scope, owner, fingerprint))
    return raw ? (JSON.parse(raw) as StoredOperation) : undefined
  } catch {
    return undefined
  }
}

function read(scope: string, owner: string, fingerprint: string): StoredOperation | undefined {
  return readFor(origin(), scope, owner, fingerprint)
}

function write(op: StoredOperation): void {
  try {
    globalThis.localStorage?.setItem(storageKeyFor(op.origin, op.scope, op.owner, op.fingerprint), JSON.stringify(op))
    notify()
  } catch {
    // Storage can be unavailable; the caller still receives an in-memory key.
  }
}

export function beginOperation(scope: string, owner: string, payload: unknown, expectedVersion?: number): StoredOperation {
  const fingerprint = fingerprintFor(scope, payload)
  const existing = read(scope, owner, fingerprint)
  if (existing && existing.status !== 'failed') return existing
  if (existing?.status === 'failed') {
    try { globalThis.localStorage?.removeItem(storageKey(scope, owner, fingerprint)) } catch { /* ignore */ }
  }
  // Records written before the versionless identity used the full payload as
  // their storage key. Find them by their exact wire body and reuse their key.
  const legacy = listUnresolved(owner).find((op) =>
    op.scope === scope && fingerprintFor(scope, op.payload) === fingerprint)
  if (legacy) return legacy
  const now = new Date().toISOString()
  const op: StoredOperation = {
    id: newIdempotencyKey(),
    scope,
    owner,
    origin: origin(),
    fingerprint,
    key: newIdempotencyKey(),
    payload,
    expectedVersion,
    status: 'pending',
    createdAt: now,
  }
  write(op)
  return op
}

// Transfers have no expectedVersion in their API body. Their journal identity
// is the exact command only, so a response loss followed by a re-entered page
// (which may have a newer account version) still reuses the original key.
// The same lookup also accepts legacy records whose payload included
// expectedVersion.
export function beginTransferOperation(owner: string, command: TransferInput): StoredOperation {
  return beginOperation('transfer', owner, { command })
}

// Matching is for routing the operator back to an uncertain submission.
// Only the persisted command, with its original version and key, is replayed.
export function unresolvedOrder(command: OrderInput): StoredOperation | undefined {
  const key = (input: OrderInput) => {
    const { expectedVersion: _version, memo: _memo, expectedPrice: _price, expectedFxRate: _fx, ...economic } = input
    return stable(economic)
  }
  const fingerprint = key(command)
  return listUnresolved(command.accountId).find((op) =>
    op.scope === 'order' && op.payload !== null && typeof op.payload === 'object' &&
    key(op.payload as OrderInput) === fingerprint)
}

export function markOperationUnknown(op: StoredOperation): void {
  const current = readFor(op.origin, op.scope, op.owner, op.fingerprint)
  if (current?.id !== op.id) return
  write({ ...current, status: 'unknown' })
}

export function markOperationFailed(op: StoredOperation, reason: string): void {
  const current = readFor(op.origin, op.scope, op.owner, op.fingerprint)
  if (current?.id !== op.id) return
  write({ ...current, status: 'failed', reason })
}

export function completeOperation(op: StoredOperation): void {
  const current = readFor(op.origin, op.scope, op.owner, op.fingerprint)
  if (current?.id !== op.id) return
  try {
    globalThis.localStorage?.removeItem(storageKeyFor(op.origin, op.scope, op.owner, op.fingerprint))
    notify()
  } catch {
    // ignore
  }
}

export function listUnresolved(owner: string): StoredOperation[] {
  const out: StoredOperation[] = []
  try {
    const store = globalThis.localStorage
    if (!store) return out
    const prefix = `${PREFIX}${origin()}.`
    for (let i = 0; i < store.length; i++) {
      const key = store.key(i)
      if (!key?.startsWith(prefix)) continue
      const raw = store.getItem(key)
      if (!raw) continue
      try {
        const op = JSON.parse(raw) as StoredOperation
        if (op.owner === owner && op.status !== 'failed') out.push(op)
      } catch {
        // skip malformed
      }
    }
  } catch {
    // ignore
  }
  return out
}
