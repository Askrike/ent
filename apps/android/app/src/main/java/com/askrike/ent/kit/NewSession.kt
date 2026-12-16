package com.askrike.ent.kit

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.util.Locale

data class ModelChoice(val value: String, val label: String) {
    val id: String get() = value

    companion object {
        val all = listOf(
            ModelChoice("", "Default"),
            ModelChoice("opus", "Opus"),
            ModelChoice("sonnet", "Sonnet"),
            ModelChoice("haiku", "Haiku"),
        )

        fun family(model: String): String {
            val lower = model.lowercase()
            return all.firstOrNull { it.value.isNotEmpty() && lower.contains(it.value) }?.value ?: ""
        }

        fun version(model: String): String {
            val lower = model.lowercase()
            for (family in listOf("opus", "sonnet", "haiku", "fable")) {
                val index = lower.indexOf("$family-")
                if (index < 0) continue
                val parts = lower.substring(index + family.length + 1).split("-")
                val numbers = parts.take(2).takeWhile { it.isNotEmpty() && it.length <= 2 && it.all(Char::isDigit) }
                val name = family.replaceFirstChar { it.titlecase(Locale.getDefault()) }
                val major = numbers.firstOrNull() ?: return name
                val minor = numbers.getOrNull(1)?.let { ".$it" } ?: ""
                return "$name $major$minor"
            }
            return model
        }
    }
}

/** The New Session form: which sandbox, folder and model, and the prompt; starts the sandbox first when it's stopped. */
class NewSessionModel(val account: Account, sandboxId: String? = null) {
    var sandboxId by mutableStateOf(sandboxId ?: defaultSandbox(account))
    var prompt by mutableStateOf("")
    var folder by mutableStateOf("")
    var model by mutableStateOf("")
    var folders by mutableStateOf<List<String>>(emptyList()); private set
    var home by mutableStateOf("/home/user"); private set
    var loadingFolders by mutableStateOf(false); private set
    var starting by mutableStateOf(false); private set
    var startingSandbox by mutableStateOf(false); private set
    var failure by mutableStateOf<ShownError?>(null); private set
    val error: String? get() = failure?.message
    private var folderJob: Job? = null

    val sandbox: Sandbox? get() = sandboxId?.let { account.sandbox(it) }

    val choices: List<Sandbox>
        get() = account.sandboxes.filter { it.state != SandboxState.Deleting }.sortedWith { lhs, rhs ->
            val l = lhs.state == SandboxState.Running
            val r = rhs.state == SandboxState.Running
            if (l != r) (if (l) -1 else 1) else String.CASE_INSENSITIVE_ORDER.compare(lhs.name, rhs.name)
        }

    val canStart: Boolean get() = prompt.isNotBlank() && sandbox?.state == SandboxState.Running && !starting

    fun selectSandbox(id: String) {
        sandboxId = id
        folder = ""
        folders = emptyList()
        loadFolders()
    }

    fun loadFolders() {
        folderJob?.cancel()
        val sandbox = sandbox ?: return
        if (sandbox.state != SandboxState.Running) return
        loadingFolders = true
        folderJob = account.scope.launch {
            try {
                val result = account.client.folders(sandbox.id)
                home = result.home
                folders = result.folders
            } catch (error: CancellationException) {
                throw error
            } catch (_: Exception) {
            } finally {
                loadingFolders = false
            }
        }
    }

    suspend fun startSandbox() {
        val sandbox = sandbox ?: return
        failure = null
        startingSandbox = true
        try {
            account.start(sandbox)
            for (attempt in 0 until 90) {
                if (account.sandbox(sandbox.id)?.state == SandboxState.Running) break
                delay(2000)
                runCatching { account.client.sandbox(sandbox.id) }.getOrNull()?.let { account.upsert(it) }
            }
            loadFolders()
        } catch (error: CancellationException) {
            throw error
        } catch (error: Exception) {
            failure = ShownError(error)
        } finally {
            startingSandbox = false
        }
    }

    suspend fun start(): ClaudeSession? {
        val sandbox = sandbox ?: return null
        if (!canStart) return null
        starting = true
        failure = null
        try {
            val session = account.client.startSession(sandbox.id, prompt.trim(), folder.ifEmpty { null }, model.ifEmpty { null })
            var shown = session
            if (shown.sandboxId.isEmpty()) shown = shown.copy(sandboxId = sandbox.id)
            if (shown.sandboxName.isEmpty()) shown = shown.copy(sandboxName = sandbox.name)
            if (shown.firstPrompt.isEmpty()) shown = shown.copy(firstPrompt = prompt)
            shown = shown.copy(starting = shown.starting || !shown.running)
            account.insert(shown)
            account.refreshSessions(sandbox.id, 2000)
            prompt = ""
            return shown
        } catch (error: CancellationException) {
            throw error
        } catch (error: Exception) {
            failure = ShownError(error)
            return null
        } finally {
            starting = false
        }
    }

    fun folderLabel(path: String): String {
        if (path.isEmpty()) return "Home"
        if (path.startsWith("$home/")) return path.drop(home.length + 1)
        return ToolInput.shortenPath(path)
    }

    companion object {
        fun defaultSandbox(account: Account): String? {
            val running = account.sandboxes.filter { it.state == SandboxState.Running }
            val runningIds = running.map { it.id }.toSet()
            val recent = account.sessions.filter { it.sandboxId in runningIds }.maxByOrNull { it.sortDate }
            return recent?.sandboxId ?: running.firstOrNull()?.id ?: account.sandboxes.firstOrNull()?.id
        }
    }
}
