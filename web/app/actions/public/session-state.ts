import { deliveryProblem, heldByTerminalDraft, terminalDraftNote, upperFirst } from './routine-format.ts'
import type { Message, MessageFrom, SessionEvent } from './types.ts'

export interface ClaudeQueueItem {
  id: string
  text: string
  from?: MessageFrom
}

export interface TranscriptState {
  turnOpen: boolean
  openedAt: number
  openedByDequeue: boolean
  closedAt: number
  queue: ClaudeQueueItem[]
  promptIds: Set<string>
  messageIds: Set<string>
  dequeuedIds: Set<string>
  texts: Map<string, number>
  textAt: Map<string, number>
  turns: number
  absorbed: number
  removed: number
  unmatched: number
}

export function newTranscriptState(): TranscriptState {
  return { turnOpen: false, openedAt: 0, openedByDequeue: false, closedAt: 0, queue: [], promptIds: new Set(), messageIds: new Set(), dequeuedIds: new Set(), texts: new Map(), textAt: new Map(), turns: 0, absorbed: 0, removed: 0, unmatched: 0 }
}

function sameSender(a: MessageFrom | undefined, b: MessageFrom | undefined) {
  return (a?.kind ?? '') === (b?.kind ?? '') && (a?.sender ?? '') === (b?.sender ?? '')
}

function openTurn(state: TranscriptState, event: SessionEvent) {
  let at = Date.parse(event.time) || 0
  if (!state.turnOpen) {
    state.turns++
    state.openedAt = at
    state.openedByDequeue = event.kind === 'dequeued'
  } else if (state.openedByDequeue && event.kind !== 'dequeued') {
    state.openedAt = Math.min(state.openedAt, at)
    state.openedByDequeue = false
  }
  state.turnOpen = true
}

function closeTurn(state: TranscriptState, event: SessionEvent) {
  state.turnOpen = false
  state.closedAt = Date.parse(event.time) || 0
}

function endsTheOpenTurn(state: TranscriptState, event: SessionEvent) {
  let at = Date.parse(event.time)
  return !Number.isFinite(at) || at >= state.openedAt || state.openedByDequeue
}

export function reduceTranscript(state: TranscriptState, event: SessionEvent) {
  switch (event.kind) {
    case 'queued':
      state.queue.push({ id: event.id, text: event.text ?? '', from: event.from })
      return state
    case 'dequeued':
      if (state.queue.length === 0) state.unmatched++
      let taken = state.queue.shift()
      if (taken?.from?.messageId) state.dequeuedIds.add(taken.from.messageId)
      openTurn(state, event)
      return state
    case 'unqueued': {
      let index = state.queue.findIndex((item) => item.text === (event.text ?? '') && sameSender(item.from, event.from))
      if (index < 0) {
        state.unmatched++
        return state
      }
      state.queue.splice(index, 1)
      if (event.reason === 'absorbed_mid_turn') state.absorbed++
      else state.removed++
      return state
    }
    case 'turn_end':
      if (endsTheOpenTurn(state, event)) closeTurn(state, event)
      return state
    case 'notice':
      if (event.text === 'Interrupted') closeTurn(state, event)
      return state
    case 'assistant':
    case 'tool_use':
    case 'tool_result':
      openTurn(state, event)
      return state
    case 'user': {
      if (event.promptId) state.promptIds.add(event.promptId)
      if (event.from?.messageId) state.messageIds.add(event.from.messageId)
      let text = event.text?.trim()
      if (text) state.texts.set(text, (state.texts.get(text) ?? 0) + 1)
      if (text) state.textAt.set(text, Math.max(state.textAt.get(text) ?? 0, Date.parse(event.time) || 0))
      if (!event.command) openTurn(state, event)
      return state
    }
  }
  return state
}

export function terminalQueue(state: TranscriptState) {
  return state.queue.filter((item) => item.text.trim() && !item.from)
}

export function textSeen(state: TranscriptState, text: string) {
  return state.texts.get(text.trim()) ?? 0
}

export interface LocalSend {
  key: string
  text: string
  failed?: string
  interrupt?: boolean
  seenBefore: number
}

