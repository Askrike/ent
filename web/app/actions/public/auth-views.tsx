import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { Icon, Logo } from './icons.tsx'
import { ErrorText, Spinner } from './ui.tsx'

function safeNext(next: string | undefined) {
  return next && next.startsWith('/') && !next.startsWith('//') ? next : '/sandboxes'
}

export const AuthForm = clientEntry(import.meta.url, function AuthForm(handle: Handle<{ mode: 'setup' | 'login'; next?: string }>) {
  let error: string | null = null
  let pending = false

  return () => {
    let setup = handle.props.mode === 'setup'
    return (
      <div class="card auth-card">
        <div class="brand">
          <Logo size={40} />
        </div>
        <h1>{setup ? 'Welcome aboard' : 'Sign in to båt'}</h1>
        <p class="auth-sub">
          {setup ? 'Choose an admin password to secure your control plane.' : 'Enter the admin password for this server.'}
        </p>
        <form
          method="post"
          mix={on('submit', async (event) => {
            event.preventDefault()
            let data = new FormData(event.currentTarget)
            let password = String(data.get('password') ?? '')
            if (setup && password !== String(data.get('confirm') ?? '')) {
              error = 'The passwords do not match.'
              handle.update()
              return
            }
            error = null
            pending = true
            handle.update()
            try {
              await api(setup ? '/api/v1/auth/setup' : '/api/v1/auth/login', { method: 'POST', body: { password } })
              location.href = safeNext(handle.props.next)
            } catch (caught) {
              error = errorMessage(caught)
              pending = false
              handle.update()
            }
          })}
        >
          <label class="field">
            <span class="label">Password</span>
            <input
              class="input"
              type="password"
              name="password"
              required
              minLength={setup ? 8 : undefined}
              autocomplete={setup ? 'new-password' : 'current-password'}
              autofocus
              placeholder={setup ? 'At least 8 characters' : '••••••••'}
            />
          </label>
          {setup && (
            <label class="field">
              <span class="label">Confirm password</span>
              <input class="input" type="password" name="confirm" required minLength={8} autocomplete="new-password" />
            </label>
          )}
          <ErrorText message={error} />
          <button type="submit" class="btn btn-primary btn-lg" disabled={pending}>
            {pending ? <Spinner /> : <Icon name={setup ? 'shield' : 'arrowRight'} size={15} />}
            {setup ? 'Create password and continue' : 'Sign in'}
          </button>
        </form>
        <p class="auth-foot">
          {setup ? 'You can change it later in Settings.' : <>Forgot it? Restart the server with <code>--admin-password</code>.</>}
        </p>
      </div>
    )
  }
})

export const DeviceApproval = clientEntry(import.meta.url, function DeviceApproval(handle: Handle<{ code: string }>) {
  let code = handle.props.code.toUpperCase()
  let error: string | null = null
  let pending = false
  let approved: string | null = null
  let declined = false

  async function approve() {
    error = null
    pending = true
    handle.update()
    try {
      let result = await api<{ name: string }>('/api/v1/auth/device/approve', { method: 'POST', body: { userCode: code } })
      approved = result.name || 'cli'
    } catch (caught) {
      error = errorMessage(caught)
    }
    pending = false
    handle.update()
  }

  return () => {
    if (approved) {
      return (
        <div class="card auth-card">
          <div class="success-mark">
            <Icon name="check" size={24} />
          </div>
          <h1>CLI authorized</h1>
          <p class="auth-sub">
            <span class="mono">{approved}</span> can now use this server. You can close this tab and return to your terminal.
          </p>
          <a class="btn" href="/sandboxes">
            Go to dashboard
          </a>
        </div>
      )
    }
    if (declined) {
      return (
        <div class="card auth-card">
          <h1>Request ignored</h1>
          <p class="auth-sub">Nothing was authorized. The code expires on its own in a few minutes.</p>
          <a class="btn" href="/sandboxes">
            Go to dashboard
          </a>
        </div>
      )
    }
    let groups = code.includes('-') ? code.split('-') : [code]
    return (
      <div class="card auth-card">
        <div class="brand">
          <Logo size={40} />
        </div>
        <h1>Authorize the båt CLI?</h1>
        <p class="auth-sub">Make sure this code matches the one shown in your terminal after running <code>bat login</code>.</p>
        {code ? (
          <div class="device-code" aria-label="Device code">
            {groups.map((group, index) => (
              <span key={index}>{group}</span>
            ))}
          </div>
        ) : (
          <form
            class="stack"
            mix={on('submit', (event) => {
              event.preventDefault()
              code = String(new FormData(event.currentTarget).get('code') ?? '').trim().toUpperCase()
              handle.update()
            })}
          >
            <label class="field">
              <span class="label">Code from your terminal</span>
              <input class="input mono" name="code" placeholder="XXXX-XXXX" required autofocus autocomplete="off" />
            </label>
            <button type="submit" class="btn">
              Continue
            </button>
          </form>
        )}
        {code && (
          <div class="stack">
            <div class="callout warn">
              <Icon name="alert" />
              <span>This grants full access to your sandboxes and workers. Only approve if you started this sign-in yourself.</span>
            </div>
            <ErrorText message={error} />
            <button type="button" class="btn btn-primary btn-lg" disabled={pending} mix={on('click', approve)}>
              {pending ? <Spinner /> : <Icon name="shield" size={15} />}
              Authorize CLI
            </button>
            <button
              type="button"
              class="btn btn-ghost"
              mix={on('click', () => {
                declined = true
                handle.update()
              })}
            >
              Cancel
            </button>
          </div>
        )}
      </div>
    )
  }
})
