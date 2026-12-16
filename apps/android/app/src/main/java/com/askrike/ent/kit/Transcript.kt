package com.askrike.ent.kit

import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import java.time.Instant

enum class ToolStatus { Running, Done, Error, Idle }

data class ToolCall(
    val id: String,
    val toolUseId: String,
    val tool: String,
    val input: String,
    val result: String?,
    val resultTruncated: Boolean,
    val status: ToolStatus,
    val images: List<SessionImage>,
) {
    val kind: ToolKind get() = ToolKind.of(tool)
    val phrase: String get() = ToolLabel.phrase(tool, input, status == ToolStatus.Running)
    val detail: String
        get() = when (kind) {
            ToolKind.Bash -> ToolInput.string(input, "command")
            else -> ToolInput.summary(input)
        }
}

data class TranscriptItem(val id: String, val time: Instant?, val content: Content) {
    sealed interface Content {
        data class User(val text: String, val images: List<SessionImage>, val from: String) : Content
        data class Assistant(val text: String) : Content
        data class Tools(val calls: List<ToolCall>) : Content
        data class Notice(val text: String) : Content
    }

    val tools: List<ToolCall> get() = (content as? Content.Tools)?.calls ?: emptyList()
}

/** The session's events in order, deduplicated by id, with tool results indexed by tool use. A value type: copy() before changing a shared one. */
class TranscriptLog(initial: List<SessionEvent> = emptyList()) {
    private val _events = ArrayList<SessionEvent>()
    val events: List<SessionEvent> get() = _events
    private val _results = HashMap<String, SessionEvent>()
    val results: Map<String, SessionEvent> get() = _results
    private val _queue = ArrayList<String>()
    val queue: List<String> get() = _queue
    var earlierAvailable = false
    private val seen = HashSet<String>()
    private val toolUseIds = HashSet<String>()

    init {
        for (event in initial) add(event)
    }

    fun copy(): TranscriptLog {
        val other = TranscriptLog()
        other._events.addAll(_events)
        other._results.putAll(_results)
        other._queue.addAll(_queue)
        other.earlierAvailable = earlierAvailable
        other.seen.addAll(seen)
        other.toolUseIds.addAll(toolUseIds)
        return other
    }

    val isEmpty: Boolean get() = _events.isEmpty()

    fun has(id: String) = id in seen

    fun add(event: SessionEvent): Boolean {
        if (event.id in seen) return false
        seen.add(event.id)
        when (event.kind) {
            SessionEventKind.Queued -> {
                _queue.add(event.text)
                return true
            }
            SessionEventKind.Dequeued -> {
                if (_queue.isNotEmpty()) _queue.removeAt(0)
                return true
            }
            SessionEventKind.Unqueued -> {
                val index = _queue.indexOf(event.text)
                if (index >= 0) _queue.removeAt(index) else if (_queue.isNotEmpty()) _queue.removeAt(0)
                return true
            }
            SessionEventKind.Rewound -> {
                drop(event.removed.toSet())
                return true
            }
            SessionEventKind.Unknown -> return false
            else -> {}
        }
        if (event.kind == SessionEventKind.Notice && event.text == "Interrupted") _queue.clear()
        if (event.kind == SessionEventKind.ToolResult && event.toolUseId.isNotEmpty()) _results[event.toolUseId] = event
        if (event.kind == SessionEventKind.ToolUse && event.toolUseId.isNotEmpty()) toolUseIds.add(event.toolUseId)
        _events.add(event)
        if (_events.size > LIMIT) trimOldest()
        return true
    }

    private fun trimOldest() {
        val overflow = _events.size - LIMIT
        _events.subList(0, overflow).clear()
        earlierAvailable = true
        reindex()
    }

    private fun drop(lines: Set<String>) {
        if (lines.isEmpty()) return
        _events.removeAll { line(it.id) in lines }
        reindex()
    }

    private fun reindex() {
        _results.clear()
        toolUseIds.clear()
        for (event in _events) {
            if (event.kind == SessionEventKind.ToolResult && event.toolUseId.isNotEmpty()) _results[event.toolUseId] = event
            if (event.kind == SessionEventKind.ToolUse && event.toolUseId.isNotEmpty()) toolUseIds.add(event.toolUseId)
        }
    }

    sealed interface Merge {
        data class Continued(val added: Int) : Merge
        data object Replaced : Merge
    }

    /** Joins a reconnect's backlog onto what is already here, or replaces it when the two don't overlap. Returns the log to use. */
    fun merge(backlog: List<SessionEvent>, earlier: Boolean): Pair<TranscriptLog, Merge> {
        val anchor = _events.lastOrNull()?.id
        if (anchor != null) {
            val index = backlog.indexOfFirst { it.id == anchor }
            if (index >= 0) {
                var added = 0
                for (event in backlog.subList(index + 1, backlog.size)) if (add(event)) added++
                return this to Merge.Continued(added)
            }
        }
        if (_events.isNotEmpty() && backlog.isEmpty()) return this to Merge.Continued(0)
        val fresh = TranscriptLog(backlog)
        fresh.earlierAvailable = earlier
        return fresh to Merge.Replaced
    }

