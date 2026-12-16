package com.askrike.ent.kit

import java.time.Duration
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.util.Locale

enum class SessionActivity(val label: String) {
    NeedsYou("Needs you"), Working("Working"), Starting("Starting"), Idle("Ready"), Stopped("Ready"), Archived("Archived");

    companion object {
        fun of(session: ClaudeSession): SessionActivity = when {
            session.archived -> Archived
            session.starting -> Starting
            !session.running -> Stopped
            session.signIn.isNotEmpty() || (session.waiting && !session.working) -> NeedsYou
            session.working || (!session.waiting && session.pending > 0) -> Working
            else -> Idle
        }
    }
}

val ClaudeSession.activity: SessionActivity get() = SessionActivity.of(this)

val ClaudeSession.displayTitle: String
    get() {
        for (candidate in listOf(title, firstPrompt, lastPrompt)) {
            val line = ToolInput.oneLine(candidate, 120)
            if (line.isNotEmpty()) return line
        }
        return "New session"
    }

val ClaudeSession.preview: String
    get() {
        if (signIn.isNotEmpty()) return "Sign in to $signIn"
        if (activity == SessionActivity.NeedsYou && waitingFor.isNotBlank()) return ToolInput.oneLine(waitingFor, 200)
        val message = ToolInput.oneLine(MarkdownText.plainText(lastMessage), 200)
        if (message.isNotEmpty()) return message
        return ToolInput.oneLine(lastPrompt, 200)
    }

val ClaudeSession.sortDate: Instant get() = lastReplyAt ?: updatedAt ?: startedAt ?: Instant.MIN

val ClaudeSession.folderName: String
    get() {
        if (cwd.isEmpty()) return ""
        val short = ToolInput.shortenPath(cwd)
        return if (short == "~") "" else short
    }

data class InboxSection(val kind: Kind, val sessions: List<ClaudeSession>) {
    enum class Kind(val title: String) { NeedsYou("Needs you"), Working("Working"), Recent("Recent"), Archived("Archived") }

    val id: String get() = kind.name
    val title: String get() = kind.title
}

object Inbox {
    fun sections(sessions: List<ClaudeSession>, query: String = "", sandboxId: String? = null, includeArchived: Boolean = false): List<InboxSection> {
        val needle = query.trim().lowercase()
        val visible = sessions.filter { session ->
            if (sandboxId != null && session.sandboxId != sandboxId) return@filter false
            if (!includeArchived && session.archived) return@filter false
            if (needle.isEmpty()) return@filter true
            listOf(session.displayTitle, session.sandboxName, session.lastMessage, session.firstPrompt, session.cwd).any { it.lowercase().contains(needle) }
        }
        val known = visible.map { it.id }.toSet()
        val roots = if (needle.isEmpty()) visible.filter { it.parentId.isEmpty() || it.parentId !in known } else visible
        val needsYou = mutableListOf<ClaudeSession>()
        val working = mutableListOf<ClaudeSession>()
        val recent = mutableListOf<ClaudeSession>()
        val archived = mutableListOf<ClaudeSession>()
        for (session in roots) {
            when (session.activity) {
                SessionActivity.NeedsYou -> needsYou.add(session)
                SessionActivity.Working, SessionActivity.Starting -> working.add(session)
                SessionActivity.Archived -> archived.add(session)
                else -> recent.add(session)
            }
        }
        needsYou.sortByDescending { it.sortDate }
        working.sortWith(compareByDescending<ClaudeSession> { it.startedAt ?: Instant.MIN }.thenByDescending { it.id })
        recent.sortByDescending { it.sortDate }
        archived.sortByDescending { it.sortDate }
        return listOf(
            InboxSection(InboxSection.Kind.NeedsYou, needsYou),
            InboxSection(InboxSection.Kind.Working, working),
            InboxSection(InboxSection.Kind.Recent, recent),
            InboxSection(InboxSection.Kind.Archived, archived),
        ).filter { it.sessions.isNotEmpty() }
    }

    fun children(session: ClaudeSession, sessions: List<ClaudeSession>): List<ClaudeSession> =
        sessions.filter { it.parentId == session.id && !it.archived }.sortedByDescending { it.sortDate }

    fun badgeCount(sessions: List<ClaudeSession>): Int = sessions.count { it.activity == SessionActivity.NeedsYou }
}

/** Markdown helpers that need no UI: Markdown rendering itself lives in the ui package. */
object MarkdownText {
    fun plainText(source: String): String {
        var text = source
        for (token in listOf("**", "__", "`", "~~")) text = text.replace(token, "")
        val output = StringBuilder(text.length)
        var index = 0
        while (index < text.length) {
            val character = text[index]
            if (character == '[') {
                val close = text.indexOf(']', index)
                if (close >= 0 && close + 1 < text.length && text[close + 1] == '(') {
                    val end = text.indexOf(')', close)
                    if (end >= 0) {
                        output.append(text, index + 1, close)
                        index = end + 1
                        continue
                    }
                }
            }
            if (character == '#' && (output.isEmpty() || output.last() == '\n')) {
                var next = index
                while (next < text.length && (text[next] == '#' || text[next] == ' ')) next++
                index = next
                continue
            }
            output.append(character)
            index++
        }
        return output.toString()
    }
}

object RelativeTime {
    fun short(date: Instant?, now: Instant = Instant.now(), zone: ZoneId = ZoneId.systemDefault(), locale: Locale = Locale.getDefault()): String {
        if (date == null) return ""
        val seconds = Duration.between(date, now).seconds
        if (seconds < 60) return "now"
        if (seconds < 3600) return "${seconds / 60}m"
        val day = date.atZone(zone).toLocalDate()
        val today = now.atZone(zone).toLocalDate()
        if (day == today) return "${seconds / 3600}h"
        if (day == today.minusDays(1)) return "Yesterday"
        if (seconds < 6 * 86400) return DateTimeFormatter.ofPattern("EEE", locale).format(date.atZone(zone))
        if (day.year == today.year) return DateTimeFormatter.ofPattern("d MMM", locale).format(date.atZone(zone))
        return DateTimeFormatter.ofLocalizedDate(FormatStyle.SHORT).withLocale(locale).format(date.atZone(zone))
    }

    fun elapsed(start: Instant, now: Instant = Instant.now()): String {
        val seconds = maxOf(0, Duration.between(start, now).seconds)
        if (seconds < 60) return "${seconds}s"
        val minutes = seconds / 60
        if (minutes < 60) return "${minutes}m ${"%02d".format(seconds % 60)}s"
        return "${minutes / 60}h ${"%02d".format(minutes % 60)}m"
    }

    @Suppress("unused")
    private fun LocalDate.isSameYear(other: LocalDate) = year == other.year
}
