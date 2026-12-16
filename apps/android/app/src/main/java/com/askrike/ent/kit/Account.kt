package com.askrike.ent.kit

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.cancel
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.IOException
import java.time.Instant
import java.time.ZoneId

sealed interface LoadState {
    data object Idle : LoadState
    data object Loading : LoadState
    data object Loaded : LoadState
    data class Failed(val message: String) : LoadState
}

sealed interface Connection {
    data object Connecting : Connection
    data object Live : Connection
    data class Offline(val reason: String) : Connection
}

data class ShownError(val message: String, val link: ServerLink? = null) {
    constructor(error: Throwable) : this(Account.describe(error), Account.link(error))
}

/**
 * Everything the signed-in app shows: sandboxes, sessions, routines and templates, kept live from the server's
 * event stream. Compose state throughout, so screens recompose when it changes. Runs on the main thread.
 */
class Account(val credentials: Credentials, transport: HttpTransport, val cache: DiskCache) {
    val client = APIClient(credentials.server, credentials.token, transport)
    val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    var user by mutableStateOf<User?>(null); private set
    var sandboxes by mutableStateOf<List<Sandbox>>(emptyList()); private set
    var sessions by mutableStateOf<List<ClaudeSession>>(emptyList()); private set
    var loadState by mutableStateOf<LoadState>(LoadState.Idle); private set
    var connection by mutableStateOf<Connection>(Connection.Connecting); private set
    var lastRefresh by mutableStateOf<Instant?>(null); private set
    val messages = mutableStateMapOf<String, Message>()
    val loginRequests = mutableStateMapOf<String, SiteLoginRequest>()
    val appRequests = mutableStateMapOf<String, AppRequest>()
    var busySandboxes by mutableStateOf<Set<String>>(emptySet()); private set
    var routines by mutableStateOf<List<Routine>>(emptyList())
    var routinesLoaded by mutableStateOf(false)
    var routinesError by mutableStateOf<String?>(null)
    var templates by mutableStateOf<List<SandboxTemplate>>(emptyList())
    var sizes by mutableStateOf(SandboxSize.defaults); private set
    var busyRoutines by mutableStateOf<Set<String>>(emptySet())
    var status by mutableStateOf<ServerStatus?>(null); private set
    var onUnauthorized: (() -> Unit)? = null

    private var feedJob: Job? = null
    private var refreshJob: Job? = null
    private val sandboxRefreshes = mutableMapOf<String, Job>()
    private val settleWatches = mutableMapOf<String, Job>()
    private var saveJob: Job? = null
    private var closed = false

    suspend fun restoreCache() {
        val state = withContext(Dispatchers.IO) { cache.loadState() } ?: return
        if (sessions.isNotEmpty() || sandboxes.isNotEmpty()) return
        sandboxes = state.sandboxes
        sessions = state.sessions
        user = state.user
        lastRefresh = state.savedAt
    }

    fun activate() {
        if (feedJob == null) connect()
        refresh()
    }

    fun deactivate() {
        feedJob?.cancel()
        feedJob = null
        connection = Connection.Connecting
        persistSoon(0)
    }

    fun close() {
        feedJob?.cancel()
        feedJob = null
        refreshJob?.cancel()
        sandboxRefreshes.values.forEach { it.cancel() }
        sandboxRefreshes.clear()
        settleWatches.values.forEach { it.cancel() }
        settleWatches.clear()
        saveJob?.cancel()
        closed = true
        scope.cancel()
        cache.clear()
    }

    fun refresh() {
        refreshJob?.cancel()
        refreshJob = scope.launch { reload() }
    }

