package com.kabusim.app

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import com.google.gson.Gson
import com.kabusim.app.data.OperationJournal
import com.kabusim.app.data.SessionStore
import com.kabusim.app.data.TransferCash
import com.kabusim.app.data.TransferInput
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class OperationJournalTest {
    private lateinit var context: Context

    @Before fun setUp() { context = ApplicationProvider.getApplicationContext() }
    @After fun tearDown() {
        context.getSharedPreferences("kabu-operation-journal", Context.MODE_PRIVATE).edit().clear().apply()
    }

    @Test fun exactUnknownIntentSurvivesRecreationAndCompletedIntentGetsFreshKey() {
        val payload = mapOf("accountId" to "A", "quantity" to "100", "expectedVersion" to 4)
        val first = OperationJournal.begin(context, "order", "A", payload, 4)
        assertEquals(4, first.expectedVersion)
        assertEquals(first.key, OperationJournal.begin(context, "order", "A", payload, 4).key)
        OperationJournal.markUnknown(context, first)
        assertEquals(first.key, OperationJournal.begin(context, "order", "A", payload, 4).key)
        OperationJournal.complete(context, first)
        val next = OperationJournal.begin(context, "order", "A", payload, 4)
        assertNotEquals(first.key, next.key)
        // Old completion cannot remove the new record.
        OperationJournal.complete(context, first)
        assertEquals(next.id, OperationJournal.begin(context, "order", "A", payload, 4).id)
    }

    @Test fun versionlessWireScopesReuseKeysAndAcceptLegacyPayloads() {
        val deposit = OperationJournal.begin(context, "deposit", "A", mapOf("currency" to "JPY", "amount" to "1000", "expectedVersion" to 1), 1)
        OperationJournal.markUnknown(context, deposit)
        assertEquals(deposit.key, OperationJournal.begin(context, "deposit", "A", mapOf("currency" to "JPY", "amount" to "1000", "expectedVersion" to 2), 2).key)

        val convert = OperationJournal.begin(context, "convert", "A", mapOf("accountId" to "A", "fromCurrency" to "JPY", "toCurrency" to "USD", "amount" to "1000", "expectedVersion" to 1), 1)
        OperationJournal.markUnknown(context, convert)
        assertEquals(convert.key, OperationJournal.begin(context, "convert", "A", mapOf("accountId" to "A", "fromCurrency" to "JPY", "toCurrency" to "USD", "amount" to "1000", "expectedVersion" to 2), 2).key)

        val command = TransferInput(fromAccountId = "A", toAccountId = "B", cash = listOf(TransferCash(currency = "JPY", amount = "1000")))
        val transfer = OperationJournal.beginTransfer(context, "A", command)
        OperationJournal.markUnknown(context, transfer)
        assertEquals(transfer.key, OperationJournal.beginTransfer(context, "A", command).key)

        val legacy = OperationJournal.Record(id = "legacy", scope = "deposit", owner = "A", origin = SessionStore(context).baseUrl(),
            fingerprint = "legacy", key = "legacy-key", payloadJson = """{"currency":"JPY","amount":"2000","expectedVersion":9}""", status = "unknown", createdAt = 1)
        context.getSharedPreferences("kabu-operation-journal", Context.MODE_PRIVATE).edit()
            .putString("legacy-key", Gson().toJson(legacy)).apply()
        assertEquals("legacy-key", OperationJournal.begin(context, "deposit", "A", mapOf("currency" to "JPY", "amount" to "2000", "expectedVersion" to 10), 10).key)
    }

    @Test fun journalIsAccountScoped() {
        val payload = mapOf("accountId" to "A", "amount" to "1000")
        val a = OperationJournal.begin(context, "deposit", "A", payload, 1)
        val b = OperationJournal.begin(context, "deposit", "B", payload, 1)
        assertNotEquals(a.key, b.key)
        assertEquals(1, OperationJournal.listUnresolved(context, "A").size)
    }
}
