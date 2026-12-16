package com.askrike.ent.kit

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.time.Instant
import java.util.UUID

sealed interface FeedState {
    data object Connecting : FeedState
    data object Live : FeedState
    data class Retrying(val reason: String) : FeedState
    data class Unavailable(val reason: String) : FeedState
}

data class OutgoingMessage(
    val id: String,
    val text: String,
    val mode: MessageMode,
    val state: State,
    val messageId: String?,
    val idempotencyKey: String,
) {
    sealed interface State {
        data object Sending : State
        data object Queued : State
        data class Failed(val reason: String) : State
    }
}

/** One open session: its live transcript, the messages you send, and what Claude is waiting on. Runs on the main thread. */
class SessionModel(val key: SessionKey, val account: Account) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    var log by mutableStateOf(TranscriptLog()); private set
    var items by mutableStateOf<List<TranscriptItem>>(emptyList()); private set
    var feed by mutableStateOf<FeedState>(FeedState.Connecting); private set
    var backlogLoaded by mutableStateOf(false); private set
    var loadingEarlier by mutableStateOf(false); private set
    var prompt by mutableStateOf<SessionPrompt?>(null); private set
    var answering by mutableStateOf(false); private set
    var outgoing by mutableStateOf<List<OutgoingMessage>>(emptyList()); private set
    var serverQueue by mutableStateOf<List<Message>>(emptyList()); private set
    var savedLogins by mutableStateOf<List<SavedLogin>>(emptyList()); private set
    var lastFailure by mutableStateOf<ShownError?>(null); private set
    var newEventsWhileAway by mutableIntStateOf(0); private set
    private var answeredSignature by mutableStateOf<String?>(null)
    val attachments by lazy { AttachmentTray(account.client, key.sandboxId) }

    private var visibleState by mutableStateOf(false)
    var isVisible: Boolean
        get() = visibleState
        set(value) {
            if (value == visibleState) return
            visibleState = value
            if (value) {
                newEventsWhileAway = 0
                markSeen()
                watchPrompt()
            }
        }

    private var feedJob: Job? = null
    private var promptJob: Job? = null
    private var readJob: Job? = null
    private var refreshJob: Job? = null
    private var requestedTail: Int? = null
    private var rebuildGeneration = 0

    val session: ClaudeSession? get() = account.session(key)
    val sandbox: Sandbox? get() = account.sandbox(key.sandboxId)

    val working: Boolean
        get() {
            val activity = session?.activity ?: return false
            return activity == SessionActivity.Working || activity == SessionActivity.Starting
        }

    val waiting: Boolean get() = session?.activity == SessionActivity.NeedsYou

    val pendingQuestion: Pair<SessionEvent, List<Question>>? get() = log.pendingQuestion(working || waiting)
    val pendingLoginEvent: SessionEvent? get() = log.pendingLogin(working || waiting)

    val loginRequest: SiteLoginRequest?
        get() {
            val all = account.loginRequests.values
            val candidates = all.filter { it.sandboxId == key.sandboxId && !it.state.settled }
            val event = pendingLoginEvent
            if (event != null) {
                val match = all.firstOrNull { it.sandboxId == key.sandboxId && it.toolUseId == event.toolUseId }
                if (match != null) return if (match.state.settled) null else match
                return candidates.filter { it.claudeId.isEmpty() || it.claudeId == key.sessionId }.maxByOrNull { it.createdAt ?: Instant.MIN }
            }
            return candidates.firstOrNull { it.claudeId == key.sessionId }
        }

    val pendingAppEvent: SessionEvent? get() = log.pendingAppTool(working || waiting)

    val appRequest: AppRequest?
        get() = account.appRequests.values.filter { it.isAsking && it.belongs(key) }.maxByOrNull { it.updatedAt ?: Instant.MIN }

    suspend fun loadAppRequests() {
        val requests = runCatching { account.client.appRequests() }.getOrNull() ?: return
        requests.forEach { account.record(it) }
    }

    suspend fun decline(request: AppRequest) = settle { it.declineAppRequest(request.id) }
    suspend fun markPaid(request: AppRequest) = settle { it.markAppRequestPaid(request.id) }

    private suspend fun settle(call: suspend (APIClient) -> AppRequest) {
        if (answering) return
        answering = true
        try {
            account.record(call(account.client))
        } catch (error: CancellationException) {
            throw error
        } catch (error: Exception) {
            lastFailure = ShownError(error)
        } finally {
            answering = false
        }
    }

    val shownPrompt: SessionPrompt?
        get() {
            val prompt = prompt
            if (!waiting || pendingQuestion != null || prompt == null || prompt.isEmpty) return null
            if (answeredSignature != null && answeredSignature == prompt.signature) return null
            return prompt
        }

    val currentActivity: ToolCall?
        get() {
            if (!working) return null
            val event = log.currentActivity ?: return null
            return ToolCall(event.id, event.toolUseId, event.tool, event.input, null, false, ToolStatus.Running, emptyList())
        }

    val workingSince: Instant?
        get() = if (!working) null else log.events.lastOrNull { it.kind == SessionEventKind.User }?.time

    val showsUnfinishedNotice: Boolean
        get() {
            val session = session ?: return false
            if (!backlogLoaded || session.running || outgoing.isNotEmpty() || sandbox?.state != SandboxState.Running) return false
            return log.endsUnfinished
        }

    fun start() {
        if (feedJob != null) return
        if (log.isEmpty) {
            val cached = account.cache.loadTranscript(key)
            if (!cached.isNullOrEmpty()) {
                log = TranscriptLog(cached)
                rebuild()
            }
        }
        connect()
        loadQueue()
    }

    fun stop() {
        feedJob?.cancel()
        feedJob = null
        promptJob?.cancel()
        promptJob = null
        persist()
    }

    /** Ends everything this model started; call when its screen goes away for good. */
    fun dispose() {
        stop()
        scope.cancel()
    }

    fun reconnect() {
        feedJob?.cancel()
        feedJob = null
        connect()
        loadQueue()
    }

    fun loadEarlier() {
        if (!log.earlierAvailable || loadingEarlier) return
        loadingEarlier = true
        requestedTail = minOf(2000, log.events.size + 400)
        reconnect()
    }

    private fun connect() {
        feed = FeedState.Connecting
        val flow = SessionFeed.events(account.client, key) { withContext(Dispatchers.Main) { takeTail() } }
        feedJob = scope.launch { flow.collect { handle(it) } }
    }

    private fun takeTail(): Int = requestedTail ?: if (log.isEmpty) 300 else 120

    fun handle(event: SessionFeedEvent) {
        when (event) {
            SessionFeedEvent.Connecting -> if (feed != FeedState.Live) feed = FeedState.Connecting
            is SessionFeedEvent.Backlog -> {
                val requested = requestedTail
                if (requested != null) {
                    val fresh = TranscriptLog(event.events)
                    fresh.earlierAvailable = event.earlier && requested < 2000
                    log = fresh
                    requestedTail = null
                    loadingEarlier = false
                } else {
                    val (merged, _) = log.copy().merge(event.events, event.earlier)
                    log = merged
                }
                backlogLoaded = true
                feed = FeedState.Live
                rebuild()
                refreshSession(100)
                markSeen()
                watchPrompt()
            }
            is SessionFeedEvent.Live -> {
                val next = log.copy()
                var changed = false
                var shouldRefresh = false
                for (e in event.events) {
                    if (!next.add(e)) continue
                    changed = true
                    when (e.kind) {
                        SessionEventKind.Assistant, SessionEventKind.Notice, SessionEventKind.User, SessionEventKind.ToolResult -> shouldRefresh = true
                        else -> {}
                    }
                    if (e.kind == SessionEventKind.User) settleOutgoing(e.text)
                }
                if (!changed) return
                log = next
                if (!isVisible) newEventsWhileAway += event.events.size
                rebuild()
                if (shouldRefresh) refreshSession(700)
                markSeen()
                watchPrompt()
            }
            is SessionFeedEvent.Failed -> when (val failure = event.failure) {
                FeedFailure.Unauthorized -> account.onUnauthorized?.invoke()
                is FeedFailure.Gone -> {
                    feed = FeedState.Unavailable(failure.reason)
                    loadingEarlier = false
                }
                is FeedFailure.Offline -> feed = FeedState.Retrying(failure.reason)
            }
        }
    }

    private fun rebuild() {
        rebuildGeneration += 1
        val generation = rebuildGeneration
        val snapshot = log
        val working = working
        if (snapshot.events.size <= INLINE_REBUILD_LIMIT) {
            items = snapshot.items(working)
            return
        }
        scope.launch {
            val built = withContext(Dispatchers.Default) { snapshot.items(working) }
            if (generation == rebuildGeneration) items = built
        }
    }

    fun sessionDidChange() {
        rebuild()
        watchPrompt()
    }

    private fun refreshSession(delayMs: Long) {
        refreshJob?.cancel()
        refreshJob = scope.launch {
            delay(delayMs)
            account.reloadSessions(key.sandboxId)
            sessionDidChange()
        }
    }

    private fun markSeen() {
        if (!isVisible || !(session?.unread == true || backlogLoaded)) return
        readJob?.cancel()
        readJob = scope.launch {
            delay(800)
            if (!isVisible) return@launch
            val newest = listOfNotNull(log.lastActivity, session?.lastReplyAt).maxOrNull()
            account.markRead(key, newest)
        }
    }

    private fun watchPrompt() {
        if (!isVisible || !waiting || pendingQuestion != null) {
            if (!waiting) prompt = null
            return
        }
        if (promptJob != null) return
        promptJob = scope.launch {
            try {
                while (isVisible && waiting && pendingQuestion == null) {
                    loadPrompt()
                    delay(1500)
                }
            } finally {
                promptJob = null
            }
        }
    }

    suspend fun loadPrompt() {
        try {
            val next = account.client.prompt(key)
            if (next.signature != prompt?.signature) {
                if (next.isEmpty) answeredSignature = null
                prompt = next
            }
        } catch (error: CancellationException) {
            throw error
        } catch (_: Exception) {
        }
    }

    private fun loadQueue() {
        scope.launch {
            val queue = runCatching { account.client.messages(key) }.getOrNull() ?: return@launch
            serverQueue = queue.filter { !it.status.settled && it.status != MessageStatus.Delivered }
            queue.forEach { account.record(it) }
        }
    }

    fun messagesDidChange() {
        val mine = account.messages.values.filter { it.claudeId == key.sessionId && it.sandboxId == key.sandboxId }
        serverQueue = mine.filter { it.status == MessageStatus.Pending || it.status == MessageStatus.Delivering }.sortedBy { it.seq }
        var next = outgoing
        for (message in mine) {
            if (message.status != MessageStatus.Pending && message.status != MessageStatus.Failed) {
                next = next.filterNot { it.messageId == message.id }
            }
        }
        if (next != outgoing) outgoing = next
    }

    private fun settleOutgoing(text: String) {
        val trimmed = text.trim()
        val sent = outgoing.firstOrNull { it.text.trim() == trimmed } ?: return
        outgoing = outgoing.filter { it.id != sent.id }
        serverQueue = serverQueue.filter { it.id != sent.messageId }
    }

    fun send(text: String, mode: MessageMode = MessageMode.Queue) {
        val trimmed = text.trim()
        if (trimmed.isEmpty()) return
        val message = OutgoingMessage(UUID.randomUUID().toString(), trimmed, mode, OutgoingMessage.State.Sending, null, UUID.randomUUID().toString())
        outgoing = outgoing + message
        deliver(message)
    }

    fun retry(id: String) {
        val message = outgoing.firstOrNull { it.id == id } ?: return
        val updated = message.copy(state = OutgoingMessage.State.Sending)
        outgoing = outgoing.map { if (it.id == id) updated else it }
        deliver(updated)
    }

    fun discard(id: String) {
        val message = outgoing.firstOrNull { it.id == id } ?: return
        outgoing = outgoing.filter { it.id != id }
        val messageId = message.messageId ?: return
        scope.launch { runCatching { account.client.cancelMessage(key, messageId) } }
    }

    suspend fun sendOutgoingNow(id: String) {
        val messageId = outgoing.firstOrNull { it.id == id }?.messageId ?: return
        try {
            account.client.sendMessageNow(key, messageId)
            outgoing = outgoing.map { if (it.id == id) it.copy(mode = MessageMode.Interrupt) else it }
        } catch (error: CancellationException) {
            throw error
        } catch (error: Exception) {
            lastFailure = ShownError(error)
        }
    }

    suspend fun sendNow(message: Message) {
        try {
            account.client.sendMessageNow(key, message.id)
            loadQueue()
        } catch (error: CancellationException) {
            throw error
        } catch (error: Exception) {
            lastFailure = ShownError(error)
        }
    }

    suspend fun cancelQueued(message: Message) {
        try {
            account.client.cancelMessage(key, message.id)
            serverQueue = serverQueue.filter { it.id != message.id }
        } catch (error: CancellationException) {
            throw error
        } catch (error: Exception) {
            lastFailure = ShownError(error)
        }
    }

    private fun deliver(message: OutgoingMessage) {
        scope.launch {
            try {
                val sent = account.client.sendMessage(key, message.text, message.mode, message.idempotencyKey)
                outgoing = outgoing.map { if (it.id == message.id) it.copy(messageId = sent?.id, state = OutgoingMessage.State.Queued) else it }
                sent?.let { account.record(it) }
                account.update(key) { it.copy(pending = it.pending + 1) }
                refreshSession(600)
            } catch (error: CancellationException) {
                throw error
            } catch (error: Exception) {
                outgoing = outgoing.map { if (it.id == message.id) it.copy(state = OutgoingMessage.State.Failed(Account.describe(error))) else it }
            }
        }
    }

    suspend fun interrupt() {
        try {
            account.client.interrupt(key)
            refreshSession(500)
        } catch (error: CancellationException) {
            throw error
        } catch (error: Exception) {
            lastFailure = ShownError(error)
        }
    }

    suspend fun choose(option: SessionPromptOption): Boolean {
        val prompt = prompt ?: return false
        if (answering) return false
        answering = true
        try {
            val keys = option.keys.ifEmpty { listOf(option.key).filter { it.isNotEmpty() } }
            account.client.sendKeys(key, keys, prompt.onScreen)
            answeredSignature = prompt.signature
            refreshSession(300)
            return true
        } catch (error: CancellationException) {
            throw error
        } catch (error: Exception) {
            lastFailure = ShownError(error)
            answering = false
            loadPrompt()
            return false
        } finally {
            answering = false
        }
    }

    suspend fun replyToPrompt(text: String): Boolean {
        val trimmed = text.trim()
        val prompt = prompt ?: return false
        if (trimmed.isEmpty() || answering) return false
        answering = true
        try {
            account.client.sendText(key, trimmed, prompt.onScreen)
            answeredSignature = prompt.signature
            refreshSession(300)
            return true
        } catch (error: CancellationException) {
            throw error
        } catch (error: Exception) {
            lastFailure = ShownError(error)
            return false
        } finally {
            answering = false
        }
    }

    suspend fun answer(questions: List<Question>, answers: List<QuestionAnswer>): Boolean {
        if (answering) return false
        answering = true
        try {
            account.client.run(AnswerPlan.steps(questions, answers), key)
            refreshSession(600)
            return true
        } catch (error: CancellationException) {
            throw error
        } catch (error: Exception) {
            lastFailure = ShownError(error)
            return false
        } finally {
            answering = false
        }
    }

    suspend fun loadLoginRequests() {
        runCatching { account.client.loginRequests(key.sandboxId) }.getOrNull()?.forEach { account.record(it) }
        runCatching { account.client.savedLogins() }.getOrNull()?.let { savedLogins = it }
    }

    fun savedLogins(request: SiteLoginRequest): List<SavedLogin> = savedLogins.filter { it.serves(request) }
    fun otherSavedLogins(request: SiteLoginRequest): List<SavedLogin> = savedLogins.filter { !it.serves(request) }

    suspend fun answer(request: SiteLoginRequest, answer: SiteLoginAnswer): Boolean {
        if (answering) return false
        answering = true
        try {
            account.record(account.client.answerLogin(request, answer))
            return true
        } catch (error: CancellationException) {
            throw error
        } catch (error: Exception) {
            lastFailure = ShownError(error)
            return false
        } finally {
            answering = false
        }
    }

    suspend fun setModel(model: String) {
        try {
            account.client.setSessionModel(key, model)
            refreshSession(800)
        } catch (error: CancellationException) {
            throw error
        } catch (error: Exception) {
            lastFailure = ShownError(error)
        }
    }

    suspend fun shareURL(publicLink: Boolean): String? = try {
        account.client.createShare(key, publicLink).url.ifEmpty { null }
    } catch (error: CancellationException) {
        throw error
    } catch (error: Exception) {
        lastFailure = ShownError(error)
        null
    }

    suspend fun stopSharing() {
        try {
            account.client.deleteShare(key)
        } catch (error: CancellationException) {
            throw error
        } catch (error: Exception) {
            lastFailure = ShownError(error)
        }
    }

    fun clearError() {
        lastFailure = null
    }

    fun fail(error: ShownError) {
        lastFailure = error
    }

    private fun persist() {
        val events = log.events.toList()
        if (events.isEmpty()) return
        val cache = account.cache
        CoroutineScope(Dispatchers.IO).launch {
            withContext(NonCancellable) { cache.saveTranscript(key, events) }
        }
    }

    companion object {
        const val INLINE_REBUILD_LIMIT = 300
    }
}
