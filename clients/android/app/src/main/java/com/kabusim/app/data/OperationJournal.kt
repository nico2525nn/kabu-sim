package com.kabusim.app.data

import android.content.Context
import android.util.Log
import com.google.gson.Gson
import com.google.gson.JsonParser
import java.util.UUID

/**
 * Durable exact-command journal. A record is scoped by server origin, scope and
 * account; the payload is the exact command snapshot (including the original
 * expectedVersion). A completed record is removed, so a later identical trade
 * gets a fresh key. A stale response can only remove the record with its id.
 */
object OperationJournal {
    private const val PREFS = "kabu-operation-journal"
    private val gson = Gson()

    data class Record(
        val id: String = "",
        val scope: String = "",
        val owner: String = "",
        val origin: String = "",
        val fingerprint: String = "",
        val key: String = "",
        val payloadJson: String = "",
        val expectedVersion: Int? = null,
        val status: String = "pending",
        val reason: String = "",
        val createdAt: Long = 0,
    )

    /** An unreadable record loses its retry key, so it must at least be visible in the log. */
    private fun decode(raw: String): Record? =
        runCatching { gson.fromJson(raw, Record::class.java) }
            .onFailure { Log.e("OperationJournal", "unreadable record", it) }
            .getOrNull()

    private fun storageKey(origin: String, scope: String, owner: String, fingerprint: String): String =
        UUID.nameUUIDFromBytes("$origin|$scope|$owner|$fingerprint".toByteArray()).toString()

    private fun currentOrigin(context: Context): String = SessionStore(context).baseUrl()

    private val versionlessWireScopes = setOf("deposit", "convert", "transfer")

    /** Journal identity is the actual wire body, not a client-only version. */
    private fun fingerprintJson(scope: String, payloadJson: String): String {
        if (scope !in versionlessWireScopes) return payloadJson
        return runCatching {
            val root = JsonParser.parseString(payloadJson)
            if (!root.isJsonObject) return payloadJson
            val objectValue = root.asJsonObject
            if (scope == "transfer") {
                val command = objectValue.get("command")
                if (command != null && !command.isJsonNull) return gson.toJson(command)
            } else {
                objectValue.remove("expectedVersion")
                return gson.toJson(objectValue)
            }
            payloadJson
        }.getOrDefault(payloadJson)
    }

    fun begin(context: Context, scope: String, owner: String, payload: Any, expectedVersion: Int? = null): Record {
        val json = gson.toJson(payload)
        val fingerprint = fingerprintJson(scope, json)
        val origin = currentOrigin(context)
        val name = storageKey(origin, scope, owner, fingerprint)
        val prefs = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        prefs.getString(name, null)?.let { raw ->
            decode(raw)?.let {
                if (it.status != "failed") return it
                prefs.edit().remove(name).apply()
            }
        }
        // Old records were keyed by the payload including expectedVersion.
        // Reuse them when their wire body is the same.
        listUnresolved(context, owner).firstOrNull {
            it.scope == scope && fingerprintJson(scope, it.payloadJson) == fingerprint
        }?.let { return it }
        val record = Record(
            id = ApiClient.idem(), scope = scope, owner = owner, origin = origin,
            fingerprint = fingerprint, key = ApiClient.idem(), payloadJson = json, expectedVersion = expectedVersion,
            status = "pending", createdAt = System.currentTimeMillis(),
        )
        prefs.edit().putString(name, gson.toJson(record)).apply()
        return record
    }

    /** Transfer API has no expectedVersion; begin() normalizes its wire body. */
    fun beginTransfer(context: Context, owner: String, command: TransferInput): Record =
        begin(context, "transfer", owner, mapOf("command" to command))

    fun unresolvedOrder(context: Context, command: OrderInput): Record? {
        fun economic(body: String) = runCatching {
            JsonParser.parseString(body).asJsonObject.apply {
                remove("expectedVersion")
                remove("memo")
                remove("expectedPrice")
                remove("expectedFxRate")
            }
        }.getOrNull()
        val intent = economic(gson.toJson(command)) ?: return null
        return listUnresolved(context, command.accountId).firstOrNull {
            it.scope == "order" && economic(it.payloadJson) == intent
        }
    }

    fun markUnknown(context: Context, record: Record) {
        val name = storageKey(record.origin, record.scope, record.owner, record.fingerprint)
        val prefs = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        val current = prefs.getString(name, null)?.let(::decode) ?: return
        if (current.id != record.id) return
        prefs.edit().putString(name, gson.toJson(current.copy(status = "unknown"))).apply()
    }

    fun markFailed(context: Context, record: Record, reason: String) {
        val name = storageKey(record.origin, record.scope, record.owner, record.fingerprint)
        val prefs = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        val current = prefs.getString(name, null)?.let(::decode) ?: return
        if (current.id != record.id) return
        prefs.edit().putString(name, gson.toJson(current.copy(status = "failed", reason = reason))).apply()
    }

    fun complete(context: Context, record: Record) {
        val name = storageKey(record.origin, record.scope, record.owner, record.fingerprint)
        val prefs = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        val current = prefs.getString(name, null)?.let(::decode) ?: return
        if (current.id == record.id) prefs.edit().remove(name).apply()
    }

    fun listUnresolved(context: Context, owner: String): List<Record> {
        val prefs = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        val origin = currentOrigin(context)
        val out = mutableListOf<Record>()
        for (key in prefs.all.keys) {
            val raw = prefs.getString(key, null) ?: continue
            val record = decode(raw) ?: continue
            if (record.owner == owner && record.origin == origin && record.status != "failed") out += record
        }
        return out
    }
}
