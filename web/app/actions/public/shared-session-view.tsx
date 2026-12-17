import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { ConnectAppCard } from './app-card.tsx'
import { SecretCard } from './secret-card.tsx'
import { Icon, Wordmark } from './icons.tsx'
import { modelVersion } from './session-models.ts'
import { clearTitlePart, setTitlePart } from './page-title.ts'
import { LightboxHost, setSharedImageBase } from './session-images.tsx'
import { EventLog, currentActivity, groupTranscript, sessionState, sessionTitle, shortenPath, toolKind, toolPhrase, workingSince } from './session-format.ts'
import { pollWhileVisible } from './poll.ts'
import { SessionStatus } from './session-parts.tsx'
import { sharedSessionEventsUrl, streamSessionEvents, type StreamState } from './session-stream.ts'
import { AnsweredCard, PlanCard, ResultCard, ToolGroup } from './session-tools.tsx'
import { LoginToolCard } from './login-card.tsx'
import { TranscriptEvent, WorkingIndicator, backlogPatienceMs, backlogSettleMs } from './session-view.tsx'
import { RoutineToolCard } from './session-mailbox.tsx'
import { routineToolKind } from './routine-format.ts'
import type { SharedSession } from './types.ts'
import { Spinner } from './ui.tsx'

const bottomSlack = 96

