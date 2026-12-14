import { api } from './api.ts'
import { sessionTitle } from './session-format.ts'
import type { ClaudeSession } from './types.ts'

const askDelay = 450
const shortestAsk = 3

type SessionKey = { sandboxId: string; id: string }

interface SessionSearchResult {
  enabled: boolean
  matches: SessionKey[]
  error?: string
}

export type AskStatus = 'idle' | 'asking' | 'done' | 'failed'

let aiSearchEnabled: boolean | undefined

export function setAISearchEnabled(enabled: boolean) {
  aiSearchEnabled = enabled
}

let learning: Promise<void> | undefined

export function learnAISearchSetting() {
  if (aiSearchEnabled !== undefined || learning) return
  learning = api<SessionSearchResult>('/api/v1/sessions/search', { method: 'POST', body: { query: '' } })
    .then((result) => {
      aiSearchEnabled ??= Boolean(result?.enabled)
    })
    .catch(() => {})
    .finally(() => {
      learning = undefined
    })
}

export function matchesQuery(session: ClaudeSession, query: string) {
  let normalized = query.trim().toLowerCase()
  if (!normalized) return true
  let haystack = [sessionTitle(session), session.sandboxName, session.sandboxId, session.cwd].join(' ').toLowerCase()
  return normalized.split(/\s+/).every((word) => haystack.includes(word))
}

function sameSession(a: SessionKey, b: SessionKey) {
  return a.id === b.id && a.sandboxId === b.sandboxId
}

export function createClaudeSearch(onChange: () => void) {
  let timer: ReturnType<typeof setTimeout> | undefined
  let inFlight: AbortController | undefined
  let askedFor = ''
  let matches: SessionKey[] = []
  let status: AskStatus = 'idle'
  let error = ''

  function settle(next: AskStatus, found: SessionKey[] = [], message = '') {
    status = next
    matches = found
    error = message
    onChange()
  }

  function reset() {
    clearTimeout(timer)
    inFlight?.abort()
    inFlight = undefined
    askedFor = ''
    if (status !== 'idle' || matches.length > 0) settle('idle')
  }

  async function ask(query: string) {
    inFlight?.abort()
    let controller = new AbortController()
    inFlight = controller
    askedFor = query
    settle('asking', matches)
    try {
      let result = await api<SessionSearchResult>('/api/v1/sessions/search', { method: 'POST', body: { query }, signal: controller.signal })
      if (controller.signal.aborted) return
      aiSearchEnabled = Boolean(result?.enabled)
      if (!aiSearchEnabled) return settle('idle')
      if (result.error) return settle('failed', [], result.error)
      settle('done', result.matches ?? [])
    } catch (caught) {
      if (controller.signal.aborted) return
      settle('failed', [], caught instanceof Error ? caught.message : 'Claude could not search right now')
    }
  }

  return {
    get status() {
      return status
    },
    get error() {
      return error
    },
    search(query: string) {
      let trimmed = query.trim()
      if (trimmed === askedFor) return
      clearTimeout(timer)
      if (aiSearchEnabled === false || trimmed.length < shortestAsk) return reset()
      inFlight?.abort()
      askedFor = ''
      if (aiSearchEnabled) settle('asking')
      else if (status !== 'idle' || matches.length > 0) settle('idle')
      timer = setTimeout(() => ask(trimmed), askDelay)
    },
    reset,
    results(sessions: ClaudeSession[], query: string) {
      let typed = sessions.filter((session) => matchesQuery(session, query))
      let found = status === 'done' && query.trim() === askedFor ? matches : []
      let suggested = found
        .map((key) => sessions.find((session) => sameSession(session, key)))
        .filter((session): session is ClaudeSession => Boolean(session) && !typed.some((match) => sameSession(match, session!)))
      return { rows: [...typed, ...suggested], suggestedFrom: suggested.length > 0 ? typed.length : -1 }
    },
  }
}

export type ClaudeSearch = ReturnType<typeof createClaudeSearch>
