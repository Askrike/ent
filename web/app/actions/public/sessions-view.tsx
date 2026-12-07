import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api } from './api.ts'
import { Icon } from './icons.tsx'
import { NewSessionDialog } from './new-session-dialog.tsx'
import { byUpdated } from './session-format.ts'
import { SessionList, pollWhileVisible } from './session-parts.tsx'
import type { ClaudeSession } from './types.ts'
import { CodeBlock } from './ui.tsx'

export const SessionsView = clientEntry(import.meta.url, function SessionsView(handle: Handle<{ sessions: ClaudeSession[]; now: number }>) {
  let sessions = [...handle.props.sessions].sort(byUpdated)
  let now = handle.props.now
  let newOpen = false

  function openNew() {
    newOpen = true
    handle.update()
  }

  handle.queueTask(() => {
    pollWhileVisible(
      5000,
      async (signal) => {
        let fresh = await api<ClaudeSession[]>('/api/v1/sessions', { signal })
        sessions = (fresh ?? []).sort(byUpdated)
        now = Date.now()
        handle.update()
      },
      handle.signal,
    )
  })

  return () => {
    let active = sessions.filter((session) => session.running)
    let ended = sessions.filter((session) => !session.running)
    let working = active.filter((session) => session.working).length
    let waiting = active.filter((session) => session.waiting && !session.working).length

    return (
      <div class="page sessions-page">
        <div class="page-header">
          <div>
            <h1 class="page-title">Sessions</h1>
            <p class="page-subtitle">
              {sessions.length === 0
                ? 'Claude Code sessions across your running sandboxes.'
                : `${active.length} active${working ? `, ${working} working` : ''}${waiting ? `, ${waiting} need${waiting === 1 ? 's' : ''} input` : ''} across your sandboxes.`}
            </p>
          </div>
          <button type="button" class="btn btn-primary" mix={on('click', openNew)}>
            <Icon name="plus" size={15} />
            New session
          </button>
        </div>

        {sessions.length === 0 ? (
          <div class="card empty">
            <div class="empty-icon">
              <Icon name="message" size={24} />
            </div>
            <h2>No Claude sessions yet</h2>
            <p>Sessions show up here as soon as Claude Code runs in a sandbox. Follow along live and send prompts from your phone.</p>
            <button type="button" class="btn btn-primary" mix={on('click', openNew)}>
              <Icon name="plus" size={15} />
              New session
            </button>
            <CodeBlock code="bat claude my-sandbox" />
          </div>
        ) : (
          <div class="stack">
            {active.length > 0 && (
              <section class="session-group">
                <h2 class="session-group-title">Active</h2>
                <div class="card">
                  <SessionList sessions={active} now={now} />
                </div>
              </section>
            )}
            {ended.length > 0 && (
              <section class="session-group">
                <h2 class="session-group-title">Ended</h2>
                <div class="card">
                  <SessionList sessions={ended} now={now} />
                </div>
              </section>
            )}
          </div>
        )}

        <NewSessionDialog
          open={newOpen}
          onClose={() => {
            newOpen = false
            handle.update()
          }}
        />
      </div>
    )
  }
})
