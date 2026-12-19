import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { Icon } from './icons.tsx'
import { subscribe } from './live.ts'
import { pollWhileVisible } from './poll.ts'
import { envNamePattern, findSecretRequest, secretInput } from './session-format.ts'
import { toast } from './toast.ts'
import type { EnvVar, SecretRequest, SessionEvent } from './types.ts'
import { ErrorText, Spinner, focusComposerIfLost } from './ui.tsx'

export function secretNameProblem(name: string) {
  if (!name) return 'Give it a name'
  if (!envNamePattern.test(name)) return 'Letters, digits and _, not starting with a digit'
  return null
}

function settledText(request: SecretRequest) {
  let name = request.savedName || request.name
  if (request.state === 'saved') {
    return (
      <>
        Saved <strong class="mono">{name}</strong> to Settings → Environment
        {request.name !== name && <span class="login-done-detail">Claude asked for {request.name}</span>}
        {request.detail && <span class="login-done-detail">{request.detail}</span>}
      </>
    )
  }
  if (request.state === 'declined') {
    return (
      <>
        You declined to give <strong class="mono">{name}</strong>
      </>
    )
  }
  return (
    <>
      The request for <strong class="mono">{name}</strong> ended
      {request.detail && <span class="login-done-detail">{request.detail}</span>}
    </>
  )
}

export function SecretCard(handle: Handle<{ event: SessionEvent; result?: SessionEvent; readOnly?: boolean }>) {
  let request: SecretRequest | undefined
  let searching = true
  let busy = false
  let error: string | null = null
  let name: string | undefined
  let hasValue = false
  let existing = new Set<string>()

  function accept(next: SecretRequest | undefined) {
    if (!next) return
    if (request && next.id === request.id && Date.parse(next.updatedAt) < Date.parse(request.updatedAt)) return
    request = next
    handle.update()
  }

  handle.queueTask(() => {
    if (handle.props.readOnly) return
    let toolUseId = handle.props.event.toolUseId
    subscribe((event) => {
      if (event.type === 'secret_request' && toolUseId && event.secretRequest.toolUseId === toolUseId) accept(event.secretRequest)
    }, handle.signal)
    pollWhileVisible(
      () => (request?.state === 'asking' ? 15_000 : request || handle.props.result ? 120_000 : 3_000),
      async (signal) => {
        let requests = await api<SecretRequest[]>('/api/v1/secret-requests', { signal })
        accept(findSecretRequest(requests ?? [], toolUseId))
        searching = false
        handle.update()
      },
      handle.signal,
    )
    api<EnvVar[]>('/api/v1/env', { signal: handle.signal })
      .then((vars) => {
        existing = new Set((vars ?? []).map((variable) => variable.key))
        handle.update()
      })
      .catch(() => {})
  })

  async function save(current: SecretRequest, form: HTMLFormElement) {
    let data = new FormData(form)
    let chosen = String(data.get('name') ?? '').trim()
    let value = String(data.get('value') ?? '')
    let problem = secretNameProblem(chosen)
    if (problem || !value.trim()) {
      error = problem ?? 'Paste a value first'
      handle.update()
      return
    }
    busy = true
    error = null
    handle.update()
    try {
      accept(await api<SecretRequest>(`/api/v1/secret-requests/${encodeURIComponent(current.id)}`, { method: 'POST', body: { name: chosen, value } }))
      form.reset()
      handle.queueTask(focusComposerIfLost)
    } catch (caught) {
      error = errorMessage(caught)
    }
    busy = false
    handle.update()
  }

  async function decline(current: SecretRequest) {
    busy = true
    error = null
    handle.update()
    try {
      accept(await api<SecretRequest>(`/api/v1/secret-requests/${encodeURIComponent(current.id)}/decline`, { method: 'POST' }))
      handle.queueTask(focusComposerIfLost)
    } catch (caught) {
      error = errorMessage(caught)
      toast.error(`Could not decline ${current.name}`, error)
    }
    busy = false
    handle.update()
  }

  return () => {
    let { event, result, readOnly } = handle.props
    let input = secretInput(event.input)
    let asked = request?.name || input.name || 'a secret'

    if (request && request.state === 'asking') {
      let current = request
      let draft = name ?? current.name
      let problem = secretNameProblem(draft.trim())
      let replaces = !problem && existing.has(draft.trim())
      return (
        <form
          class="login secret-request"
          data-state="asking"
          autocomplete="off"
          mix={on('submit', (submit) => {
            submit.preventDefault()
            save(current, submit.currentTarget)
          })}
        >
          <div class="login-head">
            <span class="login-site-mark" aria-hidden="true">
              <Icon name="key" size={16} />
            </span>
            <div class="login-head-text">
              <span class="login-title">Claude needs a secret</span>
              <span class="login-site mono">{current.name}</span>
            </div>
          </div>
          {current.reason && <p class="login-reason">{current.reason}</p>}
          <div class="login-form">
            <label class="field">
              <span class="label">Name</span>
              <input
                class="input mono"
                name="name"
                value={draft}
                required
                spellcheck={false}
                autocapitalize="off"
                autocomplete="off"
                disabled={busy}
                aria-invalid={problem ? 'true' : undefined}
                mix={on('input', (typed) => {
                  name = typed.currentTarget.value
                  handle.update()
                })}
              />
              {problem ? <span class="hint danger-text">{problem}</span> : replaces && <span class="hint">Replaces the {draft.trim()} you already have</span>}
            </label>
            <label class="field">
              <span class="label">Value</span>
              <input
                class="input mono"
                name="value"
                type="password"
                placeholder="Paste it here"
                autocomplete="off"
                spellcheck={false}
                autocapitalize="off"
                disabled={busy}
                mix={on('input', (typed) => {
                  let next = typed.currentTarget.value.trim() !== ''
                  if (next !== hasValue) {
                    hasValue = next
                    handle.update()
                  }
                })}
              />
            </label>
            <p class="login-privacy">
              <Icon name="shield" size={13} />
              <span>Saved encrypted in Settings → Environment and set in all your sandboxes. Claude gets the name, never the value.</span>
            </p>
            <ErrorText message={error} />
            <div class="login-actions">
              <button type="button" class="btn btn-ghost btn-sm" disabled={busy} mix={on('click', () => decline(current))}>
                Not now
              </button>
              <button type="submit" class="btn btn-primary btn-sm" disabled={busy || !hasValue || problem !== null}>
                {busy ? <Spinner size={13} /> : <Icon name="lock" size={13} />}
                Save
              </button>
            </div>
          </div>
        </form>
      )
    }

    if (request) {
      return (
        <div class={request.state === 'saved' ? 'login-done' : 'login-done muted-card'} data-outcome={request.state}>
          <Icon name={request.state === 'saved' ? 'circleCheck' : request.state === 'declined' ? 'x' : 'clock'} size={14} />
          <span class="login-done-text">{settledText(request)}</span>
        </div>
      )
    }

    if (result || readOnly) {
      return (
        <div class="login-done muted-card" data-outcome={result?.isError ? 'failed' : 'answered'}>
          <Icon name={result?.isError ? 'alert' : 'key'} size={14} />
          <span class="login-done-text">
            Claude asked for <strong class="mono">{asked}</strong>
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
            <span class="login-title">{searching ? 'Getting the card ready' : 'Waiting for the sandbox'}</span>
            <span class="login-site mono">{asked}</span>
          </div>
        </div>
        {input.reason && <p class="login-reason">{input.reason}</p>}
      </div>
    )
  }
}
