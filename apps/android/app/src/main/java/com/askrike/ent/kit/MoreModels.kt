package com.askrike.ent.kit

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

@Serializable
data class SessionRef(
    val sandboxId: String = "",
    val sandboxName: String = "",
    val claudeId: String = "",
    val title: String = "",
) {
    val key: SessionKey? get() = if (sandboxId.isEmpty() || claudeId.isEmpty()) null else SessionKey(sandboxId, claudeId)
}

@Serializable
enum class RunStatus(val label: String) {
    @SerialName("queued") Queued("Queued"),
    @SerialName("starting") Starting("Starting"),
    @SerialName("delivering") Delivering("Delivering"),
    @SerialName("running") Running("Running"),
    @SerialName("succeeded") Succeeded("Succeeded"),
    @SerialName("failed") Failed("Failed"),
    @SerialName("skipped") Skipped("Skipped"),
    @SerialName("missed") Missed("Missed"),
    @SerialName("cancelled") Cancelled("Cancelled"),
    @SerialName("expired") Expired("Expired"),
    @SerialName("unknown") Unknown("Unknown");

    val active: Boolean get() = this in setOf(Queued, Starting, Delivering, Running)
}

@Serializable
data class RoutineRun(
    val id: String,
    val routineId: String = "",
    val routineName: String = "",
    val manual: Boolean = false,
    val status: RunStatus = RunStatus.Unknown,
    val reason: String = "",
    val outcome: String = "",
    val summary: String = "",
    val sandboxName: String = "",
    val session: SessionRef? = null,
    val stateDetail: String = "",
    val createdAt: Date = null,
    val startedAt: Date = null,
    val finishedAt: Date = null,
) {
    val passed: Boolean?
        get() = when {
            status == RunStatus.Failed || outcome == "fail" -> false
            status == RunStatus.Succeeded || outcome == "pass" -> true
            else -> null
        }

    val verdict: String
        get() = when {
            status.active -> status.label
            outcome == "pass" -> "Passed"
            outcome == "fail" -> "Failed"
            else -> status.label
        }
}

@Serializable
data class RoutineTrigger(
    val id: String = "",
    val kind: String = "",
    val cron: String = "",
    val every: String = "",
    val url: String = "",
    val describe: String = "",
    val enabled: Boolean = true,
    val at: Date = null,
    val nextFireAt: Date = null,
)

@Serializable
enum class RoutineStatus(val label: String) {
    @SerialName("active") Active("Active"),
    @SerialName("suggested") Suggested("Suggested"),
    @SerialName("paused") Paused("Paused"),
    @SerialName("done") Done("Done"),
    @SerialName("expired") Expired("Expired"),
    @SerialName("unknown") Unknown("Unknown");

    val wire: String get() = name.lowercase()
}

@Serializable
data class Routine(
    val id: String,
    val name: String = "",
    val title: String = "",
    val reminder: Boolean = false,
    val prompt: String = "",
    val status: RoutineStatus = RoutineStatus.Unknown,
    val statusReason: String = "",
    val action: String = "",
    val session: SessionRef? = null,
    val placeName: String = "",
    val describe: String = "",
    val target: String = "",
    val timezone: String = "",
    val triggers: List<RoutineTrigger> = emptyList(),
    val nextFireAt: Date = null,
    val lastRun: RoutineRun? = null,
    val runsToday: Int = 0,
    val createdBy: String = "",
    val updatedAt: Date = null,
) {
    val displayName: String
        get() {
            val trimmed = title.trim()
            if (trimmed.isNotEmpty()) return trimmed
            val words = name.split('-', '_').filter { it.isNotEmpty() }.joinToString(" ")
            if (words.isEmpty()) return name
            return words.first().uppercase() + words.drop(1)
        }

    val whereText: String
        get() {
            val arrow = target.trim()
            if (arrow.isNotEmpty()) {
                val stripped = if (arrow.startsWith("→")) arrow.drop(1).trim() else arrow
                return stripped.take(1).uppercase() + stripped.drop(1)
            }
            val session = session
            if (action == "message" && session != null) {
                return "Messages ${session.title.ifEmpty { "a session" }} in ${session.sandboxName}"
            }
            return if (placeName.isEmpty()) "" else "In $placeName"
        }

    val isPaused: Boolean get() = status == RoutineStatus.Paused || status == RoutineStatus.Suggested
    val isFinished: Boolean get() = status == RoutineStatus.Done || status == RoutineStatus.Expired || status == RoutineStatus.Unknown
}

@Serializable
enum class TemplateState {
    @SerialName("saving") Saving,
    @SerialName("ready") Ready,
    @SerialName("failed") Failed,
    @SerialName("unknown") Unknown,
}

@Serializable
data class SandboxTemplate(
    val id: String,
    val name: String = id,
    val version: Int = 1,
    val state: TemplateState = TemplateState.Unknown,
    val error: String = "",
    val sourceName: String = "",
    val size: String = "",
    val cpus: Int = 0,
    val memoryMB: Int = 0,
    val diskGB: Int = 0,
    val owner: String = "",
    val updatedAt: Date = null,
)

@Serializable
data class SandboxSize(
    val name: String,
    val cpus: Int = 0,
    val memoryMB: Int = 0,
    val diskGB: Int = 0,
) {
    val id: String get() = name
    val summary: String get() = "$cpus CPU · ${memoryMB / 1024} GB · $diskGB GB disk"

    companion object {
        val defaults = listOf(
            SandboxSize("small", 2, 4096, 30),
            SandboxSize("medium", 4, 8192, 50),
            SandboxSize("large", 8, 16384, 100),
        )
    }
}

