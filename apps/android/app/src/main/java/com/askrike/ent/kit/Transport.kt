package com.askrike.ent.kit

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.flow.flowOn
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import okhttp3.Call
import okhttp3.Callback
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import java.io.IOException
import java.util.concurrent.TimeUnit
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException

/** A request in EntKit's own terms, so the demo transport and tests need no HTTP stack. */
data class HttpRequest(
    val method: String,
    val url: String,
    val headers: Map<String, String> = emptyMap(),
    val body: ByteArray? = null,
) {
    val path: String get() = java.net.URI(url).rawPath ?: ""
    val query: Map<String, String>
        get() = (java.net.URI(url).rawQuery ?: "").split("&").filter { it.isNotEmpty() }.associate {
            val parts = it.split("=", limit = 2)
            java.net.URLDecoder.decode(parts[0], "UTF-8") to java.net.URLDecoder.decode(parts.getOrElse(1) { "" }, "UTF-8")
        }
    val bodyText: String get() = body?.toString(Charsets.UTF_8) ?: ""
}

class HttpResponse(val status: Int, val body: ByteArray) {
    val ok: Boolean get() = status in 200..299
    val text: String get() = body.toString(Charsets.UTF_8)
}

sealed interface StreamChunk {
    data class Head(val status: Int) : StreamChunk
    class Data(val bytes: ByteArray) : StreamChunk
}

interface HttpTransport {
    suspend fun send(request: HttpRequest): HttpResponse
    fun stream(request: HttpRequest): Flow<StreamChunk>
}

/** Network failures in plain words, the same ones the iOS app shows. */
class TransportException(message: String, cause: Throwable? = null) : IOException(message, cause)

class OkHttpTransport(
    requestTimeoutSeconds: Long = 20,
    streamIdleTimeoutSeconds: Long = 45,
) : HttpTransport {
    val requests: OkHttpClient = OkHttpClient.Builder()
        .connectTimeout(requestTimeoutSeconds, TimeUnit.SECONDS)
        .readTimeout(requestTimeoutSeconds, TimeUnit.SECONDS)
        .writeTimeout(60, TimeUnit.SECONDS)
        .build()

    private val streams: OkHttpClient = requests.newBuilder()
        .readTimeout(streamIdleTimeoutSeconds, TimeUnit.SECONDS)
        .callTimeout(0, TimeUnit.SECONDS)
        .build()

    private fun build(request: HttpRequest): Request {
        val builder = Request.Builder().url(request.url)
        for ((name, value) in request.headers) builder.header(name, value)
        val type = request.headers["Content-Type"]?.toMediaTypeOrNull()
        val body = request.body?.toRequestBody(type)
            ?: if (request.method in setOf("POST", "PUT", "PATCH")) ByteArray(0).toRequestBody(null) else null
        builder.method(request.method, body)
        return builder.build()
    }

    override suspend fun send(request: HttpRequest): HttpResponse = withContext(Dispatchers.IO) {
        val call = requests.newCall(build(request))
        val response = call.await()
        response.use { HttpResponse(it.code, it.body?.bytes() ?: ByteArray(0)) }
    }

    override fun stream(request: HttpRequest): Flow<StreamChunk> = callbackFlow {
        val call = streams.newCall(build(request))
        val thread = Thread {
            try {
                call.execute().use { response ->
                    trySend(StreamChunk.Head(response.code))
                    val source = response.body?.source()
                    if (source != null) {
                        val buffer = ByteArray(16 * 1024)
                        val input = source.inputStream()
                        while (true) {
                            val read = input.read(buffer)
                            if (read < 0) break
                            if (read > 0) trySend(StreamChunk.Data(buffer.copyOf(read)))
                        }
                    }
                }
                close()
            } catch (error: Throwable) {
                close(if (call.isCanceled()) null else describe(error))
            }
        }
        thread.isDaemon = true
        thread.start()
        awaitClose { call.cancel() }
    }.flowOn(Dispatchers.IO)

    companion object {
        fun describe(error: Throwable): Throwable = when (error) {
            is java.net.UnknownHostException -> TransportException("Couldn't find that server.", error)
            is java.net.ConnectException -> TransportException("Couldn't connect to the server.", error)
            is java.net.SocketTimeoutException -> TransportException("The server took too long to answer.", error)
            is javax.net.ssl.SSLException -> TransportException("The server's certificate isn't trusted.", error)
            is java.net.NoRouteToHostException -> TransportException("You're offline.", error)
            else -> error
        }
    }
}

private suspend fun Call.await(): Response = suspendCancellableCoroutine { continuation ->
    enqueue(object : Callback {
        override fun onResponse(call: Call, response: Response) = continuation.resume(response)
        override fun onFailure(call: Call, e: IOException) {
            if (!continuation.isCancelled) continuation.resumeWithException(OkHttpTransport.describe(e))
        }
    })
    continuation.invokeOnCancellation { cancel() }
}