    suspend fun reload() {
        if (sessions.isEmpty() && sandboxes.isEmpty()) loadState = LoadState.Loading
        try {
            val (newSandboxes, newSessions) = coroutineScope {
                val fetchedSandboxes = async { client.sandboxes() }
                val fetchedSessions = async { client.allSessions() }
                val fetchedUser = async { runCatching { client.me() }.getOrNull() }
                val fetchedRoutines = async { runCatching { client.routines() } }
                val fetchedTemplates = async { runCatching { client.templates() }.getOrNull() }
                val fetchedSizes = async { runCatching { client.sizes() }.getOrNull() }
                val fetchedStatus = async { runCatching { client.status() }.getOrNull() }
                val result = fetchedSandboxes.await() to fetchedSessions.await()
                fetchedUser.await()?.let { user = it }
                fetchedRoutines.await().fold(
                    onSuccess = {
                        if (it != routines) routines = it
                        routinesLoaded = true
                        routinesError = null
                    },
                    onFailure = { if (it !is CancellationException) routinesError = describe(it) },
                )
                fetchedTemplates.await()?.let { if (it != templates) templates = it }
                fetchedSizes.await()?.let { if (it.isNotEmpty() && it != sizes) sizes = it }
                fetchedStatus.await()?.let { status = it }
                result
            }
            if (newSandboxes != sandboxes) sandboxes = newSandboxes
            if (newSessions != sessions) sessions = newSessions
            lastRefresh = Instant.now()
            loadState = LoadState.Loaded
            persistSoon()
        } catch (error: CancellationException) {
            throw error
        } catch (error: APIError) {
            if (error.isUnauthorized) onUnauthorized?.invoke() else loadState = LoadState.Failed(error.message)
        } catch (error: Exception) {
            loadState = LoadState.Failed(describe(error))
        }
    }

    private fun connect() {
        connection = Connection.Connecting
        feedJob = scope.launch {
            ServerFeed.events(client).collect { handle(it) }
        }
    }

    private fun handle(feed: ServerFeedEvent) {
        when (feed) {
            ServerFeedEvent.Connected -> {
                val wasOffline = connection != Connection.Live
                connection = Connection.Live
                val stale = lastRefresh?.let { Instant.now().epochSecond - it.epochSecond > 2 } ?: true
                if (wasOffline && stale) refresh()
            }
            is ServerFeedEvent.Failed -> when (val failure = feed.failure) {
                FeedFailure.Unauthorized -> onUnauthorized?.invoke()
                is FeedFailure.Offline -> connection = Connection.Offline(failure.reason)
                is FeedFailure.Gone -> {}
            }
            is ServerFeedEvent.Event -> handle(feed.event)
        }
    }

    fun handle(event: ServerEvent) {
        when (event.type) {
            "sandbox" -> event.sandbox?.let { upsert(it) }
            "sandbox.deleted" -> {
                sandboxes = sandboxes.filter { it.id != event.deleted }
                sessions = sessions.filter { it.sandboxId != event.deleted }
            }
            "sessions" -> if (event.sandboxId.isNotEmpty()) refreshSessions(event.sandboxId)
            "session.deleted" -> sessions = sessions.filterNot { it.id == event.deleted && (event.sandboxId.isEmpty() || it.sandboxId == event.sandboxId) }
            "message" -> event.message?.let { messages[it.id] = it }
            "login_request" -> event.loginRequest?.let { loginRequests[it.id] = it }
            "app_request" -> event.appRequest?.let { appRequests[it.id] = it }
            "routine" -> event.routine?.let { upsert(it) }
            "routine.deleted" -> routines = routines.filter { it.id != event.deleted }
            "run" -> event.run?.let { apply(it) }
            "template" -> event.template?.let { upsert(it) }
            "template.deleted" -> templates = templates.filter { it.id != event.deleted }
        }
    }

    fun upsert(sandbox: Sandbox) {
        val index = sandboxes.indexOfFirst { it.id == sandbox.id }
        if (index >= 0) {
            val wasRunning = sandboxes[index].state == SandboxState.Running
            if (sandboxes[index] != sandbox) sandboxes = sandboxes.toMutableList().also { it[index] = sandbox }
            if (wasRunning != (sandbox.state == SandboxState.Running)) refreshSessions(sandbox.id)
        } else {
            sandboxes = sandboxes + sandbox
        }
        persistSoon()
    }

    fun refreshSessions(sandboxId: String, delayMs: Long = 250) {
        sandboxRefreshes[sandboxId]?.cancel()
        sandboxRefreshes[sandboxId] = scope.launch {
            delay(delayMs)
            reloadSessions(sandboxId)
        }
    }

