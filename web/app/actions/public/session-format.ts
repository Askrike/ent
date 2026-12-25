import { appToolLabel, connectInput, isConnectAppTool } from './app-catalog.ts'
import { entMCPServers, formatWhen, isEntTool, routineToolKind, wallTimeInZone, zonedWallTimeToISO } from './routine-format.ts'
import { newTranscriptState, reduceTranscript, terminalQueue, type TranscriptState } from './session-state.ts'
import type { ClaudeSession, SecretRequest, SessionEvent, SessionPrompt } from './types.ts'

export type SessionState = 'working' | 'waiting' | 'ready'

export function sessionState(session: Pick<ClaudeSession, 'running' | 'working' | 'waiting' | 'signIn' | 'secret' | 'pending'>): SessionState {
  if (!session.running) return 'ready'
  if (session.signIn || session.secret) return 'waiting'
  if (session.working) return 'working'
  if (session.waiting) return 'waiting'
  return workingThroughQueue(session) ? 'working' : 'ready'
}

export function workingThroughQueue(session: Pick<ClaudeSession, 'running' | 'working' | 'waiting' | 'pending'>) {
  return Boolean(session.running && (session.working || (!session.waiting && (session.pending ?? 0) > 0)))
}

export type TimeBucket = 'today' | 'yesterday' | 'week' | 'older'

export const timeBucketLabels: Record<TimeBucket, string> = {
  today: 'Today',
  yesterday: 'Yesterday',
  week: 'This week',
  older: 'Older',
}

let todayFor = { now: NaN, zone: '', start: 0 }

function startOfDay(now: number, zone?: string) {
  if (todayFor.now !== now || todayFor.zone !== (zone ?? '')) {
    let start = new Date(now)
    start.setHours(0, 0, 0, 0)
    let zoned = zone ? zonedWallTimeToISO(`${wallTimeInZone(new Date(now).toISOString(), zone).slice(0, 10)}T00:00`, zone) : null
    todayFor = { now, zone: zone ?? '', start: zoned ? Date.parse(zoned) : start.getTime() }
  }
  return todayFor.start
}

export function timeBucket(updatedAt: string, now: number, zone?: string): TimeBucket {
  let startOfToday = startOfDay(now, zone)
  let day = 24 * 60 * 60 * 1000
  let at = Date.parse(updatedAt)
  if (at >= startOfToday) return 'today'
  if (at >= startOfToday - day) return 'yesterday'
  if (at >= startOfToday - 6 * day) return 'week'
  return 'older'
}

const uploadedPathPattern = /^\/home\/user\/\.ent\/uploads\/([0-9]{8}-[0-9]{6}-[0-9a-f]{6})\/([A-Za-z0-9._-]+)$/

export interface SentFile {
  dir: string
  name: string
}

export function splitAttachments(text: string) {
  let lines = text.split('\n')
  let files: SentFile[] = []
  while (lines.length > 0) {
    let match = uploadedPathPattern.exec(lines[lines.length - 1]!.trim())
    if (!match) break
    files.unshift({ dir: match[1]!, name: match[2]! })
    lines.pop()
  }
  return { text: files.length ? lines.join('\n').trimEnd() : text, files }
}

export function promptSummary(text: string) {
  let { text: typed, files } = splitAttachments(text.trim())
  if (typed.trim() || files.length === 0) return typed
  return `📎 ${files.map((file) => file.name).join(', ')}`
}

function titlePrompt(text: string | undefined) {
  let summary = promptSummary(text ?? '').trim()
  return summary === '/clear' ? '' : summary
}

export function sessionTitle(session: Pick<ClaudeSession, 'title' | 'firstPrompt' | 'id'> & { lastPrompt?: string }) {
  let title = session.title?.trim() || titlePrompt(session.firstPrompt) || titlePrompt(session.lastPrompt)
  if (!title) return `Session ${session.id.slice(0, 8)}`
  return title.split('\n')[0]
}

export function titledByPrompt(session: Pick<ClaudeSession, 'title' | 'firstPrompt'>) {
  let title = session.title?.trim()
  return !title || title === session.firstPrompt?.trim()
}

