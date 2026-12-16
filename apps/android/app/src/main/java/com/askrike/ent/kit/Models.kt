package com.askrike.ent.kit

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

@Serializable
data class ServerLink(
    val label: String = "",
    val href: String = "",
    @SerialName("description") val detail: String = "",
) {
    val url: String? get() = href.takeIf { it.startsWith("https://") || it.startsWith("http://") }
    val title: String get() = label.ifEmpty { "Open" }
}

@Serializable
data class ServerStatus(
    val version: String = "",
    val setupRequired: Boolean = false,
    val passwordLogin: Boolean = false,
    val authenticated: Boolean = false,
    val baseUrl: String = "",
    val previewDomain: String = "",
    val settingsLinks: List<ServerLink> = emptyList(),
    val pages: List<PageRef> = emptyList(),
)

@Serializable
data class User(
    val id: String,
    val login: String = "",
    val name: String = "",
    val avatarUrl: String = "",
    val admin: Boolean = false,
    val timezone: String = "",
) {
    val displayName: String get() = name.ifEmpty { login }
}

@Serializable
enum class SandboxState(val label: String) {
    @SerialName("pending") Pending("Pending"),
    @SerialName("creating") Creating("Creating"),
    @SerialName("starting") Starting("Starting"),
    @SerialName("running") Running("Running"),
    @SerialName("stopping") Stopping("Stopping"),
    @SerialName("moving") Moving("Moving"),
    @SerialName("stopped") Stopped("Stopped"),
    @SerialName("deleting") Deleting("Deleting"),
    @SerialName("error") Error("Error"),
    @SerialName("unknown") Unknown("Unknown");

    val isTransitioning: Boolean
        get() = this in setOf(Pending, Creating, Starting, Stopping, Moving, Deleting)
}

@Serializable
data class Port(
    val port: Int,
    @SerialName("public") val isPublic: Boolean = false,
    val url: String = "",
)

@Serializable
data class ListeningPort(
    val port: Int,
    val address: String = "",
    val process: String = "",
)

@Serializable
data class Sandbox(
    val id: String,
    val name: String = id,
    val state: SandboxState = SandboxState.Unknown,
    val size: String = "",
    val cpus: Int = 0,
    val memoryMB: Int = 0,
    val diskGB: Int = 0,
    val repos: List<String> = emptyList(),
    val ports: List<Port> = emptyList(),
    val error: String = "",
    val createdAt: Date = null,
    val updatedAt: Date = null,
    val startedAt: Date = null,
    val admin: Boolean = false,
    val owner: String = "",
    val workerOffline: Boolean = false,
    val template: String = "",
    val stopReason: String = "",
)

@Serializable
data class SessionOrigin(
    val kind: String = "",
    val id: String = "",
    val name: String = "",
)

@Serializable
data class ClaudeSession(
    val id: String,
    val sandboxId: String = "",
    val sandboxName: String = "",
    val title: String = "",
    val parentId: String = "",
    val parentSandboxId: String = "",
    val cwd: String = "",
    val firstPrompt: String = "",
    val lastPrompt: String = "",
    val lastMessage: String = "",
    val model: String = "",
    val startedAt: Date = null,
    val updatedAt: Date = null,
    val running: Boolean = false,
    val working: Boolean = false,
    val waiting: Boolean = false,
    val waitingFor: String = "",
    val signIn: String = "",
    val starting: Boolean = false,
    val archived: Boolean = false,
    val attached: Boolean = false,
    val lastReplyAt: Date = null,
    val unread: Boolean = false,
    val openedAt: Date = null,
    val origin: SessionOrigin? = null,
    val pending: Int = 0,
) {
    val key: SessionKey get() = SessionKey(sandboxId, id)
}

@Serializable
data class SessionKey(val sandboxId: String, val sessionId: String)

@Serializable
enum class SessionEventKind {
    @SerialName("user") User,
    @SerialName("assistant") Assistant,
    @SerialName("tool_use") ToolUse,
    @SerialName("tool_result") ToolResult,
    @SerialName("notice") Notice,
    @SerialName("queued") Queued,
    @SerialName("dequeued") Dequeued,
    @SerialName("unqueued") Unqueued,
    @SerialName("rewound") Rewound,
    @SerialName("unknown") Unknown,
}

@Serializable
data class SessionImage(
    val mediaType: String = "image/png",
    val ref: String = "",
    val size: Int = 0,
)

@Serializable
data class MessageFrom(
    val kind: String = "",
    val sender: String = "",
    val routine: String = "",
)

