package com.askrike.ent.ui.sandboxes

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import com.askrike.ent.kit.Account
import com.askrike.ent.kit.SandboxState
import com.askrike.ent.kit.SandboxStats
import com.askrike.ent.kit.Usage
import com.askrike.ent.kit.UsageSample
import kotlinx.coroutines.Job
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import java.time.Instant

/** One sandbox's stats and the last hour of CPU and memory, polled every few seconds while its screen shows. */
class SandboxStatsModel(val account: Account, val sandboxId: String) {
    var stats by mutableStateOf<SandboxStats?>(null); private set
    var usage by mutableStateOf<List<UsageSample>>(emptyList()); private set
    private var job: Job? = null

    fun start(everyMs: Long = 3000) {
        if (job != null) return
        job = account.scope.launch {
            while (isActive) {
                poll()
                delay(everyMs)
            }
        }
    }

    fun stop() {
        job?.cancel()
        job = null
    }

    suspend fun poll(now: Instant = Instant.now()) {
        if (account.sandbox(sandboxId)?.state != SandboxState.Running) {
            stats = null
            usage = emptyList()
            return
        }
        val fresh = runCatching { account.client.stats(sandboxId, Usage.from(usage, now)) }.getOrNull() ?: return
        if (account.sandbox(sandboxId)?.state != SandboxState.Running) return
        stats = fresh
        usage = Usage.merge(usage, fresh.usage, now)
    }
}

/** Every running sandbox's latest stats and CPU line, for the Sandboxes list. */
class FleetStatsModel(val account: Account) {
    data class Live(val latest: SandboxStats, val usage: List<UsageSample>)

    var live by mutableStateOf<Map<String, Live>>(emptyMap()); private set
    private var job: Job? = null

    fun start(everyMs: Long = 10_000) {
        if (job != null) return
        job = account.scope.launch {
            while (isActive) {
                poll()
                delay(everyMs)
            }
        }
    }

    fun stop() {
        job?.cancel()
        job = null
    }

    suspend fun poll(now: Instant = Instant.now()) {
        val running = account.sandboxes.filter { it.state == SandboxState.Running }
        val ids = running.map { it.id }.toSet()
        live = live.filterKeys { it in ids }
        val requests = running.map { it.id to Usage.from(live[it.id]?.usage ?: emptyList(), now) }
        val results = coroutineScope {
            requests.map { (id, from) -> async { id to runCatching { account.client.stats(id, from) }.getOrNull() } }.awaitAll()
        }
        val next = live.toMutableMap()
        for ((id, fresh) in results) {
            if (fresh == null || account.sandbox(id)?.state != SandboxState.Running) continue
            next[id] = Live(fresh, Usage.merge(next[id]?.usage ?: emptyList(), fresh.usage, now))
        }
        live = next
    }
}
