import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api } from './api.ts'
import { Icon } from './icons.tsx'
import { watchLiveState, type LiveState } from './live.ts'
import { byUpdated, sessionHref, sessionTitle, shortenPath } from './session-format.ts'
import { pollWhileVisible } from './session-parts.tsx'
import { dismissToast, toast, watchToasts, type Toast } from './toast.ts'
import type { ClaudeSession } from './types.ts'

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

export const SessionMenu = clientEntry(import.meta.url, function SessionMenu(handle: Handle<{ version: string }>) {
  let state: LiveState = 'connecting'
  let signingOut = false

  handle.queueTask(() => {
    watchLiveState((next) => {
      state = next
      handle.update()
    }, handle.signal)
  })

  return () => (
    <div class="session">
      <span class="live" data-state={state} title="Live updates from the båt server">
        <span class="live-dot" />
        {liveLabels[state]}
        <span class="live-version">{handle.props.version}</span>
      </span>
      <button
        type="button"
        class="icon-btn"
        title="Sign out"
        aria-label="Sign out"
        disabled={signingOut}
        mix={on('click', async () => {
          signingOut = true
          handle.update()
          try {
            await api('/api/v1/auth/logout', { method: 'POST' })
          } catch {}
          navigator.serviceWorker?.controller?.postMessage('clear-pages')
          location.href = '/login'
        })}
      >
        <Icon name="logout" size={15} />
      </button>
    </div>
  )
})

export const WorkingSessions = clientEntry(import.meta.url, function WorkingSessions(handle: Handle<{ sessions: ClaudeSession[] }>) {
  let sessions = handle.props.sessions

  handle.queueTask(() => {
    pollWhileVisible(
      5000,
      async (signal) => {
        let fresh = await api<ClaudeSession[]>('/api/v1/sessions', { signal })
        sessions = fresh ?? []
        handle.update()
      },
      handle.signal,
    )
  })

  return () => {
    let working = sessions
      .filter((session) => session.running && (session.working || session.waiting))
      .sort((a, b) => Number(!!b.waiting && !b.working) - Number(!!a.waiting && !a.working) || byUpdated(a, b))
    if (working.length === 0) return null
    let current = typeof location === 'undefined' ? '' : location.pathname
    return (
      <section class="working" aria-label="Working sessions">
        <h2 class="working-title">
          Active
          <span class="badge">{working.length}</span>
        </h2>
        <ul class="working-list">
          {working.map((session) => {
            let href = sessionHref(session)
            return (
              <li key={`${session.sandboxId}/${session.id}`}>
                <a class="working-row" href={href} aria-current={href === current ? 'page' : undefined} data-rmx-prefetch="intent">
                  <span class={`pill session-pill tone-${session.working ? 'working' : 'waiting'}`} data-transitional="">
                    <span class="dot" />
                  </span>
                  <span class="working-body">
                    <span class="working-name">{sessionTitle(session)}</span>
                    <span class="working-meta">
                      {!session.working && session.waiting ? 'Needs your input · ' : ''}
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
