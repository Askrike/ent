import { clientEntry, on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { api } from './api.ts'
import { Icon } from './icons.tsx'
import { NewSessionDialog } from './new-session-dialog.tsx'
import { byUpdated, sessionState, sessionTitle, type SessionState } from './session-format.ts'
import { SessionGlyph, SessionList, pollWhileVisible } from './session-parts.tsx'
import type { ClaudeSession } from './types.ts'
import { CodeBlock } from './ui.tsx'

type Filter = 'all' | SessionState

const filters: { key: Filter; label: string }[] = [
  { key: 'all', label: 'All' },
  { key: 'waiting', label: 'Needs input' },
  { key: 'working', label: 'Working' },
  { key: 'idle', label: 'Idle' },
  { key: 'ended', label: 'Ended' },
]

const groups: { state: SessionState; label: string }[] = [
  { state: 'waiting', label: 'Needs input' },
  { state: 'working', label: 'Working' },
  { state: 'idle', label: 'Idle' },
  { state: 'ended', label: 'Ended' },
]

function matches(session: ClaudeSession, query: string) {
  if (!query) return true
  let haystack = [sessionTitle(session), session.sandboxName, session.cwd, session.lastMessage, session.lastPrompt, session.model].join(' ').toLowerCase()
  return query.split(/\s+/).every((word) => haystack.includes(word))
}

export const SessionsView = clientEntry(import.meta.url, function SessionsView(handle: Handle<{ sessions: ClaudeSession[]; now: number }>) {
  let sessions = [...handle.props.sessions].sort(byUpdated)
  let now = handle.props.now
  let newOpen = false
  let filter: Filter = 'all'
  let query = ''
  let collapsed = new Set<SessionState>(['ended'])
  let search: HTMLInputElement | null = null

  function openNew() {
    newOpen = true
    handle.update()
  }

  function toggleGroup(state: SessionState) {
    if (collapsed.has(state)) collapsed.delete(state)
    else collapsed.add(state)
    handle.update()
  }

  handle.queueTask(() => {
    document.addEventListener(
      'keydown',
      (event) => {
        let target = event.target as HTMLElement | null
        let typing = target?.matches('input, textarea, select, [contenteditable]')
        if (event.key === '/' && !typing && !event.metaKey && !event.ctrlKey) {
          event.preventDefault()
          search?.focus()
        }
      },
      { signal: handle.signal },
    )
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
    let counts: Record<SessionState, number> = { waiting: 0, working: 0, idle: 0, ended: 0 }
    for (let session of sessions) counts[sessionState(session)]++
    let normalized = query.trim().toLowerCase()
    let visible = sessions.filter((session) => matches(session, normalized) && (filter === 'all' || sessionState(session) === filter))
    let filtered = normalized !== '' || filter !== 'all'

    return (
      <div class="page sessions-page">
        <div class="page-header">
          <div>
            <h1 class="page-title">Sessions</h1>
            <p class="page-subtitle">Claude Code across your sandboxes.</p>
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
            <CodeBlock code={'bat use my-sandbox\nbat claude'} />
          </div>
        ) : (
          <>
            <div class="session-toolbar">
              <div class="session-filters" role="tablist">
                {filters.map((item) => {
                  let count = item.key === 'all' ? sessions.length : counts[item.key]
                  return (
                    <button
                      key={item.key}
                      type="button"
                      role="tab"
                      class="session-filter"
                      data-tone={item.key}
                      aria-selected={filter === item.key ? 'true' : 'false'}
                      mix={on('click', () => {
                        filter = item.key
                        handle.update()
                      })}
                    >
                      {item.label}
                      <span class="session-filter-count">{count}</span>
                    </button>
                  )
                })}
              </div>
              <label class="session-search">
                <Icon name="search" size={14} />
                <input
                  type="search"
                  placeholder="Search sessions"
                  aria-label="Search sessions"
                  value={query}
                  mix={[
                    ref((node) => {
                      search = node
                    }),
                    on('input', (event) => {
                      query = event.currentTarget.value
                      handle.update()
                    }),
                    on('keydown', (event) => {
                      if (event.key !== 'Escape') return
                      query = ''
                      event.currentTarget.blur()
                      handle.update()
                    }),
                  ]}
                />
                <kbd class="session-search-key">/</kbd>
              </label>
            </div>

            {visible.length === 0 ? (
              <div class="session-none">
                <Icon name="search" size={18} />
                <p>{filtered ? 'No sessions match.' : 'Nothing here.'}</p>
                {filtered && (
                  <button
                    type="button"
                    class="btn btn-sm"
                    mix={on('click', () => {
                      filter = 'all'
                      query = ''
                      handle.update()
                    })}
                  >
                    Clear filters
                  </button>
                )}
              </div>
            ) : (
              <div class="session-groups">
                {groups.map((group) => {
                  let rows = visible.filter((session) => sessionState(session) === group.state)
                  if (rows.length === 0) return null
                  let open = filtered || !collapsed.has(group.state)
                  return (
                    <section key={group.state} class="session-group" data-open={open ? 'true' : 'false'}>
                      <button type="button" class="session-group-head" aria-expanded={open ? 'true' : 'false'} mix={on('click', () => toggleGroup(group.state))}>
                        <Icon name="chevronRight" size={13} class="session-group-chevron" />
                        <SessionGlyph state={group.state} />
                        <span class="session-group-name">{group.label}</span>
                        <span class="session-group-count">{rows.length}</span>
                      </button>
                      {open && <SessionList sessions={rows} now={now} />}
                    </section>
                  )
                })}
              </div>
            )}
          </>
        )}

        <NewSessionDialog
          open={newOpen}
          sessions={sessions}
          onClose={() => {
            newOpen = false
            handle.update()
          }}
        />
      </div>
    )
  }
})
