import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { Icon } from './icons.tsx'
import { subscribe } from './live.ts'
import { loginPageHref } from './login-page-href.ts'
import { dismissToast, showCarriedToasts, showToast, toast, watchToasts, type Toast } from './toast.ts'

export const Toaster = clientEntry(import.meta.url, function Toaster(handle: Handle<{ flash?: { tone: 'success' | 'error'; title: string; detail?: string }; announceSignInRequests: boolean }>) {
  let toasts: Toast[] = []

  handle.queueTask(() => {
    watchToasts((next) => {
      toasts = next
      handle.update()
    }, handle.signal)
    showCarriedToasts()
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
              <a
                class="link toast-link"
                href={item.link.href}
                data-rmx-document={item.link.document ? '' : undefined}
                mix={on('click', (event) => {
                  if (!opensElsewhere(event)) dismissToast(item.id)
                })}
              >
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

function opensElsewhere(event: MouseEvent) {
  return event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey
}