export interface Live {
  sandboxRunning: boolean
  sandboxName: string
  claudeRunning: boolean
  question: boolean
  permission: boolean
  transcriptLoaded: boolean
  paused?: boolean
  askingBeforeStart?: boolean
  launching?: boolean
}

export type MessageState =
  | { kind: 'up_next'; reason: string }
  | { kind: 'sending'; detail?: string }
  | { kind: 'sent' }
  | { kind: 'not_sent'; reason: string }

export const sendsWhenDone = 'Sends when Claude finishes'
export const pausedDetail = 'paused after you stopped Claude'
export const pausedReason = 'Paused after you stopped Claude'
const sentShownForMs = 30_000

function isSlashCommand(text: string) {
  return /^\/[\w:.-]+(\s|$)/.test(text.trim())
}

export function reachedTranscript(state: TranscriptState, message: Message, local?: LocalSend) {
  if (message.promptId && state.promptIds.has(message.promptId)) return true
  if (state.messageIds.has(message.id)) return true
  if (local && textSeen(state, local.text) > local.seenBefore) return true
  return isSlashCommand(message.text) && (message.status === 'delivered' || message.status === 'answered')
}

export function upNextReason(state: TranscriptState, live: Live, message: Message | undefined, ahead: boolean) {
  let problem = message ? deliveryProblem(message) : ''
  if (problem) return problem
  if (!live.sandboxRunning) return `Starting ${live.sandboxName}`
  if (live.askingBeforeStart) return "Waiting for your answer to Claude’s question"
  let detail = message?.stateDetail ?? ''
  if (/^(starting|waiting for) /i.test(detail) && detail !== 'waiting for the terminal draft') return upperFirst(detail)
  if (!live.claudeRunning) return 'Starting Claude'
  if (message?.stateDetail === pausedDetail || (live.paused && message?.kind === 'person')) return pausedReason
  if (live.question) return "Waiting for your answer to Claude’s question"
  if (live.permission) return 'Claude is waiting for permission'
  if (message && heldByTerminalDraft(message)) return terminalDraftNote
  if (state.turnOpen) return message?.mode === 'interrupt' && message.stateDetail !== heldUntilTurnEnds ? interrupting : sendsWhenDone
  if (ahead) return 'After the message being sent'
  return ''
}

export const waitingToSend = 'Waiting to send'
export const sendingNow = 'Sending'
export const interrupting = 'Interrupting Claude'
const heldUntilTurnEnds = 'Claude is working'

export function serverWaitingReason(message: Message) {
  let detail = message.stateDetail?.trim() ?? ''
  if (!detail || detail === pausedDetail) return detail ? pausedReason : ''
  if (detail === 'Claude is working') return sendsWhenDone
  if (heldByTerminalDraft(message)) return terminalDraftNote
  return upperFirst(detail)
}

function seenIdle(state: TranscriptState, live: Live) {
  return live.transcriptLoaded && !state.turnOpen
}

function notSentReason(message: Message) {
  if (message.status === 'expired') return 'Not delivered within 24 hours'
  return message.error ? upperFirst(message.error) : 'Could not be delivered'
}

