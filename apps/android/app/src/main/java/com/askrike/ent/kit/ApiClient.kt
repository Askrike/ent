package com.askrike.ent.kit

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.serializer
import java.net.URI
import java.net.URLEncoder
import java.time.Instant

class APIError(
    val status: Int,
    override val message: String,
    val code: String = "",
    val link: ServerLink? = null,
) : Exception(message) {
    val isUnauthorized: Boolean get() = status == 401
}

object ServerURL {
    /** Turns what people type ("ent.example.com", a pasted dashboard link) into a server base URL. */
    fun normalize(raw: String): String? {
        var text = raw.trim()
        if (text.isEmpty()) return null
        if (!text.contains("://")) {
            val local = text.startsWith("localhost") || text.startsWith("127.0.0.1")
            text = (if (local) "http://" else "https://") + text
        }
        while (text.endsWith("/")) text = text.dropLast(1)
        val uri = try {
            URI(text)
        } catch (_: Exception) {
            return null
        }
        val host = uri.host ?: return null
        if (host.isEmpty()) return null
        if (uri.scheme != "https" && uri.scheme != "http") return null
        val port = if (uri.port > 0) ":${uri.port}" else ""
        val path = (uri.rawPath ?: "").let { if (it == "/") "" else it }
        return "${uri.scheme}://$host$port$path"
    }

    fun origin(url: String): String {
        val uri = URI(url)
        val port = if (uri.port > 0) ":${uri.port}" else ""
        return "${uri.scheme}://${uri.host}$port"
    }

    fun host(url: String): String = try {
        URI(url).host ?: ""
    } catch (_: Exception) {
        ""
    }
}

@Serializable
private data class Uploaded(val path: String? = null)

class APIClient(val baseURL: String, val token: String?, val transport: HttpTransport) {
    fun withToken(token: String?) = APIClient(baseURL, token, transport)

    fun url(path: String, query: List<Pair<String, String>> = emptyList()): String {
        val base = baseURL.trimEnd('/')
        if (query.isEmpty()) return base + path
        return base + path + "?" + query.joinToString("&") { (k, v) -> "${enc(k)}=${enc(v)}" }
    }

    fun request(method: String, path: String, query: List<Pair<String, String>> = emptyList(), body: String? = null, accept: String = "application/json"): HttpRequest {
        val headers = mutableMapOf("Accept" to accept)
        token?.let { headers["Authorization"] = "Bearer $it" }
        if (body != null) headers["Content-Type"] = "application/json"
        return HttpRequest(method, url(path, query), headers, body?.toByteArray())
    }

    suspend fun call(method: String, path: String, query: List<Pair<String, String>> = emptyList(), body: String? = null): ByteArray {
        val response = transport.send(request(method, path, query, body))
        if (!response.ok) throw error(response.status, response.body)
        return response.body
    }

    suspend inline fun <reified T> get(path: String, query: List<Pair<String, String>> = emptyList()): T =
        EntJson.decodeFromString(serializer<T>(), call("GET", path, query).toString(Charsets.UTF_8))

    suspend inline fun <reified T> list(path: String, query: List<Pair<String, String>> = emptyList()): List<T> {
        val text = call("GET", path, query).toString(Charsets.UTF_8).trim()
        if (text.isEmpty() || text == "null") return emptyList()
        return EntJson.decodeFromString(serializer<List<T>>(), text)
    }

    suspend inline fun <reified T> send(method: String, path: String, body: String? = EMPTY): T =
        EntJson.decodeFromString(serializer<T>(), call(method, path, body = body).toString(Charsets.UTF_8))

    suspend fun upload(sandboxId: String, name: String, data: ByteArray, contentType: String): String {
        val base = request("POST", "/api/v1/sandboxes/${segment(sandboxId)}/uploads", listOf("name" to name))
        val request = base.copy(headers = base.headers + ("Content-Type" to contentType), body = data)
        val response = transport.send(request)
        if (!response.ok) throw error(response.status, response.body)
        val path = EntJson.decodeFromString<Uploaded>(response.text).path
        if (path.isNullOrEmpty()) throw APIError(response.status, "The upload finished without a file path.")
        return path
    }

