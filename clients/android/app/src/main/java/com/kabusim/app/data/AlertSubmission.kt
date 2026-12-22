package com.kabusim.app.data

import java.math.BigDecimal
import kotlin.coroutines.cancellation.CancellationException

data class AlertInput(val instrumentId: String, val condition: String, val price: String)

/** [alerts] is what the server has for the instrument, or null when it could not be read. */
sealed interface AlertOutcome {
    val alerts: List<Alert>?

    /** The alert exists. */
    data class Saved(val alert: Alert, override val alerts: List<Alert>?) : AlertOutcome

    /** The retry got the answer of an alert that was deleted since. */
    data class Gone(override val alerts: List<Alert>?) : AlertOutcome

    /** Not known to exist; submitting the same input again is safe. */
    data class Failed(override val alerts: List<Alert>?) : AlertOutcome
}

/** Creates price alerts. The same input after a lost response is the same request, not a second alert. */
class AlertSubmission(private val api: ApiClient) {
    private var attempt: Pair<AlertInput, String>? = null

    suspend fun submit(input: AlertInput): AlertOutcome {
        val current = attempt?.takeIf { it.first == input } ?: (input to ApiClient.idem())
        attempt = current
        val answer = orNull { api.createAlert(input.instrumentId, input.condition, input.price, key = current.second) }
        // A retry gets the first answer even if that alert is gone by now, and a new alert is checked
        // against the current price at once. The list tells what exists.
        val alerts = orNull { api.alerts() }?.alerts?.filter { it.instrumentId == input.instrumentId }
        if (answer == null) {
            // The alert may have been saved although the response was lost.
            val arrived = alerts?.find { it.triggeredAt == null && it.condition == input.condition && samePrice(it.price, input.price) }
                ?: return AlertOutcome.Failed(alerts)
            attempt = null
            return AlertOutcome.Saved(arrived, alerts)
        }
        attempt = null
        if (alerts != null && alerts.none { it.id == answer.id }) return AlertOutcome.Gone(alerts)
        return AlertOutcome.Saved(answer, alerts)
    }

    private suspend fun <T> orNull(call: suspend () -> T): T? = try {
        call()
    } catch (e: CancellationException) {
        throw e
    } catch (_: Exception) {
        null
    }

    private fun samePrice(a: String, b: String): Boolean {
        val left: BigDecimal = a.toBigDecimalOrNull() ?: return false
        return b.toBigDecimalOrNull()?.compareTo(left) == 0
    }
}