@Serializable
data class SessionEvent(
    val id: String,
    val time: Date = null,
    val kind: SessionEventKind = SessionEventKind.Unknown,
    val text: String = "",
    val tool: String = "",
    val input: String = "",
    val toolUseId: String = "",
    val isError: Boolean = false,
    val truncated: Boolean = false,
    val images: List<SessionImage> = emptyList(),
    val removed: List<String> = emptyList(),
    val from: MessageFrom? = null,
)

@Serializable
data class SessionPromptOption(
    val key: String = "",
    val label: String = "",
    val keys: List<String> = emptyList(),
    val selected: Boolean = false,
    val detail: String = "",
)

@Serializable
data class SessionPrompt(
    val title: String = "",
    val body: List<String> = emptyList(),
    val question: String = "",
    val closesIn: Int = 0,
    val options: List<SessionPromptOption> = emptyList(),
    val input: Boolean = false,
    val links: List<String> = emptyList(),
    val screen: List<String> = emptyList(),
    val draft: String = "",
    val problem: String = "",
) {
    val signature: String
        get() = when {
            options.isNotEmpty() -> (listOf(title, question) + options.map { it.label }).joinToString("\n")
            input -> listOf("input", title, question, problem).joinToString("\n")
            screen.isNotEmpty() -> (listOf("screen") + screen).joinToString("\n")
            else -> ""
        }

    val isEmpty: Boolean get() = signature.isEmpty()

    val onScreen: PromptOnScreen?
        get() = if (options.isEmpty()) null else PromptOnScreen(title, question, options.map { it.label })

    val signInLink: String?
        get() = links.firstOrNull { link ->
            val lower = link.lowercase()
            lower.contains("redirect_uri=http%3a%2f%2flocalhost") ||
                lower.contains("redirect_uri=http%3a%2f%2f127.0.0.1") ||
                lower.contains("redirect_uri=https%3a%2f%2flocalhost")
        }
}

@Serializable
data class PromptOnScreen(val title: String, val question: String, val options: List<String>)

@Serializable
enum class MessageStatus {
    @SerialName("pending") Pending,
    @SerialName("delivering") Delivering,
    @SerialName("delivered") Delivered,
    @SerialName("answered") Answered,
    @SerialName("cancelled") Cancelled,
    @SerialName("expired") Expired,
    @SerialName("failed") Failed,
    @SerialName("unknown") Unknown;

    val settled: Boolean get() = this in setOf(Answered, Cancelled, Expired, Failed)
}

@Serializable
enum class MessageMode {
    @SerialName("queue") Queue,
    @SerialName("interrupt") Interrupt,
}

@Serializable
data class Message(
    val id: String,
    val sandboxId: String = "",
    val claudeId: String = "",
    val seq: Int = 0,
    val kind: String = "",
    val author: String = "",
    val text: String = "",
    val mode: MessageMode = MessageMode.Queue,
    val status: MessageStatus = MessageStatus.Unknown,
    val error: String = "",
    val createdAt: Date = null,
    val deliveredAt: Date = null,
)

@Serializable
data class SendResult(val message: Message? = null)

@Serializable
data class DeviceCode(
    val code: String,
    val userCode: String = "",
    @SerialName("verifyUrl") val verifyURL: String = "",
    val expiresAt: Date = null,
    @SerialName("intervalMs") val intervalMS: Int = 1500,
)

@Serializable
data class DevicePoll(val status: String = "", val token: String = "")

@Serializable
data class APIToken(val id: String, val name: String = "", val prefix: String = "")

@Serializable
data class AccessURL(val url: String, val expiresAt: Date = null)

@Serializable
data class SessionFolders(val home: String = "/home/user", val folders: List<String> = emptyList())

@Serializable
enum class LoginState {
    @SerialName("asking") Asking,
    @SerialName("signing_in") SigningIn,
    @SerialName("importing") Importing,
    @SerialName("verifying") Verifying,
    @SerialName("credentials") Credentials,
    @SerialName("signed_in") SignedIn,
    @SerialName("declined") Declined,
    @SerialName("failed") Failed,
    @SerialName("unknown") Unknown;

    val settled: Boolean get() = this in setOf(SignedIn, Declined, Failed, Credentials)
}

@Serializable
data class SiteLoginRequest(
    val id: String,
    val sandboxId: String = "",
    val sandboxName: String = "",
    val toolUseId: String = "",
    val claudeId: String = "",
    val site: String = "",
    val reason: String = "",
    val url: String = "",
    val state: LoginState = LoginState.Unknown,
    val method: String = "",
    val detail: String = "",
    val failure: String = "",
    val fields: List<LoginField> = emptyList(),
    val domains: List<String> = emptyList(),
    val createdAt: Date = null,
) {
    val siteName: String get() = LoginSite.name(site)
    val formFields: List<LoginField> get() = fields.ifEmpty { LoginField.defaults }
    val formTitle: String get() = LoginField.title(formFields)
}

