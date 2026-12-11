import { clientEntry, on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { api } from './api.ts'
import { Icon, type IconName } from './icons.tsx'
import { trackSoftKeyboard } from './keyboard.ts'
import { hideTabbarOnScroll } from './tabbar.ts'
import { watchLiveState, watchServerVersion, type LiveState } from './live.ts'
import { byUpdated, sessionHref, sessionTitle, shortenPath } from './session-format.ts'
import { pollWhileVisible } from './poll.ts'
import { dismissToast, toast, watchToasts, type Toast } from './toast.ts'
import { setTitlePart } from './page-title.ts'
import type { ClaudeSession } from './types.ts'
import { ConfirmDialog } from './ui.tsx'
import { NewSessionDialog } from './new-session-dialog.tsx'
import { altShortcutLabel, matchesAltShortcut, newSessionShortcut } from './shortcuts.ts'

export const Toaster = clientEntry(import.meta.url, function Toaster(handle: Handle<{ flash?: { tone: 'success' | 'error'; title: string; detail?: string } }>) {
  let toasts: Toast[] = []

  handle.queueTask(() => {
    watchToasts((next) => {
      toasts = next
      handle.update()
    }, handle.signal)
    let flash = handle.props.flash
    if (flash) toast[flash.tone](flash.title, flash.detail)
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
              <a class="link toast-link" href={item.link.href}>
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

const remixDocumentReload = 'remix-document-reload'

function reloadWholeDocument() {
  let navigation = (window as { navigation?: { reload(options: { info: unknown }): unknown } }).navigation
  if (navigation) navigation.reload({ info: remixDocumentReload })
  else location.reload()
}

export const SessionMenu = clientEntry(import.meta.url, function SessionMenu(handle: Handle<{ version: string }>) {
  let state: LiveState = 'connecting'
  let confirmingSignOut = false
  let serverVersion = ''

  async function signOut() {
    try {
      await api('/api/v1/auth/logout', { method: 'POST' })
    } catch {}
    try {
      sessionStorage.clear()
    } catch {}
    navigator.serviceWorker?.controller?.postMessage('clear-pages')
    location.href = '/login'
  }

  handle.queueTask(() => {
    trackSoftKeyboard(handle.signal)
    hideTabbarOnScroll(handle.signal)
    watchLiveState((next) => {
      state = next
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
        <span class="live" data-state={state} data-update={updateAvailable ? '' : undefined} title="Live updates from the båt server">
          <span class="live-dot" />
          <span class="live-label">{liveLabels[state]}</span>
          {!updateAvailable && <span class="live-version">{handle.props.version}</span>}
        </span>
        {updateAvailable && (
          <button
            type="button"
            class="update-pill"
            title="A newer båt is running on the server"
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
          body="You will need to sign in with GitHub again to use the dashboard on this device."
          confirmLabel="Sign out"
          confirmIcon="logout"
          onConfirm={signOut}
          onClose={() => {
            confirmingSignOut = false
            handle.update()
          }}
        />
      </div>
    )
  }
})

const inboxKey = 'bat-inbox'

function readInbox() {
  try {
    let cached = JSON.parse(sessionStorage.getItem(inboxKey) ?? 'null') as ClaudeSession[] | null
    return Array.isArray(cached) ? cached : null
  } catch {
    return null
  }
}

function writeInbox(sessions: ClaudeSession[]) {
  try {
    sessionStorage.setItem(inboxKey, JSON.stringify(sessions))
  } catch {}
}

let inboxCount = 0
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
  return !session.archived && ((session.running && (session.working || session.waiting)) || session.unread)
}

export const WorkingSessions = clientEntry(import.meta.url, function WorkingSessions(handle: Handle<{ sessions: ClaudeSession[] }>) {
  let sessions = handle.props.sessions
  let fetchedAt = 0

  handle.queueTask(() => {
    let listener = () => {
      writeInbox(withSessionChanges(sessions, fetchedAt).filter(needsAttention))
      handle.update()
    }
    sessionChangeListeners.add(listener)
    handle.signal.addEventListener('abort', () => sessionChangeListeners.delete(listener))
    window.addEventListener('popstate', () => handle.update(), { signal: handle.signal })
    let cached = readInbox()
    if (cached) {
      sessions = cached
      handle.update()
    }
    pollWhileVisible(
      5000,
      async (signal) => {
        let startedAt = Date.now()
        let fresh = await api<ClaudeSession[]>('/api/v1/sessions', { signal })
        sessions = fresh ?? []
        fetchedAt = startedAt
        writeInbox(withSessionChanges(sessions, fetchedAt).filter(needsAttention))
        handle.update()
      },
      handle.signal,
    )
  })

  return () => {
    let current = typeof location === 'undefined' ? '' : location.pathname
    let rank = (session: ClaudeSession) => (session.waiting && !session.working ? 0 : session.working ? 2 : 1)
    let inbox = withSessionChanges(sessions, fetchedAt)
      .map((session) => (sessionHref(session) === current ? { ...session, unread: false } : session))
      .filter(needsAttention)
      .sort((a, b) => rank(a) - rank(b) || byUpdated(a, b))
    let attention = inbox.filter((session) => rank(session) < 2).length
    if (typeof document !== 'undefined')
      handle.queueTask(() => {
        setTitlePart('count', attention > 0 ? `(${attention})` : '')
        publishInboxCount(attention)
      })
    return (
      <section class="working" aria-label="Sessions that need you">
        <h2 class="working-title">
          Inbox
          {attention > 0 && <span class="badge accent">{attention}</span>}
        </h2>
        {inbox.length === 0 && <p class="working-empty">Nothing needs you right now.</p>}
        <ul class="working-list">
          {inbox.map((session) => {
            let href = sessionHref(session)
            let state = session.waiting && !session.working ? 'waiting' : session.working ? 'working' : 'unread'
            return (
              <li key={`${session.sandboxId}/${session.id}`}>
                <a class="working-row" href={href} data-state={state} aria-current={href === current ? 'page' : undefined} data-rmx-prefetch="intent">
                  <span class="sr-only">{inboxStateLabels[state]}: </span>
                  {state === 'unread' ? (
                    <span class="session-unread-dot" title="Unread" />
                  ) : (
                    <span class={`pill session-pill tone-${state}`} data-transitional="">
                      <span class="dot" />
                    </span>
                  )}
                  <span class="working-body">
                    <span class="working-name">{sessionTitle(session)}</span>
                    <span class="working-meta">
                      {state === 'waiting' ? 'Needs your input · ' : state === 'unread' ? 'New reply · ' : ''}
                      {session.sandboxName || session.sandboxId}
                      {session.cwd ? ` · ${shortenPath(session.cwd)}` : ''}
                    </span>
                  </span>
                </a>
              </li>
            )
          })}
        </ul>
      </section>
    )
  }
})

const inboxStateLabels: Record<string, string> = { waiting: 'Needs input', working: 'Working', unread: 'Unread' }

export const InboxBadge = clientEntry(import.meta.url, function InboxBadge(handle: Handle) {
  let count = 0

  handle.queueTask(() => {
    let listener = (next: number) => {
      count = next
      handle.update()
    }
    inboxCountListeners.add(listener)
    handle.signal.addEventListener('abort', () => inboxCountListeners.delete(listener))
    listener(inboxCount)
  })

  return () =>
    count > 0 ? (
      <span class="nav-badge" aria-label={`${count} need${count === 1 ? 's' : ''} you`}>
        {count > 9 ? '9+' : count}
      </span>
    ) : null
})

export interface NavMoreItem {
  href: string
  label: string
  icon: IconName
  current: boolean
}

export const NavMore = clientEntry(import.meta.url, function NavMore(handle: Handle<{ items: NavMoreItem[] }>) {
  let details: HTMLDetailsElement | null = null

  function close() {
    if (details) details.open = false
  }

  handle.queueTask(() => {
    document.addEventListener(
      'pointerdown',
      (event) => {
        if (details?.open && !details.contains(event.target as Node)) close()
      },
      { signal: handle.signal },
    )
    document.addEventListener(
      'keydown',
      (event) => {
        if (event.key !== 'Escape' || !details?.open) return
        close()
        details.querySelector('summary')?.focus()
      },
      { signal: handle.signal },
    )
  })

  return () => {
    let { items } = handle.props
    return (
      <details class="nav-more" mix={ref((node) => (details = node as HTMLDetailsElement))}>
        <summary class={items.some((item) => item.current) ? 'nav-link current' : 'nav-link'}>
          <Icon name="more" />
          More
        </summary>
        <div class="nav-more-menu">
          {items.map((item) => (
            <a key={item.href} class="nav-more-link" href={item.href} aria-current={item.current ? 'page' : undefined} mix={on('click', close)}>
              <Icon name={item.icon} size={16} />
              {item.label}
            </a>
          ))}
        </div>
      </details>
    )
  }
})

export const NewSessionButton = clientEntry(import.meta.url, function NewSessionButton(handle: Handle) {
  let open = false
  let shortcutLabel = ''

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
        if (!matchesAltShortcut(event, newSessionShortcut) || event.repeat) return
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
        class="sidebar-new-session"
        aria-label="New session"
        aria-keyshortcuts={`Alt+${newSessionShortcut.key}`}
        title={shortcutLabel ? `New session (${shortcutLabel})` : 'New session'}
        mix={on('click', show)}
      >
        <Icon name="plus" size={15} />
        <span class="sidebar-new-session-label">New session</span>
        {shortcutLabel && <kbd class="sidebar-new-session-key">{shortcutLabel}</kbd>}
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
