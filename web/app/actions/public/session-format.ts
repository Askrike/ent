import type { ClaudeSession, SessionEvent } from './types.ts'

export type SessionState = 'working' | 'idle' | 'ended'

export function sessionState(session: Pick<ClaudeSession, 'running' | 'working'>): SessionState {
  if (!session.running) return 'ended'
  return session.working ? 'working' : 'idle'
}

export function sessionTitle(session: Pick<ClaudeSession, 'title' | 'firstPrompt' | 'id'>) {
  let title = session.title?.trim() || session.firstPrompt?.trim()
  if (!title) return `Session ${session.id.slice(0, 8)}`
  return title.split('\n')[0]
}

export function sessionHref(session: Pick<ClaudeSession, 'id' | 'sandboxId' | 'sandboxName'>) {
  return `/sandboxes/${encodeURIComponent(session.sandboxName || session.sandboxId)}/sessions/${encodeURIComponent(session.id)}`
}

export function byUpdated(a: { updatedAt: string }, b: { updatedAt: string }) {
  return Date.parse(b.updatedAt) - Date.parse(a.updatedAt)
}

export function toolLabel(tool: string | undefined) {
  if (!tool) return 'Tool'
  let mcp = /^mcp__([^_]+(?:_[^_]+)*?)__(.+)$/.exec(tool)
  if (!mcp) return tool
  let [, server, name] = mcp
  return name.startsWith(server + '_') ? `${server} ${name.slice(server.length + 1)}` : `${server} ${name}`
}

export function shortenPath(path: string | undefined) {
  if (!path) return ''
  return path.replace(/^\/home\/[^/]+(?=\/|$)/, '~')
}

const summaryKeys = ['command', 'file_path', 'path', 'notebook_path', 'pattern', 'url', 'query', 'description', 'prompt', 'skill', 'subject', 'content']

function oneLine(value: string, max = 160) {
  let line = value.replace(/\s+/g, ' ').trim()
  return line.length > max ? `${line.slice(0, max - 1)}…` : line
}

export function parseToolInput(input: string | undefined): unknown {
  if (!input) return undefined
  try {
    return JSON.parse(input)
  } catch {
    return input
  }
}

export function toolSummary(input: string | undefined) {
  let parsed = parseToolInput(input)
  if (parsed === undefined || parsed === null) return ''
  if (typeof parsed === 'string') return oneLine(parsed)
  if (typeof parsed !== 'object' || Array.isArray(parsed)) return oneLine(JSON.stringify(parsed))
  let record = parsed as Record<string, unknown>
  for (let key of summaryKeys) {
    let value = record[key]
    if (typeof value === 'string' && value.trim()) return oneLine(key.endsWith('path') ? shortenPath(value) : value)
  }
  for (let value of Object.values(record)) {
    if (typeof value === 'string' && value.trim()) return oneLine(value)
  }
  return oneLine(JSON.stringify(record))
}

export function prettyToolInput(input: string | undefined) {
  let parsed = parseToolInput(input)
  if (parsed === undefined) return ''
  if (typeof parsed === 'string') return parsed
  return JSON.stringify(parsed, null, 2)
}

export class EventLog {
  events: SessionEvent[] = []
  results = new Map<string, SessionEvent>()
  toolUseIds = new Set<string>()
  private seen = new Set<string>()

  add(event: SessionEvent) {
    if (this.seen.has(event.id)) return false
    this.seen.add(event.id)
    if (event.kind === 'tool_result' && event.toolUseId) this.results.set(event.toolUseId, event)
    if (event.kind === 'tool_use' && event.toolUseId) this.toolUseIds.add(event.toolUseId)
    this.events.push(event)
    return true
  }

  isPairedResult(event: SessionEvent) {
    return event.kind === 'tool_result' && !!event.toolUseId && this.toolUseIds.has(event.toolUseId)
  }
}