export const SharedSessionView = clientEntry(
  import.meta.url,
  function SharedSessionView(handle: Handle<{ token: string; shared: SharedSession; signedIn: boolean }>) {
    let shared = handle.props.shared
    let log = new EventLog()
    let expanded = new Set<string>()
    let streamState: StreamState = 'connecting'
    let stuck = true
    let renderQueued = false
    let ended = ''
    let olderCut = false
    let backlogLoaded = false
    let backlogSettled = false
    let backlogOverdue = false
    let settleTimer: ReturnType<typeof setTimeout> | undefined
    let patienceTimer: ReturnType<typeof setTimeout> | undefined
    let unreachable = false

    function isAtBottom() {
      return window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - bottomSlack
    }

    function scrollToBottom(behavior: ScrollBehavior = 'auto') {
      window.scrollTo({ top: Math.max(0, document.documentElement.scrollHeight - window.innerHeight), behavior })
    }

    function scheduleRender() {
      if (renderQueued) return
      renderQueued = true
      requestAnimationFrame(() => {
        renderQueued = false
        handle.update()
        if (stuck) handle.queueTask(() => scrollToBottom())
      })
    }

    async function refresh(signal: AbortSignal) {
      let response = await fetch(`/api/v1/shared/${encodeURIComponent(handle.props.token)}`, { credentials: 'same-origin', signal })
      if (response.status === 404 || response.status === 401) {
        ended = response.status === 401 ? 'This session is now shared with signed-in members only.' : 'This session is no longer shared.'
        connection.abort()
        scheduleRender()
        return
      }
      if (!response.ok) return
      shared = (await response.json()) as SharedSession
      scheduleRender()
    }

    let connection = new AbortController()

    function connect() {
      if (!shared.available) return
      setSharedImageBase(handle.props.token)
      patienceTimer = setTimeout(giveUpWaitingForBacklog, backlogPatienceMs)
      streamSessionEvents(
        sharedSessionEventsUrl(handle.props.token),
        {
          onEvent(event) {
            if (!log.add(event)) return
            scheduleRender()
          },
          onReady() {
            backlogLoaded = true
            scheduleRender()
          },
          onEarlier() {
            olderCut = true
          },
          onProblem(problem) {
            unreachable = problem !== ''
            scheduleRender()
          },
          onState(next) {
            streamState = next
            scheduleRender()
          },
        },
        connection.signal,
      )
      pollWhileVisible(() => 10_000, refresh, connection.signal)
    }

    handle.signal.addEventListener('abort', () => {
      connection.abort()
      clearTimeout(settleTimer)
      clearTimeout(patienceTimer)
      clearTitlePart('state')
    })

    handle.queueTask(() => {
      window.addEventListener(
        'scroll',
        () => {
          let next = isAtBottom()
          if (next === stuck) return
          stuck = next
          handle.update()
        },
        { signal: handle.signal, passive: true },
      )
      connect()
    })

    function toggle(id: string) {
      if (expanded.has(id)) expanded.delete(id)
      else expanded.add(id)
      handle.update()
    }

    function giveUpWaitingForBacklog() {
      backlogOverdue = true
      scheduleRender()
    }

    function settleBacklog() {
      backlogSettled = true
      scheduleRender()
    }

    return () => {
      let { signedIn, token } = handle.props
      if (backlogLoaded && !backlogSettled && !settleTimer) settleTimer = setTimeout(settleBacklog, backlogSettleMs)
      let session = shared.session
      let state = session ? sessionState(session) : 'idle'
      let working = state === 'working'
      let items = groupTranscript(log.events.filter((event) => !log.isPairedResult(event)))
      let activity = working ? currentActivity(log.events, log.results) : undefined
      let lastPlan = [...log.events].reverse().find((event) => event.kind === 'tool_use' && toolKind(event.tool) === 'todo')
      let target = { sandboxId: '', sessionId: session?.id ?? '' }
      let title = session ? sessionTitle(session) : 'Shared session'
      setTitlePart('state', working ? '●' : '')
      let next = encodeURIComponent(`/share/${token}`)

      return (
        <div class="share-page">
          <header class="share-top">
            <a class="auth-brand" href={signedIn ? '/sessions' : '/login'} aria-label="ent home">
              <Wordmark size={17} />
            </a>
            <span class="share-badge">
              <Icon name="eye" size={13} />
              Read-only
            </span>
            <span class="spacer" />
            {signedIn ? (
              <a class="btn btn-sm btn-ghost" href="/sessions">
                Open dashboard
              </a>
            ) : (
              <a class="btn btn-sm btn-ghost" href={`/login?next=${next}`}>
                Sign in
              </a>
            )}
          </header>
          <div class="page transcript-page share-transcript" data-quiet={backlogSettled ? undefined : ''}>
            <header class="transcript-header">
              <h1 class="transcript-title">{title}</h1>
              <div class="transcript-meta">
                {session && <SessionStatus session={session} />}
                <span class="session-meta-item mono">
                  <Icon name="sandbox" size={12} />
                  {shared.sandboxName}
                </span>
                {session?.cwd && (
                  <span class="session-meta-item mono hide-sm" title={session.cwd}>
                    <Icon name="folder" size={13} />
                    <span class="truncate">{shortenPath(session.cwd)}</span>
                  </span>
                )}
                {session?.model && <span class="session-meta-item hide-sm" title={session.model}>{modelVersion(session.model)}</span>}
                {shared.sharedBy && <span class="session-meta-item">Shared by {shared.sharedBy}</span>}
                <span class="spacer" />
                {shared.available && !ended && (
                  <span class="live" data-state={streamState === 'live' ? 'live' : 'connecting'} title="Transcript stream">
                    <span class="live-dot" />
                    {streamState === 'live' ? 'Live' : streamState === 'connecting' ? 'Connecting…' : 'Reconnecting…'}
                  </span>
                )}
              </div>
            </header>

            <div class="transcript" role="log" aria-live="polite" aria-busy={working ? 'true' : 'false'}>
              {ended && items.length === 0 ? (
                <div class="transcript-empty">
                  <Icon name="lock" size={22} />
                  <p>{ended}</p>
                </div>
              ) : !shared.available ? (
                <div class="transcript-empty">
                  <Icon name="clock" size={22} />
                  <p>This session is resting</p>
                  <span>The sandbox it runs in is stopped. The transcript comes back when it starts again.</span>
                </div>
              ) : !backlogLoaded && !backlogOverdue ? (
                <div class="transcript-loading loading-late">
                  <Spinner />
                  {unreachable ? 'Can’t reach the sandbox right now. Retrying…' : 'Loading transcript…'}
                </div>
              ) : items.length === 0 ? (
                <div class="transcript-empty">
                  <Icon name="message" size={22} />
                  <p>No messages yet</p>
                </div>
              ) : (
                [olderCut && <div key="earlier" class="transcript-notice transcript-earlier">Older messages are not shown</div>, ...items.map((item) => {
                  if (item.kind === 'tools') {
                    return <ToolGroup key={item.id} id={item.id} events={item.events} results={log.results} working={working} open={expanded} onToggle={toggle} />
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
                        sandboxName={handle.props.shared.sandboxName}
                        readOnly
                      />
                    )
                  }
                  if (event.kind === 'tool_use' && toolKind(event.tool) === 'connect') {
                    return <ConnectAppCard key={event.id} event={event} result={event.toolUseId ? log.results.get(event.toolUseId) : undefined} readOnly />
                  }
                  if (event.kind === 'tool_use' && toolKind(event.tool) === 'secret') {
                    return <SecretCard key={event.id} event={event} result={event.toolUseId ? log.results.get(event.toolUseId) : undefined} readOnly />
                  }
                  if (event.kind === 'tool_use' && toolKind(event.tool) === 'login') {
                    return <LoginToolCard key={event.id} event={event} result={event.toolUseId ? log.results.get(event.toolUseId) : undefined} sandboxId="" readOnly />
                  }
                  if (event.kind === 'tool_use') {
                    return (
                      <AnsweredCard
                        key={event.id}
                        event={event}
                        result={event.toolUseId ? log.results.get(event.toolUseId) : undefined}
                        pending={false}
                        target={target}
                        readOnly
                      />
                    )
                  }
                  if (event.kind === 'tool_result') {
                    return <ResultCard key={event.id} event={event} open={expanded.has(event.id)} onToggle={() => toggle(event.id)} />
                  }
                  return <TranscriptEvent key={event.id} event={event} />
                })]
              )}
              {working && !ended && <WorkingIndicator since={workingSince(log.events)} activity={activity ? toolPhrase(activity, 'running') : ''} />}
              {ended && items.length > 0 && <div class="transcript-notice">{ended}</div>}
            </div>
            <div class="transcript-dock">
              {!stuck && items.length > 0 && (
                <button
                  type="button"
                  class="jump-latest"
                  mix={on('click', () => {
                    stuck = true
                    scrollToBottom('smooth')
                    handle.update()
                  })}
                >
                  <Icon name="arrowDown" size={14} />
                  Jump to latest
                </button>
              )}
            </div>
            <LightboxHost />
          </div>
        </div>
      )
    }
  },
)