    suspend fun reloadSessions(sandboxId: String) {
        val running = sandbox(sandboxId)?.state == SandboxState.Running
        try {
            val fresh = if (running) client.sessions(sandboxId) else emptyList()
            merge(fresh, sandboxId)
            persistSoon()
        } catch (error: CancellationException) {
            throw error
        } catch (error: APIError) {
            if (error.isUnauthorized) onUnauthorized?.invoke()
        } catch (_: Exception) {
        }
    }

    fun merge(fresh: List<ClaudeSession>, sandboxId: String) {
        val next = sessions.filter { it.sandboxId != sandboxId } + fresh
        if (next != sessions) sessions = next
    }

    fun session(key: SessionKey): ClaudeSession? = sessions.firstOrNull { it.id == key.sessionId && it.sandboxId == key.sandboxId }
    fun sandbox(id: String): Sandbox? = sandboxes.firstOrNull { it.id == id }
    fun sandboxNamed(name: String): Sandbox? = sandboxes.firstOrNull { it.name == name }

    fun update(key: SessionKey, change: (ClaudeSession) -> ClaudeSession) {
        val index = sessions.indexOfFirst { it.id == key.sessionId && it.sandboxId == key.sandboxId }
        if (index < 0) return
        val updated = change(sessions[index])
        if (updated != sessions[index]) sessions = sessions.toMutableList().also { it[index] = updated }
    }

    fun insert(session: ClaudeSession) {
        sessions = sessions.filterNot { it.id == session.id && it.sandboxId == session.sandboxId } + session
    }

    fun record(message: Message) { messages[message.id] = message }
    fun record(request: SiteLoginRequest) { loginRequests[request.id] = request }
    fun record(request: AppRequest) { appRequests[request.id] = request }

    val sessionsNeedingYou: Int get() = Inbox.badgeCount(sessions)

    // ---- Sandbox actions

    suspend fun start(sandbox: Sandbox) = perform(sandbox, SandboxState.Starting) { it.startSandbox(sandbox.id) }
    suspend fun stop(sandbox: Sandbox) = perform(sandbox, SandboxState.Stopping) { it.stopSandbox(sandbox.id) }
    suspend fun restart(sandbox: Sandbox) = perform(sandbox, SandboxState.Starting) { it.restartSandbox(sandbox.id) }

    suspend fun delete(sandbox: Sandbox) {
        perform(sandbox, SandboxState.Deleting) {
            it.deleteSandbox(sandbox.id)
            null
        }
        removeSandbox(sandbox.id)
    }

    private suspend fun perform(sandbox: Sandbox, showing: SandboxState, call: suspend (APIClient) -> Sandbox?) {
        busySandboxes = busySandboxes + sandbox.id
        val previous = sandbox.state
        setState(sandbox.id, showing)
        try {
            call(client)?.let { upsert(it) }
            followUntilSettled(sandbox.id)
        } catch (error: Throwable) {
            setState(sandbox.id, previous)
            throw error
        } finally {
            busySandboxes = busySandboxes - sandbox.id
        }
    }

    suspend fun createSandbox(name: String, size: String, template: String?): Sandbox {
        val trimmed = name.trim()
        val sandbox = client.createSandbox(trimmed.ifEmpty { null }, if (template == null) size else null, template)
        upsert(sandbox)
        return sandbox
    }

    suspend fun rename(sandbox: Sandbox, name: String) {
        val updated = client.renameSandbox(sandbox.id, name.trim())
        upsert(updated)
        sessions = sessions.map { if (it.sandboxId == updated.id) it.copy(sandboxName = updated.name) else it }
    }

    suspend fun fork(sandbox: Sandbox, name: String): Sandbox {
        val created = client.forkSandbox(sandbox.id, name.trim().ifEmpty { null })
        upsert(created)
        return created
    }

    suspend fun saveTemplate(sandbox: Sandbox, name: String): SandboxTemplate {
        val template = client.saveTemplate(name.trim(), sandbox.id)
        upsert(template)
        return template
    }