export function sessionChoiceLabels(sessions: Pick<ClaudeSession, 'id' | 'title' | 'firstPrompt' | 'lastPrompt' | 'startedAt'>[], zone: string, now: number) {
  let titles = sessions.map((session) => sessionTitle(session).slice(0, 70))
  let counts = new Map<string, number>()
  for (let title of titles) counts.set(title, (counts.get(title) ?? 0) + 1)
  let labels = sessions.map((session, index) => (counts.get(titles[index])! > 1 && session.startedAt ? `${titles[index]} · ${formatWhen(session.startedAt, zone, now)}` : titles[index]))
  let seen = new Map<string, number>()
  for (let label of labels) seen.set(label, (seen.get(label) ?? 0) + 1)
  return new Map(sessions.map((session, index) => [session.id, seen.get(labels[index])! > 1 ? `${labels[index]} · ${session.id.slice(0, 8)}` : labels[index]]))
}

export function sessionHref(session: Pick<ClaudeSession, 'id' | 'sandboxId' | 'sandboxName'>) {
  return `/sandboxes/${encodeURIComponent(session.sandboxName || session.sandboxId)}/sessions/${encodeURIComponent(session.id)}`
}

export function isSessionPath(session: Pick<ClaudeSession, 'id'>, path: string) {
  return path.startsWith('/sandboxes/') && path.endsWith(`/sessions/${encodeURIComponent(session.id)}`)
}

export function byUpdated(a: { updatedAt: string }, b: { updatedAt: string }) {
  return Date.parse(b.updatedAt) - Date.parse(a.updatedAt)
}

export function toolLabel(tool: string | undefined) {
  if (!tool) return 'Tool'
  let app = appToolLabel(tool)
  if (app) return app
  let mcp = /^mcp__([^_]+(?:_[^_]+)*?)__(.+)$/.exec(tool)
  if (!mcp) return tool
  let [, server, name] = mcp
  let shown = mcpServerNames[server] ?? server
  return name.startsWith(server + '_') ? `${shown} ${name.slice(server.length + 1)}` : `${shown} ${name}`
}

const mcpServerNames: Record<string, string> = Object.fromEntries(entMCPServers.map((server) => [server, 'ent']))

export function shortenPath(path: string | undefined) {
  if (!path) return ''
  return path.replace(/^\/home\/[^/]+(?=\/|$)/, '~')
}

