import { api, mySessionsPath } from './api.ts'
import { subscribe, watchLiveState } from './live.ts'
import { pollWhileVisible } from './poll.ts'
import type { ClaudeSession } from './types.ts'

type FeedListener = (sessions: ClaudeSession[], startedAt: number) => void

const feedIntervalMs = 5000
const liveFeedIntervalMs = 20_000
const eventRefreshGapMs = 1000

let latest: ClaudeSession[] | null = null
const listeners = new Set<(sessions: ClaudeSession[]) => void>()
const feedListeners = new Set<FeedListener>()
const failureListeners = new Set<() => void>()
let feed: { refresh: () => void; stop: AbortController } | null = null

export function publishAllSessions(sessions: ClaudeSession[]) {
  latest = sessions
  for (let listener of listeners) listener(sessions)
}

export function knownSessions() {
  return latest ?? []
}

export function watchAllSessions(listener: (sessions: ClaudeSession[]) => void, signal: AbortSignal) {
  listeners.add(listener)
  signal.addEventListener('abort', () => listeners.delete(listener))
  if (latest) listener(latest)
}

function startFeed() {
  let stop = new AbortController()
  let published = ''
  let live = false
  watchLiveState((state) => {
    live = state === 'live'
  }, stop.signal)
  let polling = pollWhileVisible(
    () => (live ? liveFeedIntervalMs : feedIntervalMs),
    async (signal) => {
      let startedAt = Date.now()
      let fresh: ClaudeSession[]
      try {
        fresh = (await api<ClaudeSession[]>(mySessionsPath, { signal })) ?? []
      } catch (error) {
        if (!signal.aborted) for (let listener of failureListeners) listener()
        throw error
      }
      for (let listener of feedListeners) listener(fresh, startedAt)
      let json = JSON.stringify(fresh)
      if (json === published && latest) return
      published = json
      publishAllSessions(fresh)
    },
    stop.signal,
    { refreshGapMs: eventRefreshGapMs },
  )
  subscribe((event) => {
    if (event.type === 'sessions' || event.type === 'resync') polling.refresh()
  }, stop.signal)
  return { refresh: polling.refresh, stop }
}

export function followAllSessions(listener: FeedListener, signal: AbortSignal, onFailure?: () => void) {
  feedListeners.add(listener)
  if (onFailure) failureListeners.add(onFailure)
  if (!feed) feed = startFeed()
  signal.addEventListener('abort', () => {
    feedListeners.delete(listener)
    if (onFailure) failureListeners.delete(onFailure)
    if (feedListeners.size > 0 || !feed) return
    feed.stop.abort()
    feed = null
  })
  return { refresh: () => feed?.refresh() }
}