@Serializable
data class UsageSample(val t: Double, val cpu: Double = 0.0, val memUsedMB: Double = 0.0)

@Serializable
data class SandboxStats(
    val uptime: Double = 0.0,
    val load1: Double = 0.0,
    val memTotalMB: Int = 0,
    val memUsedMB: Int = 0,
    val diskTotalGB: Double = 0.0,
    val diskUsedGB: Double = 0.0,
    val cpu: Double? = null,
    val usage: List<UsageSample> = emptyList(),
) {
    val memoryFraction: Double get() = if (memTotalMB > 0) minOf(1.0, memUsedMB.toDouble() / memTotalMB) else 0.0
    val diskFraction: Double get() = if (diskTotalGB > 0) minOf(1.0, diskUsedGB / diskTotalGB) else 0.0
    val cpuFraction: Double? get() = cpu?.let { minOf(1.0, maxOf(0.0, it / 100)) }
}

@Serializable
data class ClaudeUsageWindow(
    val name: String = "",
    val label: String = "",
    val utilization: Double = 0.0,
    val resetsAt: Date = null,
) {
    val id: String get() = name
    val fraction: Double get() = minOf(1.0, maxOf(0.0, utilization / 100))
    val known: Boolean get() = utilization >= 0
}

@Serializable
data class ClaudeUsage(
    val status: String = "",
    val windows: List<ClaudeUsageWindow> = emptyList(),
    val error: String = "",
)

@Serializable
data class ClaudeAccount(
    val id: String,
    val label: String = "",
    val account: String = "",
    val hint: String = "",
    val kind: String = "",
    val active: Boolean = false,
    val usage: ClaudeUsage? = null,
) {
    val displayName: String
        get() = listOf(label, account, hint).firstOrNull { it.isNotEmpty() } ?: "Claude account"
}

@Serializable
data class EnvVar(val key: String = "", val value: String = "", val secret: Boolean = false) {
    val id: String get() = key
}

@Serializable
data class GitIdentity(val name: String = "", val email: String = "")

@Serializable
data class Integrations(
    val github: GitHub? = null,
    val sessionModel: Model? = null,
    val git: GitIdentity = GitIdentity(),
) {
    @Serializable
    data class GitHub(
        val configured: Boolean = false,
        val installed: Boolean = false,
        val account: String = "",
        val accounts: List<String> = emptyList(),
        @SerialName("installUrl") val installURL: String = "",
        @SerialName("settingsUrl") val settingsURL: String = "",
    )

    @Serializable
    data class Model(val model: String = "")
}

@Serializable
data class SessionShare(val url: String = "", val access: String = "")

@Serializable
data class AppRequest(
    val id: String,
    val kind: String = "",
    val payReason: String = "",
    val sandboxId: String = "",
    val claudeId: String = "",
    val toolUseId: String = "",
    val appId: String = "",
    val appName: String = "",
    val account: String = "",
    val appDomain: String = "",
    val authKind: String = "",
    val reason: String = "",
    val state: State = State.Unknown,
    val connectUrl: String = "",
    val error: String = "",
    val updatedAt: Date = null,
) {
    @Serializable
    enum class State {
        @SerialName("asking") Asking,
        @SerialName("connected") Connected,
        @SerialName("declined") Declined,
        @SerialName("expired") Expired,
        @SerialName("paid") Paid,
        @SerialName("unknown") Unknown,
    }

    val isPayment: Boolean get() = kind == "pay"
    val isAsking: Boolean get() = state == State.Asking
    val url: String? get() = connectUrl.takeIf { it.startsWith("https://") || it.startsWith("http://") }
    val appLabel: String get() = if (account.isEmpty() || appName.isEmpty()) appName else "$appName ($account)"

    val title: String
        get() = if (isPayment) "Pay ${if (appName.isEmpty()) "to continue" else "on $appName"}"
        else "Connect ${appName.ifEmpty { null }?.let { appLabel } ?: "an app"}"

    val actionTitle: String
        get() = if (isPayment) "Open Payment Page" else "Connect ${if (appName.isEmpty()) "App" else appLabel}"

    val hint: String
        get() = if (isPayment) "Pay in your browser, then tap I've Paid and Claude runs the step again."
        else "Opens in your browser. Sign in there and Claude continues on its own."

    val settledText: String
        get() {
            val name = if (appName.isEmpty()) "the app" else appLabel
            return when (state) {
                State.Connected -> "Connected $name"
                State.Paid -> "Paid on $name"
                State.Declined -> if (isPayment) "You declined to pay on $name" else "You declined to connect $name"
                State.Expired -> if (isPayment) "The payment request for $name expired" else "The request to connect $name expired"
                State.Asking, State.Unknown -> title
            }
        }

    fun belongs(key: SessionKey): Boolean {
        if (sandboxId != key.sandboxId) return false
        return claudeId.isEmpty() || claudeId == key.sessionId
    }
}

/** A page that a server extension adds to the app (such as Billing in Settings). Pages.kt holds the page content models. */
@Serializable
data class PageRef(
    @SerialName("extension") val extensionName: String = "",
    @SerialName("id") val page: String = "",
    val title: String = "",
    val place: String = SETTINGS,
    val path: String = "",
) {
    val id: String get() = "$extensionName/$page"

    companion object {
        const val SETTINGS = "settings"
    }
}
