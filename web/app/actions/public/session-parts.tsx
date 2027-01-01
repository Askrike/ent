import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, ApiError, errorMessage } from './api.ts'
import { FamilyToggle, familyState, mostUrgent } from './family-toggle.tsx'
import { timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { plainText } from './markdown.ts'
import { modelVersion } from './session-models.ts'
import type { IconName } from './icons.tsx'
import { byUpdated, promptSummary, sessionHref, sessionState, sessionTitle, shortenPath, type SessionState } from './session-format.ts'
import { slackOriginLabel } from './slack-format.ts'
import type { ClaudeSession } from './types.ts'
import { NewSessionDialog } from './new-session-dialog.tsx'
import { archiveSession, deleteSession, interruptSession, restoreSession } from './session-input.ts'
import { toast } from './toast.ts'
import { pollWhileVisible } from './poll.ts'
import { subscribe, watchLiveState } from './live.ts'
import { ConfirmDialog, ErrorText, Spinner } from './ui.tsx'

const stateLabels: Record<SessionState, string> = {
  working: 'Working',
  waiting: 'Needs input',
  ready: 'Ready',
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
  ready: 'circle',
}

export function SessionGlyph(handle: Handle<{ state: SessionState; decorative?: boolean }>) {
  return () => {
    let { state, decorative } = handle.props
    return (
      <span class={`session-glyph tone-${state}`} title={stateLabels[state]} aria-hidden={decorative ? 'true' : undefined}>
        <Icon name={stateGlyphs[state]} size={16} class={state === 'working' ? 'spin' : undefined} />
        {!decorative && <span class="sr-only">{stateLabels[state]}: </span>}
      </span>
    )
  }
}

export type SessionAction = 'stop' | 'archive' | 'restore' | 'delete'

const actionVerbs: Record<SessionAction, { done: string; failed: string }> = {
  stop: { done: 'Claude stopped', failed: 'Could not stop Claude' },
  archive: { done: 'Session archived', failed: 'Could not archive the session' },
  restore: { done: 'Session restored', failed: 'Could not restore the session' },
  delete: { done: 'Session deleted', failed: 'Could not delete the session' },
}

export async function runSessionAction(session: ClaudeSession, action: SessionAction) {
  let target = { sandboxId: session.sandboxId, sessionId: session.id }
  try {
    if (action === 'stop') await interruptSession(target)
    if (action === 'archive') await archiveSession(target)
    if (action === 'restore') await restoreSession(target)
    if (action === 'delete') await deleteSession(target)
  } catch (error) {
    if (!(action === 'delete' && error instanceof ApiError && error.status === 404)) {
      toast.error(actionVerbs[action].failed, errorMessage(error))
      return false
    }
  }
  toast.success(actionVerbs[action].done)
  return true
}

export function applySessionAction(sessions: ClaudeSession[], changed: ClaudeSession, action: SessionAction) {
  let same = (session: ClaudeSession) => session.id === changed.id && session.sandboxId === changed.sandboxId
  if (action === 'delete') return sessions.filter((session) => !same(session))
  return sessions.map((session) => {
    if (!same(session)) return session
    if (action === 'archive') return { ...session, archived: true, running: false, working: false, waiting: false }
    if (action === 'restore') return { ...session, archived: false }
    return { ...session, working: false, waiting: false }
  })
}

function rowActions(session: ClaudeSession): { action: SessionAction; icon: IconName; label: string }[] {
  if (session.archived) {
    return [
      { action: 'restore', icon: 'archiveRestore', label: 'Restore' },
      { action: 'delete', icon: 'trash', label: 'Delete' },
    ]
  }
  let state = sessionState(session)
  if (state === 'working' || state === 'waiting') return [{ action: 'stop', icon: 'stop', label: 'Stop Claude' }]
  return [{ action: 'archive', icon: 'archive', label: 'Archive' }]
}

export function SessionList(
  handle: Handle<{
    sessions: ClaudeSession[]
    now: number
    showSandbox?: boolean
    owners?: Record<string, string>
    onAction?: (session: ClaudeSession, action: SessionAction) => void
    membersOf?: (session: ClaudeSession) => ClaudeSession[]
  }>,
) {
  let busy = new Set<string>()
  let confirming: ClaudeSession | null = null
  let openFamilies = new Set<string>()

  function toggleFamily(key: string) {
    if (openFamilies.has(key)) openFamilies.delete(key)
    else openFamilies.add(key)
    handle.update()
  }

  async function act(session: ClaudeSession, action: SessionAction) {
    let key = `${session.sandboxId}/${session.id}`
    if (busy.has(key)) return
    busy.add(key)
    handle.update()
    let ok = await runSessionAction(session, action)
    busy.delete(key)
    if (ok) handle.props.onAction?.(session, action)
    handle.update()
  }

  return () => {
    let { sessions, now, showSandbox = true, owners = {}, onAction, membersOf } = handle.props
    return (
      <>
        <ul class="session-list">
          {sessions.flatMap((session) => {
            let state = sessionState(session)
            let key = `${session.sandboxId}/${session.id}`
            let members = membersOf?.(session) ?? []
            let familyOpen = openFamilies.has(key)
            let preview = (session.signIn && `Sign in to ${session.signIn}`) || (session.secret && `Paste ${session.secret}`) || (state === 'waiting' && session.waitingFor?.trim()) || plainText(session.lastMessage ?? '') || promptSummary(session.lastPrompt ?? '').trim()
            let model = modelVersion(session.model)
            return [
              <li key={key} class="session-item" data-busy={busy.has(key) ? '' : undefined} data-parent={members.length > 0 ? '' : undefined} data-open={familyOpen ? 'true' : undefined}>
                <a
                  class="session-row"
                  href={sessionHref(session)}
                  data-state={state}
                  data-archived={session.archived ? '' : undefined}
                  data-unread={session.unread && state !== 'working' ? '' : undefined}
                  data-rmx-prefetch="intent"
                >
                  {session.unread && state === 'ready' ? (
                    <span class="session-glyph session-unread" title="Unread">
                      <span class="session-unread-dot" />
                      <span class="sr-only">Unread: </span>
                    </span>
                  ) : (
                    <SessionGlyph state={state} />
                  )}
                  <span class="session-row-body">
                    <span class="session-row-title">
                      {sessionTitle(session)}
                    </span>
                    {preview && <span class="session-row-preview">{preview}</span>}
                  </span>
                  <span class="session-row-meta">
                    {showSandbox && (
                      <span class="session-chip" title="Sandbox">
                        <Icon name="sandbox" size={12} />
                        {session.sandboxName || session.sandboxId}
                      </span>
                    )}
                    {members.length > 0 && (
                      <span
                        class="session-chip family-chip"
                        aria-hidden="true"
                        data-state={mostUrgent(members.map(familyState))}
                        data-open={familyOpen ? '' : undefined}
                        mix={on('click', (event) => {
                          event.preventDefault()
                          event.stopPropagation()
                          toggleFamily(key)
                        })}
                      >
                        {familyOpen ? 'Hide' : `+${members.length}`}
                      </span>
                    )}
                    {owners[session.sandboxId] && (
                      <span class="session-chip" title="Owner">
                        <Icon name="user" size={12} />
                        {owners[session.sandboxId]}
                      </span>
                    )}
                    {session.cwd && (
                      <span class="session-chip session-chip-path" title={session.cwd}>
                        <Icon name="folder" size={12} />
                        <span class="session-chip-text">{shortenPath(session.cwd)}</span>
                      </span>
                    )}
                    {model && <span class="session-chip session-chip-model">{model}</span>}
                    {session.guest && (
                      <span class="session-chip session-chip-guest" title={session.guest.title}>
                        <Icon name="asterisk" size={12} />
                        <span class="session-chip-text">{session.guest.label}</span>
                      </span>
                    )}
                    {session.origin?.kind === 'routine' && (
                      <span class="session-chip session-chip-routine" title={session.origin.name ? `Started by routine ${session.origin.name}` : 'Started by a routine'}>
                        <Icon name="repeat" size={12} />
                        routine
                      </span>
                    )}
                    {session.origin?.kind === 'slack' && (
                      <span class="session-chip session-chip-slack" title={`Started from Slack in ${slackOriginLabel(session.origin)}`}>
                        <Icon name="slack" size={12} />
                        <span class="session-chip-text">{slackOriginLabel(session.origin)}</span>
                      </span>
                    )}
                  </span>
                  <span class="session-row-time">{state === 'working' ? 'now' : timeAgo(session.updatedAt, now).replace(' ago', '')}</span>
                </a>
                {members.length > 0 && (
                  <FamilyToggle states={members.map(familyState)} open={familyOpen} parentTitle={sessionTitle(session)} onToggle={() => toggleFamily(key)} />
                )}
                {onAction && (
                  <span class="session-row-actions">
                    {busy.has(key) ? (
                      <span class="session-row-action">
                        <Spinner size={13} />
                      </span>
                    ) : (
                      rowActions(session).map((item) => (
                        <button
                          key={item.action}
                          type="button"
                          class="session-row-action"
                          data-action={item.action}
                          aria-label={`${item.label} ${sessionTitle(session)}`}
                          title={item.label}
                          mix={on('click', () => {
                            if (item.action === 'delete') {
                              confirming = session
                              handle.update()
                              return
                            }
                            act(session, item.action)
                          })}
                        >
                          <Icon name={item.icon} size={14} />
                        </button>
                      ))
                    )}
                  </span>
                )}
              </li>,
              members.length > 0 && familyOpen && (
                <li key={`${key}/members`} class="session-family-members">
                  <SessionList sessions={members} now={now} showSandbox={showSandbox} owners={owners} onAction={onAction} />
                </li>
              ),
            ]
          })}
        </ul>
        {onAction && (
          <ConfirmDialog
            open={confirming !== null}
            title="Delete this session?"
            body={`“${confirming ? sessionTitle(confirming) : ''}” and its transcript are removed from the sandbox for good. This can’t be undone.`}
            confirmLabel="Delete session"
            onClose={() => {
              confirming = null
              handle.update()
            }}
            onConfirm={async () => {
              let session = confirming
              confirming = null
              handle.update()
              if (session) await act(session, 'delete')
            }}
          />
        )}
      </>
    )
  }
}

const sandboxSessionsShown = 8

export function SandboxSessions(handle: Handle<{ sandboxId: string; sandboxName: string; owner?: string; running: boolean; now: number; readOnly?: boolean; initial?: ClaudeSession[] | null }>) {
  let sessions: ClaudeSession[] | null = handle.props.running && handle.props.initial ? [...handle.props.initial].sort(byUpdated) : null
  let error: string | null = null
  let polling: AbortController | null = null
  let wasRunning = false
  let newOpen = false
  let showAll = false

  function start() {
    polling?.abort()
    polling = new AbortController()
    let pollingSignal = polling.signal
    let live = false
    watchLiveState((state) => {
      live = state === 'live'
    }, pollingSignal)
    let listing = pollWhileVisible(
      () => (live ? 20_000 : 5000),
      async (signal) => {
        try {
          let fresh = await api<ClaudeSession[]>(`/api/v1/sandboxes/${encodeURIComponent(handle.props.sandboxId)}/sessions`, { signal })
          sessions = (fresh ?? []).sort(byUpdated)
          error = null
        } catch (caught) {
          if (signal.aborted) return
          error = errorMessage(caught)
        }
        handle.update()
      },
      pollingSignal,
      { refreshGapMs: 1000 },
    )
    subscribe((event) => {
      if ((event.type === 'sessions' && event.sandboxId === handle.props.sandboxId) || event.type === 'resync') listing.refresh()
    }, pollingSignal)
  }

  handle.signal.addEventListener('abort', () => polling?.abort())

  return () => {
    let { running, now, sandboxName } = handle.props
    if (running && !wasRunning) handle.queueTask(start)
    if (!running && wasRunning) {
      polling?.abort()
      sessions = null
      error = null
    }
    wasRunning = running
    let active = sessions?.filter((session) => !session.archived) ?? null
    let count = active?.length ?? 0

    return (
      <section class="card">
        <div class="card-header">
          <h2 class="card-title nowrap">
            <Icon name="message" size={15} />
            Claude sessions
            {count > 0 && <span class="badge">{count}</span>}
          </h2>
          {running && !handle.props.readOnly && (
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
          <div style={{ padding: '4px' }}>
            <span class="skeleton session-skeleton" />
          </div>
        ) : !active || active.length === 0 ? (
          <div class="card-body">
            {handle.props.readOnly ? (
              <p class="muted">No Claude sessions yet.</p>
            ) : (
              <p class="muted">
                No Claude sessions yet. Start one here or with <code class="inline-code">ent use {sandboxName}</code> and <code class="inline-code">ent claude</code>.
              </p>
            )}
          </div>
        ) : (
          <>
            <SessionList
              sessions={showAll ? active : active.slice(0, sandboxSessionsShown)}
              now={now}
              showSandbox={false}
              onAction={(session, action) => {
                sessions = applySessionAction(sessions ?? [], session, action)
                handle.update()
              }}
            />
            {active.length > sandboxSessionsShown && (
              <button
                type="button"
                class="list-more"
                aria-expanded={showAll ? 'true' : 'false'}
                mix={on('click', () => {
                  showAll = !showAll
                  handle.update()
                })}
              >
                {showAll ? 'Show fewer' : `Show all ${active.length}`}
              </button>
            )}
          </>
        )}
        <NewSessionDialog
          open={newOpen}
          sandbox={{ id: handle.props.sandboxId, name: sandboxName, owner: handle.props.owner }}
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