export function splitPathTail(path: string) {
  let cut = path.lastIndexOf('/', path.length - 2)
  if (cut < 3) return { head: '', tail: path }
  return { head: path.slice(0, cut + 1), tail: path.slice(cut + 1) }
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

const planFilePattern = /\/\.claude\/plans\/[^/]+\.md$/

function inputFields(event: SessionEvent) {
  let input = parseToolInput(event.input)
  return input && typeof input === 'object' ? (input as Record<string, unknown>) : {}
}

export function proposedPlan(tool: SessionEvent | undefined, events: readonly SessionEvent[] = []) {
  if (tool?.tool !== 'ExitPlanMode') return ''
  let given = inputFields(tool).plan
  if (typeof given === 'string' && given.trim()) return given.trim()
  let plan: string | undefined
  for (let event of events) {
    if (event.kind !== 'tool_use' || (event.tool !== 'Write' && event.tool !== 'Edit')) continue
    let fields = inputFields(event)
    if (typeof fields.file_path !== 'string' || !planFilePattern.test(fields.file_path)) continue
    if (event.tool === 'Write') {
      plan = typeof fields.content === 'string' ? fields.content : undefined
    } else if (plan !== undefined && typeof fields.old_string === 'string' && typeof fields.new_string === 'string') {
      plan = fields.replace_all ? plan.split(fields.old_string).join(fields.new_string) : plan.replace(fields.old_string, () => fields.new_string as string)
    }
  }
  return plan?.trim() ?? ''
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

export function continuesFrom(log: EventLog, first: SessionEvent) {
  return log.events.length === 0 || log.has(first.id)
}

const queueKinds = new Set(['queued', 'dequeued', 'unqueued'])

export class EventLog {
  events: SessionEvent[] = []
  results = new Map<string, SessionEvent>()
  toolUseIds = new Set<string>()
  state: TranscriptState = newTranscriptState()
  earlierAvailable = false
  earlierLoaded = false
  olderCut = false
  private seen = new Set<string>()

  has(id: string) {
    return this.seen.has(id)
  }

  add(event: SessionEvent) {
    if (this.seen.has(event.id)) return false
    this.seen.add(event.id)
    reduceTranscript(this.state, event)
    if (queueKinds.has(event.kind) || event.kind === 'turn_end') return true
    if (event.kind === 'rewound') {
      this.drop(new Set(event.removed ?? []))
      return true
    }
    if (event.kind === 'tool_result' && event.toolUseId) this.results.set(event.toolUseId, event)
    if (event.kind === 'tool_use' && event.toolUseId) this.toolUseIds.add(event.toolUseId)
    this.events.push(event)
    return true
  }

  private drop(lines: Set<string>) {
    this.events = this.events.filter((event) => !lines.has(event.id.split(':')[0]))
    this.results = new Map()
    this.toolUseIds = new Set()
    for (let event of this.events) {
      if (event.kind === 'tool_result' && event.toolUseId) this.results.set(event.toolUseId, event)
      if (event.kind === 'tool_use' && event.toolUseId) this.toolUseIds.add(event.toolUseId)
    }
  }

  isPairedResult(event: SessionEvent) {
    return event.kind === 'tool_result' && !!event.toolUseId && this.toolUseIds.has(event.toolUseId)
  }

  get queue() {
    return this.state.queue
  }

  visibleQueue() {
    return terminalQueue(this.state)
  }

  lastUserText() {
    for (let index = this.events.length - 1; index >= 0; index--) {
      let event = this.events[index]
      if (event.kind === 'user' && event.text) return event.text
    }
    return ''
  }

  userPrompts() {
    let prompts: string[] = []
    for (let event of this.events) {
      if (event.kind === 'user' && event.text && prompts[prompts.length - 1] !== event.text) prompts.push(event.text)
    }
    return prompts
  }
}

export type ToolKind = 'bash' | 'screenshot' | 'edit' | 'write' | 'read' | 'search' | 'todo' | 'question' | 'login' | 'connect' | 'secret' | 'report' | 'agent' | 'web' | 'message' | 'other'

export function toolKind(tool: string | undefined): ToolKind {
  if (tool && /screenshot/i.test(tool)) return 'screenshot'
  if (tool && /__request_login$/.test(tool)) return 'login'
  if (tool && /__request_secret$/.test(tool)) return 'secret'
  if (isConnectAppTool(tool)) return 'connect'
  if (isEntTool(tool, 'report_run')) return 'report'
  switch (tool) {
    case 'Bash':
    case 'BashOutput':
    case 'KillShell':
      return 'bash'
    case 'Edit':
    case 'MultiEdit':
    case 'NotebookEdit':
      return 'edit'
    case 'Write':
      return 'write'
    case 'Read':
      return 'read'
    case 'Grep':
    case 'Glob':
    case 'LS':
    case 'ToolSearch':
      return 'search'
    case 'TodoWrite':
      return 'todo'
    case 'AskUserQuestion':
      return 'question'
    case 'Task':
    case 'Agent':
      return 'agent'
    case 'WebFetch':
    case 'WebSearch':
      return 'web'
    case 'SendMessage':
      return 'message'
    default:
      return 'other'
  }
}

export interface QuestionOption {
  label: string
  description: string
}

export interface Question {
  question: string
  header: string
  multiSelect: boolean
  options: QuestionOption[]
}

function asRecord(value: unknown): Record<string, unknown> | undefined {
  return value && typeof value === 'object' && !Array.isArray(value) ? (value as Record<string, unknown>) : undefined
}

export function parseQuestions(input: string | undefined): Question[] | null {
  let record = asRecord(parseToolInput(input))
  let raw = record?.questions
  if (!Array.isArray(raw)) return null
  let questions: Question[] = []
  for (let entry of raw) {
    let item = asRecord(entry)
    if (!item || typeof item.question !== 'string') continue
    let options = (Array.isArray(item.options) ? item.options : []).flatMap((option) => {
      let parsed = asRecord(option)
      if (!parsed || typeof parsed.label !== 'string') return []
      return [{ label: parsed.label, description: typeof parsed.description === 'string' ? parsed.description : '' }]
    })
    questions.push({
      question: item.question,
      header: typeof item.header === 'string' ? item.header : '',
      multiSelect: item.multiSelect === true,
      options,
    })
  }
  return questions.length ? questions : null
}

export function parseAnswers(text: string | undefined): { question: string; answer: string }[] {
  if (!text) return []
  let answers: { question: string; answer: string }[] = []
  for (let match of text.matchAll(/"((?:[^"\\]|\\.)*)"\s*=\s*"((?:[^"\\]|\\.)*)"/g)) {
    answers.push({ question: match[1], answer: match[2] })
  }
  return answers
}

export type TodoStatus = 'pending' | 'in_progress' | 'completed'

export interface Todo {
  text: string
  status: TodoStatus
}

export function parseTodos(input: string | undefined): Todo[] | null {
  let record = asRecord(parseToolInput(input))
  let raw = record?.todos
  if (!Array.isArray(raw)) return null
  let todos: Todo[] = []
  for (let entry of raw) {
    let item = asRecord(entry)
    if (!item) continue
    let text = typeof item.content === 'string' ? item.content : typeof item.activeForm === 'string' ? item.activeForm : ''
    if (!text) continue
    let status: TodoStatus = item.status === 'completed' || item.status === 'in_progress' ? item.status : 'pending'
    todos.push({ text, status })
  }
  return todos
}

export interface DiffLine {
  kind: 'add' | 'del' | 'same'
  text: string
}

export function diffLines(before: string, after: string): DiffLine[] {
  let a = before.split('\n')
  let b = after.split('\n')
  let start = 0
  while (start < a.length && start < b.length && a[start] === b[start]) start++
  let endA = a.length
  let endB = b.length
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) {
    endA--
    endB--
  }
  let lines: DiffLine[] = []
  for (let line of a.slice(Math.max(0, start - 2), start)) lines.push({ kind: 'same', text: line })
  for (let line of a.slice(start, endA)) lines.push({ kind: 'del', text: line })
  for (let line of b.slice(start, endB)) lines.push({ kind: 'add', text: line })
  for (let line of a.slice(endA, endA + 2)) lines.push({ kind: 'same', text: line })
  return lines
}

export interface EditChange {
  before: string
  after: string
}

export function parseEdits(tool: string | undefined, input: string | undefined): EditChange[] | null {
  let record = asRecord(parseToolInput(input))
  if (!record) return null
  let pair = (item: Record<string, unknown> | undefined) =>
    item && typeof item.old_string === 'string' && typeof item.new_string === 'string' ? { before: item.old_string, after: item.new_string } : null
  if (tool === 'MultiEdit' && Array.isArray(record.edits)) {
    let edits = record.edits.map((edit) => pair(asRecord(edit))).filter((edit): edit is EditChange => edit !== null)
    return edits.length ? edits : null
  }
  let single = pair(record)
  return single ? [single] : null
}

export function toolPath(input: string | undefined) {
  let record = asRecord(parseToolInput(input))
  if (!record) return ''
  for (let key of ['file_path', 'path', 'notebook_path']) {
    let value = record[key]
    if (typeof value === 'string') return shortenPath(value)
  }
  return ''
}

export function toolCommand(input: string | undefined) {
  let record = asRecord(parseToolInput(input))
  return typeof record?.command === 'string' ? record.command : ''
}

export function toolDescription(input: string | undefined) {
  let record = asRecord(parseToolInput(input))
  return typeof record?.description === 'string' ? record.description : ''
}

export type ToolStatus = 'error' | 'done' | 'running' | 'idle'

export function toolStatus(event: SessionEvent, results: Map<string, SessionEvent>, working: boolean): ToolStatus {
  let result = event.toolUseId ? results.get(event.toolUseId) : undefined
  if (declinedByUser(result?.text)) return 'idle'
  if (result?.isError || reportsFailure(result?.text)) return 'error'
  if (result) return 'done'
  return working ? 'running' : 'idle'
}

const persistedOutputPattern = /^\s*<persisted-output>\s*Output too large \(([^)]+)\)\. Full output saved to: (\S+)\s+Preview \(first ([^)]+)\):\n([\s\S]*?)\n?<\/persisted-output>\s*$/

