import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { plainText } from './markdown.ts'
import { modelVersion } from './session-models.ts'
import type { IconName } from './icons.tsx'
import { byUpdated, promptSummary, sessionHref, sessionState, sessionTitle, shortenPath, type SessionState } from './session-format.ts'
import type { ClaudeSession } from './types.ts'
import { NewSessionDialog } from './new-session-dialog.tsx'
import { archiveSession, deleteSession, interruptSession, restoreSession } from './session-input.ts'
import { toast } from './toast.ts'
import { pollWhileVisible } from './poll.ts'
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
    toast.error(actionVerbs[action].failed, errorMessage(error))
    return false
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

function familyUrgency(members: ClaudeSession[]) {
  if (members.some((member) => sessionState(member) === 'waiting')) return 'waiting'
  if (members.some((member) => sessionState(member) === 'working')) return 'working'
  if (members.some((member) => member.unread)) return 'unread'
  return 'ready'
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
            let urgent = familyUrgency(members)
            let preview = (state === 'waiting' && session.waitingFor?.trim()) || plainText(session.lastMessage ?? '') || promptSummary(session.lastPrompt ?? '').trim()
            let model = modelVersion(session.model)
            return [
              <li key={key} class="session-item" data-busy={busy.has(key) ? '' : undefined} data-parent={members.length > 0 ? '' : undefined} data-open={familyOpen ? 'true' : undefined}>
                {members.length > 0 && (
                  <button
                    type="button"
                    class="session-family-toggle"
                    aria-expanded={familyOpen ? 'true' : 'false'}
                    aria-label={`${familyOpen ? 'Hide' : 'Show'} ${members.length} session${members.length === 1 ? '' : 's'} started from ${sessionTitle(session)}`}
                    mix={on('click', () => toggleFamily(key))}
                  >
                    <Icon name="chevronRight" size={13} />
                  </button>
                )}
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
                      {members.length > 0 && !familyOpen && (
                        <span class="session-folded" data-state={urgent} title={`${members.length} session${members.length === 1 ? '' : 's'} started from this one`}>
                          {' '}({members.length})
                        </span>
                      )}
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
                    {owners[session.sandboxId] && (
                      <span class="session-chip" title="Owner">
                        <Icon name="user" size={12} />
                        {owners[session.sandboxId]}
                      </span>
                    )}
                    {session.cwd && (
                      <span class="session-chip session-chip-path" title={session.cwd}>
                        <Icon name="folder" size={12} />
                        {shortenPath(session.cwd)}
                      </span>
                    )}
                    {model && <span class="session-chip session-chip-model">{model}</span>}
                    {session.origin?.kind === 'routine' && (
                      <span class="session-chip session-chip-routine" title={session.origin.name ? `Started by routine ${session.origin.name}` : 'Started by a routine'}>
                        <Icon name="repeat" size={12} />
                        routine
                      </span>
                    )}
                  </span>
                  <span class="session-row-time">{state === 'working' ? 'now' : timeAgo(session.updatedAt, now).replace(' ago', '')}</span>
                </a>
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
            body={`“${confirming ? sessionTitle(confirming) : ''}” and its transcript are removed from the sandbox for good. This can't be undone.`}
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
          error = errorMessage(caught)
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
        ) : !active || active.length === 0 ? (
          <div class="card-body">
            <p class="muted">
              No Claude sessions yet. Start one here or with <code class="inline-code">bat use {sandboxName}</code> and <code class="inline-code">bat claude</code>.
            </p>
          </div>
        ) : (
          <SessionList
            sessions={active}
            now={now}
            showSandbox={false}
            onAction={(session, action) => {
              sessions = applySessionAction(sessions ?? [], session, action)
              handle.update()
            }}
          />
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
