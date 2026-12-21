import { api, mySessionsPath } from './api.ts'
import { isSessionPath } from './session-format.ts'
import type { ClaudeSession } from './types.ts'

const opensKey = 'ent-session-opens'
const openLimit = 100

type SessionRef = Pick<ClaudeSession, 'sandboxId' | 'id'>

let knownSessions: ClaudeSession[] = []

function keyOf(session: SessionRef) {
  return `${session.sandboxId}/${session.id}`
}

export function readOpens(): Record<string, number> {
  try {
    let stored = JSON.parse(localStorage.getItem(opensKey) ?? '{}')
    return stored && typeof stored === 'object' ? stored : {}
  } catch {
    return {}
  }
}

export function recordSessionOpen(session: SessionRef) {
  try {
    let opens = { ...readOpens(), [keyOf(session)]: Date.now() }
    let newest = Object.entries(opens)
      .sort((a, b) => b[1] - a[1])
      .slice(0, openLimit)
    localStorage.setItem(opensKey, JSON.stringify(Object.fromEntries(newest)))
  } catch {}
}

export function openedTime(session: ClaudeSession, opens = readOpens()) {
  let remote = session.openedAt ? Date.parse(session.openedAt) : 0
  return Math.max(Number.isNaN(remote) ? 0 : remote, opens[keyOf(session)] ?? 0)
}

export function sortByRecentlyOpened(sessions: ClaudeSession[]) {
  let opens = readOpens()
  let times = new Map(sessions.map((session) => [session, { opened: openedTime(session, opens), updated: Date.parse(session.updatedAt) }]))
  return [...sessions].sort((a, b) => {
    let first = times.get(a)!
    let second = times.get(b)!
    return second.opened - first.opened || second.updated - first.updated
  })
}

export function isCurrentSession(session: SessionRef) {
  if (typeof location === 'undefined') return false
  let path = location.pathname
  return path.endsWith(`/sessions/${encodeURIComponent(session.id)}`) || path.endsWith(`/sessions/${session.id}`)
}

export function publishSessions(sessions: ClaudeSession[]) {
  knownSessions = sessions
}

export function recentSessions() {
  return sortByRecentlyOpened(knownSessions.filter((session) => !session.archived && !isCurrentSession(session)))
}

export async function refreshSessions(signal?: AbortSignal) {
  let fresh = await api<ClaudeSession[]>(mySessionsPath, { signal })
  knownSessions = fresh ?? []
  return recentSessions()
}

const sidebarShown = 8
const sidebarInboxShown = 5

export function capSidebarInbox<T>(entries: T[], keep: (entry: T) => boolean) {
  let shown = entries.filter((entry, index) => index < sidebarInboxShown || keep(entry))
  return { shown, hidden: entries.length - shown.length }
}

export function sidebarRecent(list: ClaudeSession[], currentPath: string) {
  let ordered = sortByRecentlyOpened(
    list.filter((session) => !session.archived).map((session) => (isSessionPath(session, currentPath) ? { ...session, unread: false } : session)),
  )
  let currentIndex = ordered.findIndex((session) => isSessionPath(session, currentPath))
  if (currentIndex > 0) ordered.unshift(...ordered.splice(currentIndex, 1))
  return ordered.slice(0, sidebarShown)
}