export function persistedOutput(text: string | undefined) {
  let match = text ? persistedOutputPattern.exec(text) : null
  if (!match) return undefined
  let preview = match[4].replace(/\n\.\.\.$/, '')
  return { size: match[1], path: match[2], previewSize: match[3], preview }
}

const declinedToolText = "The user doesn't want to proceed with this tool use."

export function declinedByUser(text: string | undefined) {
  return text?.trimStart().startsWith(declinedToolText) === true
}

function reportsFailure(text: string | undefined) {
  if (!text?.trimStart().startsWith('{"success":false')) return false
  try {
    return (JSON.parse(text) as { success?: unknown }).success === false
  } catch {
    return false
  }
}

export function toolSearchPhrase(input: string | undefined, active: boolean) {
  let query = toolSummary(input)
  let selected = /^select:(.+)$/.exec(query)
  if (!selected) return `${active ? 'Looking for tools' : 'Looked for tools'}${query ? `: ${query}` : ''}`
  let names = selected[1]
    .split(',')
    .map((name) => name.trim())
    .filter(Boolean)
    .map((name) => /^mcp__.+?__(.+)$/.exec(name)?.[1] ?? name)
  return `${active ? 'Loading' : 'Loaded'} ${names.length === 1 ? 'tool' : 'tools'} ${names.join(', ')}`
}