@Serializable
data class LoginField(
    val name: String,
    val label: String = name,
    val kind: String = "text",
    val optional: Boolean = false,
    val hint: String = "",
) {
    val isHidden: Boolean get() = kind == "secret"
    val isTOTP: Boolean get() = kind == "totp"
    val startsCollapsed: Boolean get() = optional && isTOTP

    val helpText: String
        get() = hint.ifEmpty {
            if (isTOTP) "The setup key behind the QR code. ent makes the six-digit codes, so Claude can sign in again later." else ""
        }

    companion object {
        val defaults = listOf(
            LoginField("username", "Username or email", "text"),
            LoginField("password", "Password", "secret"),
            LoginField("totp", "2FA secret", "totp", optional = true),
        )

        fun title(fields: List<LoginField>): String {
            val shown = fields.filter { !it.startsCollapsed }
            if (shown.map { it.name } == listOf("username", "password")) return "Username and Password"
            if (shown.isEmpty() || shown.size > 3) return "Login Details"
            val labels = shown.map { it.label }
            if (labels.size == 1) return labels[0]
            return labels.dropLast(1).joinToString(", ") + " and " + labels.last()
        }

        fun cleaned(fields: List<LoginField>, entered: Map<String, String>): Map<String, String> {
            val values = mutableMapOf<String, String>()
            for (field in fields) {
                val raw = entered[field.name] ?: ""
                val value = if (field.isHidden) raw else raw.trim()
                if (value.isNotEmpty()) values[field.name] = value
            }
            return values
        }

        fun missing(fields: List<LoginField>, entered: Map<String, String>): LoginField? {
            val values = cleaned(fields, entered)
            return fields.firstOrNull { !it.optional && values[it.name] == null }
        }
    }
}

object LoginSite {
    fun name(site: String): String {
        var value = site.trim()
        for (prefix in listOf("https://", "http://")) {
            if (value.lowercase().startsWith(prefix)) value = value.drop(prefix.length)
        }
        if (value.lowercase().startsWith("www.")) value = value.drop(4)
        val host = value.split("/", limit = 2).firstOrNull() ?: value
        return host.ifEmpty { site }
    }

    fun host(site: String): String = name(site).lowercase().split(":").firstOrNull() ?: ""

    fun isUnder(host: String, domains: List<String>): Boolean =
        domains.any { host == it || host.endsWith(".$it") }
}

@Serializable
data class SavedLogin(
    val id: String,
    val site: String = "",
    val username: String = "",
    val hasTotp: Boolean = false,
    val fields: List<LoginField> = emptyList(),
    val filled: List<String>? = null,
    val otherSites: List<String> = emptyList(),
    val domains: List<String> = emptyList(),
) {
    fun serves(request: SiteLoginRequest): Boolean {
        val host = LoginSite.host(request.site)
        val sites = (listOf(site) + otherSites).map { LoginSite.host(it) }
        if (LoginSite.isUnder(host, domains.ifEmpty { sites })) return true
        val asked = request.domains.ifEmpty { listOf(host) }
        return sites.any { LoginSite.isUnder(it, asked) }
    }

    val account: String
        get() {
            if (username.isNotEmpty()) return username
            val names = filled ?: emptyList()
            val labels = fields.ifEmpty { LoginField.defaults }.filter { it.name in names && !it.isTOTP }.map { it.label }
            return if (labels.isEmpty()) "saved login" else labels.joinToString(" · ")
        }
}

@Serializable
data class SiteLoginAnswer(
    val action: String,
    val values: Map<String, String>? = null,
    val username: String? = null,
    val password: String? = null,
    val totp: String? = null,
    val save: Boolean? = null,
    val loginId: String? = null,
) {
    companion object {
        val decline = SiteLoginAnswer("decline")
        val done = SiteLoginAnswer("done")
        val here = SiteLoginAnswer("here")
        val retry = SiteLoginAnswer("retry")
        fun saved(loginId: String) = SiteLoginAnswer("password", loginId = loginId)
        fun fields(values: Map<String, String>, save: Boolean) = SiteLoginAnswer("password", values = values, save = save)
    }
}

@Serializable
data class ServerEvent(
    val type: String = "",
    val sandbox: Sandbox? = null,
    val message: Message? = null,
    val loginRequest: SiteLoginRequest? = null,
    val appRequest: AppRequest? = null,
    val routine: Routine? = null,
    val run: RoutineRun? = null,
    val template: SandboxTemplate? = null,
    val deleted: String = "",
    val sandboxId: String = "",
)