    suspend fun deleteTemplate(template: SandboxTemplate) {
        client.deleteTemplate(template.id)
        templates = templates.filter { it.id != template.id }
    }

    suspend fun setPortPublic(sandbox: Sandbox, port: Int, isPublic: Boolean) {
        client.hostPort(sandbox.id, port, isPublic)
        runCatching { client.sandbox(sandbox.id) }.getOrNull()?.let { upsert(it) }
    }

    suspend fun unhost(sandbox: Sandbox, port: Int) {
        client.unhostPort(sandbox.id, port)
        runCatching { client.sandbox(sandbox.id) }.getOrNull()?.let { upsert(it) }
    }

    private fun removeSandbox(id: String) {
        sandboxes = sandboxes.filter { it.id != id }
        sessions = sessions.filter { it.sandboxId != id }
        persistSoon()
    }

    private fun followUntilSettled(id: String) {
        settleWatches[id]?.cancel()
        settleWatches[id] = scope.launch {
            repeat(60) {
                delay(3000)
                val current = sandbox(id) ?: return@launch
                if (!current.state.isTransitioning) return@launch
                if (connection == Connection.Live) return@repeat
                runCatching { client.sandbox(id) }.getOrNull()?.let { upsert(it) }
            }
        }
    }

    private fun setState(id: String, state: SandboxState) {
        val index = sandboxes.indexOfFirst { it.id == id }
        if (index < 0) return
        sandboxes = sandboxes.toMutableList().also { it[index] = it[index].copy(state = state) }
    }

    // ---- Session actions

    suspend fun archive(session: ClaudeSession) {
        update(session.key) { it.copy(archived = true, running = false, working = false, waiting = false) }
        try {
            client.archive(session.key)
        } catch (error: Throwable) {
            update(session.key) { session }
            throw error
        }
        refreshSessions(session.sandboxId, 800)
    }

    suspend fun restore(session: ClaudeSession) {
        update(session.key) { it.copy(archived = false) }
        try {
            client.restore(session.key)
        } catch (error: Throwable) {
            update(session.key) { session }
            throw error
        }
        refreshSessions(session.sandboxId, 800)
    }

    suspend fun delete(session: ClaudeSession) {
        client.deleteSession(session.key)
        sessions = sessions.filterNot { it.id == session.id && it.sandboxId == session.sandboxId }
        persistSoon()
    }

    fun markRead(key: SessionKey, through: Instant?) {
        update(key) { it.copy(unread = false) }
        scope.launch { runCatching { client.markRead(key, through) } }
    }

    suspend fun previewURL(sandboxId: String, port: Int): String {
        val access = client.previewURL(sandboxId, port)
        if (access.url.isEmpty()) throw APIError(0, "The server returned an unreadable link.")
        return access.url
    }

    fun sessionURL(session: ClaudeSession): String =
        client.dashboardURL("/sandboxes/${APIClient.segment(session.sandboxName)}/sessions/${APIClient.segment(session.id)}")

    fun desktopURL(sandboxName: String): String =
        client.dashboardURL("/sandboxes/${APIClient.segment(sandboxName)}", listOf("tab" to "desktop"))

    fun terminalURL(sandboxName: String): String =
        client.dashboardURL("/sandboxes/${APIClient.segment(sandboxName)}", listOf("tab" to "terminal"))

    // ---- Routines and templates

    fun upsert(routine: Routine) {
        val index = routines.indexOfFirst { it.id == routine.id }
        routines = if (index >= 0) {
            if (routines[index] == routine) return
            routines.toMutableList().also { it[index] = routine }
        } else {
            routines + routine
        }
    }

    fun apply(run: RoutineRun) {
        val index = routines.indexOfFirst { it.id == run.routineId }
        if (index < 0) return
        val last = routines[index].lastRun
        if (last != null && last.id != run.id) {
            val lastCreated = last.createdAt
            val created = run.createdAt
            if (lastCreated != null && created != null && created.isBefore(lastCreated)) return
        }
        routines = routines.toMutableList().also { it[index] = it[index].copy(lastRun = run) }
    }

