import { clientEntry, on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { Icon, type IconName } from './icons.tsx'
import { trackSoftKeyboard } from './keyboard.ts'
import { hideTabbarOnScroll } from './tabbar.ts'
import { subscribe, watchLiveState, watchServerVersion, type LiveState } from './live.ts'
import { loginPageHref } from './login-card.tsx'
import { byUpdated, isSessionPath, sessionHref, sessionTitle, shortenPath, workingThroughQueue } from './session-format.ts'
import { dismissToast, showToast, toast, watchToasts, type Toast } from './toast.ts'
import { setTitlePart } from './page-title.ts'
import type { ClaudeSession } from './types.ts'
import { ConfirmDialog, dismissOnOutside } from './ui.tsx'
import { signOutBody, signOutThisDevice } from './signed-in-account.ts'
import { NewSessionDialog } from './new-session-dialog.tsx'
import { FamilyToggle, familyState } from './family-toggle.tsx'
import { publishSessions, sidebarRecent } from './recent-sessions.ts'
import { insideKeyboardCapture } from './keyboard-capture.ts'
import { altShortcutLabel, matchesAltShortcut, newSessionShortcut } from './shortcuts.ts'
import { followAllSessions } from './all-sessions.ts'
import { sessionFamilies, sessionKey as familyKey } from './session-family.ts'
import { clampSidebarWidth, defaultSidebarWidth, maxSidebarWidth, minSidebarWidth, saveSidebarWidth } from './sidebar-width.ts'

export const Toaster = clientEntry(import.meta.url, function Toaster(handle: Handle<{ flash?: { tone: 'success' | 'error'; title: string; detail?: string }; announceSignInRequests: boolean }>) {
  let toasts: Toast[] = []

  handle.queueTask(() => {
    watchToasts((next) => {
      toasts = next
      handle.update()
    }, handle.signal)
    let flash = handle.props.flash
    if (flash) toast[flash.tone](flash.title, flash.detail)
    if (!handle.props.announceSignInRequests) return
    let announced = new Set<string>()
    subscribe((event) => {
      if (event.type !== 'app_request' || event.appRequest.kind !== 'pay' || event.appRequest.state !== 'asking') return
      let request = event.appRequest
      if (announced.has(request.id)) return
      announced.add(request.id)
      let sessionPath = `/sandboxes/${encodeURIComponent(request.sandboxName || request.sandboxId)}/sessions/${encodeURIComponent(request.claudeId ?? '')}`
      if (request.claudeId && location.pathname === sessionPath) return
      showToast('info', `Claude needs you to pay for ${request.appName}`, request.sandboxName, { href: request.claudeId ? sessionPath : `/sandboxes/${encodeURIComponent(request.sandboxName || request.sandboxId)}`, label: 'Open' }, 30_000)
    }, handle.signal)
    subscribe((event) => {
      if (event.type !== 'login_request' || event.loginRequest.state !== 'asking') return
      let request = event.loginRequest
      if (announced.has(request.id)) return
      announced.add(request.id)
      let sandboxPath = `/sandboxes/${encodeURIComponent(request.sandboxName || request.sandboxId)}/`
      if (location.pathname.startsWith(sandboxPath + 'sessions/') || location.pathname === loginPageHref(request)) return
      showToast('info', `Claude needs you to sign in to ${request.site}`, request.reason ? `${request.sandboxName}: ${request.reason}` : request.sandboxName, { href: loginPageHref(request), label: 'Sign in' }, 20_000)
    }, handle.signal)
  })

  return () => (
    <div class="toasts" role="status" aria-live="polite">
      {toasts.map((item) => (
        <div key={item.id} class={`toast ${item.tone}`}>
          <span class="toast-icon">
            <Icon name={item.tone === 'success' ? 'circleCheck' : item.tone === 'error' ? 'alert' : 'info'} />
          </span>
          <div>
            <div class="toast-title">{item.title}</div>
            {item.detail && <div class="toast-detail">{item.detail}</div>}
            {item.link && (
              <a class="link toast-link" href={item.link.href} data-rmx-document={item.link.document ? '' : undefined}>
                {item.link.label}
              </a>
            )}
          </div>
          <button type="button" class="icon-btn" aria-label="Dismiss" mix={on('click', () => dismissToast(item.id))}>
            <Icon name="x" size={14} />
          </button>
        </div>
      ))}
    </div>
  )
})

const liveLabels: Record<LiveState, string> = {
  connecting: 'Connecting…',
  live: 'Live',
  offline: 'Offline',
}

const connectingGraceMs = 2500

const remixDocumentReload = 'remix-document-reload'

function reloadWholeDocument() {
  let navigation = (window as { navigation?: { reload(options: { info: unknown }): unknown } }).navigation
  if (navigation) navigation.reload({ info: remixDocumentReload })
  else location.reload()
}

export const SessionMenu = clientEntry(import.meta.url, function SessionMenu(handle: Handle<{ version: string }>) {
  let shownState: LiveState = 'live'
  let connectingTimer: ReturnType<typeof setTimeout> | undefined
  let confirmingSignOut = false
  let serverVersion = ''

  handle.queueTask(() => {
    trackSoftKeyboard(handle.signal)
    hideTabbarOnScroll(handle.signal)
    handle.signal.addEventListener('abort', () => clearTimeout(connectingTimer))
    watchLiveState((next) => {
      clearTimeout(connectingTimer)
      if (next === 'connecting') {
        connectingTimer = setTimeout(() => {
          shownState = 'connecting'
          handle.update()
        }, connectingGraceMs)
        return
      }
      shownState = next
      handle.update()
    }, handle.signal)
    watchServerVersion((version) => {
      serverVersion = version
      handle.update()
    }, handle.signal)
  })

  return () => {
    let updateAvailable = handle.props.version !== 'dev' && serverVersion !== '' && serverVersion !== handle.props.version
    return (
      <div class="session">
        <span class="live" data-state={shownState} data-update={updateAvailable ? '' : undefined} title="Live updates from the ent server">
          <span class="live-dot" />
          <span class="live-label">{liveLabels[shownState]}</span>
          {!updateAvailable && <span class="live-version" title={handle.props.version}>{handle.props.version}</span>}
        </span>
        {updateAvailable && (
          <button
            type="button"
            class="update-pill"
            title="A newer ent is running on the server"
            aria-label="Reload to update"
            mix={on('click', reloadWholeDocument)}
          >
            <span class="update-pill-full">Reload to update</span>
            <span class="update-pill-short">Update</span>
          </button>
        )}
        <button
          type="button"
          class="icon-btn sign-out"
          title="Sign out"
          aria-label="Sign out"
          mix={on('click', () => {
            confirmingSignOut = true
            handle.update()
          })}
        >
          <Icon name="logout" size={15} />
        </button>
        <ConfirmDialog
          open={confirmingSignOut}
          title="Sign out?"
          body={signOutBody}
          confirmLabel="Sign out"
          confirmIcon="logout"
          onConfirm={signOutThisDevice}
          onClose={() => {
            confirmingSignOut = false
            handle.update()
          }}
        />
      </div>
    )
  }
})

const inboxKey = 'ent-inbox'

function readInbox() {
  try {
    let cached = JSON.parse(sessionStorage.getItem(inboxKey) ?? 'null') as ClaudeSession[] | null
    return Array.isArray(cached) ? cached : null
  } catch {
    return null
  }
}

const inboxWriteDelayMs = 5000
let inboxWrite: ReturnType<typeof setTimeout> | undefined
let inboxToWrite: (() => ClaudeSession[]) | null = null

function writeInbox(snapshot: () => ClaudeSession[]) {
  inboxToWrite = snapshot
  if (inboxWrite) return
  inboxWrite = setTimeout(flushInbox, inboxWriteDelayMs)
}

function flushInbox() {
  clearTimeout(inboxWrite)
  inboxWrite = undefined
  let snapshot = inboxToWrite
  inboxToWrite = null
  if (!snapshot) return
  try {
    sessionStorage.setItem(inboxKey, JSON.stringify(snapshot()))
  } catch {}
}

if (typeof window !== 'undefined') window.addEventListener('pagehide', flushInbox)

let inboxCount: number | undefined
const inboxCountListeners = new Set<(count: number) => void>()
const sessionChangeListeners = new Set<() => void>()
const sessionChanges = new Map<string, { session: ClaudeSession; at: number }>()

function sessionKey(session: Pick<ClaudeSession, 'sandboxId' | 'id'>) {
  return `${session.sandboxId}/${session.id}`
}

function withSessionChanges(sessions: ClaudeSession[], since: number) {
  let merged = sessions.map((session) => {
    let change = sessionChanges.get(sessionKey(session))
    return change && change.at > since ? change.session : session
  })
  let known = new Set(merged.map(sessionKey))
  for (let [key, change] of sessionChanges) if (change.at > since && !known.has(key)) merged.push(change.session)
  return merged
}

function publishInboxCount(count: number) {
  if (count === inboxCount) return
  inboxCount = count
  for (let listener of inboxCountListeners) listener(count)
}

export function reportSessionChange(session: ClaudeSession) {
  sessionChanges.set(sessionKey(session), { session, at: Date.now() })
  for (let listener of sessionChangeListeners) listener()
}

function needsAttention(session: ClaudeSession) {
  return !session.archived && (workingThroughQueue(session) || (session.running && (session.waiting || session.signIn || session.secret)) || session.unread)
}

function inboxOrder(session: ClaudeSession) {
  return { updatedAt: inboxState(session) === 'working' ? session.startedAt : session.updatedAt }
}

export function inboxEntries(list: ClaudeSession[], current: string) {
  let everything = list.filter((session) => !session.archived).map((session) => (isSessionPath(session, current) ? { ...session, unread: false } : session))
  let { families } = sessionFamilies(everything)
  let entries = families
    .map((family) => {
      let rootShown = needsAttention(family.root)
      let children = family.members.filter(needsAttention).sort((a, b) => stateRank[inboxState(a)] - stateRank[inboxState(b)] || byUpdated(inboxOrder(a), inboxOrder(b)))
      let shown = rootShown ? [family.root, ...children] : children
      let urgency = Math.min(...shown.map((session) => stateRank[inboxState(session)]))
      let latest = shown.map((session) => inboxOrder(session).updatedAt).sort().at(-1) ?? family.root.updatedAt
      let asking = (rootShown && asksForYou(family.root, false) ? 1 : 0) + children.filter((child) => asksForYou(child, true)).length
      return { family, children, shown, urgency, latest, asking }
    })
    .filter((entry) => entry.shown.length > 0)
    .sort((a, b) => a.urgency - b.urgency || byUpdated({ updatedAt: a.latest }, { updatedAt: b.latest }))
  return { entries, attention: entries.reduce((sum, entry) => sum + entry.asking, 0) }
}

export function inboxSnapshot(list: ClaudeSession[]) {
  let { rootOf } = sessionFamilies(list)
  let keep = new Set<ClaudeSession>()
  for (let session of list) {
    if (!needsAttention(session)) continue
    keep.add(session)
    keep.add(rootOf(session))
  }
  return list.filter((session) => keep.has(session))
}

export function sidebarSnapshot(list: ClaudeSession[], path: string) {
  let inbox = new Set(inboxSnapshot(list))
  let recent = new Set(sidebarRecent(list, path).map(familyKey))
  return list.filter((session) => inbox.has(session) || recent.has(familyKey(session)))
}

const openFamiliesKey = 'ent-inbox-open'

function readOpenFamilies() {
  try {
    let stored = JSON.parse(localStorage.getItem(openFamiliesKey) ?? '[]')
    return new Set<string>(Array.isArray(stored) ? stored : [])
  } catch {
    return new Set<string>()
  }
}

function writeOpenFamilies(open: Set<string>) {
  try {
    localStorage.setItem(openFamiliesKey, JSON.stringify([...open]))
  } catch {}
}

type InboxState = 'waiting' | 'working' | 'unread' | 'idle'

function inboxState(session: ClaudeSession): InboxState {
  if (session.archived) return 'idle'
  if (session.running && (session.signIn || session.secret)) return 'waiting'
  if (session.running && session.waiting && !session.working) return 'waiting'
  if (workingThroughQueue(session)) return 'working'
  return session.unread ? 'unread' : 'idle'
}

const stateRank: Record<InboxState, number> = { waiting: 0, unread: 1, working: 2, idle: 3 }

function asksForYou(session: ClaudeSession, isChild: boolean) {
  let state = inboxState(session)
  return isChild ? state === 'waiting' : state === 'waiting' || state === 'unread'
}

export const WorkingSessions = clientEntry(import.meta.url, function WorkingSessions(handle: Handle<{ sessions?: ClaudeSession[]; path: string }>) {
  let sessions = handle.props.sessions ?? []
  let sessionsKnown = handle.props.sessions !== undefined
  publishSessions(sessions)
  let fetchedAt = 0
  let openFamilies = new Set<string>()
  let showingCache = false

  function toggleFamily(key: string) {
    if (openFamilies.has(key)) openFamilies.delete(key)
    else openFamilies.add(key)
    writeOpenFamilies(openFamilies)
    handle.update()
  }

  handle.queueTask(() => {
    openFamilies = readOpenFamilies()
    let listener = () => {
      writeInbox(() => inboxSnapshot(withSessionChanges(sessions, fetchedAt)))
      handle.update()
    }
    sessionChangeListeners.add(listener)
    handle.signal.addEventListener('abort', () => sessionChangeListeners.delete(listener))
    window.addEventListener('popstate', () => handle.update(), { signal: handle.signal })
    let cached = handle.props.sessions ? null : readInbox()
    if (cached) {
      sessions = cached
      sessionsKnown = true
      showingCache = true
      handle.update()
    }
    let lastFetched = ''
    followAllSessions((fresh, startedAt) => {
      let fetched = JSON.stringify(fresh)
      let overridden = [...sessionChanges.values()].some((change) => change.at > fetchedAt)
      if (fetched === lastFetched && !overridden) {
        fetchedAt = startedAt
        return
      }
      lastFetched = fetched
      showingCache = false
      sessionsKnown = true
      sessions = fresh
      publishSessions(sessions)
      fetchedAt = startedAt
      writeInbox(() => inboxSnapshot(withSessionChanges(sessions, fetchedAt)))
      handle.update()
    }, handle.signal)
  })

  function renderRow(session: ClaudeSession, current: string, child: boolean) {
    let href = sessionHref(session)
    let state = inboxState(session)
    return (
      <a
        class="working-row"
        href={href}
        data-state={state}
        data-child={child ? '' : undefined}
        aria-current={isSessionPath(session, current) ? 'page' : undefined}
        data-rmx-prefetch="intent"
      >
        {state !== 'idle' && <span class="sr-only">{inboxStateLabels[state]}: </span>}
        {state === 'unread' ? (
          <span class="session-unread-dot" title="Unread" />
        ) : (
          <span class={`pill session-pill tone-${state === 'idle' ? 'ready' : state}`} data-transitional={state === 'idle' ? undefined : ''}>
            <span class="dot" />
          </span>
        )}
        <span class="working-body">
          <span class="working-name">{sessionTitle(session)}</span>
          <span class="working-meta">
            {state === 'waiting' ? 'Needs your input · ' : state === 'unread' ? 'New reply · ' : ''}
            {session.sandboxName || session.sandboxId}
            {!child && session.cwd ? ` · ${shortenPath(session.cwd)}` : ''}
          </span>
        </span>
      </a>
    )
  }

  return () => {
    let current = typeof location === 'undefined' ? handle.props.path : location.pathname
    let changed = withSessionChanges(sessions, fetchedAt)
    let { entries, attention } = inboxEntries(changed, current)
    let recent = showingCache ? [] : sidebarRecent(changed, current)
    if (typeof document !== 'undefined')
      handle.queueTask(() => {
        setTitlePart('count', attention > 0 ? `(${attention})` : '')
        publishInboxCount(attention)
      })
    return (
      <section class="working" aria-label="Sessions">
        {entries.length > 0 && <h2 class="working-heading">Needs you</h2>}
        {sessionsKnown && entries.length === 0 && recent.length === 0 && <p class="working-empty">Nothing needs you right now.</p>}
        <ul class="working-list" aria-label="Sessions that need you">
          {entries.map(({ family, children }) => {
            let key = familyKey(family.root)
            let holdsCurrent = children.some((child) => isSessionPath(child, current))
            let open = openFamilies.has(key) || (holdsCurrent && !showingCache)
            return (
              <li key={key} class="working-family" data-parent={children.length > 0 ? '' : undefined} data-open={open && children.length > 0 ? 'true' : 'false'}>
                {renderRow(family.root, current, false)}
                {children.length > 0 && (
                  <FamilyToggle states={children.map(familyState)} open={open} parentTitle={sessionTitle(family.root)} onToggle={() => toggleFamily(key)} />
                )}
                {open && children.length > 0 && (
                  <ul class="working-children">
                    {children.map((child) => (
                      <li key={familyKey(child)}>{renderRow(child, current, true)}</li>
                    ))}
                  </ul>
                )}
              </li>
            )
          })}
        </ul>
        {recent.length > 0 && (
          <>
            <h2 class="working-heading">Recent</h2>
            <ul class="working-list" aria-label="Recently opened sessions">
              {recent.map((session) => (
                <li key={familyKey(session)}>{renderRow(session, current, false)}</li>
              ))}
            </ul>
          </>
        )}
      </section>
    )
  }
})

const inboxStateLabels: Record<string, string> = { waiting: 'Needs input', working: 'Working', unread: 'Unread', idle: 'Idle' }

export const InboxBadge = clientEntry(import.meta.url, function InboxBadge(handle: Handle<{ initial?: number }>) {
  let count = handle.props.initial ?? 0

  handle.queueTask(() => {
    let listener = (next: number) => {
      count = next
      handle.update()
    }
    inboxCountListeners.add(listener)
    handle.signal.addEventListener('abort', () => inboxCountListeners.delete(listener))
    if (inboxCount !== undefined) listener(inboxCount)
  })

  return () => {
    if (count === 0) return null
    let label = `${count} ${count === 1 ? 'session needs' : 'sessions need'} you: a question to answer or a reply to read`
    return (
      <span class="nav-badge" title={label}>
        <span aria-hidden="true">{count > 9 ? '9+' : count}</span>
        <span class="sr-only">{label}</span>
      </span>
    )
  }
})

export interface NavMoreItem {
  href: string
  label: string
  icon: IconName
  current: boolean
  external?: boolean
  badge?: number
  badgeLabel?: string
}

export const NavMore = clientEntry(import.meta.url, function NavMore(handle: Handle<{ items: NavMoreItem[] }>) {
  let details: HTMLDetailsElement | null = null
  let close = dismissOnOutside(handle, () => details)

  return () => {
    let { items } = handle.props
    return (
      <details class="nav-more" mix={ref((node) => (details = node as HTMLDetailsElement))}>
        <summary class={items.some((item) => item.current) ? 'nav-link current' : 'nav-link'}>
          <Icon name="more" />
          More
          {items.some((item) => item.badge) && <span class="nav-dot" aria-hidden="true" />}
        </summary>
        <div class="nav-more-menu">
          {items.map((item) => (
            <a
              key={item.href}
              class="nav-more-link"
              href={item.href}
              target={item.external ? '_blank' : undefined}
              rel={item.external ? 'noopener' : undefined}
              aria-current={item.current ? 'page' : undefined}
              mix={on('click', close)}
            >
              <Icon name={item.icon} size={16} />
              {item.label}
              {item.external && <Icon name="external" size={12} class="nav-trail" />}
              {!!item.badge && (
                <span class="nav-badge warn" title={item.badgeLabel}>
                  {item.badge}
                </span>
              )}
            </a>
          ))}
        </div>
      </details>
    )
  }
})

export const NewSessionButton = clientEntry(import.meta.url, function NewSessionButton(handle: Handle<{ placement: 'nav' | 'bar' }>) {
  let open = false
  let shortcutLabel = ''
  let button: HTMLButtonElement | undefined

  function show() {
    open = true
    handle.update()
  }

  handle.queueTask(() => {
    shortcutLabel = altShortcutLabel(newSessionShortcut)
    handle.update()
    document.addEventListener(
      'keydown',
      (event) => {
        if (!matchesAltShortcut(event, newSessionShortcut) || event.repeat || insideKeyboardCapture(event.target)) return
        if (!button || button.getClientRects().length === 0) return
        event.preventDefault()
        if (!open && !document.querySelector('dialog[open]')) show()
      },
      { signal: handle.signal },
    )
  })

  return () => (
    <>
      <button
        type="button"
        class={`new-session-${handle.props.placement}`}
        aria-label="New session"
        aria-keyshortcuts={`Alt+${newSessionShortcut.key}`}
        title={shortcutLabel ? `New session (${shortcutLabel})` : 'New session'}
        mix={[ref((node) => (button = node as HTMLButtonElement)), on('click', show)]}
      >
        {shortcutLabel && handle.props.placement === 'nav' && <kbd class="new-session-key">{shortcutLabel}</kbd>}
        <Icon name="plus" size={handle.props.placement === 'nav' ? 14 : 18} />
      </button>
      <NewSessionDialog
        open={open}
        onClose={() => {
          open = false
          handle.update()
        }}
      />
    </>
  )
})

export const SidebarResizer = clientEntry(import.meta.url, function SidebarResizer(handle: Handle<{ width: number }>) {
  let width = handle.props.width

  function shell() {
    return document.querySelector<HTMLElement>('.app')
  }

  function currentWidth() {
    return clampSidebarWidth(document.querySelector('.sidebar')?.getBoundingClientRect().width ?? width)
  }

  function apply(next: number, save: boolean) {
    width = clampSidebarWidth(next)
    shell()?.style.setProperty('--sidebar-width', `${width}px`)
    if (save) saveSidebarWidth(width)
    handle.update()
  }

  function startResize(event: PointerEvent) {
    if (event.button !== 0) return
    event.preventDefault()
    let startX = event.clientX
    let startWidth = currentWidth()
    let root = document.documentElement
    let drag = new AbortController()
    root.dataset.sidebarResizing = ''
    let end = () => {
      drag.abort()
      delete root.dataset.sidebarResizing
      apply(width, true)
    }
    window.addEventListener('pointermove', (moveEvent) => apply(startWidth + moveEvent.clientX - startX, false), { signal: drag.signal })
    window.addEventListener('pointerup', end, { signal: drag.signal })
    window.addEventListener('pointercancel', end, { signal: drag.signal })
    window.addEventListener('blur', end, { signal: drag.signal })
    handle.signal.addEventListener('abort', () => drag.abort(), { signal: drag.signal })
  }

  const keyTargets: Record<string, () => number> = {
    ArrowRight: () => currentWidth() + 16,
    ArrowLeft: () => currentWidth() - 16,
    Home: () => minSidebarWidth,
    End: () => maxSidebarWidth,
  }

  function resizeByKey(event: KeyboardEvent) {
    let target = keyTargets[event.key]
    if (!target) return
    event.preventDefault()
    apply(target(), true)
  }

  return () => (
    <div
      class="sidebar-resize"
      role="separator"
      aria-orientation="vertical"
      aria-label="Resize sidebar"
      aria-valuenow={width}
      aria-valuemin={minSidebarWidth}
      aria-valuemax={maxSidebarWidth}
      title="Drag to resize, double-click to reset"
      tabIndex={0}
      mix={[
        on('pointerdown', (event) => startResize(event)),
        on('dblclick', () => apply(defaultSidebarWidth, true)),
        on('keydown', (event) => resizeByKey(event)),
      ]}
    />
  )
})