function ownLoginPhrase(event: SessionEvent, active: boolean) {
  let site = loginInput(event.input).site
  let forSite = site ? ` for ${site}` : ''
  if (isEntTool(event.tool, 'create_login')) return active ? `Creating a login${forSite}` : `Created a login${forSite}`
  if (isEntTool(event.tool, 'save_login')) return active ? `Saving a login${forSite}` : `Saved a login${forSite}`
  if (isEntTool(event.tool, 'fill_secret')) return active ? 'Typing a saved login' : 'Typed a saved login'
  return ''
}

export function toolPhrase(event: SessionEvent, status: ToolStatus) {
  let active = status === 'running'
  let path = toolPath(event.input)
  let name = path.split('/').pop() || path
  if (event.tool === 'ExitPlanMode') return active ? 'Waiting for you to approve the plan' : 'Proposed a plan'
  let ownLogin = ownLoginPhrase(event, active)
  if (ownLogin) return ownLogin
  let routineKind = routineToolKind(event.tool)
  if (routineKind === 'schedule') return active ? 'Setting a reminder' : 'Set a reminder'
  if (routineKind === 'suggest') return active ? 'Making a routine' : 'Made a routine'
  switch (toolKind(event.tool)) {
    case 'screenshot':
      return active ? 'Taking screenshot' : 'Took screenshot'
    case 'bash':
      return toolDescription(event.input) || (active ? 'Running command' : 'Ran command')
    case 'edit':
      return `${active ? 'Editing' : 'Edited'} ${name || 'file'}`
    case 'write':
      return `${active ? 'Writing' : 'Wrote'} ${name || 'file'}`
    case 'read':
      return `${active ? 'Reading' : 'Read'} ${name || 'file'}`
    case 'search':
      if (event.tool === 'ToolSearch') return toolSearchPhrase(event.input, active)
      return `${active ? 'Searching' : 'Searched'} ${toolSummary(event.input)}`.trim()
    case 'todo':
      return active ? 'Updating plan' : 'Updated plan'
    case 'question':
      return active ? 'Waiting for your answer' : 'Asked a question'
    case 'login':
      return active ? `Waiting for you to sign in to ${loginInput(event.input).site || 'a site'}` : `Asked you to sign in to ${loginInput(event.input).site || 'a site'}`
    case 'secret':
      return active ? `Waiting for you to paste ${secretInput(event.input).name || 'a secret'}` : `Asked you for ${secretInput(event.input).name || 'a secret'}`
    case 'connect':
      return active ? `Waiting for you to connect ${connectInput(event.input).app || 'an app'}` : `Asked you to connect ${connectInput(event.input).app || 'an app'}`
    case 'report':
      return `${active ? 'Reporting' : 'Reported'} the run as ${reportedOutcome(event.input)}`
    case 'agent':
      return toolDescription(event.input) || (active ? 'Running subagent' : 'Ran subagent')
    case 'web':
      return `${active ? 'Fetching' : 'Fetched'} ${toolSummary(event.input)}`.trim()
    case 'message':
      if (status === 'error') return `Could not send a message to ${messageRecipient(event.input) || 'another session'}`
      return messageRecipient(event.input) ? `${active ? 'Sending' : 'Sent'} a message to ${messageRecipient(event.input)}` : active ? 'Sending a message' : 'Sent a message'
    default:
      return `${active ? 'Running' : 'Ran'} ${toolLabel(event.tool)}`
  }
}

