import { api } from './api.ts'
import { pollWhileVisible } from './poll.ts'
import { reachable } from './sandbox-actions.ts'
import type { Sandbox, SandboxStats, UsageSample } from './types.ts'
import { mergeUsage } from './usage-data.ts'

export interface LiveStats {
  latest: SandboxStats
  usage: UsageSample[]
  startedAt?: string
}

export function liveStatsOf(stats: Map<string, LiveStats>, sandbox: Pick<Sandbox, 'id' | 'startedAt'>) {
  let live = stats.get(sandbox.id)
  return live && live.startedAt === sandbox.startedAt ? live : undefined
}

export const listUsageSeconds = 3600
const pollEveryMs = 10_000
const slowStatsMs = 1500

export function pollSandboxStats(current: () => Sandbox[], onChange: (stats: Map<string, LiveStats>) => void, signal: AbortSignal) {
  let stats = new Map<string, LiveStats>()

  async function fetchOne(sandbox: Sandbox, roundSignal: AbortSignal) {
    let previous = liveStatsOf(stats, sandbox)
    let now = Date.now() / 1000
    let from = previous?.usage.length ? previous.usage[previous.usage.length - 1].t : Math.floor(now - listUsageSeconds)
    try {
      let latest = await api<SandboxStats>(`/api/v1/sandboxes/${sandbox.id}/stats?usageFrom=${from}`, { signal: roundSignal })
      let usage = mergeUsage(previous?.usage ?? [], latest.usage ?? [], now).filter((sample) => sample.t >= now - listUsageSeconds)
      if (!current().some((candidate) => candidate.id === sandbox.id && reachable(candidate))) return
      stats.set(sandbox.id, { latest, usage, startedAt: sandbox.startedAt })
      return true
    } catch {}
    return false
  }

  pollWhileVisible(
    pollEveryMs,
    async (roundSignal) => {
      let running = current().filter(reachable)
      let changed = false
      for (let id of stats.keys())
        if (!running.some((sandbox) => sandbox.id === id && liveStatsOf(stats, sandbox))) {
          stats.delete(id)
          changed = true
        }
      let pending = Promise.all(running.map((sandbox) => fetchOne(sandbox, roundSignal)))
      let first = await Promise.race([pending, new Promise<null>((resolve) => setTimeout(() => resolve(null), slowStatsMs))])
      if (roundSignal.aborted) return
      if (first) {
        if (changed || first.some(Boolean)) onChange(stats)
        return
      }
      onChange(stats)
      let late = await pending
      if (!roundSignal.aborted && late.some(Boolean)) onChange(stats)
    },
    signal,
  )
}
