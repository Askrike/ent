import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage, mySandboxesPath } from './api.ts'
import { accountLabel, appHue, appInitial, appLogo, connectHint, connectInput, connectWaitLimitMs, findAppRequest } from './app-catalog.ts'
import { Icon } from './icons.tsx'
import { subscribe } from './live.ts'
import { pollWhileVisible } from './poll.ts'
import { toast } from './toast.ts'
import { AppSetup } from './app-setup.tsx'
import { SlackCard } from './slack-card.tsx'
import type { AppRequest, Sandbox, SessionEvent, SlackStatus } from './types.ts'
import { ErrorText, Spinner, focusComposerIfLost } from './ui.tsx'

export function AppMark(handle: Handle<{ id: string; name: string; small?: boolean; large?: boolean }>) {
  return () => {
    let { id, name, small, large } = handle.props
    let size = small ? ' small' : large ? ' large' : ''
    let logo = appLogo(id)
    if (logo) {
      return (
        <span class={`app-mark app-logo${size}`} aria-hidden="true">
          <img src={logo} alt="" width={20} height={20} loading="lazy" decoding="async" />
        </span>
      )
    }
    return (
      <span class={`app-mark${size}`} style={{ '--app-hue': String(appHue(id)) }} aria-hidden="true">
        {appInitial(name)}
      </span>
    )
  }
}

function SlackSteps(handle: Handle<{}>) {
  let status: SlackStatus | null = null
  let sandboxes: Sandbox[] = []
  let error: string | null = null

  handle.queueTask(async () => {
    try {
      let [nextStatus, nextSandboxes] = await Promise.all([
        api<SlackStatus>('/api/v1/slack', { signal: handle.signal }),
        api<Sandbox[]>(mySandboxesPath, { signal: handle.signal }).catch(() => []),
      ])
      status = nextStatus
      sandboxes = nextSandboxes ?? []
    } catch (caught) {
      if (handle.signal.aborted) return
      error = errorMessage(caught)
    }
    handle.update()
  })

  return () => {
    if (status) return <SlackCard status={status} sandboxes={sandboxes} inChat />
    if (error) return <ErrorText message={error} />
    return (
      <span class="hint reveal-late">
        <Spinner size={12} /> Checking Slack on this server
      </span>
    )
  }
}

function settledText(request: AppRequest) {
  if (request.state === 'connected') return 'Connected '
  if (request.state === 'declined') return 'You declined to connect '
  return 'The request to connect '
}

export function ConnectAppCard(handle: Handle<{ event: SessionEvent; result?: SessionEvent; readOnly?: boolean }>) {
  let request: AppRequest | undefined
  let searching = true
  let declining = false
  let error: string | null = null

  handle.queueTask(() => {
    if (handle.props.readOnly) return
    let toolUseId = handle.props.event.toolUseId
    subscribe((event) => {
      if (event.type !== 'app_request' || !toolUseId || event.appRequest.toolUseId !== toolUseId) return
      request = event.appRequest
      handle.update()
    }, handle.signal)
    let look = async (signal: AbortSignal) => {
      let requests = await api<AppRequest[]>('/api/v1/apps/requests', { signal })
      request = findAppRequest(requests ?? [], toolUseId) ?? request
      searching = false
      handle.update()
    }
    let poller = pollWhileVisible(() => (request?.state === 'asking' ? 15_000 : request || handle.props.result ? 120_000 : 3_000), look, handle.signal)
    window.addEventListener(
      'message',
      (message) => {
        if (message.origin === location.origin && message.data?.type === 'ent-app-connected') poller.refresh()
      },
      { signal: handle.signal },
    )
  })

  async function decline(current: AppRequest) {
    declining = true
    error = null
    handle.update()
    try {
      request = await api<AppRequest>(`/api/v1/apps/requests/${encodeURIComponent(current.id)}/decline`, { method: 'POST' })
      handle.queueTask(focusComposerIfLost)
    } catch (caught) {
      error = errorMessage(caught)
      toast.error(`Could not decline ${current.appName}`, error)
    }
    declining = false
    handle.update()
  }

  return () => {
    let { event, result, readOnly } = handle.props
    let input = connectInput(event.input)
    let name = request?.appName || input.app || 'an app'

    if (request && request.state === 'asking') {
      return (
        <div class="login app-connect" data-state="asking">
          <div class="login-head">
            <AppMark id={request.appId} name={request.appName} />
            <div class="login-head-text">
              <span class="login-title">Claude wants to connect</span>
              <span class="login-site">{accountLabel(request.appName, request.account)}</span>
            </div>
          </div>
          {request.reason && <p class="login-reason">{request.reason}</p>}
          {request.authKind === 'slack' ? <SlackSteps /> : <AppSetup request={request} />}
          <ErrorText message={request.error || error} />
          <div class="app-connect-foot">
            <span class="hint">{connectHint(request.authKind, request.appName, !result && Date.now() - Date.parse(request.createdAt) < connectWaitLimitMs)}</span>
            <div class="login-actions">
              <button type="button" class="btn btn-ghost" disabled={declining} mix={on('click', () => decline(request!))}>
                {declining && <Spinner />}
                Not now
              </button>

            </div>
          </div>
        </div>
      )
    }

    if (request) {
      return (
        <div class={request.state === 'connected' ? 'login-done' : 'login-done muted-card'} data-outcome={request.state}>
          <Icon name={request.state === 'connected' ? 'circleCheck' : request.state === 'declined' ? 'x' : 'clock'} size={14} />
          <span class="login-done-text">
            {settledText(request)}
            <strong>{accountLabel(request.appName, request.account)}</strong>
            {request.state === 'expired' && ' expired'}
            {request.error && <span class="login-done-detail">{request.error}</span>}
          </span>
        </div>
      )
    }

    if (result) {
      return (
        <div class="login-done muted-card" data-outcome={result.isError ? 'failed' : 'answered'}>
          <Icon name={result.isError ? 'alert' : 'plug'} size={14} />
          <span class="login-done-text app-connect-result">{(result.text ?? '').trim().slice(0, 400) || `Claude asked to connect ${name}`}</span>
        </div>
      )
    }

    if (readOnly) {
      return (
        <div class="login-done muted-card">
          <Icon name="plug" size={14} />
          <span>
            Claude asked to connect <strong>{name}</strong>
          </span>
        </div>
      )
    }

    return (
      <div class="login reveal-late" data-state="preparing">
        <div class="login-head">
          <span class="login-site-mark" aria-hidden="true">
            <Spinner size={14} />
          </span>
          <div class="login-head-text">
            <span class="login-title">{searching ? 'Getting the Connect card ready' : 'Waiting for the sandbox'}</span>
            <span class="login-site">{name}</span>
          </div>
        </div>
        {input.reason && <p class="login-reason">{input.reason}</p>}
      </div>
    )
  }
}