export function messageState(input: { state: TranscriptState; live: Live; message?: Message; local?: LocalSend; ahead: boolean; pressed?: string; seenWhenPressed?: number; onlyOneWithItsText?: boolean; now: number }): MessageState | null {
  let { state, live, message, local, ahead, pressed, seenWhenPressed, now } = input
  if (pressed && message?.status === 'pending' && seenWhenPressed !== undefined && textSeen(state, message.text) > seenWhenPressed) return { kind: 'sent' }
  if (pressed && (!message || message.status === 'pending')) return pressed === sendingNow ? { kind: 'sending' } : { kind: 'up_next', reason: pressed }
  if (!message) {
    if (local?.failed) return { kind: 'not_sent', reason: local.failed }
    if (local?.interrupt) return { kind: 'sending' }
    let reason = upNextReason(state, live, undefined, ahead)
    if (reason) return { kind: 'up_next', reason }
    return seenIdle(state, live) ? { kind: 'sending' } : { kind: 'up_next', reason: waitingToSend }
  }
  switch (message.status) {
    case 'pending': {
      if (state.turnOpen && joinedTheOpenTurn(state, message, local)) return { kind: 'sent' }
      if (input.onlyOneWithItsText && !local && !isSlashCommand(message.text) && textArrivedSince(state, message.text, Date.parse(message.createdAt))) return { kind: 'sent' }
      if (state.dequeuedIds.has(message.id)) return { kind: 'sending' }
      let reason = upNextReason(state, live, message, ahead)
      if (reason) return { kind: 'up_next', reason }
      if (local && seenIdle(state, live)) return { kind: 'sending' }
      let waiting = serverWaitingReason(message)
      if (waiting) return { kind: 'up_next', reason: waiting }
      return live.transcriptLoaded ? { kind: 'sending' } : { kind: 'up_next', reason: waitingToSend }
    }
    case 'delivering':
      return { kind: 'sending' }
    case 'delivered':
    case 'answered': {
      let at = Date.parse(message.deliveredAt ?? '')
      if ((live.askingBeforeStart || live.launching) && message.route === 'argument') return { kind: 'sent' }
      if (!live.transcriptLoaded && !local) return { kind: 'sent' }
      if (reachedTranscript(state, message, local) || (Number.isFinite(at) && now - at > sentShownForMs)) return { kind: 'sent' }
      return { kind: 'sending' }
    }
    case 'failed':
      if (textArrivedSince(state, message.text, Date.parse(message.createdAt))) return { kind: 'sent' }
      return { kind: 'not_sent', reason: notSentReason(message) }
    case 'expired':
      return { kind: 'not_sent', reason: notSentReason(message) }
  }
  return null
}

export interface TrayItem {
  key: string
  text: string
  reason: string
  tag?: string
  messageId?: string
  saving?: boolean
  failed?: string
  local?: LocalSend
}

export interface SendingItem {
  key: string
  text: string
  failed?: string
  messageId?: string
  local?: LocalSend
  batch?: string
  members: number
  since?: number
  typed?: boolean
}

export interface SessionPage {
  tray: TrayItem[]
  sending: SendingItem[]
  heading: string
  sendingKeys: Set<string>
}

const sourceTags: Record<string, string> = { api: 'API', cli: 'CLI' }

export function messageTag(message: Message) {
  if (message.kind === 'routine') return message.reminder ? 'reminder' : 'routine'
  if (message.kind === 'slack') return 'Slack'
  if (message.kind === 'api') return 'API'
  return sourceTags[message.source]
}

