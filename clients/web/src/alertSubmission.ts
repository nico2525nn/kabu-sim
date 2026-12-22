import { newIdempotencyKey } from './api'
import type { Alert } from './types'

export type AlertInput = { instrumentId: string; condition: 'ABOVE' | 'BELOW'; price: string }
type AlertApi = { create: (input: AlertInput, key: string) => Promise<Alert>; list: () => Promise<{ alerts: Alert[] }> }

/**
 * `saved`: the alert exists. `gone`: the retry got the answer of an alert that was deleted since.
 * `failed`: not known to exist; submitting the same input again is safe.
 * `alerts` is what the server has for the instrument, or null when it could not be read.
 */
export type AlertOutcome =
  | { status: 'saved'; alert: Alert; alerts: Alert[] | null }
  | { status: 'gone' | 'failed'; alerts: Alert[] | null }

/** Creates price alerts. The same input after a lost response is the same request, not a second alert. */
export class AlertSubmission {
  private attempt: { content: string; key: string } | null = null
  constructor(private readonly api: AlertApi) {}

  async submit(input: AlertInput): Promise<AlertOutcome> {
    const content = JSON.stringify([input.instrumentId, input.condition, input.price])
    if (this.attempt?.content !== content) this.attempt = { content, key: newIdempotencyKey() }
    const list = () => this.api.list().then((r) => r.alerts.filter((a) => a.instrumentId === input.instrumentId), () => null)
    let answer: Alert
    try {
      answer = await this.api.create(input, this.attempt.key)
    } catch {
      // The alert may have been saved although the response was lost.
      const alerts = await list()
      const alert = alerts?.find((a) => !a.triggeredAt && a.condition === input.condition && Number(a.price) === Number(input.price))
      if (!alert) return { status: 'failed', alerts }
      this.attempt = null
      return { status: 'saved', alert, alerts }
    }
    this.attempt = null
    // The server checks a new alert against the current price at once, and a retry gets the first
    // answer even if that alert is gone by now. The list tells what exists.
    const alerts = await list()
    if (alerts && !alerts.some((a) => a.id === answer.id)) return { status: 'gone', alerts }
    return { status: 'saved', alert: answer, alerts }
  }
}
