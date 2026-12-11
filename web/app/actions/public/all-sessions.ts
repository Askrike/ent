import type { ClaudeSession } from './types.ts'

let latest: ClaudeSession[] | null = null
const listeners = new Set<(sessions: ClaudeSession[]) => void>()

export function publishAllSessions(sessions: ClaudeSession[]) {
  latest = sessions
  for (let listener of listeners) listener(sessions)
}

export function watchAllSessions(listener: (sessions: ClaudeSession[]) => void, signal: AbortSignal) {
  listeners.add(listener)
  signal.addEventListener('abort', () => listeners.delete(listener))
  if (latest) listener(latest)
}
