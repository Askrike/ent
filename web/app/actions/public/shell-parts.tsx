import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api } from './api.ts'
import { Icon } from './icons.tsx'
import { watchLiveState, type LiveState } from './live.ts'
import { dismissToast, toast, watchToasts, type Toast } from './toast.ts'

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
