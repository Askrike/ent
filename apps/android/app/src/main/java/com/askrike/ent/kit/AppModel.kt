package com.askrike.ent.kit

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import java.time.Instant

/** Signed in (an [Account]) or signing in (a [SignInModel]), and switching between the two. */
class AppModel(
    val store: CredentialStore,
    val transport: HttpTransport,
    private val deviceName: String,
    private val cacheFor: (String) -> DiskCache,
) {
    var account by mutableStateOf<Account?>(null); private set
    var signIn by mutableStateOf<SignInModel?>(null); private set
    var notice by mutableStateOf<String?>(null); private set

    init {
        val credentials = store.load()
        if (credentials != null) open(credentials) else showSignIn("")
    }

    private fun open(credentials: Credentials) {
        val account = Account(credentials, transport, cacheFor(credentials.server))
        account.onUnauthorized = { expire() }
        this.account = account
        signIn = null
    }

    private fun showSignIn(server: String) {
        val model = SignInModel(server, transport, deviceName)
        model.onSignedIn = { credentials, _ -> complete(credentials) }
        signIn = model
    }

    private fun complete(credentials: Credentials) {
        try {
            store.save(credentials)
        } catch (_: Exception) {
            signIn?.reset()
            notice = "Couldn't save your sign-in on this phone."
            return
        }
        notice = null
        open(credentials)
        account?.activate()
    }

    private fun expire() {
        val account = account ?: return
        account.close()
        store.clear()
        this.account = null
        notice = "You were signed out. Sign in again to continue."
        showSignIn(account.credentials.server)
    }

    suspend fun signOut() {
        val account = account ?: return
        account.deactivate()
        runCatching { account.client.revokeCurrentToken() }
        account.close()
        store.clear()
        this.account = null
        notice = null
        showSignIn(account.credentials.server)
    }

    fun dismissNotice() {
        notice = null
    }
}

class SignInModel(server: String, private val transport: HttpTransport, private val deviceName: String) {
    sealed interface Phase {
        data object EnterServer : Phase
        data object Checking : Phase
        data class Approving(val code: DeviceCode) : Phase
        data object Finishing : Phase
        data class Failed(val message: String) : Phase
    }

    var serverText by mutableStateOf(server)
    var tokenText by mutableStateOf("")
    var phase by mutableStateOf<Phase>(Phase.EnterServer); private set
    var onSignedIn: ((Credentials, User) -> Unit)? = null

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private var pollJob: Job? = null
    private var resolved: String? = null
    private var lastCode: DeviceCode? = null

    val isBusy: Boolean get() = phase is Phase.Checking || phase is Phase.Approving || phase is Phase.Finishing

    val userCode: String?
        get() = when (val p = phase) {
            is Phase.Approving -> p.code.userCode
            Phase.Finishing -> lastCode?.userCode
            else -> null
        }

    suspend fun resolveServer(): String {
        val url = ServerURL.normalize(serverText)
            ?: throw APIError(0, "Enter the address of your ent server, like ent.example.com.")
        val candidates = if (url == ServerURL.origin(url)) listOf(url) else listOf(url, ServerURL.origin(url))
        var lastError: Throwable? = null
        for (candidate in candidates) {
            val client = APIClient(candidate, null, transport)
            try {
                val status = client.status()
                if (status.setupRequired) throw APIError(0, "This server isn't set up yet. Open it in a browser first to finish setup.")
                val base = ServerURL.normalize(status.baseUrl)
                if (base != null && ServerURL.host(base) == ServerURL.host(candidate)) return base
                return candidate
            } catch (error: CancellationException) {
                throw error
            } catch (error: APIError) {
                if (error.status == 0) throw error
                lastError = error
            } catch (error: Exception) {
                lastError = error
            }
        }
        if ((lastError as? APIError)?.status == 404) throw APIError(404, "That address doesn't look like an ent server.")
        throw APIError(0, lastError?.let { Account.describe(it) } ?: "Couldn't reach that server.")
    }

    /** Starts the device flow and returns the page to open, where the person signs in and approves the code. */
    suspend fun begin(): String? {
        cancel()
        phase = Phase.Checking
        return try {
            val server = resolveServer()
            resolved = server
            val client = APIClient(server, null, transport)
            val code = client.startDeviceSignIn(deviceName)
            lastCode = code
            phase = Phase.Approving(code)
            poll(code, client)
            code.verifyURL
        } catch (error: CancellationException) {
            throw error
        } catch (error: Exception) {
            phase = Phase.Failed(Account.describe(error))
            null
        }
    }

    private fun poll(code: DeviceCode, client: APIClient) {
        pollJob = scope.launch {
            val deadline = code.expiresAt ?: Instant.now().plusSeconds(600)
            val interval = maxOf(code.intervalMS, 750).toLong()
            while (isActive) {
                delay(interval)
                if (Instant.now().isAfter(deadline)) {
                    phase = Phase.Failed("The sign-in code expired. Try again.")
                    return@launch
                }
                val poll = try {
                    client.pollDeviceSignIn(code.code)
                } catch (error: CancellationException) {
                    throw error
                } catch (_: Exception) {
                    continue
                }
                when {
                    poll.status == "approved" && poll.token.isNotEmpty() -> {
                        finish(poll.token)
                        return@launch
                    }
                    poll.status == "expired" -> {
                        phase = Phase.Failed("The sign-in code expired. Try again.")
                        return@launch
                    }
                }
            }
        }
    }

    suspend fun signIn(withToken: String) {
        val token = withToken.trim()
        if (!token.startsWith("ent_")) {
            phase = Phase.Failed("API tokens start with ent_. Create one in the dashboard under Settings → API tokens.")
            return
        }
        cancel()
        lastCode = null
        phase = Phase.Checking
        try {
            resolved = resolveServer()
            finish(token)
        } catch (error: CancellationException) {
            throw error
        } catch (error: Exception) {
            phase = Phase.Failed(Account.describe(error))
        }
    }

    private suspend fun finish(token: String) {
        val server = resolved ?: return
        phase = Phase.Finishing
        try {
            val user = APIClient(server, token, transport).me()
            onSignedIn?.invoke(Credentials(server, token, user.login), user)
        } catch (error: CancellationException) {
            throw error
        } catch (error: APIError) {
            phase = Phase.Failed(if (error.isUnauthorized) "That token isn't valid on this server." else error.message)
        } catch (error: Exception) {
            phase = Phase.Failed(Account.describe(error))
        }
    }

    fun cancel() {
        pollJob?.cancel()
        pollJob = null
        if (isBusy) phase = Phase.EnterServer
    }

    fun reset() {
        cancel()
        phase = Phase.EnterServer
    }
}