    companion object {
        const val EMPTY = "{}"

        fun enc(value: String): String = URLEncoder.encode(value, "UTF-8").replace("+", "%20")
        fun segment(value: String): String = enc(value)
        fun sessionPath(key: SessionKey) = "/api/v1/sandboxes/${segment(key.sandboxId)}/sessions/${segment(key.sessionId)}"
        fun routinePath(id: String) = "/api/v1/routines/${segment(id)}"

        inline fun <reified T> body(value: T): String = EntJson.encodeToString(serializer<T>(), value)

        fun plain(message: String): String {
            if (message.startsWith("no worker can take this sandbox") || message.startsWith("no other worker can take ")) {
                return "There's no room for a sandbox this size right now. Stop a sandbox you aren't using, pick a smaller size, or try again in a few minutes."
            }
            return message
        }

        @Serializable
        private data class ErrorBody(val error: String? = null, val code: String? = null, val link: ServerLink? = null)

        fun error(status: Int, data: ByteArray): APIError {
            val body = try {
                EntJson.decodeFromString<ErrorBody>(data.toString(Charsets.UTF_8))
            } catch (_: Exception) {
                null
            }
            val message = body?.error
            if (!message.isNullOrEmpty()) {
                val link = body.link?.takeIf { it.url != null }
                return APIError(status, plain(message), body.code ?: "", link)
            }
            return when (status) {
                401 -> APIError(status, "Your sign-in has expired.")
                403 -> APIError(status, "You don't have access to this.")
                404 -> APIError(status, "Not found.")
                502, 503, 504 -> APIError(status, "The server is unreachable right now.")
                else -> APIError(status, "The server answered with status $status.")
            }
        }
    }

    // ---- Account, sign-in

    suspend fun status(): ServerStatus = get("/api/v1/status")
    suspend fun me(): User = get("/api/v1/me")
    suspend fun startDeviceSignIn(name: String): DeviceCode = send("POST", "/api/v1/auth/device", body(mapOf("name" to name)))
    suspend fun pollDeviceSignIn(code: String): DevicePoll = send("POST", "/api/v1/auth/device/poll", body(mapOf("code" to code)))

    suspend fun revokeCurrentToken() {
        val token = token ?: return
        val tokens: List<APIToken> = list("/api/v1/tokens")
        val prefix = token.take(10)
        for (match in tokens.filter { it.prefix == prefix }) call("DELETE", "/api/v1/tokens/${segment(match.id)}")
    }

    // ---- Sandboxes

    suspend fun sandboxes(): List<Sandbox> = list("/api/v1/sandboxes")
    suspend fun sandbox(id: String): Sandbox = get("/api/v1/sandboxes/${segment(id)}")
    suspend fun startSandbox(id: String): Sandbox = send("POST", "/api/v1/sandboxes/${segment(id)}/start")
    suspend fun stopSandbox(id: String): Sandbox = send("POST", "/api/v1/sandboxes/${segment(id)}/stop")
    suspend fun restartSandbox(id: String): Sandbox = send("POST", "/api/v1/sandboxes/${segment(id)}/restart")
    suspend fun renameSandbox(id: String, name: String): Sandbox = send("PATCH", "/api/v1/sandboxes/${segment(id)}", body(mapOf("name" to name)))

    @Serializable private data class NameBody(val name: String? = null)
    suspend fun forkSandbox(id: String, name: String?): Sandbox = send("POST", "/api/v1/sandboxes/${segment(id)}/fork", body(NameBody(name)))
    suspend fun deleteSandbox(id: String) { call("DELETE", "/api/v1/sandboxes/${segment(id)}") }

    @Serializable private data class CreateSandboxBody(val name: String? = null, val size: String? = null, val from: String? = null)
    suspend fun createSandbox(name: String?, size: String?, template: String?): Sandbox =
        send("POST", "/api/v1/sandboxes", body(CreateSandboxBody(name, size, template)))

    suspend fun listeningPorts(sandboxId: String): List<ListeningPort> = list("/api/v1/sandboxes/${segment(sandboxId)}/listening")
    suspend fun previewURL(sandboxId: String, port: Int): AccessURL = send("POST", "/api/v1/sandboxes/${segment(sandboxId)}/ports/$port/url")

    @Serializable private data class PortBody(val port: Int, val public: Boolean)
    suspend fun hostPort(sandboxId: String, port: Int, isPublic: Boolean): Port =
        send("POST", "/api/v1/sandboxes/${segment(sandboxId)}/ports", body(PortBody(port, isPublic)))
    suspend fun unhostPort(sandboxId: String, port: Int) { call("DELETE", "/api/v1/sandboxes/${segment(sandboxId)}/ports/$port") }

