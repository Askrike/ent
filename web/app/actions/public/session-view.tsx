import { clientEntry, navigate, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { ApiError, api, errorMessage } from './api.ts'
import { ConnectAppCard } from './app-card.tsx'
import { appTool, loadAppNames, reloadAppNames, strayCardDelayMs, strayConnectEvents } from './app-catalog.ts'
import { SecretCard } from './secret-card.tsx'
import { Icon } from './icons.tsx'
import { SentAttachments } from './attachments.tsx'
import { parseMarkdown, type Block } from './markdown.ts'
import { replaceUrl } from './replace-url.ts'
import { Composer } from './session-composer.tsx'
import { PayCards } from './pay-card.tsx'
import { ImageStrip, LightboxHost, setImageBase } from './session-images.tsx'
import {
  EventLog,
  byUpdated,
  continuesFrom,
  currentActivity,
  formatElapsed,
  turnStartedAt,
  groupTranscript,
  pendingQuestion,
  sessionHref,
  sessionState,
  sessionTitle,
  titledByPrompt,
  splitAttachments,
  shortenPath,
  splitPathTail,
  toolKind,
  toolPhrase,
  proposedPlan,
  withEarlierEvents,
} from './session-format.ts'
import { cancelMessage, changeModel, fetchPrompt, listMessages, markOpened, markRead, newIdempotencyKey, resendMessage, sendMessage, sendWaitingNow } from './session-input.ts'
import { interrupting, interruptLabel, interruptible, mergeMessage, sendingNow, sessionPage, textSeen, trayCount, type LocalSend, type TrayItem } from './session-state.ts'
import { recordSessionOpen } from './recent-sessions.ts'
import { subscribe, watchLiveState } from './live.ts'
import { fromLabel, heldByTerminalDraft, routineHref, routineToolKind, waitingMessages } from './routine-format.ts'
import { seedRoutineList } from './known-routines.ts'
import { RoutineToolCard, SessionRoutines, UpNext } from './session-mailbox.tsx'
import { sessionMoved } from './slash-commands.ts'
import { slackOriginHref, slackOriginLabel } from './slack-format.ts'
import { clearTitlePart, replaceInTitle, setTitlePart } from './page-title.ts'
import { Markdown } from './session-markdown.tsx'
import { modelFamily, modelLabel, modelOptions, modelVersion, subagentLabel } from './session-models.ts'
import { pollWhileVisible } from './poll.ts'
import { watchAllSessions } from './all-sessions.ts'
import { childrenOf, parentOf } from './session-family.ts'
import { ResumeDialog } from './resume-dialog.tsx'
import { SessionStatus, runSessionAction, type SessionAction } from './session-parts.tsx'
import { EngineSwitch } from './engine.tsx'
import { reportSessionChange } from './shell-parts.tsx'
import { ShareDialog } from './session-share.tsx'
import { SessionTerminal } from './session-terminal.tsx'
import { sessionEventsUrl, streamSessionEvents, type StreamState } from './session-stream.ts'
import { AnsweredCard, PlanCard, PromptBanner, ResultCard, ToolGroup } from './session-tools.tsx'
import { LoginToolCard } from './login-card.tsx'
import type { AppRequest, AppsList, ClaudeSession, Message, Origin, Routine, SandboxState, SessionEvent } from './types.ts'
import { historyEntryKey, loadedByBackOrForward, readingPosition, rememberReadingPosition } from './reading-position.ts'
import { toast } from './toast.ts'
import { ConfirmDialog, CopyButton, Spinner } from './ui.tsx'
import { leaveDocument } from './quiet-back.ts'

const bottomSlack = 96
const headerScrollDepth = 140
const navigationScrollSettleMs = 700
const sessionPagePath = /^\/sandboxes\/[^/]+\/sessions\/[^/]+\/?$/
const archiveHint = 'Stop Claude and hide this session from the list. Sending a message brings it back.'
const resolvingMaxMs = 6000
export const backlogSettleMs = 300
const sendHoldsBottomMs = 1000
export const backlogPatienceMs = 2000
const cardTools = new Set(['login', 'connect', 'secret'])
const streamDotGraceMs = 1500
const earlierTail = 2000
const anchorHoldMs = 3000
const barHideDelayMs = 900
const settleWindowMs = 15000
const recentTranscriptLimit = 8
const recentTranscripts = new Map<string, EventLog>()
const sentBubbleMemoryMs = 30_000
const localSaveWaitMs = 5000
const sentBubbles = new Map<string, number>()

const claudeAsksDetail = 'input needed'

function rememberSentBubble(text: string) {
  sentBubbles.set(text.trim(), Date.now())
}

function replacesSentBubble(text: string) {
  let shownAt = sentBubbles.get(text.trim())
  if (shownAt === undefined) return false
  sentBubbles.delete(text.trim())
  return Date.now() - shownAt < sentBubbleMemoryMs
}

function recentTranscript(key: string, log = recentTranscripts.get(key) ?? new EventLog()) {
  recentTranscripts.delete(key)
  recentTranscripts.set(key, log)
  for (let oldest of recentTranscripts.keys()) {
    if (recentTranscripts.size <= recentTranscriptLimit) break
    recentTranscripts.delete(oldest)
  }
  return log
}

const dismissedKey = 'ent-dismissed-messages'

function readDismissed() {
  try {
    return new Set<string>(JSON.parse(sessionStorage.getItem(dismissedKey) ?? '[]'))
  } catch {
    return new Set<string>()
  }
}

function writeDismissed(ids: Set<string>) {
  try {
    sessionStorage.setItem(dismissedKey, JSON.stringify([...ids].slice(-200)))
  } catch {}
}

function unsentKey(sessionId: string) {
  return `ent-unsent:${sessionId}`
}

function readUnsent(sessionId: string): LocalSend[] {
  try {
    let saved: unknown = JSON.parse(sessionStorage.getItem(unsentKey(sessionId)) ?? '[]')
    if (!Array.isArray(saved)) return []
    return saved.filter((local): local is LocalSend => typeof local?.key === 'string' && typeof local?.text === 'string' && typeof local?.failed === 'string')
  } catch {
    return []
  }
}

function writeUnsent(sessionId: string, locals: LocalSend[]) {
  let unsent = locals.filter((local) => local.failed).map(({ key, text, failed, seenBefore }) => ({ key, text, failed, seenBefore }))
  let json = JSON.stringify(unsent)
  try {
    if (unsent.length > 0) {
      if (sessionStorage.getItem(unsentKey(sessionId)) !== json) sessionStorage.setItem(unsentKey(sessionId), json)
    } else sessionStorage.removeItem(unsentKey(sessionId))
  } catch {}
}

export const SessionView = clientEntry(
  import.meta.url,
  function SessionView(handle: Handle<{ session: ClaudeSession; relatives?: ClaudeSession[]; routines?: Routine[]; zone?: string; sandboxId: string; sandboxName: string; sandboxState?: SandboxState; access?: 'view' | 'use'; owner?: string; messages?: Message[] }>) {
    let session = handle.props.session
    let titleShown = { id: session.id, title: sessionTitle(session).slice(0, 80) }
    let sandboxState: SandboxState = handle.props.sandboxState ?? 'running'
    let sandboxRunning = sandboxState === 'running'
    let listener: AbortController | null = null
    let chosenModel: { sessionId: string; model: string; from: string; at: number } | null = null
    let log = new EventLog()
    let expanded = new Set<string>()
    let appRequests = new Map<string, AppRequest>()
    let appRequestSeen = new Map<string, number>()
    let locals: LocalSend[] = []
    let messages: Message[] = []
    let dismissed = new Set<string>()
    let sendingKeys = new Set<string>()
    let pressed = new Map<string, string>()
    let seenWhenPressed = new Map<string, number>()
    let withdrawing = new Set<string>()
    let pausedLocally = false
    let stoppedAt = 0
    let editing: { text: string; at: number } | undefined
    let streamState: StreamState = 'connecting'
    let dotConnecting = false
    let browserOffline = false
    let earlier: '' | 'available' | 'loading' | 'cut' = ''
    let heldAnchor: { fromBottom: number; until: number } | null = null
    let dotTimer: ReturnType<typeof setTimeout> | undefined
    let streamProblem = ''
    let shownStarting = false
    let backlogLoaded = false
    let backlogSettled = false
    let backlogOverdue = false
    let restoredKeys = new Set<string>()
    let settleTimer: ReturnType<typeof setTimeout> | undefined
    let patienceTimer: ReturnType<typeof setTimeout> | undefined
    let stuck = true
    let holdBottomUntil = 0
    let unseen = 0
    let renderQueued = false
    let connection: AbortController | null = null
    let connectedTo = ''
    let confirmingOverlap = false
    let readTimer: ReturnType<typeof setTimeout> | undefined
    let scrolledPast = false
    let leaving = false
    let lastScrollY = 0
    let navigating = false
    let traversedTo = ''
    let connectedOnce = false
    let restoringTo: number | undefined
    let resolvingSince = 0
    let bannerAsks: boolean | undefined
    let promptAnswered = false
    let turnSentAt = 0
    let freshFrom = 0
    let lastToggle: Element | null = null
    let restored: { text: string; at: number } | undefined
    let followed = ''
    let allSessions: ClaudeSession[] = handle.props.relatives ?? []

    async function pickUpRestoredDraft() {
      try {
        let screen = await fetchPrompt({ sandboxId: handle.props.sandboxId, sessionId: session.id })
        let draft = screen.draft?.trim()
        if (!draft || !log.userPrompts().includes(draft)) return
        restored = { text: draft, at: Date.now() }
        toast.success('Your message is back in the box', 'Edit it and send it again, or clear it.')
        scheduleRender()
      } catch {}
    }

    function followMovedSession(fresh: ClaudeSession, sessions: ClaudeSession[]) {
      let next = sessionMoved({ id: fresh.id, running: fresh.running, archived: fresh.archived, startedAt: fresh.startedAt, tmux: fresh.tmux || session.tmux }, sessions)
      if (!next || next === followed) return
      followed = next
      toast.success('Claude moved to a new session', 'Following it here.')
      leaveDocument(`/sandboxes/${encodeURIComponent(currentSandboxName())}/sessions/${encodeURIComponent(next)}`)
    }

    function isAtBottom() {
      return window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - bottomSlack
    }

    function typingInComposer() {
      return document.activeElement instanceof HTMLTextAreaElement && document.activeElement.closest('.transcript-dock') !== null
    }

    function scrollToBottom(behavior: ScrollBehavior = 'auto') {
      if (leaving) return
      window.scrollTo({ top: Math.max(0, document.documentElement.scrollHeight - window.innerHeight), behavior })
    }

    function isPastHeader() {
      return window.scrollY > headerScrollDepth
    }

    function arrivedByTraversal(entry: string) {
      if (traversedTo) return traversedTo === entry
      if (connectedOnce) return false
      if (typeof navigation !== 'undefined' && navigation.transition) return navigation.transition.navigationType === 'traverse'
      return loadedByBackOrForward()
    }

    function rememberWhereReading() {
      if (!connectedTo || restoringTo !== undefined) return
      rememberReadingPosition(historyEntryKey(), stuck ? null : window.scrollY)
    }

    function restoreReadingPosition() {
      if (restoringTo === undefined || leaving) return
      let reachable = document.documentElement.scrollHeight - window.innerHeight
      window.scrollTo({ top: Math.min(restoringTo, Math.max(0, reachable)), behavior: 'instant' })
      lastScrollY = window.scrollY
      if (backlogSettled && !navigating) restoringTo = undefined
    }

    function stopRestoring() {
      restoringTo = undefined
    }

    let barHideTimer: ReturnType<typeof setTimeout> | undefined

    function barChanges(past: boolean) {
      if (past) {
        clearTimeout(barHideTimer)
        barHideTimer = undefined
        return !scrolledPast
      }
      if (!scrolledPast || barHideTimer) return false
      barHideTimer = setTimeout(() => {
        barHideTimer = undefined
        if (isPastHeader() || !scrolledPast) return
        scrolledPast = false
        handle.update()
      }, barHideDelayMs)
      return false
    }

    function scrollToBottomWithBar() {
      scrollToBottom()
      if (!barChanges(isPastHeader())) return
      scrolledPast = true
      handle.update()
    }

    function scheduleRender() {
      if (renderQueued) return
      renderQueued = true
      requestAnimationFrame(() => {
        renderQueued = false
        handle.update()
        if (stuck) handle.queueTask(scrollToBottomWithBar)
        else if (restoringTo !== undefined) handle.queueTask(restoreReadingPosition)
      })
    }

    let renamedTo = ''

    function currentSandboxName() {
      return renamedTo || handle.props.sandboxName
    }

    function followRename(name: string) {
      if (!name || name === currentSandboxName()) return
      let previous = `/sandboxes/${encodeURIComponent(currentSandboxName())}/`
      renamedTo = name
      if (location.pathname.startsWith(previous)) {
        replaceUrl(`/sandboxes/${encodeURIComponent(name)}/${location.pathname.slice(previous.length)}${location.search}${location.hash}`)
      }
      scheduleRender()
    }

    function ownsMessage(message: Message) {
      return message.sandboxId === handle.props.sandboxId && (message.claudeId === session.id || Boolean(session.key && message.sessionKey === session.key))
    }

    async function loadMessages(signal: AbortSignal) {
      try {
        let fresh = await listMessages({ sandboxId: handle.props.sandboxId, sessionId: session.id }, signal)
        if (signal.aborted) return
        messages = fresh.reduce((list, message) => mergeMessage(list, message), messages)
        scheduleRender()
      } catch {}
    }

    function forgetLocal(key: string) {
      locals = locals.filter((local) => local.key !== key)
    }

    function dismiss(messageId: string | undefined) {
      if (!messageId) return
      dismissed.add(messageId)
      writeDismissed(dismissed)
    }

    function putBackInComposer(text: string) {
      editing = { text, at: Date.now() }
    }

    async function withdraw(item: TrayItem, action: 'edit' | 'remove') {
      if (item.local) forgetLocal(item.local.key)
      if (item.failed || !item.messageId) {
        dismiss(item.messageId)
        if (action === 'edit') putBackInComposer(item.text)
        handle.update()
        return
      }
      let id = item.messageId
      withdrawing.add(id)
      if (action === 'edit') putBackInComposer(item.text)
      handle.update()
      try {
        await cancelMessage(target(), id)
        messages = messages.map((message) => (message.id === id ? { ...message, status: 'cancelled' } : message))
      } catch (error) {
        if (error instanceof ApiError && error.status === 410) {
          messages = messages.map((message) => (message.id === id ? { ...message, status: 'cancelled' } : message))
        } else if (tooLate(error)) {
          pressed.set(id, sendingNow)
          toast.error('Claude already has it', action === 'edit' ? 'It went to Claude before you pressed Edit. Its text is still in the box if you want to send it again.' : 'It went to Claude before you pressed Remove.')
        } else {
          toast.error(action === 'edit' ? 'Could not edit the message' : 'Could not remove the message', errorMessage(error))
        }
        if (!(error instanceof ApiError && error.status === 410) && connection) loadMessages(connection.signal)
      } finally {
        withdrawing.delete(id)
      }
      scheduleRender()
    }

    function editItem(item: TrayItem) {
      return withdraw(item, 'edit')
    }

    function removeItem(item: TrayItem) {
      return withdraw(item, 'remove')
    }

    async function retryItem(item: { text: string; messageId?: string; local?: LocalSend }) {
      let key = newIdempotencyKey()
      dismiss(item.messageId)
      if (item.local) forgetLocal(item.local.key)
      locals.push({ key, text: item.text, seenBefore: textSeen(log.state, item.text) })
      scheduleRender()
      try {
        let sent = item.messageId && !item.local ? await resendMessage(target(), item.messageId, key) : await sendMessage(target(), item.text, 'queue', key)
        if (sent) messages = mergeMessage(messages, sent)
      } catch (error) {
        let local = locals.find((candidate) => candidate.key === key)
        if (local) local.failed = errorMessage(error)
      }
      scheduleRender()
    }

    function pressAll(reason: string) {
      for (let message of messages) {
        if (message.status !== 'pending' || message.kind !== 'person') continue
        pressed.set(message.id, reason)
        seenWhenPressed.set(message.id, textSeen(log.state, message.text))
      }
      for (let local of locals) pressed.set(local.key, reason)
    }

    async function localsSaved() {
      let until = Date.now() + localSaveWaitMs
      while (Date.now() < until && locals.some((local) => !local.failed && !messages.some((message) => message.idempotencyKey === local.key))) {
        await new Promise((resolve) => setTimeout(resolve, 50))
      }
    }

    async function interruptAndSend() {
      await localsSaved()
      let reason = log.state.turnOpen && !pausedNow() ? interrupting : sendingNow
      let before = new Map(pressed)
      pressAll(reason)
      pausedLocally = false
      handle.update()
      try {
        let hurried = await sendWaitingNow(target())
        for (let message of hurried) messages = mergeMessage(messages, message)
        turnSentAt = Date.now()
      } catch (error) {
        pressed = before
        toast.error('Could not interrupt Claude', errorMessage(error))
      }
      scheduleRender()
    }

    function pausedNow() {
      return Boolean(session.paused) || pausedLocally
    }

    function target() {
      return { sandboxId: handle.props.sandboxId, sessionId: session.id }
    }

    function showEarlier() {
      if (earlier !== 'available' || !connection) return
      earlier = 'loading'
      scheduleRender()
      let fetching = new AbortController()
      connection.signal.addEventListener('abort', () => fetching.abort())
      let collected: SessionEvent[] = []
      let more = false
      streamSessionEvents(
        sessionEventsUrl(handle.props.sandboxId, session.id, earlierTail),
        {
          onEvent(event) {
            collected.push(event)
          },
          onEarlier() {
            more = true
          },
          onState() {},
          onReady() {
            fetching.abort()
            prependEarlier(collected, more)
          },
        },
        fetching.signal,
      )
    }

    function prependEarlier(events: SessionEvent[], more: boolean) {
      earlier = more ? 'cut' : ''
      let merged = withEarlierEvents(log, events)
      if (merged) log = recentTranscript(connectedTo, merged)
      log.earlierLoaded = true
      log.olderCut = more
      heldAnchor = { fromBottom: document.documentElement.scrollHeight - window.scrollY, until: performance.now() + anchorHoldMs }
      stuck = false
      handle.update()
      handle.queueTask(keepAnchorInPlace)
    }

    function keepToastsAboveDock() {
      let dock = document.querySelector('.transcript-dock')
      if (!dock) return
      let box = dock.getBoundingClientRect()
      let docked = box.bottom > window.innerHeight - dock.clientHeight
      document.documentElement.style.setProperty('--dock-clearance', `${docked ? Math.max(0, Math.round(window.innerHeight - box.top)) : 0}px`)
    }

    function keepAnchorInPlace() {
      if (!heldAnchor || leaving) return
      if (performance.now() > heldAnchor.until) {
        heldAnchor = null
        return
      }
      let target = document.documentElement.scrollHeight - heldAnchor.fromBottom
      if (Math.abs(target - window.scrollY) >= 1) window.scrollTo({ top: target, behavior: 'instant' })
    }

    function earlierMessages() {
      if (!earlier) return null
      return (
        <div key="earlier" class="transcript-notice transcript-earlier">
          {earlier === 'cut' ? (
            'Older messages are not shown'
          ) : (
            <button type="button" class="btn btn-ghost btn-sm" disabled={earlier === 'loading'} mix={on('click', showEarlier)}>
              {earlier === 'loading' ? 'Loading earlier messages…' : 'Show earlier messages'}
            </button>
          )}
        </div>
      )
    }

    function showStreamDot(state: StreamState) {
      if (state === 'live') {
        clearTimeout(dotTimer)
        dotTimer = undefined
        dotConnecting = false
        return
      }
      dotTimer ??= setTimeout(() => {
        dotTimer = undefined
        dotConnecting = streamState !== 'live'
        scheduleRender()
      }, streamDotGraceMs)
    }

    function followSandbox(state: SandboxState) {
      if (state === sandboxState) return
      sandboxState = state
      sandboxRunning = state === 'running'
      if (!sandboxRunning) {
        listener?.abort()
        listener = null
      } else if (connection && !listener) listen(connection.signal, handle.props.sandboxId, session.id)
      scheduleRender()
    }

    function connect() {
      connection?.abort()
      connection = new AbortController()
      let signal = connection.signal
      let { sandboxId } = handle.props
      let sessionId = session.id
      connectedTo = `${sandboxId}/${sessionId}`
      setImageBase(sandboxId, sessionId)
      log = recentTranscript(connectedTo)
      expanded = new Set()
      locals = readUnsent(sessionId)
      restoredKeys = new Set(locals.map((local) => local.key))
      sendingKeys = new Set()
      pressed = new Map()
      seenWhenPressed = new Map()
      pausedLocally = false
      dismissed = readDismissed()
      unseen = 0
      let entry = historyEntryKey()
      restoringTo = arrivedByTraversal(entry) ? readingPosition(entry) : undefined
      connectedOnce = true
      stuck = restoringTo === undefined
      streamProblem = ''
      shownStarting = false
      earlier = log.olderCut ? 'cut' : log.earlierAvailable && !log.earlierLoaded ? 'available' : ''
      backlogLoaded = log.events.length > 0
      backlogSettled = false
      backlogOverdue = false
      clearTimeout(settleTimer)
      settleTimer = undefined
      messages = handle.props.messages && handle.props.session.id === sessionId ? handle.props.messages : []
      loadMessages(signal)
      listener = null
      if (sandboxRunning) listen(signal, sandboxId, sessionId)
    }

    function listen(connectionSignal: AbortSignal, sandboxId: string, sessionId: string) {
      let current = new AbortController()
      listener = current
      connectionSignal.addEventListener('abort', () => current.abort())
      let signal = current.signal
      if (!backlogLoaded) {
        backlogOverdue = false
        clearTimeout(patienceTimer)
        patienceTimer = setTimeout(giveUpWaitingForBacklog, backlogPatienceMs)
      }
      streamSessionEvents(
        sessionEventsUrl(sandboxId, sessionId),
        {
          onEvent(event) {
            if (confirmingOverlap) {
              confirmingOverlap = false
              if (!continuesFrom(log, event)) {
                log = recentTranscript(connectedTo, new EventLog())
                expanded = new Set()
              }
            }
            if (!log.add(event)) return
            if (chosenModel && keptModel(event, chosenModel.at)) chosenModel = null
            let switchedTo = switchedModel(event)
            if (switchedTo) chosenModel = switchedTo === modelFamily(session.model) ? null : { sessionId: session.id, model: switchedTo, from: session.model ?? '', at: Date.parse(event.time) || Date.now() }
            if (event.kind === 'tool_use' && appTool(event.tool)) loadAppNames(() => api<AppsList>('/api/v1/apps').then((list) => list.apps)).then(scheduleRender)
            let visible = event.kind === 'user' || event.kind === 'assistant' || event.kind === 'tool_use' || event.kind === 'notice'
            if (!stuck && visible) unseen++
            if (backlogLoaded) refreshAfter(event)
            if (event.kind === 'assistant') markSeen()
            scheduleRender()
          },
          onReady() {
            backlogLoaded = true
            scheduleRender()
          },
          onEarlier() {
            log.earlierAvailable = true
            if (log.earlierLoaded || earlier) return
            earlier = 'available'
            scheduleRender()
          },
          onProblem(problem) {
            streamProblem = problem
            scheduleRender()
          },
          onState(next) {
            if (next === 'live' && streamState !== 'live' && backlogLoaded) loadMessages(signal)
            if (next === 'live') confirmingOverlap = true
            streamState = next
            if (next === 'live') markSeen()
            showStreamDot(next)
            scheduleRender()
          },
        },
        signal,
      )
      pollWhileVisible(() => (session.waiting ? 5000 : 15000), (pollSignal) => refreshSession(sandboxId, sessionId, signal, pollSignal), signal)
    }

    let acting: SessionAction | null = null
    let confirmDelete = false
    let confirmArchive = false
    let sharing = false
    let resuming = false
    let terminalOpen = false

    function toggleTerminal() {
      if (handle.props.access === 'view') return
      terminalOpen = !terminalOpen
      handle.update()
    }

    function openShare() {
      sharing = true
      handle.update()
    }

    function askArchive() {
      if (session.running && session.attached) {
        confirmArchive = true
        handle.update()
        return
      }
      act('archive').catch(() => {})
    }

    function askDelete() {
      confirmDelete = true
      handle.update()
    }

    function leaveDeleted() {
      confirmDelete = false
      confirmArchive = false
      handle.update()
      if (acting === 'delete') return
      toast.info(`${sessionTitle(session)} was deleted`)
      navigate('/sessions')
    }

    async function act(action: SessionAction) {
      if (acting) return
      acting = action
      handle.update()
      let neverStarted = action === 'archive' && Boolean(session.starting) && !session.lastPrompt && !session.lastMessage && log.events.length === 0
      let ok = await runSessionAction(session, action)
      if (ok && action === 'delete') {
        leaveDocument('/sessions')
        return
      }
      if (ok && neverStarted) {
        navigate('/sessions')
        return
      }
      acting = null
      if (ok) changeLocally({ archived: action === 'archive', ...(action === 'archive' ? { running: false, working: false, waiting: false } : {}) })
      handle.update()
      refreshSoon(800)
    }

    function changeLocally(change: Partial<ClaudeSession>) {
      freshFrom = Date.now()
      session = { ...session, ...change }
      reportSessionChange(session)
    }

    function shownModelFamily() {
      if (chosenModel && (chosenModel.sessionId !== session.id || (session.model ?? '') !== chosenModel.from)) chosenModel = null
      return chosenModel?.model ?? modelFamily(session.model)
    }

    async function refreshSession(sandboxId: string, sessionId: string, signal: AbortSignal, pollSignal?: AbortSignal) {
      let startedAt = Date.now()
      let sessions = await api<ClaudeSession[]>(`/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/sessions`, { signal: pollSignal })
      let fresh = (sessions ?? []).find((candidate) => candidate.id === sessionId)
      if (!fresh || signal.aborted || startedAt < freshFrom) return
      followMovedSession(fresh, sessions ?? [])
      freshFrom = startedAt
      session = fresh
      if (pausedLocally && stoppedAt && startedAt > stoppedAt + 2000 && !fresh.paused) pausedLocally = false
      reportSessionChange(fresh, startedAt)
      if (resolvingSince && startedAt >= resolvingSince && !fresh.waiting) resolvingSince = 0
      if (settling()) refreshSoon(1000)
      scheduleRender()
    }

    let refreshTimer: ReturnType<typeof setTimeout> | undefined

    function refreshAfter(event: SessionEvent) {
      if (event.kind === 'tool_result' && session.waiting) {
        resolvingSince = Date.now()
        refreshSoon(300)
      } else if (event.kind === 'assistant' || event.kind === 'notice' || event.kind === 'user') refreshSoon(900)
    }

    function settling() {
      let last = log.events[log.events.length - 1]
      return session.working && last?.kind === 'assistant' && Date.now() - Date.parse(last.time) < settleWindowMs
    }

    function refreshSoon(delay: number) {
      let { sandboxId } = handle.props
      let sessionId = session.id
      let signal = connection?.signal
      if (!signal) return
      clearTimeout(refreshTimer)
      refreshTimer = setTimeout(() => {
        if (document.visibilityState !== 'visible') return
        refreshSession(sandboxId, sessionId, signal).catch(() => {})
      }, delay)
    }

    function markSeen() {
      clearTimeout(readTimer)
      readTimer = setTimeout(() => {
        if (document.visibilityState !== 'visible') return
        let latestEvent = log.events.length > 0 ? log.events[log.events.length - 1]!.time : undefined
        let newest = Math.max(...[latestEvent, session.lastReplyAt].map((time) => (time ? Date.parse(time) : NaN)).filter((time) => !Number.isNaN(time)), 0)
        let through = newest > 0 ? new Date(newest).toISOString() : undefined
        markRead({ sandboxId: handle.props.sandboxId, sessionId: session.id }, through)
          .then(() => {
            session = { ...session, unread: false }
            reportSessionChange(session)
          })
          .catch(() => {})
      }, 800)
    }

    handle.signal.addEventListener('abort', () => {
      connection?.abort()
      clearTimeout(readTimer)
      clearTimeout(refreshTimer)
      clearTimeout(dotTimer)
      clearTimeout(settleTimer)
      clearTimeout(patienceTimer)
      clearTitlePart('state')
    })

    handle.queueTask(() => {
      watchAllSessions((sessions) => {
        allSessions = sessions
        scheduleRender()
      }, handle.signal)
      document.addEventListener(
        'keydown',
        (event) => {
          if (event.key !== '`' || !event.ctrlKey || event.altKey || event.metaKey || event.shiftKey) return
          event.preventDefault()
          toggleTerminal()
        },
        { signal: handle.signal },
      )
      document.addEventListener(
        'visibilitychange',
        () => {
          if (document.visibilityState === 'visible') markSeen()
        },
        { signal: handle.signal },
      )
      window.addEventListener(
        'scroll',
        () => {
          let past = barChanges(isPastHeader()) ? true : scrolledPast
          let scrolledUp = window.scrollY < lastScrollY
          lastScrollY = window.scrollY
          let next = restoringTo === undefined && (isAtBottom() || (stuck && (navigating || !scrolledUp || Date.now() < holdBottomUntil)))
          if (next === stuck && past === scrolledPast) return
          stuck = next
          scrolledPast = past
          if (stuck) unseen = 0
          handle.update()
        },
        { signal: handle.signal, passive: true },
      )
      let navigationSettleTimer: ReturnType<typeof setTimeout> | undefined
      function holdBottomThroughNavigation(event?: NavigateEvent) {
        if (event) rememberWhereReading()
        leaving = event !== undefined && !sessionPagePath.test(new URL(event.destination.url).pathname)
        if (event?.navigationType === 'traverse') traversedTo = `entry:${event.destination.key}`
        else if (event) traversedTo = ''
        clearTimeout(navigationSettleTimer)
        navigating = true
      }
      function stopHoldingBottom() {
        if (!navigating) return
        clearTimeout(navigationSettleTimer)
        navigating = false
        lastScrollY = window.scrollY
      }
      function releaseAfterNavigation() {
        requestAnimationFrame(() => {
          if (navigating && stuck) scrollToBottom()
          restoreReadingPosition()
        })
        navigationSettleTimer = setTimeout(() => {
          if (navigating && stuck) scrollToBottom()
          stopHoldingBottom()
          restoreReadingPosition()
        }, navigationScrollSettleMs)
      }
      for (let type of ['wheel', 'touchstart', 'pointerdown', 'keydown']) {
        window.addEventListener(type, stopHoldingBottom, { signal: handle.signal, capture: true, passive: true })
        window.addEventListener(type, stopRestoring, { signal: handle.signal, capture: true, passive: true })
      }
      window.addEventListener('pagehide', rememberWhereReading, { signal: handle.signal })
      handle.signal.addEventListener('abort', () => clearTimeout(navigationSettleTimer))
      if (typeof navigation !== 'undefined') {
        navigation.addEventListener('navigate', holdBottomThroughNavigation, { signal: handle.signal })
        navigation.addEventListener('navigatesuccess', releaseAfterNavigation, { signal: handle.signal })
        navigation.addEventListener(
          'navigateerror',
          () => {
            leaving = false
            releaseAfterNavigation()
          },
          { signal: handle.signal },
        )
        if (navigation.transition) holdBottomThroughNavigation()
      }
      let contentResized = new ResizeObserver(() => {
        if (stuck) scrollToBottom()
        else if (restoringTo !== undefined) restoreReadingPosition()
        else keepAnchorInPlace()
        keepToastsAboveDock()
      })
      let dock = document.querySelector('.transcript-dock')
      let dockResized = new ResizeObserver(keepToastsAboveDock)
      if (dock) dockResized.observe(dock)
      window.addEventListener(
        'resize',
        () => {
          if (stuck && typingInComposer()) scrollToBottom()
          keepToastsAboveDock()
        },
        { signal: handle.signal },
      )
      handle.signal.addEventListener('abort', () => {
        dockResized.disconnect()
        document.documentElement.style.removeProperty('--dock-clearance')
      })
      for (let input of ['wheel', 'touchstart', 'keydown'] as const) {
        window.addEventListener(input, () => (heldAnchor = null), { signal: handle.signal, passive: true })
      }
      contentResized.observe(document.body)
      handle.signal.addEventListener('abort', () => contentResized.disconnect())
      document.addEventListener(
        'click',
        (event) => {
          lastToggle = event.target instanceof Element ? event.target.closest('.tool-head, .tool-group-head') : null
        },
        { signal: handle.signal, capture: true },
      )
      document.addEventListener(
        'load',
        (event) => {
          if (stuck && event.target instanceof HTMLImageElement) scrollToBottom()
          else if (event.target instanceof HTMLImageElement) keepAnchorInPlace()
        },
        { signal: handle.signal, capture: true },
      )
      api<AppRequest[]>('/api/v1/apps/requests', { signal: handle.signal })
        .then((requests) => {
          for (let request of requests ?? []) if (request.state === 'asking' && !appRequests.has(request.id)) noteAppRequest(request)
        })
        .catch(() => {})
      subscribe((event) => {
        if (event.type === 'app_request' && (event.appRequest.state === 'asking' || appRequests.has(event.appRequest.id))) {
          noteAppRequest(event.appRequest)
        }
        if (event.type === 'message' && ownsMessage(event.message)) {
          messages = mergeMessage(messages, event.message)
          scheduleRender()
        }
        if (event.type === 'resync' && connection) {
          loadMessages(connection.signal)
          refreshSoon(0)
        }
        if (event.type === 'apps' && log.events.some((logged) => logged.kind === 'tool_use' && appTool(logged.tool))) reloadAppNames(() => api<AppsList>('/api/v1/apps').then((list) => list.apps)).then(scheduleRender)
        if (event.type === 'sessions' && event.sandboxId === handle.props.sandboxId) refreshSoon(0)
        if (event.type === 'session.deleted' && event.sandboxId === handle.props.sandboxId && event.deleted === session.id) leaveDeleted()
        if (event.type === 'sandbox' && event.sandbox.id === handle.props.sandboxId) followSandbox(event.sandbox.state)
        if (event.type === 'sandbox' && event.sandbox.id === handle.props.sandboxId) followRename(event.sandbox.name)
      }, handle.signal)
      watchLiveState((state) => {
        if ((state === 'offline') === browserOffline) return
        browserOffline = state === 'offline'
        scheduleRender()
      }, handle.signal)
      connect()
    })

    function noteAppRequest(request: AppRequest) {
      appRequests.set(request.id, request)
      if (!appRequestSeen.has(request.id)) {
        let seen = Math.min(Date.now(), Date.parse(request.createdAt) || Date.now())
        appRequestSeen.set(request.id, seen)
        let wait = seen + strayCardDelayMs - Date.now()
        if (wait > 0) setTimeout(() => handle.signal.aborted || scheduleRender(), wait + 50)
      }
      scheduleRender()
    }

    function strayRequests() {
      let now = Date.now()
      return [...appRequests.values()].filter((request) => now - (appRequestSeen.get(request.id) ?? now) >= strayCardDelayMs)
    }

    function toggle(id: string) {
      if (expanded.has(id)) expanded.delete(id)
      else expanded.add(id)
      let anchor = lastToggle?.isConnected ? lastToggle : null
      let before = anchor?.getBoundingClientRect().top
      handle.update()
      if (!anchor || before === undefined) return
      handle.queueTask(() => {
        if (!anchor.isConnected) return
        window.scrollBy({ top: anchor.getBoundingClientRect().top - before, behavior: 'instant' })
        stuck = isAtBottom()
      })
    }

    let openedKey = ''

    function noteOpened() {
      let key = `${handle.props.sandboxId}/${session.id}`
      if (key === openedKey) return
      openedKey = key
      recordSessionOpen(session)
      markOpened({ sandboxId: handle.props.sandboxId, sessionId: session.id }).catch(() => {})
    }

    function giveUpWaitingForBacklog() {
      backlogOverdue = true
      scheduleRender()
    }

    function settleBacklog() {
      backlogSettled = true
      if (restoringTo !== undefined) handle.queueTask(restoreReadingPosition)
      scheduleRender()
    }

    function syncTitle(prefix: string) {
      let named = sessionTitle(session).slice(0, 80)
      if (titleShown.id === session.id && named !== titleShown.title) replaceInTitle(titleShown.title, named)
      titleShown = { id: session.id, title: named }
      setTitlePart('state', prefix)
    }

    return () => {
      let { sandboxId } = handle.props
      seedRoutineList(handle.props.routines)
      let sandboxName = currentSandboxName()
      if (handle.props.session.id !== session.id) session = handle.props.session
      if (openedKey !== `${sandboxId}/${session.id}`) handle.queueTask(noteOpened)
      if (connectedTo && connectedTo !== `${sandboxId}/${session.id}`) handle.queueTask(connect)
      let state = sessionState({ ...session, signIn: undefined, secret: undefined })
      if (state === 'working' && endsInterrupted(log.events)) state = 'ready'
      if (state === 'working' && backlogLoaded && !log.state.turnOpen && endsWithCommandOutput(log.events)) state = 'ready'
      if (state === 'working' && !session.working && onlyHeldByTerminalDraft(messages)) state = 'ready'
      if (state === 'ready' && session.running && backlogLoaded && log.state.turnOpen && recentlyActive(log.events) && Date.now() - stoppedAt > stopSettleMs) state = 'working'
      if (!sandboxRunning) state = 'ready'
      let resolving = state === 'waiting' && resolvingSince > 0 && Date.now() - resolvingSince < resolvingMaxMs
      let working = state === 'working' || resolving
      let waiting = state === 'waiting' && !resolving
      let items = groupTranscript(log.events.filter((event) => !log.isPairedResult(event)))
      let sandboxHref = `/sandboxes/${encodeURIComponent(sandboxName || sandboxId)}`
      let target = { sandboxId, sessionId: session.id }
      let question = pendingQuestion(log.events, log.results, working || waiting)
      if (question && working) {
        working = false
        waiting = true
      }
      let activity = (working || waiting) && backlogLoaded ? currentActivity(log.events, log.results) : undefined
      if (!waiting || question) bannerAsks = undefined
      if (!session.waiting) promptAnswered = false
      let asking = Boolean(question) || (bannerAsks ?? session.waitingFor === claudeAsksDetail)
      let live = { sandboxRunning, sandboxName: sandboxName || 'the sandbox', claudeRunning: session.running || Boolean(session.starting), question: asking && waiting && !promptAnswered, permission: waiting && !asking && !promptAnswered, transcriptLoaded: backlogLoaded, paused: pausedNow(), askingBeforeStart: waiting && Boolean(session.starting), launching: Boolean(session.starting) && items.length === 0 && !session.lastPrompt && !session.lastMessage }
      let outbox = sessionPage({ state: log.state, live, messages, locals, dismissed: withdrawing.size ? new Set([...dismissed, ...withdrawing]) : dismissed, sendingBefore: sendingKeys, pressed, seenWhenPressed, now: Date.now() })
      sendingKeys = outbox.sendingKeys
      let awaitingBacklog = sandboxRunning && !backlogLoaded && !backlogOverdue
      let outgoing = outbox.sending.filter((message) => !(awaitingBacklog && restoredKeys.has(message.key)))
      if (connectedTo === `${sandboxId}/${session.id}`) writeUnsent(session.id, locals)
      for (let message of outgoing) rememberSentBubble(message.text)
      for (let item of outbox.tray) if (pressed.has(item.key) || (item.messageId && pressed.has(item.messageId))) rememberSentBubble(item.text)
      let handingOver = outgoing.some((item) => !item.failed) || outbox.tray.some((item) => item.reason === interrupting && !item.failed)
      let turnShown = !backlogLoaded || log.state.turnOpen || handingOver
      let mailboxWaiting = waitingMessages(messages).length
      let lastPlan = [...log.events].reverse().find((event) => event.kind === 'tool_use' && toolKind(event.tool) === 'todo')
      let signingIn = (session.running && !!(session.signIn || session.secret)) || (activity !== undefined && (toolKind(activity.tool) === 'login' || toolKind(activity.tool) === 'connect' || toolKind(activity.tool) === 'secret'))
      let answeredByCard = signingIn && activity !== undefined && cardTools.has(toolKind(activity.tool))
      let emptySoFar = items.length === 0 && outgoing.length === 0
      if (!emptySoFar || (backlogSettled && !(session.firstPrompt && session.running))) shownStarting = false
      let starting = emptySoFar && ((session.starting && !session.lastPrompt && !session.lastMessage) || shownStarting)
      if (starting) shownStarting = true
      let loadingTranscript = sandboxRunning && !backlogLoaded && !backlogOverdue && !starting && outgoing.length === 0
      if (backlogLoaded && !backlogSettled && !settleTimer) settleTimer = setTimeout(settleBacklog, backlogSettleMs)
      syncTitle(question || waiting || signingIn ? '❓' : working ? '●' : '')
      let canUse = handle.props.access !== 'view'
      let owns = !handle.props.access

      return (
        <div class="page transcript-page" data-quiet={backlogSettled ? undefined : ''}>
          <div class="transcript-bar" data-visible={scrolledPast ? '' : undefined} inert={!scrolledPast}>
            <SessionStatus session={{ running: session.running, working, waiting }} compact />
            <span class="transcript-bar-title">{sessionTitle(session)}</span>
            <span class="live" data-state={!sandboxRunning ? 'stopped' : browserOffline ? 'offline' : dotConnecting ? 'connecting' : 'live'}>
              <span class="live-dot" />
            </span>
            <span class="transcript-bar-actions">
              {canUse && (
                <button
                  type="button"
                  class="icon-btn"
                  aria-label="Terminal"
                  aria-pressed={terminalOpen ? 'true' : 'false'}
                  title="Open a terminal in this sandbox (Ctrl+`)"
                  mix={on('click', toggleTerminal)}
                >
                  <Icon name="terminal" size={14} />
                </button>
              )}
              <a class="icon-btn wide-only" href={`${sandboxHref}?tab=desktop`} aria-label="Desktop" title="Open this sandbox’s screen, where Claude’s browser runs">
                <Icon name="monitor" size={14} />
              </a>
              {owns && (
                <button type="button" class="icon-btn wide-only" aria-label="Share" title="Create a read-only link to this session" mix={on('click', openShare)}>
                  <Icon name="link" size={14} />
                </button>
              )}
              {session.archived ? (
                <>
                  {canUse && (
                    <button type="button" class="icon-btn" aria-label="Restore" title="Restore" disabled={acting !== null} mix={on('click', () => act('restore'))}>
                      {acting === 'restore' ? <Spinner size={13} /> : <Icon name="archiveRestore" size={14} />}
                    </button>
                  )}
                  {owns && (
                    <button type="button" class="icon-btn danger" aria-label="Delete" title="Delete" disabled={acting !== null} mix={on('click', askDelete)}>
                      {acting === 'delete' ? <Spinner size={13} /> : <Icon name="trash" size={14} />}
                    </button>
                  )}
                </>
              ) : canUse ? (
                  <button type="button" class="icon-btn" aria-label="Archive" title={archiveHint} disabled={acting !== null} mix={on('click', askArchive)}>
                    {acting === 'archive' ? <Spinner size={13} /> : <Icon name="archive" size={14} />}
                  </button>
              ) : null}
            </span>
            <button type="button" class="icon-btn" aria-label="Scroll to top" mix={on('click', () => window.scrollTo({ top: 0, behavior: 'smooth' }))}>
              <Icon name="arrowUp" size={14} />
            </button>
          </div>
          <header class="transcript-header">
            <nav class="breadcrumb" aria-label="Breadcrumb">
              <a href="/sessions">Sessions</a>
              <Icon name="chevronRight" size={13} />
              <a href={sandboxHref}>
                {sandboxName || sandboxId}
              </a>
            </nav>
            <h1 class="transcript-title" data-prompt={titledByPrompt(session) ? '' : undefined}>
              {sessionTitle(session)}
            </h1>
            <SessionRelatives session={session} sessions={allSessions} />
            <div class="transcript-meta">
              {session.cwd && (
                <span class="session-meta-item mono" title={session.cwd}>
                  <Icon name="folder" size={13} />
                  {pathParts(shortenPath(session.cwd))}
                </span>
              )}
              {session.running && session.model ? (
                <select
                  class="select select-compact"
                  aria-label="Model"
                  title={session.model}
                  value={shownModelFamily()}
                  mix={on('change', async (event) => {
                    let select = event.currentTarget
                    let model = select.value
                    if (!model) return
                    try {
                      let { confirm } = await changeModel(target, model)
                      if (confirm) {
                        select.value = shownModelFamily()
                        toast.info(`Confirm the switch to ${modelLabel(model)}`, 'Claude asks below: the next reply re-reads the whole conversation, so it is slower and uses more tokens.')
                        refreshSoon(500)
                        scrollToBottom('smooth')
                      } else {
                        chosenModel = { sessionId: session.id, model, from: session.model ?? '', at: Date.now() }
                        toast.success(`Switching to ${modelLabel(model)}`)
                        refreshSoon(2500)
                      }
                    } catch (caught) {
                      select.value = shownModelFamily()
                      toast.error('Could not change the model', errorMessage(caught))
                    }
                    handle.update()
                  })}
                >
                  {!shownModelFamily() && <option value="">{session.model}</option>}
                  {modelOptions.map((option) => (
                    <option key={option.value} value={option.value} selected={option.value === shownModelFamily()}>
                      {option.label}
                    </option>
                  ))}
                </select>
              ) : (
                session.model && <span class="session-meta-item hide-sm" title={session.model}>{modelVersion(session.model)}</span>
              )}
              {session.subagentModel && (
                <span class="session-meta-item hide-sm" title={`Subagents use ${session.subagentModel}`}>
                  <Icon name="bot" size={13} />
                  {subagentLabel(session.subagentModel)}
                </span>
              )}
              {canUse && <EngineSwitch session={session} onSwitched={(engine) => { changeLocally({ engine: engine === 'acp' ? 'acp' : undefined, tmux: undefined }); refreshSoon(800) }} />}
              <SessionRoutines claudeId={session.id} sandboxId={sandboxId} initial={handle.props.routines} zone={handle.props.zone} />
              {session.origin?.kind === 'routine' && (session.origin.name || session.origin.id) && (
                <a class="origin-badge" href={routineHref({ id: session.origin.id || session.origin.name || '', name: '' })} title="This session was started by a routine">
                  <Icon name="repeat" size={12} />
                  Started by routine <strong>{session.origin.name || session.origin.id}</strong>
                </a>
              )}
              {session.origin?.kind === 'slack' && SlackOrigin(session.origin)}
              {session.claudeOf && (
                <span class="origin-badge" title={`Runs on ${session.claudeOf}'s Claude account, not the sandbox owner's`}>
                  <Icon name="asterisk" size={12} />
                  On <strong>{`${session.claudeOf}'s`}</strong> Claude
                </span>
              )}
              {session.archived && (
                <span class="pill session-pill tone-archived">
                  <Icon name="archive" size={11} />
                  Archived
                </span>
              )}
              {streamState === 'reconnecting' && sandboxRunning && (
                <span class="live" data-state="connecting" role="status" aria-label="Reconnecting" title={streamProblem ? `Transcript stream: ${streamProblem}` : 'Transcript stream'}>
                  <span class="live-dot" />
                  <span class="hide-sm">Reconnecting…</span>
                </span>
              )}
              <span class="transcript-meta-actions">
                {canUse && (
                  <button
                    type="button"
                    class="btn btn-sm btn-ghost"
                    aria-label="Terminal"
                    aria-pressed={terminalOpen ? 'true' : 'false'}
                    title="Open a terminal in this sandbox (Ctrl+`)"
                    mix={on('click', toggleTerminal)}
                  >
                    <Icon name="terminal" size={14} />
                    <span class="hide-sm">Terminal</span>
                  </button>
                )}
                <a class="btn btn-sm btn-ghost" href={`${sandboxHref}?tab=desktop`} aria-label="Desktop" title="Open this sandbox’s screen, where Claude’s browser runs">
                  <Icon name="monitor" size={14} />
                  <span class="hide-sm">Desktop</span>
                </a>
                {canUse && (
                  <button
                    type="button"
                    class="btn btn-sm btn-ghost hide-sm"
                    title="Open this session from your own terminal"
                    mix={on('click', () => {
                      resuming = true
                      handle.update()
                    })}
                  >
                    <Icon name="terminal" size={14} />
                    Resume in terminal
                  </button>
                )}
                {owns && (
                  <button
                    type="button"
                    class="btn btn-sm btn-ghost"
                    aria-label="Share"
                    title="Create a read-only link to this session"
                    mix={on('click', openShare)}
                  >
                    <Icon name="link" size={14} />
                    <span class="hide-sm">Share</span>
                  </button>
                )}
                {session.archived ? (
                  <>
                    {canUse && (
                      <button type="button" class="btn btn-sm btn-ghost" aria-label="Restore" title="Restore this session to the list" disabled={acting !== null} mix={on('click', () => act('restore'))}>
                        {acting === 'restore' ? <Spinner size={13} /> : <Icon name="archiveRestore" size={14} />}
                      </button>
                    )}
                    {owns && (
                      <button
                        type="button"
                        class="btn btn-sm btn-ghost btn-danger"
                        aria-label="Delete"
                        title="Delete this session"
                        disabled={acting !== null}
                        mix={on('click', askDelete)}
                      >
                        {acting === 'delete' ? <Spinner size={13} /> : <Icon name="trash" size={14} />}
                      </button>
                    )}
                  </>
                ) : canUse ? (
                    <button
                      type="button"
                      class="btn btn-sm btn-ghost"
                      aria-label="Archive"
                      title={archiveHint}
                      disabled={acting !== null}
                      mix={on('click', askArchive)}
                    >
                      {acting === 'archive' ? <Spinner size={13} /> : <Icon name="archive" size={14} />}
                      <span class="hide-sm">Archive</span>
                    </button>
                ) : null}
              </span>
            </div>
          </header>

          <div class="transcript" role="log" aria-live="polite" aria-busy={working ? 'true' : 'false'}>
            {starting ? (
              <>
                {session.firstPrompt && (
                  <div class="msg-user outgoing">
                    <div class="msg-user-stack">
                      <UserBubble text={session.firstPrompt} />
                    </div>
                  </div>
                )}
                {waiting ? (
                  <div class="transcript-waiting" role="status">
                    <Icon name="help" size={13} />
                    Claude asks a question before it starts
                  </div>
                ) : (
                  <div class="transcript-loading">
                    <Spinner />
                    Starting Claude in {sandboxName || 'the sandbox'}…
                  </div>
                )}
              </>
            ) : loadingTranscript ? (
              <div class="transcript-loading loading-late">
                <Spinner />
                {streamProblem ? `Can’t load the transcript yet: ${streamProblem}. Retrying…` : 'Loading transcript…'}
              </div>
            ) : items.length === 0 && outgoing.length === 0 && !backlogLoaded && !sandboxRunning ? (
              <div class="transcript-empty">
                <Icon name="message" size={22} />
                <p>
                  {sandboxName || 'The sandbox'} is {sandboxState === 'stopped' || sandboxState === 'error' ? 'stopped' : sandboxState === 'stopping' ? 'stopping' : 'starting'}
                </p>
                <span>Its transcript shows once it runs.{sandboxState === 'stopped' && mailboxWaiting === 0 ? ' A message sent below starts it.' : ''}</span>
              </div>
            ) : items.length === 0 && outgoing.length === 0 && sandboxRunning && !backlogLoaded && (streamProblem || messages.length > 0 || session.firstPrompt) ? (
              <div class="transcript-loading">
                <Spinner />
                {streamProblem
                  ? `Can’t load the transcript yet: ${streamProblem}. Retrying…`
                  : `Waiting for ${sandboxName || 'the sandbox'} to send the transcript. It may be busy; the messages show here as soon as it answers.`}
              </div>
            ) : items.length === 0 && outgoing.length === 0 ? (
              <div class="transcript-empty">
                <Icon name="message" size={22} />
                <p>No messages yet</p>
                <span>Say something below to get Claude going.</span>
              </div>
            ) : (
              [earlierMessages(), ...items.map((item) => {
                if (item.kind === 'tools') {
                  return (
                    <ToolGroup key={item.id} id={item.id} events={item.events} results={log.results} working={working || waiting} open={expanded} onToggle={toggle} />
                  )
                }
                let { event } = item
                if (event.kind === 'tool_use' && toolKind(event.tool) === 'todo') {
                  return <PlanCard key={event.id} event={event} latest={event.id === lastPlan?.id} />
                }
                if (event.kind === 'tool_use' && routineToolKind(event.tool)) {
                  return (
                    <RoutineToolCard
                      key={event.id}
                      event={event}
                      result={event.toolUseId ? log.results.get(event.toolUseId) : undefined}
                      sandboxName={sandboxName || sandboxId}
                    />
                  )
                }
                if (event.kind === 'tool_use' && toolKind(event.tool) === 'connect') {
                  return <ConnectAppCard key={event.id} event={event} result={event.toolUseId ? log.results.get(event.toolUseId) : undefined} />
                }
                if (event.kind === 'tool_use' && toolKind(event.tool) === 'secret') {
                  return <SecretCard key={event.id} event={event} result={event.toolUseId ? log.results.get(event.toolUseId) : undefined} />
                }
                if (event.kind === 'tool_use' && toolKind(event.tool) === 'login') {
                  return <LoginToolCard key={event.id} event={event} result={event.toolUseId ? log.results.get(event.toolUseId) : undefined} sandboxId={sandboxId} />
                }
                if (event.kind === 'tool_use') {
                  return (
                    <AnsweredCard
                      key={event.id}
                      event={event}
                      result={event.toolUseId ? log.results.get(event.toolUseId) : undefined}
                      pending={question?.event.id === event.id}
                      target={target}
                    />
                  )
                }
                if (event.kind === 'tool_result') {
                  return <ResultCard key={event.id} event={event} open={expanded.has(event.id)} onToggle={() => toggle(event.id)} />
                }
                return <TranscriptEvent key={event.id} event={event} />
              })]
            )}
            {!loadingTranscript && strayConnectEvents(strayRequests(), session.id, log.events).map((event) => (
              <ConnectAppCard key={event.id} event={event} />
            ))}
            {outgoing.map((message) => (
              <div key={message.key} class="msg-user outgoing" data-state={message.failed ? 'failed' : 'sending'}>
                <div class="msg-user-stack">
                  <UserBubble text={message.text} />
                  {message.failed ? (
                    <span class="msg-user-state" data-problem="">
                      <Icon name="alert" size={11} />
                      <span title={message.failed}>Not sent</span>
                      <button type="button" class="msg-user-act" mix={on('click', () => retryItem(message))}>
                        Retry
                      </button>
                      <button
                        type="button"
                        class="msg-user-act"
                        mix={on('click', () => editItem({ key: message.key, text: message.text, messageId: message.messageId, local: message.local, reason: '', failed: message.failed }))}
                      >
                        Edit
                      </button>
                    </span>
                  ) : (
                    <span class="msg-user-state">
                      <Spinner size={10} />
                      Sending…
                    </span>
                  )}
                </div>
              </div>
            ))}
            {sandboxRunning && !session.running && !working && !waiting && backlogSettled && locals.length === 0 && outgoing.length === 0 && outbox.tray.length === 0 && endsUnfinished(log.events) && (
              <div class="transcript-notice">Claude stopped before finishing this turn. Send a message to pick it up again.</div>
            )}
            {working && turnShown && !question && !signingIn && !loadingTranscript && !starting && <WorkingIndicator since={turnStartedAt(log.events, turnSentAt)} activity={activity ? toolPhrase(activity, 'running') : ''} />}
            {question && (
              <div class="transcript-waiting" role="status">
                <Icon name="help" size={13} />
                Waiting for your answer
              </div>
            )}
            {waiting && !question && !answeredByCard && acting !== 'archive' && (
              <PromptBanner
                target={target}
                detail={session.waitingFor}
                tool={activity}
                onAsking={(next) => {
                  if (next === bannerAsks) return
                  bannerAsks = next
                  handle.update()
                }}
                onAnswered={(next) => {
                  if (next === promptAnswered) return
                  promptAnswered = next
                  handle.update()
                }}
                plan={proposedPlan(activity, log.events)}
                concealed={loadingTranscript}
                onSettled={() => {
                  refreshSoon(250)
                  setTimeout(pickUpRestoredDraft, 900)
                }}
                onResize={() => {
                  if (stuck) scrollToBottom()
                }}
              />
            )}
          </div>

          <div class="transcript-dock">
            {!stuck && items.length > 0 && (
              <button
                type="button"
                class="jump-latest"
                mix={on('click', () => {
                  stuck = true
                  unseen = 0
                  scrollToBottom('smooth')
                  handle.update()
                })}
              >
                <Icon name="arrowDown" size={14} />
                {unseen > 0 ? `${unseen} new` : 'Jump to latest'}
              </button>
            )}
            <PayCards sandboxId={target.sandboxId} sessionId={target.sessionId} />
            {handle.props.access !== 'view' && (
              <UpNext
                heading={outbox.heading}
                items={outbox.tray}
                canInterrupt={interruptible(outbox, log.state, live)}
                interruptLabel={interruptLabel(live, outbox)}
                stale={browserOffline || dotConnecting}
                onInterrupt={interruptAndSend}
                onEdit={editItem}
                onRemove={removeItem}
                onRetry={retryItem}
              />
            )}
            {handle.props.access === 'view' ? (
              <p class="callout session-watch-only" role="note">
                <Icon name="eye" size={14} />
                <span>{`You can watch this session. Ask ${handle.props.owner ?? 'the owner'} for use access to message Claude.`}</span>
              </p>
            ) : (
              <Composer
              target={target}
              working={(working || handingOver) && !live.paused && backlogLoaded && (log.state.turnOpen || handingOver)}
              waiting={waiting}
              stoppable={!live.askingBeforeStart}
              queued={trayCount(outbox)}
              history={[...log.userPrompts(), ...outgoing.map((message) => message.text)]}
              cwd={session.cwd}
              fill={restored}
              insert={editing}
              onStopped={() => refreshSoon(1200)}
              onSent={(key, sent) => {
                if (sent && !messages.some((message) => message.id === sent.id)) messages = mergeMessage(messages, sent)
                if (!sent) forgetLocal(key)
                scheduleRender()
              }}
              onFailed={(key, problem) => {
                let local = locals.find((candidate) => candidate.key === key)
                if (local) local.failed = problem
                if (!log.state.turnOpen && locals.every((candidate) => candidate.failed)) changeLocally({ working: false })
                scheduleRender()
              }}
              onSubmit={(text, mode, key) => {
                let starting = !session.running
                refreshSoon(starting ? 4000 : 2500)
                let resuming = pausedNow()
                if (!log.state.turnOpen || mode === 'interrupt' || resuming) turnSentAt = Date.now()
                locals.push({ key, text, interrupt: mode === 'interrupt', seenBefore: textSeen(log.state, text) })
                if (resuming) {
                  pressAll(sendingNow)
                  pausedLocally = false
                  changeLocally({ paused: false })
                }
                let waitsForAnswer = waiting && mode !== 'interrupt' && !resuming
                if (!waitsForAnswer && !browserOffline && (!log.state.turnOpen || resuming || mode === 'interrupt')) changeLocally({ working: true, archived: false })
                else changeLocally({ archived: false })
                stuck = true
                holdBottomUntil = Date.now() + sendHoldsBottomMs
                handle.update()
              }}
              onStopping={() => {
                stoppedAt = Date.now()
                pausedLocally = messages.some((message) => message.status === 'pending' && message.kind === 'person')
                changeLocally({ working: false })
                handle.update()
              }}
              onStopFailed={() => {
                stoppedAt = 0
                pausedLocally = false
                refreshSoon(0)
              }}
            />
            )}
          </div>
          {terminalOpen && (
            <SessionTerminal
              key={sandboxId}
              sandboxId={sandboxId}
              onClose={() => {
                terminalOpen = false
                handle.update()
              }}
            />
          )}
          <ResumeDialog
            open={resuming}
            sandbox={sandboxName || sandboxId}
            sessionId={session.id}
            onClose={() => {
              resuming = false
              handle.update()
            }}
          />
          <LightboxHost />
          <ShareDialog
            open={sharing}
            target={target}
            onClose={() => {
              sharing = false
              handle.update()
            }}
          />
          <ConfirmDialog
            open={confirmArchive}
            title="Archive while it is open in a terminal?"
            body="Someone has this session open in a terminal with ent claude. Archiving stops Claude there too; sending a message later brings it back."
            confirmLabel="Archive"
            confirmIcon="archive"
            onClose={() => {
              confirmArchive = false
              handle.update()
            }}
            onConfirm={async () => {
              confirmArchive = false
              await act('archive')
            }}
          />
          <ConfirmDialog
            open={confirmDelete}
            title="Delete this session?"
            body="The session and its transcript are removed from the sandbox for good. This can’t be undone."
            confirmLabel="Delete session"
            onClose={() => {
              confirmDelete = false
              handle.update()
            }}
            onConfirm={async () => {
              confirmDelete = false
              await act('delete')
            }}
          />
        </div>
      )
    }
  },
)

export function WorkingIndicator(handle: Handle<{ since?: number; activity: string }>) {
  let timer: ReturnType<typeof setInterval> | undefined
  handle.queueTask(() => {
    timer = setInterval(() => handle.update(), 1000)
  })
  handle.signal.addEventListener('abort', () => clearInterval(timer))

  return () => {
    let { since, activity } = handle.props
    let elapsed = since && !Number.isNaN(since) ? formatElapsed(Date.now() - since) : ''
    return (
      <div class="transcript-working" role="status">
        <span class="working-dots" aria-hidden="true">
          <span />
          <span />
          <span />
        </span>
        <span class="working-activity">{activity || 'Claude is working…'}</span>
        {elapsed && <span class="working-elapsed">{elapsed}</span>}
      </div>
    )
  }
}

const eventTimes = new Map<string, string | undefined>()

function localTimestamp(date: Date) {
  let two = (value: number) => String(value).padStart(2, '0')
  return `${date.getFullYear()}-${two(date.getMonth() + 1)}-${two(date.getDate())} ${two(date.getHours())}:${two(date.getMinutes())}:${two(date.getSeconds())}`
}

function eventTime(event: SessionEvent) {
  let known = eventTimes.get(event.time)
  if (known !== undefined || eventTimes.has(event.time)) return known
  if (eventTimes.size >= 5000) eventTimes.clear()
  let time = Date.parse(event.time)
  let shown = Number.isNaN(time) ? undefined : localTimestamp(new Date(time))
  eventTimes.set(event.time, shown)
  return shown
}

const collapsedUserLines = 14

function isLongPrompt(text: string) {
  return text.split('\n').length > collapsedUserLines || text.length > 1200
}

function UserBubble(handle: Handle<{ text: string }>) {
  return () => {
    let { text, files } = splitAttachments(handle.props.text)
    return (
      <>
        {files.length > 0 && <SentAttachments files={files} />}
        {text && (
          <div class="msg-user-bubble" data-clamped={isLongPrompt(text) ? '' : undefined}>
            <span class="msg-user-text">{text}</span>
          </div>
        )}
      </>
    )
  }
}

function UserMessage(handle: Handle<{ event: SessionEvent }>) {
  let showAll = false
  let replacesBubble = handle.props.event.from?.kind !== 'session' && replacesSentBubble(handle.props.event.text ?? '')
  return () => {
    let { event } = handle.props
    let { text, files } = splitAttachments(event.text ?? '')
    let long = isLongPrompt(text) || (event.from?.kind === 'session' && text.length > 160)
    let clamped = long && !showAll
    let label = event.from?.kind === 'person' ? null : fromLabel(event.from)
    return (
      <div class="msg-user" title={eventTime(event)} data-from={event.from?.kind} data-sent={replacesBubble ? '' : undefined}>
        <div class="msg-user-stack">
          {label && (
            <span class="msg-user-from">
              <Icon name={event.from?.kind === 'routine' ? 'repeat' : event.from?.kind === 'reminder' ? 'clock' : event.from?.kind === 'slack' ? 'slack' : 'cornerDownLeft'} size={11} />
              {label}
            </span>
          )}
          {event.images?.length ? <ImageStrip images={event.images} /> : null}
          {files.length > 0 && <SentAttachments files={files} />}
          {text && (
            <div class="msg-user-bubble" data-clamped={clamped ? '' : undefined}>
              <span class="msg-user-text">{text}</span>
            </div>
          )}
          {long && (
            <button
              type="button"
              class="msg-user-more"
              mix={on('click', () => {
                showAll = !showAll
                handle.update()
              })}
            >
              {showAll ? 'Show less' : 'Show more'}
            </button>
          )}
        </div>
      </div>
    )
  }
}

function AssistantMessage(handle: Handle<{ event: SessionEvent }>) {
  let blocks: Block[] | null = null
  let parsedText: string | undefined
  return () => {
    let { event } = handle.props
    if (parsedText !== event.text) {
      parsedText = event.text
      blocks = parseMarkdown(event.text ?? '')
    }
    return (
      <div class="msg-assistant-wrap" title={eventTime(event)}>
        <div class="msg-assistant md">
          <Markdown blocks={blocks ?? []} />
        </div>
        <div class="msg-actions">
          <CopyButton value={event.text ?? ''} name="Copy Claude’s reply" />
        </div>
      </div>
    )
  }
}

export function TranscriptEvent(handle: Handle<{ event: SessionEvent }>) {
  return () => {
    let { event } = handle.props
    if (event.kind === 'user') return <UserMessage event={event} />
    if (event.kind === 'assistant') return <AssistantMessage event={event} />
    if (event.kind === 'notice') return <div class="transcript-notice">{withInlineCode(event.text ?? '')}</div>
    return null
  }
}

function endsUnfinished(events: SessionEvent[]) {
  for (let index = events.length - 1; index >= 0; index--) {
    let event = events[index]
    if (event.kind === 'assistant' || event.kind === 'notice' || event.kind === 'rewound') return false
    if (event.kind === 'user' || event.kind === 'tool_use' || event.kind === 'tool_result') return true
  }
  return false
}

function endsInterrupted(events: SessionEvent[]) {
  for (let index = events.length - 1; index >= 0; index--) {
    let event = events[index]
    if (event.kind === 'notice' && event.text === 'Interrupted') return true
    if (event.kind === 'user' || event.kind === 'assistant' || event.kind === 'tool_use') return false
  }
  return false
}

function withInlineCode(text: string) {
  return text.split(/`([^`\n]+)`/).map((part, index) => (index % 2 === 1 ? <code>{part}</code> : part))
}

function switchedModel(event: SessionEvent) {
  if (event.kind !== 'notice' || !/^Set model to\b/.test(event.text ?? '')) return ''
  return modelFamily(event.text)
}

function keptModel(event: SessionEvent, since: number) {
  return event.kind === 'notice' && /^Kept model as\b/.test(event.text ?? '') && Date.parse(event.time) >= since - 5000
}

const shownRelatives = 4

function SessionRelatives(handle: Handle<{ session: ClaudeSession; sessions: ClaudeSession[] }>) {
  let showAll = false
  return () => {
    let { session, sessions } = handle.props
    let parent = parentOf(session, sessions)
    let children = childrenOf(session, sessions).sort(byUpdated)
    if (!session.parentId && children.length === 0) return null
    let parentHref = parent
      ? sessionHref(parent)
      : `/sandboxes/${encodeURIComponent(session.parentSandboxId || session.sandboxId)}/sessions/${encodeURIComponent(session.parentId ?? '')}`
    let visible = showAll ? children : children.slice(0, shownRelatives)
    return (
      <div class="session-relatives">
        {session.parentId && (
          <span class="session-relative-line">
            Started by
            <a class="session-relative" href={parentHref} data-rmx-prefetch="intent">
              {parent ? sessionTitle(parent) : `session ${session.parentId.slice(0, 8)}`}
            </a>
          </span>
        )}
        {children.length > 0 && (
          <span class="session-relative-line">
            Started {children.length} session{children.length === 1 ? '' : 's'}
            {visible.map((child) => (
              <a key={`${child.sandboxId}/${child.id}`} class="session-relative" href={sessionHref(child)} data-state={sessionState(child)} data-rmx-prefetch="intent">
                {sessionState(child) !== 'ready' && (
                  <span class={`pill session-pill tone-${sessionState(child)}`} data-transitional="">
                    <span class="dot" />
                  </span>
                )}
                {sessionTitle(child)}
              </a>
            ))}
            {children.length > visible.length && (
              <button
                type="button"
                class="session-relative session-relative-more"
                mix={on('click', () => {
                  showAll = true
                  handle.update()
                })}
              >
                {children.length - visible.length} more
              </button>
            )}
          </span>
        )}
      </div>
    )
  }
}

function pathParts(path: string) {
  let { head, tail } = splitPathTail(path)
  return (
    <span class="path-parts">
      {head && <span class="path-head">{head}</span>}
      <span class="path-tail">{tail}</span>
    </span>
  )
}

function SlackOrigin(origin: Origin) {
  let href = slackOriginHref(origin)
  let content = (
    <>
      <Icon name="slack" size={12} />
      From Slack <strong>{slackOriginLabel(origin)}</strong>
    </>
  )
  return href ? (
    <a class="origin-badge" href={href} target="_blank" rel="noopener noreferrer" title="This session was started from Slack. Replies in the Slack thread come here.">
      {content}
    </a>
  ) : (
    <span class="origin-badge" title="This session was started from Slack. Replies in the Slack thread come here.">
      {content}
    </span>
  )
}

const turnTrustMs = 120_000
const stopSettleMs = 5000

function endsWithCommandOutput(events: SessionEvent[]) {
  let last = events.length - 1
  if (events[last]?.kind !== 'notice') return false
  return events[last - 1]?.kind === 'user' && Boolean(events[last - 1].command)
}

function recentlyActive(events: SessionEvent[]) {
  let last = events[events.length - 1]
  return Boolean(last) && Date.now() - Date.parse(last.time) < turnTrustMs
}

function tooLate(error: unknown) {
  return error instanceof ApiError && error.status === 409
}

function onlyHeldByTerminalDraft(messages: Message[]) {
  let waiting = waitingMessages(messages)
  return waiting.length > 0 && waiting.every(heldByTerminalDraft)
}