export function sessionPage(input: {
  state: TranscriptState
  live: Live
  messages: Message[]
  locals: LocalSend[]
  dismissed: Set<string>
  sendingBefore?: Set<string>
  pressed?: Map<string, string>
  seenWhenPressed?: Map<string, number>
  now: number
}): SessionPage {
  let { state, live, locals, dismissed, now } = input
  let messages = input.messages.map(settledStatus)
  let pressed = input.pressed ?? new Map<string, string>()
  let seenWhenPressed = input.seenWhenPressed ?? new Map<string, number>()
  let sendingBefore = input.sendingBefore ?? new Set<string>()
  let sendingKeys = new Set<string>()
  let tray: TrayItem[] = []
  let sending: SendingItem[] = []
  let byKey = new Map<string, Message>()
  for (let message of messages) if (message.idempotencyKey) byKey.set(message.idempotencyKey, message)
  let claimed = new Set<string>()
  let ahead = messages.some((message) => message.status === 'delivering')
  let confirmed = new Set<Message['status']>(['delivering', 'delivered', 'answered'])

  let entries: { message?: Message; local?: LocalSend; key: string; text: string }[] = []
  for (let local of locals) {
    let message = byKey.get(local.key)
    if (message) claimed.add(message.id)
    entries.push({ message, local, key: local.key, text: local.text })
  }
  for (let message of messages) if (!claimed.has(message.id)) entries.push({ message, key: message.id, text: message.text })
  entries = entries
    .map((entry, index) => ({ entry, index }))
    .sort((a, b) => deliveryOrder(a.entry.message, b.entry.message) || a.index - b.index)
    .map(({ entry }) => entry)

  let textCounts = new Map<string, number>()
  for (let message of messages) {
    if (message.status === 'cancelled' || message.status === 'failed' || message.status === 'expired') continue
    let text = message.text.trim()
    textCounts.set(text, (textCounts.get(text) ?? 0) + 1)
  }

  let aheadIsGuessedBatch = false
  let takenBatch = messages.findLast((message) => message.kind === 'person' && message.promptId && message.deliveredAt && message.status !== 'pending' && confirmed.has(message.status) && !isSlashCommand(message.text) && now - Date.parse(message.deliveredAt) < sentShownForMs)
  let takenArrived = takenBatch ? reachedTranscript(state, takenBatch) : false
  let takenWith = (message: Message | undefined, text: string) => Boolean(takenBatch && joinsBatch(text, message, undefined, Date.parse(takenBatch.deliveredAt ?? '')))

  for (let entry of entries) {
    let { message, local } = entry
    if (message && dismissed.has(message.id)) continue
    if (message && !local && (message.status === 'failed' || message.status === 'expired') && message.kind !== 'person') continue
    let batchable = joinsBatch(entry.text, message, local, state.closedAt)
    let waitsBehind = ahead && !(aheadIsGuessedBatch && batchable)
    let shown: MessageState | null = messageState({ state, live, message, local, ahead: waitsBehind && message?.status !== 'delivering', pressed: pressed.get(entry.key) ?? (message ? pressed.get(message.id) : undefined), seenWhenPressed: seenWhenPressed.get(entry.key) ?? (message ? seenWhenPressed.get(message.id) : undefined), onlyOneWithItsText: message ? textCounts.get(message.text.trim()) === 1 : false, now })
    if (!shown || shown.kind === 'sent') continue
    let inTaken = takenWith(message, entry.text)
    if (inTaken && takenArrived) {
      if (arrivedInPrompt(state, entry.text, message ? Date.parse(message.createdAt) : NaN)) continue
      inTaken = false
    }
    let joinsTaken = shown.kind === 'up_next' && inTaken
    if (joinsTaken || (shown.kind === 'up_next' && sendingBefore.has(entry.key))) shown = { kind: 'sending' }
    if (message && confirmed.has(message.status)) sendingKeys.add(entry.key)
    if (shown.kind === 'sending' && !(message && confirmed.has(message.status))) {
      aheadIsGuessedBatch = (ahead ? aheadIsGuessedBatch : true) && batchable
      ahead = true
    }
    let base = { key: entry.key, text: entry.text, messageId: message?.id, local }
    if (shown.kind === 'up_next') tray.push({ ...base, reason: shown.reason, tag: message ? messageTag(message) : undefined, saving: !message })
    else if (shown.kind === 'sending') addSending(sending, { ...base, members: 1, batch: inTaken ? batchOf(takenBatch) : batchOf(message), since: message ? Date.parse(message.createdAt) : undefined, typed: Boolean(message && (inTaken || message.status !== 'pending')) })
    else if (local && !(state.turnOpen && !local.interrupt)) sending.push({ ...base, failed: shown.reason, members: 1 })
    else {
      tray.push({ ...base, reason: shown.reason, tag: message ? messageTag(message) : undefined, failed: shown.reason })
    }
  }
  sending = sending.filter((item) => !arrivedAsText(state, item))
  tray.unshift(...terminalQueue(state).map((item) => ({ key: item.id, text: item.text, reason: sendsWhenDone, tag: 'terminal' })))
  let heading = tray.find((item) => !item.failed)?.reason ?? 'Not sent'
  return { tray, sending, heading, sendingKeys }
}

export function probing(message: Message) {
  if (message.status !== 'delivering') return false
  let detail = message.stateDetail?.trim() ?? ''
  return detail === 'Claude is working' || detail === pausedDetail || /^(starting|waiting for) /i.test(detail) || / is (stopped|stopping|moving|pending|creating|starting)$/.test(detail)
}

function settledStatus(message: Message): Message {
  return probing(message) ? { ...message, status: 'pending' } : message
}

export function deliveryOrder(a: Message | undefined, b: Message | undefined) {
  let rank = (m: Message | undefined) => [-(m?.priority ?? 0), m && m.kind !== 'person' ? 1 : 0, m ? m.seq : Infinity]
  let [x, y] = [rank(a), rank(b)]
  for (let i = 0; i < x.length; i++) if (x[i] !== y[i]) return x[i] < y[i] ? -1 : 1
  return 0
}