    suspend fun stats(sandboxId: String, usageFrom: Instant? = null): SandboxStats =
        get("/api/v1/sandboxes/${segment(sandboxId)}/stats", usageFrom?.let { listOf("usageFrom" to it.epochSecond.toString()) } ?: emptyList())

    suspend fun sizes(): List<SandboxSize> = list("/api/v1/sizes")
    suspend fun templates(): List<SandboxTemplate> = list("/api/v1/templates")
    suspend fun deleteTemplate(id: String) { call("DELETE", "/api/v1/templates/${segment(id)}") }

    @Serializable private data class TemplateBody(val name: String, val sandbox: String)
    suspend fun saveTemplate(name: String, sandboxId: String): SandboxTemplate = send("POST", "/api/v1/templates", body(TemplateBody(name, sandboxId)))

    // ---- Sessions

    suspend fun allSessions(): List<ClaudeSession> = list("/api/v1/sessions")
    suspend fun sessions(sandboxId: String): List<ClaudeSession> = list("/api/v1/sandboxes/${segment(sandboxId)}/sessions")
    suspend fun folders(sandboxId: String): SessionFolders = get("/api/v1/sandboxes/${segment(sandboxId)}/folders")

    @Serializable private data class StartBody(val prompt: String, val cwd: String? = null, val model: String? = null)
    suspend fun startSession(sandboxId: String, prompt: String, cwd: String?, model: String?): ClaudeSession =
        send("POST", "/api/v1/sandboxes/${segment(sandboxId)}/sessions", body(StartBody(prompt, cwd, model)))

    @Serializable private data class MessageBody(val text: String, val mode: MessageMode, val idempotencyKey: String)
    suspend fun sendMessage(key: SessionKey, text: String, mode: MessageMode, idempotencyKey: String): Message? =
        send<SendResult>("POST", sessionPath(key) + "/messages", body(MessageBody(text, mode, idempotencyKey))).message

    suspend fun messages(key: SessionKey): List<Message> = list(sessionPath(key) + "/messages")
    suspend fun cancelMessage(key: SessionKey, messageId: String) { call("DELETE", sessionPath(key) + "/messages/${segment(messageId)}") }
    suspend fun sendMessageNow(key: SessionKey, messageId: String) { call("POST", sessionPath(key) + "/messages/${segment(messageId)}/now") }

    @Serializable private data class TextBody(val text: String, val expect: PromptOnScreen? = null)
    @Serializable private data class KeysBody(val keys: List<String>, val expect: PromptOnScreen? = null)
    suspend fun sendText(key: SessionKey, text: String, expect: PromptOnScreen? = null) { call("POST", sessionPath(key) + "/input", body = body(TextBody(text, expect))) }
    suspend fun sendKeys(key: SessionKey, keys: List<String>, expect: PromptOnScreen? = null) { call("POST", sessionPath(key) + "/keys", body = body(KeysBody(keys, expect))) }

    suspend fun prompt(key: SessionKey): SessionPrompt {
        val text = call("GET", sessionPath(key) + "/prompt").toString(Charsets.UTF_8).trim()
        if (text.isEmpty() || text == "null") return SessionPrompt()
        return EntJson.decodeFromString(text)
    }

    suspend fun interrupt(key: SessionKey) { call("POST", sessionPath(key) + "/interrupt", body = EMPTY) }

    @Serializable private data class ReadBody(val through: String? = null)
    suspend fun markRead(key: SessionKey, through: Instant?) { call("POST", sessionPath(key) + "/read", body = body(ReadBody(through?.let(Dates::format)))) }
    suspend fun archive(key: SessionKey) { call("POST", sessionPath(key) + "/archive", body = EMPTY) }
    suspend fun restore(key: SessionKey) { call("POST", sessionPath(key) + "/restore", body = EMPTY) }
    suspend fun deleteSession(key: SessionKey) { call("DELETE", sessionPath(key)) }
    suspend fun setSessionModel(key: SessionKey, model: String) { call("POST", sessionPath(key) + "/model", body = body(mapOf("model" to model))) }