    fun upsert(template: SandboxTemplate) {
        val index = templates.indexOfFirst { it.id == template.id }
        templates = if (index >= 0) {
            if (templates[index] == template) return
            templates.toMutableList().also { it[index] = template }
        } else {
            templates + template
        }
    }

    fun routine(id: String): Routine? = routines.firstOrNull { it.id == id }

    val sortedRoutines: List<Routine>
        get() = routines.sortedWith { lhs, rhs ->
            if (lhs.isPaused != rhs.isPaused) return@sortedWith if (!lhs.isPaused) -1 else 1
            val l = lhs.nextFireAt
            val r = rhs.nextFireAt
            when {
                l != null && r != null -> l.compareTo(r)
                l != null -> -1
                r != null -> 1
                else -> String.CASE_INSENSITIVE_ORDER.compare(lhs.displayName, rhs.displayName)
            }
        }

    suspend fun reloadRoutines() {
        try {
            val fresh = client.routines()
            if (fresh != routines) routines = fresh
            routinesLoaded = true
            routinesError = null
        } catch (error: CancellationException) {
            throw error
        } catch (error: Exception) {
            routinesError = describe(error)
        }
    }

    suspend fun runNow(routine: Routine) {
        busyRoutines = busyRoutines + routine.id
        try {
            val run = client.runRoutine(routine.id)
            apply(if (run.routineId.isEmpty()) run.copy(routineId = routine.id) else run)
        } finally {
            busyRoutines = busyRoutines - routine.id
        }
    }

    suspend fun setPaused(routine: Routine, paused: Boolean) {
        busyRoutines = busyRoutines + routine.id
        try {
            upsert(client.setRoutineStatus(routine.id, if (paused) RoutineStatus.Paused else RoutineStatus.Active))
        } finally {
            busyRoutines = busyRoutines - routine.id
        }
    }

    suspend fun delete(routine: Routine) {
        val previous = routines
        routines = routines.filter { it.id != routine.id }
        try {
            client.deleteRoutine(routine.id)
        } catch (error: Throwable) {
            routines = previous
            throw error
        }
    }

    val timezone: String get() = ZoneId.systemDefault().id

    fun persistSoon(delayMs: Long = 1000) {
        if (closed) return
        saveJob?.cancel()
        val state = CachedState(sandboxes, sessions, user)
        saveJob = scope.launch(Dispatchers.IO) {
            if (delayMs > 0) delay(delayMs)
            cache.saveState(state)
        }
    }

    companion object {
        fun link(error: Throwable): ServerLink? = (error as? APIError)?.link

        fun describe(error: Throwable): String = when (error) {
            is APIError -> error.message
            is TransportException -> error.message ?: "Couldn't reach the server."
            is java.net.UnknownHostException -> "Couldn't find that server."
            is java.net.ConnectException -> "Couldn't connect to the server."
            is java.net.SocketTimeoutException -> "The server took too long to answer."
            is javax.net.ssl.SSLException -> "The server's certificate isn't trusted."
            is IOException -> error.message?.takeIf { it.isNotBlank() } ?: "You're offline."
            is kotlinx.serialization.SerializationException -> "The server sent something this app can't read."
            else -> error.message ?: error.toString()
        }
    }
}

data class RoutineGroup(val title: String, val routines: List<Routine>)

object RoutineGroups {
    const val FINISHED_REMINDERS_SHOWN = 3

    fun group(sorted: List<Routine>, trimFinishedReminders: Boolean = true): List<RoutineGroup> {
        val recurring = sorted.filter { !it.reminder }
        val reminders = sorted.filter { it.reminder }
        var finished = reminders.filter { it.isFinished }.sortedByDescending { it.updatedAt ?: Instant.MIN }
        if (trimFinishedReminders) finished = finished.take(FINISHED_REMINDERS_SHOWN)
        return listOf(
            RoutineGroup("Routines", recurring.filter { !it.isFinished } + recurring.filter { it.isFinished }),
            RoutineGroup("Reminders", reminders.filter { !it.isFinished } + finished),
        ).filter { it.routines.isNotEmpty() }
    }
}
