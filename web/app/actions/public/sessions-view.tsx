import { clientEntry, on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { api } from './api.ts'
import { Icon } from './icons.tsx'
import { NewSessionDialog } from './new-session-dialog.tsx'
import { byUpdated, sessionState, sessionTitle, timeBucket, timeBucketLabels, type SessionState, type TimeBucket } from './session-format.ts'
import { SessionGlyph, SessionList, applySessionAction, pollWhileVisible } from './session-parts.tsx'
import type { ClaudeSession } from './types.ts'
import { CodeBlock } from './ui.tsx'

type Filter = 'all' | 'waiting' | 'working' | 'archived'

const filters: { key: Filter; label: string }[] = [
  { key: 'all', label: 'All' },
  { key: 'waiting', label: 'Needs input' },
  { key: 'working', label: 'Working' },
  { key: 'archived', label: 'Archived' },
]

type GroupKey = 'waiting' | 'working' | TimeBucket

interface Group {
  key: GroupKey
  label: string
  glyph?: SessionState
  rows: ClaudeSession[]
}

const buckets: TimeBucket[] = ['today', 'yesterday', 'week', 'older']

function inFilter(session: ClaudeSession, filter: Filter) {
  if (filter === 'archived') return Boolean(session.archived)
  if (session.archived) return false
  return filter === 'all' || sessionState(session) === filter
}

function groupSessions(sessions: ClaudeSession[], now: number, pinActive: boolean): Group[] {
  let groups: Group[] = []
  let rest = sessions
  if (pinActive) {
    for (let state of ['waiting', 'working'] as const) {
      let rows = sessions.filter((session) => sessionState(session) === state)
      if (rows.length > 0) groups.push({ key: state, label: state === 'waiting' ? 'Needs input' : 'Working', glyph: state, rows })
    }
    rest = sessions.filter((session) => sessionState(session) === 'ready')
  }
  for (let bucket of buckets) {
    let rows = rest.filter((session) => timeBucket(session.updatedAt, now) === bucket)
    if (rows.length > 0) groups.push({ key: bucket, label: timeBucketLabels[bucket], rows })
  }
  return groups
}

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
  let collapsed = new Set<GroupKey>()
  let search: HTMLInputElement | null = null

  function openNew() {
    newOpen = true
    handle.update()
  }

  function toggleGroup(key: GroupKey) {
    if (collapsed.has(key)) collapsed.delete(key)
    else collapsed.add(key)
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
    let counts = Object.fromEntries(filters.map((item) => [item.key, sessions.filter((session) => inFilter(session, item.key)).length])) as Record<Filter, number>
    let normalized = query.trim().toLowerCase()
    let visible = sessions.filter((session) => matches(session, normalized) && inFilter(session, filter))
    let filtered = normalized !== '' || (filter !== 'all' && filter !== 'archived')
    let groups = groupSessions(visible, now, filter === 'all')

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
                  let count = counts[item.key]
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
                <p>{filtered ? 'No sessions match.' : filter === 'archived' ? 'Nothing archived. Archiving a session stops its Claude and keeps it here.' : 'Nothing here.'}</p>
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
                  let open = normalized !== '' || !collapsed.has(group.key)
                  return (
                    <section key={group.key} class="session-group" data-open={open ? 'true' : 'false'}>
                      <button type="button" class="session-group-head" aria-expanded={open ? 'true' : 'false'} mix={on('click', () => toggleGroup(group.key))}>
                        <Icon name="chevronRight" size={13} class="session-group-chevron" />
                        {group.glyph && <SessionGlyph state={group.glyph} />}
                        <span class="session-group-name">{group.label}</span>
                        <span class="session-group-count">{group.rows.length}</span>
                      </button>
                      {open && (
                        <SessionList
                          sessions={group.rows}
                          now={now}
                          onAction={(session, action) => {
                            sessions = applySessionAction(sessions, session, action)
                            handle.update()
                          }}
                        />
                      )}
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