    val lastActivity: Instant? get() = _events.lastOrNull()?.time

    val currentActivity: SessionEvent?
        get() {
            for (event in _events.asReversed()) {
                if (event.kind == SessionEventKind.ToolUse && event.toolUseId.isNotEmpty() && _results[event.toolUseId] == null) return event
                if (event.kind == SessionEventKind.User || event.kind == SessionEventKind.Assistant) return null
            }
            return null
        }

    fun pendingQuestion(working: Boolean): Pair<SessionEvent, List<Question>>? {
        if (!working) return null
        val event = currentActivity ?: return null
        if (ToolKind.of(event.tool) != ToolKind.Question) return null
        val questions = Question.parse(event.input) ?: return null
        return event to questions
    }

    fun pendingLogin(working: Boolean): SessionEvent? {
        if (!working) return null
        val event = currentActivity ?: return null
        return if (ToolKind.of(event.tool) == ToolKind.Login) event else null
    }

    fun pendingAppTool(working: Boolean): SessionEvent? {
        if (!working) return null
        val event = currentActivity ?: return null
        return if (event.tool.startsWith("mcp__") && event.tool.endsWith("__connect_app")) event else null
    }

    val userPrompts: List<String>
        get() {
            val prompts = mutableListOf<String>()
            for (event in _events) {
                if (event.kind == SessionEventKind.User && event.text.isNotEmpty() && prompts.lastOrNull() != event.text) prompts.add(event.text)
            }
            return prompts
        }

    val endsUnfinished: Boolean
        get() {
            val last = _events.lastOrNull { it.kind != SessionEventKind.Notice } ?: return false
            return last.kind == SessionEventKind.User || last.kind == SessionEventKind.ToolUse || last.kind == SessionEventKind.ToolResult
        }

    /** Rows for the transcript: each run of tool steps folds into one row. */
    fun items(working: Boolean): List<TranscriptItem> {
        val items = ArrayList<TranscriptItem>(_events.size / 2 + 1)
        var group = ArrayList<ToolCall>()
        var groupStart: SessionEvent? = null

        fun flush() {
            val start = groupStart
            if (start != null && group.isNotEmpty()) items.add(TranscriptItem(start.id, start.time, TranscriptItem.Content.Tools(group)))
            group = ArrayList()
            groupStart = null
        }

        for (event in _events) {
            when (event.kind) {
                SessionEventKind.ToolUse -> {
                    val result = if (event.toolUseId.isEmpty()) null else _results[event.toolUseId]
                    val status = if (result != null) {
                        if (result.isError || reportsFailure(result.text)) ToolStatus.Error else ToolStatus.Done
                    } else {
                        if (working) ToolStatus.Running else ToolStatus.Idle
                    }
                    if (groupStart == null) groupStart = event
                    group.add(ToolCall(event.id, event.toolUseId, event.tool, event.input, result?.text, result?.truncated ?: false, status, result?.images ?: emptyList()))
                }
                SessionEventKind.User -> {
                    flush()
                    val text = trimmed(event.text)
                    if (text.isEmpty() && event.images.isEmpty()) continue
                    items.add(TranscriptItem(event.id, event.time, TranscriptItem.Content.User(text, event.images, sender(event.from))))
                }
                SessionEventKind.Assistant -> {
                    val text = trimmed(event.text)
                    if (text.isEmpty()) continue
                    flush()
                    items.add(TranscriptItem(event.id, event.time, TranscriptItem.Content.Assistant(text)))
                }
                SessionEventKind.Notice -> {
                    flush()
                    val text = trimmed(event.text)
                    if (text.isEmpty()) continue
                    items.add(TranscriptItem(event.id, event.time, TranscriptItem.Content.Notice(text)))
                }
                else -> continue
            }
        }
        flush()
        return items
    }

    companion object {
        const val LIMIT = 3000

        fun line(id: String): String = id.split(":", limit = 2).first()

        fun trimmed(text: String): String {
            if (text.isEmpty()) return text
            return if (text.first().isWhitespace() || text.last().isWhitespace()) text.trim() else text
        }

        fun reportsFailure(text: String): Boolean {
            val trimmed = text.trimStart()
            if (!trimmed.startsWith("{\"success\":false")) return false
            return (ToolInput.obj(trimmed)?.get("success") as? JsonPrimitive)?.booleanOrNull == false
        }

        fun sender(from: MessageFrom?): String {
            from ?: return ""
            return when (from.kind) {
                "reminder" -> "from reminder"
                "routine" -> if (from.routine.isEmpty()) "from a routine" else "from routine · ${humanName(from.routine)}"
                "slack" -> if (from.sender.isEmpty()) "from Slack" else "from Slack · ${from.sender}"
                "session" -> if (from.sender.isEmpty()) "from another session" else "from session · ${from.sender}"
                else -> when {
                    from.sender.isNotEmpty() -> "from ${from.sender}"
                    from.kind == "api" -> "from the API"
                    else -> ""
                }
            }
        }

        fun humanName(name: String): String {
            val words = name.split('-', '_').filter { it.isNotEmpty() }.joinToString(" ")
            if (words.isEmpty()) return name
            return words.first().uppercase() + words.drop(1)
        }
    }
}
