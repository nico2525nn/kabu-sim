import { ApiError, accounts, conversions, orders, transfers } from './api'
import type { OrderInput, TransferInput } from './types'
import { completeOperation, markOperationFailed, markOperationUnknown, type StoredOperation } from './operations'

export async function retryOperation(op: StoredOperation): Promise<{ ok: boolean; message?: string }> {
  try {
    const p = op.payload as Record<string, any>
    switch (op.scope) {
      case 'deposit':
        await accounts.deposit(op.owner, { currency: p.currency, amount: p.amount }, op.key)
        break
      case 'remainder':
        await accounts.sellRemainder(op.owner, p.instrumentId, op.key, { quantity: p.quantity, price: p.price, expectedVersion: p.expectedVersion })
        break
      case 'convert':
        await conversions.commit({ accountId: op.owner, fromCurrency: p.fromCurrency, toCurrency: p.toCurrency, amount: p.amount }, op.key)
        break
      case 'transfer':
        await transfers.commit(p.command as TransferInput, op.key)
        break
      case 'order':
        const command = p as OrderInput
        if (command.type === 'easy') await orders.easy(command, op.key)
        else await orders.place(command, op.key)
        break
      default:
        throw new Error(`unknown operation ${op.scope}`)
    }
    completeOperation(op)
    return { ok: true }
  } catch (err) {
    const message = err instanceof Error ? err.message : '再試行できません'
    if (err instanceof ApiError && err.status >= 400 && err.status < 500 && err.status !== 401 && err.status !== 403) {
      markOperationFailed(op, message)
    } else {
      markOperationUnknown(op)
    }
    return { ok: false, message }
  }
}
