package com.askrike.ent.kit

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.buffer
import kotlinx.coroutines.flow.channelFlow
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.flowOn
import kotlinx.coroutines.isActive
import kotlinx.serialization.Serializable
import kotlin.math.min
import kotlin.math.pow
import kotlin.random.Random

class Backoff(private val base: Double = 0.5, private val cap: Double = 15.0) {
    var attempt = 0
        private set

    /** Milliseconds to wait before the next try: doubling from 0.5 s to 15 s, with jitter. */
    fun next(): Long {
        val delay = min(cap, base * 2.0.pow(attempt))
        attempt += 1
        val jitter = Random.nextDouble(0.85, 1.15)
        return (delay * jitter * 1000).toLong()
    }

    fun reset() {
        attempt = 0
    }
}

object SSEConnection {
    /** Opens a server-sent events stream and emits each network chunk's messages as one batch. */
    fun open(request: HttpRequest, transport: HttpTransport): Flow<List<SSEMessage>> = flow {
        val parser = SSEParser()
        var status = 0
        val errorBody = java.io.ByteArrayOutputStream()
        transport.stream(request).collect { chunk ->
            when (chunk) {
                is StreamChunk.Head -> status = chunk.status
                is StreamChunk.Data -> {
                    if (status !in 200..299) {
                        errorBody.write(chunk.bytes)
                    } else {
                        val messages = parser.feed(chunk.bytes)
                        if (messages.isNotEmpty()) emit(messages)
                    }
                }
            }
        }
        if (status != 0 && status !in 200..299) throw APIClient.error(status, errorBody.toByteArray())
    }
}

sealed interface FeedFailure {
    data object Unauthorized : FeedFailure
    data class Gone(val reason: String) : FeedFailure
    data class Offline(val reason: String) : FeedFailure
}

sealed interface SessionFeedEvent {
    data object Connecting : SessionFeedEvent
    data class Backlog(val events: List<SessionEvent>, val earlier: Boolean) : SessionFeedEvent
    data class Live(val events: List<SessionEvent>) : SessionFeedEvent
    data class Failed(val failure: FeedFailure, val retryInMs: Long?) : SessionFeedEvent
}

@Serializable
private data class ErrorText(val error: String? = null)

object SessionFeed {
    /** Follows one session's transcript, reconnecting with backoff; each connect asks for the last [tail] events. */
    fun events(client: APIClient, key: SessionKey, tail: suspend () -> Int): Flow<SessionFeedEvent> = channelFlow {
        val backoff = Backoff()
        while (isActive) {
            send(SessionFeedEvent.Connecting)
            val backlog = mutableListOf<SessionEvent>()
            var earlier = false
            var ready = false
            var failure: FeedFailure? = null
            var stop = false
            try {
                val request = client.sessionEventsRequest(key, tail())
                SSEConnection.open(request, client.transport).collect { batch ->
                    val fresh = mutableListOf<SessionEvent>()
                    for (message in batch) {
                        when (message.event) {
                            "earlier" -> earlier = true
                            "ready" -> {
                                ready = true
                                backoff.reset()
                                send(SessionFeedEvent.Backlog(backlog.toList(), earlier))
                                backlog.clear()
                            }
                            "error" -> failure = FeedFailure.Offline(errorText(message.data))
                            "message" -> {
                                val event = try {
                                    EntJson.decodeFromString<SessionEvent>(message.data)
                                } catch (_: Exception) {
                                    null
                                } ?: continue
                                if (ready) fresh.add(event) else backlog.add(event)
                            }
                        }
                    }
                    if (fresh.isNotEmpty()) send(SessionFeedEvent.Live(fresh))
                }
                if (failure == null) failure = FeedFailure.Offline("The live connection closed.")
            } catch (error: CancellationException) {
                throw error
            } catch (error: APIError) {
                if (error.isUnauthorized) {
                    send(SessionFeedEvent.Failed(FeedFailure.Unauthorized, null))
                    stop = true
                } else if (error.status in setOf(400, 403, 404, 410)) {
                    send(SessionFeedEvent.Failed(FeedFailure.Gone(error.message), null))
                    stop = true
                } else {
                    failure = FeedFailure.Offline(error.message)
                }
            } catch (error: Exception) {
                failure = FeedFailure.Offline(Account.describe(error))
            }
            if (stop) break
            val wait = backoff.next()
            send(SessionFeedEvent.Failed(failure ?: FeedFailure.Offline(""), wait))
            delay(wait)
        }
    }.buffer(Channel.UNLIMITED).flowOn(Dispatchers.Default)

    fun errorText(data: String): String = try {
        EntJson.decodeFromString<ErrorText>(data).error ?: data
    } catch (_: Exception) {
        data
    }
}

sealed interface ServerFeedEvent {
    data object Connected : ServerFeedEvent
    data class Event(val event: ServerEvent) : ServerFeedEvent
    data class Failed(val failure: FeedFailure, val retryInMs: Long?) : ServerFeedEvent
}

object ServerFeed {
    /** The account-wide event stream: sandboxes, sessions, messages, sign-in and app requests, routines, templates. */
    fun events(client: APIClient): Flow<ServerFeedEvent> = channelFlow {
        val backoff = Backoff()
        while (isActive) {
            var reason = "The live connection closed."
            try {
                SSEConnection.open(client.eventsRequest(), client.transport).collect { batch ->
                    for (message in batch) {
                        when (message.event) {
                            "hello" -> {
                                backoff.reset()
                                send(ServerFeedEvent.Connected)
                            }
                            "ping" -> {}
                            else -> {
                                val event = try {
                                    EntJson.decodeFromString<ServerEvent>(message.data)
                                } catch (_: Exception) {
                                    null
                                } ?: continue
                                send(ServerFeedEvent.Event(event))
                            }
                        }
                    }
                }
            } catch (error: CancellationException) {
                throw error
            } catch (error: APIError) {
                if (error.isUnauthorized) {
                    send(ServerFeedEvent.Failed(FeedFailure.Unauthorized, null))
                    break
                }
                reason = error.message
            } catch (error: Exception) {
                reason = Account.describe(error)
            }
            val wait = backoff.next()
            send(ServerFeedEvent.Failed(FeedFailure.Offline(reason), wait))
            delay(wait)
        }
    }.buffer(512).flowOn(Dispatchers.Default)
}