function messageRecipient(input: string | undefined) {
  let parsed = parseToolInput(input)
  let to = parsed && typeof parsed === 'object' ? (parsed as Record<string, unknown>).to : undefined
  if (typeof to !== 'string') return ''
  return to.startsWith('uds:') ? 'another session' : oneLine(to).replace(/\s+\[\d+\]$/, '')
}

export function reportedOutcome(input: string | undefined) {
  let parsed = parseToolInput(input)
  let outcome = parsed && typeof parsed === 'object' ? (parsed as Record<string, unknown>).outcome : undefined
  return outcome === 'fail' ? 'failed' : 'passed'
}

export function reportedSummary(input: string | undefined) {
  let parsed = parseToolInput(input)
  let summary = parsed && typeof parsed === 'object' ? (parsed as Record<string, unknown>).summary : undefined
  return typeof summary === 'string' ? oneLine(summary) : ''
}

export type TranscriptItem =
  | { kind: 'event'; event: SessionEvent }
  | { kind: 'tools'; id: string; events: SessionEvent[] }

export function groupTranscript(events: SessionEvent[]): TranscriptItem[] {
  let items: TranscriptItem[] = []
  for (let event of events) {
    if (event.kind === 'assistant' && !event.text?.trim()) continue
    let last = items[items.length - 1]
    let groupable =
      (event.kind === 'tool_use' && toolKind(event.tool) !== 'question' && toolKind(event.tool) !== 'todo' && !routineToolKind(event.tool) && toolKind(event.tool) !== 'login' && toolKind(event.tool) !== 'connect' && toolKind(event.tool) !== 'secret') || event.kind === 'tool_result'
    if (groupable) {
      if (last?.kind === 'tools') last.events.push(event)
      else items.push({ kind: 'tools', id: `group:${event.id}`, events: [event] })
      continue
    }
    items.push({ kind: 'event', event })
  }
  return items
}

export function groupSummary(events: SessionEvent[]) {
  let counts = new Map<string, number>()
  let bump = (label: string) => counts.set(label, (counts.get(label) ?? 0) + 1)
  let verdict = ''
  for (let event of events) {
    if (event.kind !== 'tool_use') continue
    let kind = toolKind(event.tool)
    if (kind === 'report') verdict = `reported the run as ${reportedOutcome(event.input)}`
    else if (isEntTool(event.tool, 'cancel_routine')) bump('cancelled routine')
    else if (isEntTool(event.tool, 'list_routines')) bump('routine lookup')
    else if (kind === 'bash') bump('command')
    else if (kind === 'screenshot') bump('screenshot')
    else if (kind === 'edit' || kind === 'write') bump('edit')
    else if (kind === 'read') bump('read')
    else if (kind === 'search') bump('search')
    else if (kind === 'web') bump('web request')
    else if (kind === 'agent') bump('subagent')
    else if (kind === 'message') bump('message')
    else bump('tool call')
  }
  let parts: string[] = []
  for (let [label, count] of counts) {
    if (label === 'edit') parts.push(`${count} ${count === 1 ? 'edit' : 'edits'}`)
    else if (label === 'read') parts.push(`read ${count} ${count === 1 ? 'file' : 'files'}`)
    else if (label === 'search') parts.push(`${count} ${count === 1 ? 'search' : 'searches'}`)
    else if (label === 'cancelled routine') parts.push(count === 1 ? 'cancelled a routine' : `cancelled ${count} routines`)
    else if (label === 'routine lookup') parts.push('looked up routines')
    else parts.push(`${count} ${label}${count === 1 ? '' : 's'}`)
  }
  if (verdict) parts.push(verdict)
  let text = parts.join(', ')
  return text ? text[0].toUpperCase() + text.slice(1) : 'Tool calls'
}

