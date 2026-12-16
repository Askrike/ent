package com.askrike.ent.kit

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope

/** The person's own settings (not the server's): Claude accounts, default model, environment, Git identity, GitHub. */
class SettingsModel(val account: Account) {
    var claudeAccounts by mutableStateOf<List<ClaudeAccount>>(emptyList()); private set
    var environment by mutableStateOf<List<EnvVar>>(emptyList()); private set
    var integrations by mutableStateOf<Integrations?>(null); private set
    var links by mutableStateOf<List<ServerLink>>(emptyList()); private set
    var pages by mutableStateOf<List<PageRef>>(emptyList()); private set
    var loading by mutableStateOf(false); private set
    var refreshingUsage by mutableStateOf(false); private set
    var error by mutableStateOf<String?>(null); private set
    var defaultModel by mutableStateOf("")
    var gitName by mutableStateOf("")
    var gitEmail by mutableStateOf("")

    suspend fun load() {
        loading = true
        try {
            coroutineScope {
                val accounts = async { runCatching { account.client.claudeAccounts() } }
                val vars = async { runCatching { account.client.environment() } }
                val fetched = async { runCatching { account.client.integrations() } }
                val status = async { runCatching { account.client.status() } }
                accounts.await().getOrNull()?.let { claudeAccounts = it }
                status.await().getOrNull()?.let { s ->
                    links = s.settingsLinks.filter { it.url != null }
                    pages = s.pages.filter { it.isSettings }
                }
                vars.await().getOrNull()?.let { environment = it.sortedBy { v -> v.key } }
                fetched.await().fold(
                    onSuccess = { value ->
                        integrations = value
                        defaultModel = value.sessionModel?.model ?: ""
                        gitName = value.git.name
                        gitEmail = value.git.email
                    },
                    onFailure = { if (it !is CancellationException) error = Account.describe(it) },
                )
            }
        } finally {
            loading = false
        }
    }

    suspend fun refreshUsage() {
        refreshingUsage = true
        try {
            claudeAccounts = account.client.claudeAccounts(refresh = true)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            error = Account.describe(e)
        } finally {
            refreshingUsage = false
        }
    }

    suspend fun activate(claude: ClaudeAccount) {
        val previous = claudeAccounts
        claudeAccounts = claudeAccounts.map { it.copy(active = it.id == claude.id) }
        try {
            account.client.activateClaudeAccount(claude.id)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            claudeAccounts = previous
            error = Account.describe(e)
        }
    }

    suspend fun saveDefaultModel(model: String) {
        val previous = defaultModel
        defaultModel = model
        try {
            account.client.setDefaultModel(model)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            defaultModel = previous
            error = Account.describe(e)
        }
    }

    val gitChanged: Boolean
        get() = gitName != (integrations?.git?.name ?: "") || gitEmail != (integrations?.git?.email ?: "")

    fun revertGit() {
        gitName = integrations?.git?.name ?: ""
        gitEmail = integrations?.git?.email ?: ""
    }

    suspend fun saveGit() {
        val identity = GitIdentity(gitName.trim(), gitEmail.trim())
        try {
            account.client.setGitIdentity(identity)
            integrations = integrations?.copy(git = identity)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            error = Account.describe(e)
        }
    }

    /** Saves a variable; returns a problem to show in the form, or null when it saved. */
    suspend fun setVariable(key: String, value: String): String? {
        val name = key.trim()
        if (!validKey(name)) return "Names use letters, digits and underscores, and don't start with a digit."
        return try {
            account.client.setEnvironment(mapOf(name to value))
            environment = (environment.filter { it.key != name } + EnvVar(name, "", true)).sortedBy { it.key }
            runCatching { account.client.environment() }.getOrNull()?.let { environment = it.sortedBy { v -> v.key } }
            null
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            Account.describe(e)
        }
    }

    suspend fun deleteVariable(variable: EnvVar) {
        val previous = environment
        environment = environment.filter { it.key != variable.key }
        try {
            account.client.deleteEnvironment(variable.key)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            environment = previous
            error = Account.describe(e)
        }
    }

    fun clearError() {
        error = null
    }

    companion object {
        fun validKey(key: String): Boolean {
            val first = key.firstOrNull() ?: return false
            if (!(first.isLetter() || first == '_')) return false
            return key.all { (it.code < 128 && it.isLetterOrDigit()) || it == '_' }
        }
    }
}
