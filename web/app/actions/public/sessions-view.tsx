import { clientEntry, on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { errorMessage } from './api.ts'
import { firstSessionCommands } from './format.ts'
import { Icon } from './icons.tsx'
import { NewSessionComposer, type ComposerSandbox, type Remembered } from './new-session-dialog.tsx'
import { byUpdated, sessionState, sessionTitle, timeBucket, timeBucketLabels, type SessionState, type TimeBucket } from './session-format.ts'
import { markRead } from './session-input.ts'
import { openedTime, readOpens, sortByRecentlyOpened } from './recent-sessions.ts'
import { followAllSessions } from './all-sessions.ts'
import { SessionGlyph, SessionList, applySessionAction } from './session-parts.tsx'
import { sessionFamilies, sessionKey, type Family } from './session-family.ts'
import { familyIsUnread, familyNeedsInput, isUnread, unreadFamilies } from './unread-rows.ts'
import type { ClaudeSession } from './types.ts'
import { CodeBlock, Spinner, moveRovingFocus, holdInPlace, revealSelectedTab } from './ui.tsx'
import { historyEntryKey, loadedByReloadOrHistory, readingPosition, rememberReadingPosition, traversedWithinPage } from './reading-position.ts'
import { toast } from './toast.ts'

const pinnedUnreadRows = 3

type Filter = 'all' | 'unread' | 'waiting' | 'working' | 'archived'

const filters: { key: Filter; label: string }[] = [
  { key: 'all', label: 'All' },
  { key: 'unread', label: 'Unread' },
  { key: 'waiting', label: 'Needs input' },
  { key: 'working', label: 'Working' },
  { key: 'archived', label: 'Archived' },
]

const emptyFilterText: Record<Filter, string> = {
  all: 'No sessions yet.',
  unread: 'All caught up. Sessions with replies you have not read show up here.',
  waiting: 'Nothing needs you. Sessions where Claude asks a question or waits for permission show up here.',
  working: 'Claude is not working on anything right now.',
  archived: 'Nothing archived. Archiving a session stops its Claude and keeps it here.',
}

type GroupKey = 'waiting' | 'unread' | 'working' | 'never' | TimeBucket

type Sort = 'updated' | 'opened'

const sorts: { key: Sort; label: string }[] = [
  { key: 'updated', label: 'Last updated' },
  { key: 'opened', label: 'Recently opened' },
]

const sortCookie = 'ent_sessions_sort'

export function sortFromCookies(cookieHeader: string | null): Sort {
  return cookieHeader?.match(new RegExp(`(?:^|;\\s*)${sortCookie}=opened`)) ? 'opened' : 'updated'
}

function writeSort(sort: Sort) {
  let maxAge = sort === 'opened' ? 60 * 60 * 24 * 365 : 0
  document.cookie = `${sortCookie}=${sort}; path=/; max-age=${maxAge}; samesite=lax`
}

interface Group {
  key: GroupKey
  label: string
  glyph?: SessionState
  rows: ClaudeSession[]
}

const buckets: TimeBucket[] = ['today', 'yesterday', 'week', 'older']

const firstPaintRows = 20
const revealStepRows = 25
const typingPauseMs = 250
const labelRefreshMs = 60_000

function inFilter(session: ClaudeSession, filter: Filter) {
  if (filter === 'archived') return Boolean(session.archived)
  if (session.archived) return false
  if (filter === 'unread') return isUnread(session)
  return filter === 'all' || sessionState(session) === filter
}

function rowsFor(visible: ClaudeSession[], filter: Filter, query: string, unreadRows: Family<ClaudeSession>[]): Family<ClaudeSession>[] {
  if (query === '' && filter === 'all') return sessionFamilies(visible).families
  if (query === '' && filter === 'unread') return unreadRows
  return visible.map((session) => ({ root: session, members: [] }))
}

function byStarted(a: ClaudeSession, b: ClaudeSession) {
  return Date.parse(b.startedAt || b.updatedAt) - Date.parse(a.startedAt || a.updatedAt)
}

function groupSessions(sessions: ClaudeSession[], now: number, pinActive: boolean, membersOf: (session: ClaudeSession) => ClaudeSession[] = () => [], zone?: string): Group[] {
  let groups: Group[] = []
  let familyOf = (session: ClaudeSession) => ({ root: session, members: membersOf(session) })
  let latest = (session: ClaudeSession) => [session, ...membersOf(session)].map((member) => member.updatedAt).sort().at(-1) ?? session.updatedAt
  let rest = sessions
  if (pinActive) {
    let waiting = sessions.filter((session) => familyNeedsInput(familyOf(session)))
    let unread = sessions.filter((session) => familyIsUnread(familyOf(session)))
    let working = sessions.filter((session) => !waiting.includes(session) && !unread.includes(session) && sessionState(session) === 'working').sort(byStarted)
    if (waiting.length > 0) groups.push({ key: 'waiting', label: 'Needs input', glyph: 'waiting', rows: waiting })
    if (unread.length > 0) groups.push({ key: 'unread', label: 'Unread', rows: unread })
    if (working.length > 0) groups.push({ key: 'working', label: 'Working', glyph: 'working', rows: working })
    rest = sessions.filter((session) => !waiting.includes(session) && !unread.includes(session) && !working.includes(session))
  }
  for (let bucket of buckets) {
    let rows = rest.filter((session) => timeBucket(latest(session), now, zone) === bucket)
    if (rows.length > 0) groups.push({ key: bucket, label: timeBucketLabels[bucket], rows })
  }
  return groups
}

function groupByOpened(sessions: ClaudeSession[], now: number, membersOf: (session: ClaudeSession) => ClaudeSession[], zone?: string): Group[] {
  let groups: Group[] = []
  let opens = readOpens()
  let familyOpened = new Map(sessions.map((session) => [session, Math.max(...[session, ...membersOf(session)].map((member) => openedTime(member, opens)))]))
  let ordered = sortByRecentlyOpened(sessions).sort((a, b) => familyOpened.get(b)! - familyOpened.get(a)!)
  let opened = ordered.filter((session) => familyOpened.get(session)! > 0)
  for (let bucket of buckets) {
    let rows = opened.filter((session) => timeBucket(new Date(familyOpened.get(session)!).toISOString(), now, zone) === bucket)
    if (rows.length > 0) groups.push({ key: bucket, label: `Opened ${timeBucketLabels[bucket].toLowerCase()}`, rows })
  }
  let never = ordered.filter((session) => familyOpened.get(session) === 0)
  if (never.length > 0) groups.push({ key: 'never', label: 'Not opened yet', rows: never })
  return groups
}

function matches(session: ClaudeSession, query: string) {
  if (!query) return true
  let haystack = [sessionTitle(session), session.sandboxName, session.cwd, session.lastMessage, session.lastPrompt, session.model].join(' ').toLowerCase()
  return query.split(/\s+/).every((word) => haystack.includes(word))
}

export const SessionsView = clientEntry(import.meta.url, function SessionsView(
  handle: Handle<{ sessions?: ClaudeSession[]; owners?: Record<string, string>; running?: ComposerSandbox[]; stopped?: ComposerSandbox[]; hasSandboxes?: boolean; defaultModel?: string; claudeMissing?: boolean; sizePrices?: Record<string, string>; remembered?: Remembered; sort?: Sort; now: number; zone?: string }>,
) {
  let sessions = [...(handle.props.sessions ?? [])].sort(byUpdated)
  let loaded = handle.props.sessions !== undefined
  let loadFailed = false
  let retryLoad: (() => void) | undefined
  let now = handle.props.now
  let filter: Filter = 'all'
  let sort: Sort = handle.props.sort ?? 'updated'
  let query = ''
  let collapsed = new Set<GroupKey>()
  let search: HTMLInputElement | null = null
  let filterList: HTMLElement | null = null
  let changedAt = 0
  let rowBudget = traversedWithinPage() ? Infinity : firstPaintRows
  let rowsWanted = 0
  let lastGroupKey: GroupKey | undefined
  let revealing = 0
  let restoreTo: number | undefined

  function restoreScrollAfterReveal() {
    let target = restoreTo
    restoreTo = undefined
    if (target === undefined || target <= window.scrollY) return
    window.scrollTo({ top: target, behavior: 'instant' })
  }

  function afterNextPaint(task: () => void) {
    requestAnimationFrame(() => setTimeout(task))
  }

  function revealMoreRows(reveal: number) {
    if (handle.signal.aborted || reveal !== revealing || rowBudget === Infinity) return
    rowBudget = restoreTo !== undefined || rowBudget + revealStepRows >= rowsWanted ? Infinity : rowBudget + revealStepRows
    handle.update()
    if (rowBudget !== Infinity) afterNextPaint(() => revealMoreRows(reveal))
    else if (restoreTo !== undefined) handle.queueTask(restoreScrollAfterReveal)
  }

  function paintFewRowsFirst() {
    rowBudget = firstPaintRows
    let reveal = ++revealing
    afterNextPaint(() => revealMoreRows(reveal))
  }

  let typingPause: ReturnType<typeof setTimeout> | undefined

  function paintFewRowsWhileTyping() {
    rowBudget = firstPaintRows
    let reveal = ++revealing
    clearTimeout(typingPause)
    typingPause = setTimeout(() => revealMoreRows(reveal), typingPauseMs)
  }

  function changeLocally(next: ClaudeSession[]) {
    sessions = next
    changedAt = Date.now()
    handle.update()
  }

  async function markAllRead(button: HTMLElement) {
    let unread = sessions.filter(isUnread)
    if (document.activeElement === button) document.querySelector<HTMLElement>('.session-sort-select, .session-search input')?.focus()
    changeLocally(sessions.map((session) => (isUnread(session) ? { ...session, unread: false } : session)))
    let failed = new Set<string>()
    let firstError: unknown = null
    await Promise.all(
      unread.map((session) =>
        markRead({ sandboxId: session.sandboxId, sessionId: session.id }, session.lastReplyAt).catch((error) => {
          failed.add(sessionKey(session))
          firstError ??= error
        }),
      ),
    )
    if (failed.size === 0 || handle.signal.aborted) return
    changeLocally(sessions.map((session) => (failed.has(sessionKey(session)) ? { ...session, unread: true } : session)))
    toast.error(failed.size === 1 ? 'Could not mark a session read' : `Could not mark ${failed.size} sessions read`, errorMessage(firstError))
  }

  function toggleGroup(key: GroupKey) {
    if (collapsed.has(key)) {
      collapsed.delete(key)
      if (key === lastGroupKey && rowBudget === Infinity) revealOpenedLastGroup()
    } else collapsed.add(key)
    handle.update()
  }

  function revealOpenedLastGroup() {
    rowBudget = rowsWanted + firstPaintRows
    let reveal = ++revealing
    afterNextPaint(() => revealMoreRows(reveal))
  }

  handle.signal.addEventListener('abort', () => clearTimeout(typingPause))

  handle.queueTask(() => {
    if (rowBudget !== Infinity && loadedByReloadOrHistory()) restoreTo = readingPosition(historyEntryKey())
    let forgetRestore = () => (restoreTo = undefined)
    for (let type of ['wheel', 'touchstart', 'keydown', 'pointerdown']) window.addEventListener(type, forgetRestore, { once: true, passive: true, signal: handle.signal })
    window.addEventListener('pagehide', () => rememberReadingPosition(historyEntryKey(), window.scrollY), { signal: handle.signal })
    afterNextPaint(() => revealMoreRows(revealing))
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
    let feed = followAllSessions((fresh, startedAt) => {
      if (startedAt <= changedAt) return
      let next = [...fresh].sort(byUpdated)
      let labelsMoved = Date.now() - now >= labelRefreshMs
      if (loaded && !labelsMoved && JSON.stringify(next) === JSON.stringify(sessions)) return
      loaded = true
      loadFailed = false
      sessions = next
      now = Date.now()
      handle.update()
    }, handle.signal, () => {
      if (loaded || loadFailed) return
      loadFailed = true
      handle.update()
    })
    retryLoad = () => feed.refresh()
    if (!loaded) feed.refresh()
  })

  function selectFilter(next: Filter) {
    if (next === filter) return
    let tabsTop = filterList?.getBoundingClientRect().top
    filter = next
    paintFewRowsFirst()
    handle.update()
    handle.queueTask(() => {
      revealSelectedTab(filterList)
      holdInPlace(filterList, tabsTop)
    })
  }

  function isOpen(group: Group) {
    return query.trim() !== '' || !collapsed.has(group.key)
  }

  function renderGroup(group: Group, membersOf: (session: ClaudeSession) => ClaudeSession[], hidden = false, rows = group.rows) {
    let open = isOpen(group)
    return (
      <section key={group.key} class="session-group" data-open={open ? 'true' : 'false'} data-pinned={hidden ? '' : undefined}>
        <button type="button" class="session-group-head" aria-expanded={open ? 'true' : 'false'} mix={on('click', () => toggleGroup(group.key))}>
          <Icon name="chevronRight" size={13} class="session-group-chevron" />
          {group.glyph && <SessionGlyph state={group.glyph} decorative />}
          {group.key === 'unread' && (
            <span class="session-glyph session-unread" aria-hidden="true">
              <span class="session-unread-dot" />
            </span>
          )}
          <span class="session-group-name">{group.label}</span>
          <span class="session-group-count">{group.rows.length}</span>
        </button>
        {open && (
          <SessionList
            sessions={rows}
            owners={handle.props.owners}
            now={now}
            onAction={(session, action) => changeLocally(applySessionAction(sessions, session, action))}
            membersOf={membersOf}
          />
        )}
      </section>
    )
  }

  return () => {
    let unreadRows = unreadFamilies(sessions)
    let counts = Object.fromEntries(
      filters.map((item) => [item.key, item.key === 'unread' ? unreadRows.length : sessions.filter((session) => inFilter(session, item.key)).length]),
    ) as Record<Filter, number>
    let normalized = query.trim().toLowerCase()
    let visible = sessions.filter((session) => matches(session, normalized) && inFilter(session, filter))
    let filtered = normalized !== '' || (filter !== 'all' && filter !== 'archived')
    let families = rowsFor(visible, filter, normalized, unreadRows)
    let membersByRoot = new Map(families.map((family) => [sessionKey(family.root), family.members]))
    let membersOf = (session: ClaudeSession) => membersByRoot.get(sessionKey(session)) ?? []
    let roots = families.map((family) => family.root)
    if (filter === 'working') roots.sort(byStarted)
    let groups = sort === 'opened' ? groupByOpened(roots, now, membersOf, handle.props.zone) : groupSessions(roots, now, filter === 'all', membersOf, handle.props.zone)
    let pinned = filter === 'all' && normalized === '' ? groups.filter((group) => group.key === 'waiting' || group.key === 'unread') : []
    let remaining = rowBudget
    rowsWanted = groups.reduce((total, group) => total + (isOpen(group) ? group.rows.length : 0), 0)
    lastGroupKey = groups.at(-1)?.key

    return (
      <div class="page sessions-page">
        <div class="page-header">
          <div>
            <h1 class="page-title">Sessions</h1>
            <p class="page-subtitle">Claude Code across your sandboxes.</p>
          </div>
        </div>

        <NewSessionComposer
          sessions={sessions}
          running={handle.props.running}
          stopped={handle.props.stopped}
          hasSandboxes={handle.props.hasSandboxes}
          defaultModel={handle.props.defaultModel}
          claudeMissing={handle.props.claudeMissing}
          sizePrices={handle.props.sizePrices}
          remembered={handle.props.remembered}
          inline
          focus
        />

        {pinned.length > 0 && (
          <div class="session-groups needs-you-first">
            {pinned.map((group) => {
              let capped = group.key === 'unread' && group.rows.length > pinnedUnreadRows
              return [
                renderGroup(group, membersOf, false, capped ? group.rows.slice(0, pinnedUnreadRows) : group.rows),
                capped && isOpen(group) && (
                  <button key="unread-more" type="button" class="btn btn-sm btn-ghost needs-you-more" mix={on('click', () => selectFilter('unread'))}>
                    All {group.rows.length} unread
                  </button>
                ),
              ]
            })}
          </div>
        )}

        {!loaded && loadFailed ? (
          <p class="hint session-list-loading" role="status">
            <Icon name="alert" size={14} /> Could not load your sessions.
            <button type="button" class="btn btn-sm btn-ghost" mix={on('click', () => retryLoad?.())}>
              Try again
            </button>
          </p>
        ) : !loaded ? (
          <p class="hint session-list-loading loading-late" role="status">
            <Spinner size={13} /> Loading sessions…
          </p>
        ) : sessions.length === 0 ? (
          <div class="card empty">
            <div class="empty-icon">
              <Icon name="message" size={24} />
            </div>
            <h2>No Claude sessions yet</h2>
            <p>Sessions you start here or from a terminal show up as soon as Claude Code runs in a sandbox.</p>
            <CodeBlock code={firstSessionCommands(handle.props.running?.[0]?.name ?? handle.props.stopped?.[0]?.name)} />
          </div>
        ) : (
          <>
            <div class="session-toolbar-wrap">
              <div class="session-toolbar">
                <div
                  class="session-filters"
                  role="tablist"
                  aria-label="Filter sessions"
                  mix={[
                    ref((node) => (filterList = node)),
                    on('keydown', (event) => {
                      let next = moveRovingFocus(event, '[role="tab"]')
                      if (next) selectFilter(next.dataset.filter as Filter)
                    }),
                  ]}
                >
                  {filters.map((item) => {
                    let count = counts[item.key]
                    return (
                      <button
                        key={item.key}
                        type="button"
                        role="tab"
                        class="session-filter"
                        id={`session-filter-${item.key}`}
                        aria-controls="session-filter-panel"
                        data-filter={item.key}
                        data-tone={count > 0 ? item.key : undefined}
                        aria-selected={filter === item.key ? 'true' : 'false'}
                        tabIndex={filter === item.key ? 0 : -1}
                        mix={on('click', () => selectFilter(item.key))}
                      >
                        {item.label}
                        <span class="session-filter-count">{count}</span>
                      </button>
                    )
                  })}
                </div>
                {sessions.some(isUnread) && (
                  <button type="button" class="btn btn-sm btn-ghost session-mark-read" aria-label="Mark all read" mix={on('click', (event) => markAllRead(event.currentTarget))}>
                    <Icon name="check" size={14} />
                    <span class="session-mark-read-long">Mark all read</span>
                    <span class="session-mark-read-short">Read all</span>
                  </button>
                )}
                <label class="session-sort" title="Sort sessions">
                  <Icon name="sort" size={13} />
                  <span class="session-sort-value">{sorts.find((item) => item.key === sort)?.label}</span>
                  <Icon name="chevronDown" size={12} />
                  <select
                    class="session-sort-select"
                    aria-label="Sort sessions"
                    mix={on('change', (event) => {
                      sort = event.currentTarget.value === 'opened' ? 'opened' : 'updated'
                      writeSort(sort)
                      paintFewRowsFirst()
                      handle.update()
                    })}
                  >
                    {sorts.map((item) => (
                      <option key={item.key} value={item.key} selected={item.key === sort}>
                        {item.label}
                      </option>
                    ))}
                  </select>
                </label>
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
                        paintFewRowsWhileTyping()
                        handle.update()
                      }),
                      on('keydown', (event) => {
                        if (event.key !== 'Escape') return
                        if (query) paintFewRowsFirst()
                        query = ''
                        event.currentTarget.blur()
                        handle.update()
                      }),
                    ]}
                  />
                  <kbd class="session-search-key">/</kbd>
                </label>
              </div>
            </div>

            <div role="tabpanel" id="session-filter-panel" aria-labelledby={`session-filter-${filter}`}>
              {families.length === 0 ? (
                <div class="session-none">
                  <Icon name="search" size={18} />
                  <p>{normalized !== '' ? 'No sessions match.' : emptyFilterText[filter]}</p>
                  {filtered && (
                    <button
                      type="button"
                      class="btn btn-sm"
                      mix={on('click', () => {
                        filter = 'all'
                        query = ''
                        paintFewRowsFirst()
                        handle.update()
                      })}
                    >
                      {normalized === '' ? 'Show all sessions' : filter === 'all' ? 'Clear search' : 'Clear search and filter'}
                    </button>
                  )}
                </div>
              ) : (
                <div class="session-groups">
                  {groups.map((group) => {
                    let rows = isOpen(group) ? group.rows.slice(0, remaining) : []
                    remaining = Math.max(0, remaining - rows.length)
                    return renderGroup(group, membersOf, pinned.includes(group), rows)
                  })}
                </div>
              )}
            </div>
          </>
        )}
      </div>
    )
  }
})
