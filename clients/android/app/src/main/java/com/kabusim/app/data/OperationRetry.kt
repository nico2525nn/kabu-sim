package com.kabusim.app.data

import android.content.Context
import com.google.gson.Gson
import com.google.gson.JsonParser

object OperationRetry {
    data class Result(val ok: Boolean, val message: String = "")

    private val gson = Gson()

    suspend fun retry(context: Context, expectedOwner: String, record: OperationJournal.Record, api: ApiClient): Result {
        if (record.owner != expectedOwner || record.origin != SessionStore(context).baseUrl()) {
            return Result(false, "別の口座または接続先の操作は再試行できません")
        }
        return try {
            val root = JsonParser.parseString(record.payloadJson).asJsonObject
            when (record.scope) {
                "deposit" -> api.deposit(record.owner, root.get("currency").asString, root.get("amount").asString, record.key)
                "remainder" -> api.sellRemainder(record.owner, root.get("instrumentId").asString, record.key,
                    root.get("quantity").asString, root.get("price").asString, root.get("expectedVersion").asInt)
                "convert" -> api.convert(record.owner, root.get("fromCurrency").asString, root.get("toCurrency").asString, root.get("amount").asString, record.key)
                "transfer" -> api.transfer(gson.fromJson(root.get("command"), TransferInput::class.java), record.key)
                "order" -> {
                    val command = gson.fromJson(record.payloadJson, OrderInput::class.java)
                    if (command.type == "easy") api.easy(command, record.key) else api.place(command, record.key)
                }
                else -> return Result(false, "未対応の操作です")
            }
            OperationJournal.complete(context, record)
            Result(true)
        } catch (error: Exception) {
            val message = error.message ?: "再試行できません"
            if (error is ApiException && error.status in 400..499 && error.status != 401 && error.status != 403) {
                OperationJournal.markFailed(context, record, message)
            } else {
                OperationJournal.markUnknown(context, record)
            }
            Result(false, message)
        }
    }
}
