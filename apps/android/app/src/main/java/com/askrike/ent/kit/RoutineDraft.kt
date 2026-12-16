package com.askrike.ent.kit

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import java.time.Instant

/** What the New Routine form collects, and the routine input the server expects. */
data class RoutineDraft(
    val title: String = "",
    val prompt: String = "",
    val repeatRule: Repeat = Repeat.Daily,
    val hour: Int = 9,
    val minute: Int = 0,
    /** 1 = Sunday … 7 = Saturday, as Calendar.weekdaySymbols on iOS. */
    val weekday: Int = 2,
    val onceAt: Instant = Instant.now().plusSeconds(3600),
    val everyHours: Int = 4,
    val target: Target = Target.Sandbox,
    val sandboxId: String = "",
    val templateName: String = "",
    val session: SessionRef? = null,
    val model: String = "",
    val active: Boolean = true,
) {
    enum class Repeat(val wire: String, val label: String) {
        Once("once", "Once"),
        Daily("daily", "Every day"),
        Weekdays("weekdays", "Weekdays"),
        Weekly("weekly", "Every week"),
        Interval("interval", "Every few hours"),
    }

    enum class Target(val wire: String, val label: String) {
        Sandbox("sandbox", "In a sandbox"),
        Fork("fork", "In a fresh copy of a sandbox"),
        Template("template", "In a new sandbox from a template"),
        Session("session", "Message an existing session"),
    }

    fun problem(now: Instant = Instant.now()): String? {
        if (prompt.isBlank()) return "Write what Claude should do."
        if (repeatRule == Repeat.Once && onceAt.isBefore(now)) return "Pick a time in the future."
        if (repeatRule == Repeat.Interval && everyHours !in 1..168) return "Pick between 1 and 168 hours."
        return when (target) {
            Target.Sandbox, Target.Fork -> if (sandboxId.isEmpty()) "Pick a sandbox." else null
            Target.Template -> if (templateName.isEmpty()) "Pick a template." else null
            Target.Session -> if (session == null) "Pick the session to message." else null
        }
    }

    val cron: String?
        get() = when (repeatRule) {
            Repeat.Daily -> "$minute $hour * * *"
            Repeat.Weekdays -> "$minute $hour * * 1-5"
            Repeat.Weekly -> "$minute $hour * * ${(weekday + 6) % 7}"
            else -> null
        }

    val shownTitle: String get() = title.trim().ifEmpty { titleFromPrompt(prompt) }

    @Serializable
    data class TriggerInput(val kind: String, val at: String? = null, val cron: String? = null, val every: String? = null)

    @Serializable
    data class PlaceInput(val kind: String, val sandbox: String? = null, val template: String? = null)

    @Serializable
    data class SessionInput(val sandboxId: String, val sandboxName: String, val claudeId: String)

    @Serializable
    data class OptionsInput(val model: String? = null)

    @Serializable
    data class Input(
        val title: String,
        val prompt: String,
        val action: String,
        val triggers: List<TriggerInput>,
        val timezone: String,
        val place: PlaceInput? = null,
        val session: SessionInput? = null,
        val sessionOpts: OptionsInput? = null,
        val status: String? = null,
    )

    val trigger: TriggerInput
        get() = when (repeatRule) {
            Repeat.Once -> TriggerInput("once", at = Dates.format(onceAt))
            Repeat.Interval -> TriggerInput("interval", every = "${everyHours}h")
            else -> TriggerInput("cron", cron = cron)
        }

    fun input(timezone: String): Input {
        val options = OptionsInput(model.ifEmpty { null })
        val base = Input(
            title = shownTitle,
            prompt = prompt.trim(),
            action = if (target == Target.Session) "message" else "start",
            triggers = listOf(trigger),
            timezone = timezone,
            status = if (active) null else "paused",
        )
        return when (target) {
            Target.Session -> base.copy(session = session?.let { SessionInput(it.sandboxId, it.sandboxName, it.claudeId) })
            Target.Template -> base.copy(place = PlaceInput("template", template = templateName), sessionOpts = options)
            Target.Sandbox, Target.Fork -> base.copy(place = PlaceInput(target.wire, sandbox = sandboxId), sessionOpts = options)
        }
    }

    fun inputJson(timezone: String): JsonObject = EntJson.encodeToJsonElement(Input.serializer(), input(timezone)).jsonObject

    companion object {
        fun titleFromPrompt(prompt: String): String {
            val firstLine = prompt.trim().lines().firstOrNull { it.isNotEmpty() } ?: ""
            val end = firstLine.indexOfFirst { it in ".!?" }
            val sentence = if (end >= 0) firstLine.substring(0, end) else firstLine
            var clipped = ""
            for (word in sentence.split(" ").filter { it.isNotEmpty() }) {
                if (clipped.length + word.length + 1 > 40) break
                clipped += if (clipped.isEmpty()) word else " $word"
            }
            if (clipped.isEmpty()) clipped = sentence.take(40)
            if (clipped.isEmpty()) return ""
            return clipped.first().uppercase() + clipped.drop(1)
        }
    }
}

suspend fun Account.create(draft: RoutineDraft): Routine {
    val routine = client.createRoutine(draft.inputJson(timezone))
    upsert(routine)
    return routine
}
