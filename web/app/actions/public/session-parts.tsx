import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api } from './api.ts'
import { timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import type { IconName } from './icons.tsx'
import { byUpdated, sessionHref, sessionState, sessionTitle, shortenPath, type SessionState } from './session-format.ts'
import type { ClaudeSession } from './types.ts'
import { NewSessionDialog } from './new-session-dialog.tsx'
import { ErrorText } from './ui.tsx'

const stateLabels: Record<SessionState, string> = {
  working: 'Working',
  waiting: 'Needs input',
  idle: 'Idle',
  ended: 'Ended',
}

export function SessionStatus(handle: Handle<{ session: Pick<ClaudeSession, 'running' | 'working' | 'waiting'>; compact?: boolean }>) {
  return () => {
    let state = sessionState(handle.props.session)
    return (
      <span class={`pill session-pill tone-${state}`} data-transitional={state === 'working' || state === 'waiting' ? '' : undefined} title={stateLabels[state]}>
        <span class="dot" />
        {!handle.props.compact && stateLabels[state]}
      </span>
    )
  }
}

const stateGlyphs: Record<SessionState, IconName> = {
  working: 'spinner',
  waiting: 'help',
  idle: 'circleCheck',
  ended: 'circle',
}

export function SessionGlyph(handle: Handle<{ state: SessionState }>) {
  return () => {
    let { state } = handle.props
    return (
      <span class={`session-glyph tone-${state}`} title={stateLabels[state]}>
        <Icon name={stateGlyphs[state]} size={16} class={state === 'working' ? 'spin' : undefined} />
      </span>
    )
  }
}

function modelLabel(model: string | undefined) {
  if (!model) return ''
  let match = model.match(/(opus|sonnet|haiku|fable)-(\d+)(?:-(\d+))?/i)
  if (!match) return model
  let name = match[1]!
  return `${name[0]!.toUpperCase()}${name.slice(1)} ${match[2]}${match[3] ? `.${match[3]}` : ''}`
}

export function SessionList(handle: Handle<{ sessions: ClaudeSession[]; now: number; showSandbox?: boolean }>) {
  return () => {
    let { sessions, now, showSandbox = true } = handle.props
    return (
      <ul class="session-list">
        {sessions.map((session) => {
          let state = sessionState(session)
          let preview = (state === 'waiting' && session.waitingFor?.trim()) || session.lastMessage?.trim() || session.lastPrompt?.trim()
          let model = modelLabel(session.model)
          return (
            <li key={`${session.sandboxId}/${session.id}`}>
              <a class="session-row" href={sessionHref(session)} data-state={state} data-rmx-prefetch="intent">
                <SessionGlyph state={state} />
                <span class="session-row-body">
                  <span class="session-row-title">{sessionTitle(session)}</span>
                  {preview && <span class="session-row-preview">{preview}</span>}
                </span>
                <span class="session-row-meta">
                  {showSandbox && (
                    <span class="session-chip" title="Sandbox">
                      <Icon name="sandbox" size={12} />
                      {session.sandboxName || session.sandboxId}
                    </span>
                  )}
                  {session.cwd && (
                    <span class="session-chip session-chip-path" title={session.cwd}>
                      <Icon name="folder" size={12} />
                      {shortenPath(session.cwd)}
                    </span>
                  )}
                  {model && <span class="session-chip session-chip-model">{model}</span>}
                </span>
                <span class="session-row-time">{state === 'working' ? 'now' : timeAgo(session.updatedAt, now).replace(' ago', '')}</span>
              </a>
            </li>
          )
        })}
      </ul>
    )
  }
}

export function pollWhileVisible(intervalMs: number, poll: (signal: AbortSignal) => Promise<void>, signal: AbortSignal) {
  let timer: ReturnType<typeof setTimeout> | undefined
  let inFlight: AbortController | null = null

  async function tick() {
    clearTimeout(timer)
    if (signal.aborted) return
    if (document.visibilityState === 'visible' && !inFlight) {
      inFlight = new AbortController()
      let abortInFlight = () => inFlight?.abort()
      signal.addEventListener('abort', abortInFlight, { once: true })
      try {
        await poll(inFlight.signal)
      } catch {}
      signal.removeEventListener('abort', abortInFlight)
      inFlight = null
    }
    if (!signal.aborted) timer = setTimeout(tick, intervalMs)
  }

  document.addEventListener(
    'visibilitychange',
    () => {
      if (document.visibilityState === 'visible') tick()
    },
    { signal },
  )
  signal.addEventListener('abort', () => clearTimeout(timer))
  tick()
}

export function SandboxSessions(handle: Handle<{ sandboxId: string; sandboxName: string; running: boolean; now: number }>) {
  let sessions: ClaudeSession[] | null = null
  let error: string | null = null
  let polling: AbortController | null = null
  let wasRunning = false
  let newOpen = false

  function start() {
    polling?.abort()
    polling = new AbortController()
    pollWhileVisible(
      5000,
      async (signal) => {
        try {
          let fresh = await api<ClaudeSession[]>(`/api/v1/sandboxes/${encodeURIComponent(handle.props.sandboxId)}/sessions`, { signal })
          sessions = (fresh ?? []).sort(byUpdated)
          error = null
        } catch (caught) {
          if (signal.aborted) return
          error = caught instanceof Error ? caught.message : String(caught)
        }
        handle.update()
      },
      polling.signal,
    )
  }

  handle.signal.addEventListener('abort', () => polling?.abort())

  return () => {
    let { running, now, sandboxName } = handle.props
    if (running && !wasRunning) handle.queueTask(start)
    if (!running && wasRunning) polling?.abort()
    wasRunning = running
    let count = sessions?.length ?? 0

    return (
      <section class="card">
        <div class="card-header">
          <h2 class="card-title">
            <Icon name="message" size={15} />
            Claude sessions
          </h2>
          {count > 0 && <span class="badge">{count}</span>}
          <span class="spacer" />
          {running && (
            <button
              type="button"
              class="btn btn-sm"
              mix={on('click', () => {
                newOpen = true
                handle.update()
              })}
            >
              <Icon name="plus" size={14} />
              New session
            </button>
          )}
        </div>
        {!running && !sessions ? (
          <div class="card-body">
            <p class="muted">Sessions are listed while the sandbox is running.</p>
          </div>
        ) : error && !sessions ? (
          <div class="card-body">
            <ErrorText message={`Sessions unavailable: ${error}`} />
          </div>
        ) : !sessions ? (
          <div class="card-body stack-sm">
            <span class="skeleton" style={{ height: '44px' }} />
            <span class="skeleton" style={{ height: '44px' }} />
          </div>
        ) : sessions.length === 0 ? (
          <div class="card-body">
            <p class="muted">
              No Claude sessions yet. Start one here or with <code class="inline-code">bat use {sandboxName}</code> and <code class="inline-code">bat claude</code>.
            </p>
          </div>
        ) : (
          <SessionList sessions={sessions} now={now} showSandbox={false} />
        )}
        <NewSessionDialog
          open={newOpen}
          sandbox={{ id: handle.props.sandboxId, name: sandboxName }}
          sessions={sessions ?? []}
          onClose={() => {
            newOpen = false
            handle.update()
          }}
        />
      </section>
    )
  }
}
