package com.askrike.ent.kit

import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.emptyFlow

/** A canned server inside the app for demo mode and screenshots. */
class DemoTransport : HttpTransport {
    override suspend fun send(request: HttpRequest): HttpResponse = HttpResponse(404, ByteArray(0))
    override fun stream(request: HttpRequest): Flow<StreamChunk> = emptyFlow()

    companion object {
        val credentials = Credentials("https://demo.ent.dev", "ent_demo", "demo")
    }
}
