import { api } from './api.ts'
import { pollWhileVisible } from './poll.ts'
import { reachable } from './sandbox-actions.ts'
import type { Sandbox, SandboxStats, UsageSample } from './types.ts'
import { mergeUsage } from './usage-data.ts'

export interface LiveStats {
  latest: SandboxStats
  usage: UsageSample[]
}

export const listUsageSeconds = 3600
const pollEveryMs = 10_000

export function pollSandboxStats(current: () => Sandbox[], onChange: (stats: Map<string, LiveStats>) => void, signal: AbortSignal) {
  let stats = new Map<string, LiveStats>()

  async function fetchOne(sandbox: Sandbox, roundSignal: AbortSignal) {
    let previous = stats.get(sandbox.id)
    let now = Date.now() / 1000
    let from = previous?.usage.length ? previous.usage[previous.usage.length - 1].t : Math.floor(now - listUsageSeconds)
    try {
      let latest = await api<SandboxStats>(`/api/v1/sandboxes/${sandbox.id}/stats?usageFrom=${from}`, { signal: roundSignal })
      let usage = mergeUsage(previous?.usage ?? [], latest.usage ?? [], now).filter((sample) => sample.t >= now - listUsageSeconds)
      if (!current().some((candidate) => candidate.id === sandbox.id && reachable(candidate))) return
      stats.set(sandbox.id, { latest, usage })
      onChange(stats)
    } catch {}
  }

  pollWhileVisible(
    pollEveryMs,
    async (roundSignal) => {
      let running = current().filter(reachable)
      for (let id of stats.keys()) if (!running.some((sandbox) => sandbox.id === id)) stats.delete(id)
      onChange(stats)
      await Promise.all(running.map((sandbox) => fetchOne(sandbox, roundSignal)))
    },
    signal,
  )
}