export function currentActivity(events: SessionEvent[], results: Map<string, SessionEvent>) {
  for (let index = events.length - 1; index >= 0; index--) {
    let event = events[index]
    if (event.kind === 'tool_use' && event.toolUseId && !results.has(event.toolUseId)) return event
    if (event.kind === 'user' || event.kind === 'assistant') return undefined
  }
  return undefined
}

export function pendingQuestion(events: SessionEvent[], results: Map<string, SessionEvent>, working: boolean) {
  if (!working) return undefined
  let event = currentActivity(events, results)
  if (!event || toolKind(event.tool) !== 'question') return undefined
  let questions = parseQuestions(event.input)
  return questions ? { event, questions } : undefined
}

export function formatElapsed(ms: number) {
  let seconds = Math.max(0, Math.floor(ms / 1000))
  if (seconds < 60) return `${seconds}s`
  let minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes}m ${String(seconds % 60).padStart(2, '0')}s`
  return `${Math.floor(minutes / 60)}h ${String(minutes % 60).padStart(2, '0')}m`
}

export function turnStartedAt(events: SessionEvent[], sentAt: number) {
  let prompted = workingSince(events) ?? 0
  if (sentAt && prompted >= sentAt && prompted - sentAt < 10_000) return sentAt
  return Math.max(prompted, sentAt) || undefined
}

const toolsThatWaitForYou = new Set(['AskUserQuestion', 'ExitPlanMode'])

export function workingSince(events: SessionEvent[]) {
  let answered = new Set<string>()
  for (let index = events.length - 1; index >= 0; index--) {
    let event = events[index]
    if (event.kind === 'user') return Date.parse(event.time)
    if (event.kind === 'tool_result' && event.toolUseId) answered.add(event.toolUseId)
    if (event.kind === 'tool_use' && event.toolUseId && answered.has(event.toolUseId) && toolsThatWaitForYou.has(event.tool ?? '')) {
      let result = events.slice(index + 1).find((later) => later.kind === 'tool_result' && later.toolUseId === event.toolUseId)
      if (result) return Date.parse(result.time)
    }
  }
  return undefined
}

export interface QuestionAnswer {
  selected: number[]
  other: string
}

export type InputStep = { keys: string[] } | { text: string }

export const maxQuestionOptions = 9

export function answerPlan(questions: Question[], answers: QuestionAnswer[]): InputStep[] {
  let steps: InputStep[] = []
  let pushKeys = (keys: string[]) => {
    let last = steps[steps.length - 1]
    if (last && 'keys' in last) last.keys.push(...keys)
    else steps.push({ keys })
  }
  questions.forEach((question, index) => {
    let answer = answers[index] ?? { selected: [], other: '' }
    let other = answer.other.trim()
    if (question.multiSelect) {
      pushKeys([...answer.selected].sort((a, b) => a - b).map((option) => String(option + 1)))
      pushKeys(['Right'])
    } else if (other) {
      pushKeys([String(question.options.length + 1)])
      steps.push({ text: other })
    } else {
      pushKeys([String((answer.selected[0] ?? 0) + 1)])
    }
  })
  if (questions.length > 1 || questions.some((question) => question.multiSelect)) pushKeys(['1'])
  return steps
}

export function answerSummary(questions: Question[], answers: QuestionAnswer[]) {
  return questions.map((question, index) => {
    let answer = answers[index] ?? { selected: [], other: '' }
    let other = answer.other.trim()
    let chosen = [...answer.selected].sort((a, b) => a - b).map((option) => question.options[option]?.label ?? '')
    return { question: question.question, answer: !question.multiSelect && other ? other : chosen.filter(Boolean).join(', ') }
  })
}

export function asksQuestion(prompt: SessionPrompt | undefined) {
  return Boolean(prompt && prompt.options.length > 0 && prompt.title?.startsWith('Ask · ') && prompt.question?.trim())
}

export function promptSignature(prompt: SessionPrompt | undefined) {
  if (!prompt) return ''
  if (prompt.options.length > 0) return [prompt.title ?? '', prompt.question ?? '', ...prompt.options.map((option) => option.label)].join('\n')
  if (prompt.input) return ['input', prompt.title ?? '', prompt.question ?? '', prompt.problem ?? ''].join('\n')
  if (prompt.screen?.length) return ['screen', ...prompt.screen].join('\n')
  return ''
}

export function signInLink(links: string[] | undefined) {
  return links?.find((link) => /[?&]redirect_uri=https?%3A%2F%2F(localhost|127\.0\.0\.1)/i.test(link)) ?? null
}

export function answerComplete(question: Question, answer: QuestionAnswer | undefined) {
  if (!answer) return false
  if (question.multiSelect) return answer.selected.length > 0
  return answer.selected.length > 0 || answer.other.trim().length > 0
}

export interface LoginInput {
  site: string
  reason: string
  url: string
}

export function secretInput(input: string | undefined): { name: string; reason: string } {
  try {
    let parsed = JSON.parse(input ?? '{}') as { name?: unknown; reason?: unknown }
    return { name: String(parsed.name ?? '').trim(), reason: String(parsed.reason ?? '') }
  } catch {
    return { name: '', reason: '' }
  }
}

export function findSecretRequest(requests: SecretRequest[], toolUseId: string | undefined) {
  return toolUseId ? requests.find((request) => request.toolUseId === toolUseId) : undefined
}

export const envNamePattern = /^[A-Za-z_][A-Za-z0-9_]*$/

export function loginInput(input: string | undefined): LoginInput {
  try {
    let parsed = JSON.parse(input ?? '{}') as Partial<LoginInput>
    return { site: String(parsed.site ?? ''), reason: String(parsed.reason ?? ''), url: String(parsed.url ?? '') }
  } catch {
    return { site: '', reason: '', url: '' }
  }
}

export type LoginOutcome = 'signed_in' | 'credentials' | 'declined' | 'failed'

export function movedToBackground(text: string | undefined) {
  return /moved to the background/i.test(text ?? '')
}

export function loginOutcome(text: string | undefined, isError: boolean | undefined): LoginOutcome {
  let value = (text ?? '').toLowerCase()
  if (isError) return 'failed'
  if (/declin|dismiss|cancel/.test(value)) return 'declined'
  if (/fill_secret|saved login|login (is )?ready|credentials/.test(value)) return 'credentials'
  if (/signed in|cookies/.test(value) && !/not signed in|could not|failed/.test(value)) return 'signed_in'
  return 'failed'
}

export function siteName(site: string) {
  let host = site.replace(/^https?:\/\//, '').replace(/^www\./, '').split('/')[0]
  return host || site
}


export function withEarlierEvents(log: EventLog, backlog: SessionEvent[]) {
  let first = log.events[0]
  let cutoff = first ? backlog.findIndex((event) => event.id === first.id) : -1
  if (cutoff <= 0) return null
  let merged = new EventLog()
  for (let event of backlog.slice(0, cutoff)) if (!queueKinds.has(event.kind)) merged.add(event)
  for (let event of log.events) merged.add(event)
  merged.state = { ...log.state, promptIds: merged.state.promptIds, messageIds: merged.state.messageIds, texts: merged.state.texts }
  return merged
}
