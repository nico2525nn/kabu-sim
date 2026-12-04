package com.kabusim.app.data

import kotlinx.coroutines.suspendCancellableCoroutine
import okhttp3.Call
import okhttp3.Callback
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import java.io.IOException
import java.util.concurrent.TimeUnit

class SseClient(
    private val baseUrl: String,
    private val token: String,
    private val onEvent: (String, String) -> Unit,
    private val onOpen: () -> Unit,
    private val instrument: String? = null,
) {
    suspend fun run(): Unit = suspendCancellableCoroutine { continuation ->
        val query = if (instrument == null) "mode=portfolio" else "mode=quote&instrument=${ApiClient.enc(instrument)}"
        val request = Request.Builder()
            .url(baseUrl.trimEnd('/') + "/events?" + query)
            .header("Authorization", "Bearer $token")
            .header("Accept", "text/event-stream")
            .build()
        val call = client.newCall(request)
        continuation.invokeOnCancellation { call.cancel() }
        call.enqueue(object : Callback {
            override fun onFailure(call: Call, e: IOException) {
                if (continuation.isActive) continuation.resumeWith(Result.failure(e))
            }

            override fun onResponse(call: Call, response: Response) {
                val result = runCatching {
                    response.use {
                        if (!it.isSuccessful) throw ApiException(it.code, "STREAM", "通知に接続できません")
                        val source = it.body?.source() ?: return@use
                        onOpen()
                        var event = "message"
                        val data = StringBuilder()
                        while (continuation.isActive) {
                            val line = source.readUtf8Line() ?: break
                            when {
                                line.startsWith("event:") -> event = line.removePrefix("event:").trim()
                                line.startsWith("data:") -> {
                                    if (data.isNotEmpty()) data.append('\n')
                                    data.append(line.removePrefix("data:").trimStart())
                                }
                                line.isEmpty() -> {
                                    if (data.isNotEmpty()) onEvent(event, data.toString())
                                    event = "message"
                                    data.clear()
                                }
                            }
                        }
                    }
                }
                if (continuation.isActive) continuation.resumeWith(result)
            }
        })
    }

    companion object {
        private val client = OkHttpClient.Builder().readTimeout(45, TimeUnit.SECONDS).build()
    }
}