function joinsBatch(text: string, message: Message | undefined, local: LocalSend | undefined, heldUntil: number) {
  if (local?.interrupt || message?.mode === 'interrupt') return false
  if (!message || message.kind !== 'person' || message.status !== 'pending') return false
  return Date.parse(message.createdAt) < heldUntil && !isSlashCommand(text)
}

function batchOf(message: Message | undefined) {
  if (message && isSlashCommand(message.text)) return undefined
  if (message?.promptId) return `prompt:${message.promptId}`
  if (message?.status === 'delivering') return 'delivering'
  if (message && message.status !== 'pending') return undefined
  return 'outgoing'
}

const clockSkewMs = 10_000

function joinedTheOpenTurn(state: TranscriptState, message: Message, local: LocalSend | undefined) {
  if (isSlashCommand(message.text)) return false
  if (local && textSeen(state, local.text) > local.seenBefore) return true
  let wanted = message.text.trim()
  let since = Date.parse(message.createdAt) - clockSkewMs
  if (!wanted || !Number.isFinite(since)) return false
  for (let [seen, at] of state.textAt) {
    if (at >= since && seen !== wanted && seen.split('\n\n').some((part) => part.trim() === wanted)) return true
  }
  return false
}

function arrivedAsText(state: TranscriptState, item: SendingItem) {
  if (!item.typed || item.failed || item.since === undefined) return false
  return textArrivedSince(state, item.text, item.since)
}

function arrivedInPrompt(state: TranscriptState, text: string, since: number) {
  let wanted = text.trim()
  if (!wanted || !Number.isFinite(since)) return true
  for (let [seen, at] of state.textAt) {
    if (at >= since - clockSkewMs && (seen === wanted || seen.split('\n\n').some((part) => part.trim() === wanted))) return true
  }
  return false
}

function textArrivedSince(state: TranscriptState, text: string, since: number) {
  if (!Number.isFinite(since)) return false
  let at = state.textAt.get(text.trim())
  return at !== undefined && at >= since - clockSkewMs
}

function addSending(sending: SendingItem[], item: SendingItem) {
  let last = sending[sending.length - 1]
  if (last && !last.failed && item.batch && last.batch === item.batch) {
    sending[sending.length - 1] = { ...last, text: `${last.text}\n\n${item.text}`, members: last.members + 1, since: Math.min(last.since ?? Infinity, item.since ?? Infinity), typed: Boolean(last.typed && item.typed) }
    return
  }
  sending.push(item)
}

const statusRank: Record<Message['status'], number> = {
  pending: 0,
  delivering: 0,
  delivered: 1,
  answered: 2,
  cancelled: 3,
  expired: 3,
  failed: 3,
}

export function mergeMessage(messages: Message[], incoming: Message) {
  let existing = messages.find((message) => message.id === incoming.id)
  if (existing && statusRank[existing.status] > statusRank[incoming.status]) return messages
  return [...messages.filter((message) => message.id !== incoming.id), incoming].sort((a, b) => a.seq - b.seq)
}

export function trayCount(page: SessionPage) {
  return page.tray.filter((item) => item.tag !== 'terminal' && !item.failed).length
}

export function interruptLabel(live: Live, page: SessionPage) {
  if (live.question) return 'Send instead of answering'
  if (page.tray.some((item) => item.reason === pausedReason)) return 'Send now'
  return 'Interrupt and send'
}

export function editable(item: TrayItem) {
  return item.tag !== 'terminal' && (Boolean(item.failed) || Boolean(item.messageId) || Boolean(item.saving))
}

export function interruptible(page: SessionPage, state: TranscriptState, live: Live) {
  if (!live.sandboxRunning || !live.claudeRunning || live.askingBeforeStart) return false
  let held = state.turnOpen || live.question || live.permission || page.tray.some((item) => item.reason === pausedReason)
  return held && page.tray.some((item) => !item.failed && (item.messageId || item.saving) && item.tag !== 'terminal')
}

export function withEditedText(draft: string, text: string) {
  return draft.trim() ? `${draft.replace(/\s+$/, '')}\n\n${text}` : text
}
