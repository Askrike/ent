import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { AppMark } from './app-card.tsx'
import { Icon } from './icons.tsx'
import { subscribe } from './live.ts'
import { payHost, payRequestsFor, payTitle } from './pay-requests.ts'
import { pollWhileVisible } from './poll.ts'
import { toast } from './toast.ts'
import type { AppRequest } from './types.ts'
import { Spinner } from './ui.tsx'

export function PayCards(handle: Handle<{ sandboxId: string; sessionId: string }>) {
  let requests: AppRequest[] = []
  let busy = new Set<string>()

  function merge(next: AppRequest) {
    requests = [next, ...requests.filter((entry) => entry.id !== next.id)]
    handle.update()
  }

  handle.queueTask(() => {
    subscribe((event) => {
      if (event.type === 'app_request' && event.appRequest.kind === 'pay') merge(event.appRequest)
    }, handle.signal)
    pollWhileVisible(
      () => (payRequestsFor(requests, handle.props.sandboxId, handle.props.sessionId, Date.now()).length > 0 ? 15_000 : 60_000),
      async (signal) => {
        requests = (await api<AppRequest[]>('/api/v1/apps/requests', { signal })) ?? []
        handle.update()
      },
      handle.signal,
    )
  })

  async function answer(request: AppRequest, action: 'paid' | 'decline') {
    busy.add(request.id)
    handle.update()
    try {
      merge(await api<AppRequest>(`/api/v1/apps/requests/${encodeURIComponent(request.id)}/${action}`, { method: 'POST' }))
    } catch (caught) {
      toast.error(action === 'paid' ? 'Could not tell Claude' : `Could not decline ${request.appName}`, errorMessage(caught))
    }
    busy.delete(request.id)
    handle.update()
  }

  return () => {
    let shown = payRequestsFor(requests, handle.props.sandboxId, handle.props.sessionId, Date.now())
    if (shown.length === 0) return null
    return (
      <div class="pay-cards">
        {shown.map((request) =>
          request.state === 'asking' ? (
            <div key={request.id} class="login app-connect pay-card" data-state="asking" role="group" aria-label={payTitle(request)}>
              <div class="login-head">
                <AppMark id={request.appId} name={request.appName} />
                <div class="login-head-text">
                  <span class="login-title">Claude needs a payment to continue</span>
                  <span class="login-site">{request.appName}</span>
                </div>
              </div>
              {request.reason && <p class="login-reason pay-reason">{request.reason}</p>}
              <div class="app-connect-foot">
                <span class="hint">Pay on {payHost(request)}, in your own browser. Then press I’ve paid and Claude runs the step again.</span>
                <div class="login-actions">
                  <button type="button" class="btn btn-ghost" disabled={busy.has(request.id)} mix={on('click', () => answer(request, 'decline'))}>
                    Decline
                  </button>
                  <button type="button" class="btn" disabled={busy.has(request.id)} mix={on('click', () => answer(request, 'paid'))}>
                    {busy.has(request.id) && <Spinner />}
                    I’ve paid
                  </button>
                  <a class="btn btn-primary" href={request.connectUrl} target="_blank" rel="noopener noreferrer">
                    Pay
                    <Icon name="external" size={13} />
                  </a>
                </div>
              </div>
            </div>
          ) : (
            <div key={request.id} class={request.state === 'paid' ? 'login-done' : 'login-done muted-card'} data-outcome={request.state}>
              <Icon name={request.state === 'paid' ? 'circleCheck' : request.state === 'declined' ? 'x' : 'clock'} size={14} />
              <span class="login-done-text">{payTitle(request)}</span>
            </div>
          ),
        )}
      </div>
    )
  }
}