    fun imageURL(key: SessionKey, ref: String): String = url(sessionPath(key) + "/images/${segment(ref)}")
    suspend fun image(key: SessionKey, ref: String): ByteArray = call("GET", sessionPath(key) + "/images/${segment(ref)}")

    suspend fun share(key: SessionKey): SessionShare? {
        val text = call("GET", sessionPath(key) + "/share").toString(Charsets.UTF_8).trim()
        if (text.isEmpty() || text == "null") return null
        return EntJson.decodeFromString(text)
    }
    suspend fun createShare(key: SessionKey, publicLink: Boolean): SessionShare =
        send("PUT", sessionPath(key) + "/share", body(mapOf("access" to if (publicLink) "public" else "members")))
    suspend fun deleteShare(key: SessionKey) { call("DELETE", sessionPath(key) + "/share") }

    // ---- Logins and app requests

    suspend fun loginRequests(sandboxId: String): List<SiteLoginRequest> = list("/api/v1/sandboxes/${segment(sandboxId)}/login-requests")
    suspend fun answerLogin(request: SiteLoginRequest, answer: SiteLoginAnswer): SiteLoginRequest =
        send("POST", "/api/v1/sandboxes/${segment(request.sandboxId)}/login-requests/${segment(request.id)}/answer", body(answer))
    suspend fun savedLogins(): List<SavedLogin> = list("/api/v1/logins")
    suspend fun appRequests(): List<AppRequest> = list("/api/v1/apps/requests")
    suspend fun declineAppRequest(id: String): AppRequest = send("POST", "/api/v1/apps/requests/${segment(id)}/decline")
    suspend fun markAppRequestPaid(id: String): AppRequest = send("POST", "/api/v1/apps/requests/${segment(id)}/paid")

    // ---- Routines

    suspend fun routines(): List<Routine> = list("/api/v1/routines")
    suspend fun routine(id: String): Routine = get(routinePath(id))
    suspend fun runs(routineId: String, limit: Int = 30): List<RoutineRun> = list(routinePath(routineId) + "/runs", listOf("limit" to limit.toString()))
    suspend fun runRoutine(id: String): RoutineRun = send("POST", routinePath(id) + "/run")
    suspend fun setRoutineStatus(id: String, status: RoutineStatus): Routine = send("PATCH", routinePath(id), body(mapOf("status" to status.wire)))
    suspend fun deleteRoutine(id: String) { call("DELETE", routinePath(id)) }
    /** The body is a RoutineDraft's input (RoutineDraft.kt builds it). */
    suspend fun createRoutine(input: JsonObject): Routine = send("POST", "/api/v1/routines", EntJson.encodeToString(JsonElement.serializer(), input))
    suspend fun cancelRun(id: String) { call("POST", "/api/v1/runs/${segment(id)}/cancel", body = EMPTY) }

    // ---- Settings

    suspend fun claudeAccounts(refresh: Boolean = false): List<ClaudeAccount> =
        list("/api/v1/integrations/claude/accounts", if (refresh) listOf("refresh" to "1") else emptyList())
    suspend fun activateClaudeAccount(id: String) { call("POST", "/api/v1/integrations/claude/accounts/${segment(id)}/activate", body = EMPTY) }
    suspend fun integrations(): Integrations = get("/api/v1/integrations")
    suspend fun setDefaultModel(model: String) { call("PUT", "/api/v1/integrations/session-model", body = body(mapOf("model" to model))) }
    suspend fun setGitIdentity(identity: GitIdentity) { call("PUT", "/api/v1/integrations/git", body = body(identity)) }
    suspend fun environment(): List<EnvVar> = list("/api/v1/env")

    @Serializable private data class EnvBody(val vars: Map<String, String>)
    suspend fun setEnvironment(vars: Map<String, String>) { call("PUT", "/api/v1/env", body = body(EnvBody(vars))) }
    suspend fun deleteEnvironment(key: String) { call("DELETE", "/api/v1/env/${segment(key)}") }

    // ---- Streams

    fun eventsRequest(): HttpRequest = request("GET", "/api/v1/events", accept = "text/event-stream")
    fun sessionEventsRequest(key: SessionKey, tail: Int): HttpRequest =
        request("GET", sessionPath(key) + "/events", listOf("tail" to tail.toString()), accept = "text/event-stream")

    fun dashboardURL(path: String, query: List<Pair<String, String>> = emptyList()): String = url(path, query)
}
