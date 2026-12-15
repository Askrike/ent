import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { ApiError, api, errorMessage, type ServerLink } from './api.ts'
import { createGitHubApp, githubSignInHref } from './github-app.ts'
import { safeNext } from './safe-next.ts'
import { Icon } from './icons.tsx'
import { CodeBlock, ErrorText, Spinner } from './ui.tsx'

export const SetupView = clientEntry(import.meta.url, function SetupView(handle: Handle<{ token: string }>) {
  let error: string | null = null
  let pending = false
  let org = ''

  return () => {
    let { token } = handle.props
    if (!token) {
      let origin = typeof location === 'undefined' ? 'https://ent.example.com' : location.origin
      return (
        <div class="auth-card">
          <h1>Welcome to ent</h1>
          <p class="auth-sub">
            This server is not set up yet. So that only you can set it up, open the one-time setup link it printed when it started. The install
            script shows it at the end.
          </p>
          <div class="stack">
            <span class="hint">To print it again, run this next to your docker-compose.yml:</span>
            <CodeBlock code="docker compose exec ent ent server setup-link" wrap />
            <span class="hint">Or, without Docker:</span>
            <CodeBlock code={`sudo ent server setup-link --data /var/lib/bat-server --url ${origin}`} wrap />
          </div>
        </div>
      )
    }
    return (
      <div class="auth-card">
        <h1>Welcome to ent</h1>
        <p class="auth-sub">
          Everyone signs in to ent with GitHub. ent first creates a GitHub App for this server, which handles sign-in and gives sandboxes
          short-lived tokens for the repositories each person grants.
        </p>
        <form
          method="post"
          mix={on('submit', async (event) => {
            event.preventDefault()
            error = null
            pending = true
            handle.update()
            try {
              await createGitHubApp(org, token)
            } catch (caught) {
              error = errorMessage(caught)
              pending = false
              handle.update()
            }
          })}
        >
          <label class="field">
            <span class="label">Organization (optional)</span>
            <input
              class="input"
              name="org"
              placeholder="Leave empty for your personal account"
              autocomplete="off"
              value={org}
              mix={on('input', (event) => {
                org = event.currentTarget.value
                handle.update()
              })}
            />
          </label>
          <ErrorText message={error} />
          <button type="submit" class="btn btn-primary btn-lg" disabled={pending}>
            {pending ? <Spinner /> : <Icon name="github" size={15} />}
            Create GitHub App
          </button>
        </form>
        <div class="callout" style={{ marginTop: '20px' }}>
          <Icon name="shield" />
          <span>
            <strong>You become the admin.</strong> The admin decides who else may sign in and how much CPU, memory and disk each person gets.
          </span>
        </div>
        <p class="auth-foot">You confirm the app on GitHub and pick the repositories it may use, then land back here signed in.</p>
      </div>
    )
  }
})

export const LoginView = clientEntry(
  import.meta.url,
  function LoginView(
    handle: Handle<{
      next?: string
      error?: string
      suspended?: boolean
      passwordLogin: boolean
      openSignup?: boolean
      note?: string
      links?: ServerLink[]
    }>,
  ) {
    let error: string | null = null
    let pending = false

    return () => {
      let { next, passwordLogin, suspended, openSignup, note, links } = handle.props
      let linkRow = links && links.length > 0 && (
        <p class="auth-foot">
          {links.map((link, index) => (
            <span key={link.href}>
              {index > 0 && ' · '}
              <a class="link" href={link.href} data-rmx-document="">
                {link.label}
              </a>
            </span>
          ))}
        </p>
      )
      if (suspended) {
        return (
          <div class="auth-card">
            <h1>Account suspended</h1>
            <p class="auth-sub">The admin of this ent server suspended this account. Your sandboxes are stopped and nothing was deleted.</p>
            <div class="callout danger">
              <Icon name="lock" />
              <span>{handle.props.error}</span>
            </div>
            {linkRow}
          </div>
        )
      }
      return (
        <div class="auth-card">
          <h1>Sign in to ent</h1>
          <p class="auth-sub">
            {next?.startsWith('/share/')
              ? 'This session is shared with people who have an account on this server. Sign in with the GitHub account your admin added to see it.'
              : openSignup
                ? 'Sign in with GitHub. Your account is created the first time you sign in.'
                : 'Use the GitHub account your admin added to this server.'}
          </p>
          <div class="stack">
            <ErrorText message={handle.props.error} />
            <a class="btn btn-primary btn-lg" href={githubSignInHref(next)} data-rmx-document="">
              <Icon name="github" size={15} />
              Sign in with GitHub
            </a>
          </div>
          {passwordLogin && (
            <form
              method="post"
              class="auth-legacy"
              mix={on('submit', async (event) => {
                event.preventDefault()
                let password = String(new FormData(event.currentTarget).get('password') ?? '')
                error = null
                pending = true
                handle.update()
                try {
                  await api('/api/v1/auth/login', { method: 'POST', body: { password } })
                  location.href = safeNext(next)
                } catch (caught) {
                  error = errorMessage(caught)
                  pending = false
                  handle.update()
                }
              })}
            >
              <p class="hint">
                Admin password sign-in still works on this server until the admin links a GitHub account in Settings. After that, it is turned off.
              </p>
              <label class="field">
                <span class="label">Admin password</span>
                <input class="input" type="password" name="password" required autocomplete="current-password" placeholder="••••••••" />
              </label>
              <ErrorText message={error} />
              <button type="submit" class="btn" disabled={pending}>
                {pending && <Spinner />}
                Sign in with password
              </button>
            </form>
          )}
          {!openSignup && !note && <p class="auth-foot">Not added yet? Ask the admin of this server to add your GitHub username.</p>}
          {note && <p class="auth-foot">{note}</p>}
          {linkRow}
        </div>
      )
    }
  },
)

export function normalizeDeviceCode(raw: string) {
  let compact = raw.toUpperCase().replace(/[^A-Z0-9]/g, '')
  return (compact.match(/.{1,4}/g) ?? []).join('-')
}

type DeviceInfo = { userCode: string; name: string }

export const DeviceApproval = clientEntry(import.meta.url, function DeviceApproval(handle: Handle<{ login?: string }>) {
  let device: DeviceInfo | null = null
  let error: string | null = null
  let pending = false
  let approved: string | null = null
  let declined = false

  async function lookUp(typed: string) {
    error = null
    pending = true
    handle.update()
    try {
      device = await api<DeviceInfo>(`/api/v1/auth/device/info?code=${encodeURIComponent(normalizeDeviceCode(typed))}`)
    } catch (caught) {
      error =
        caught instanceof ApiError && caught.status === 404
          ? 'No sign-in is waiting for this code. Check it against the one shown where you started signing in, or start again for a new one.'
          : errorMessage(caught)
    }
    pending = false
    handle.update()
  }

  async function approve(current: DeviceInfo) {
    error = null
    pending = true
    handle.update()
    try {
      let result = await api<{ name: string }>('/api/v1/auth/device/approve', { method: 'POST', body: { userCode: current.userCode } })
      approved = result.name || current.name || 'cli'
    } catch (caught) {
      error =
        caught instanceof ApiError && caught.status === 404 ? 'This code has expired or was already used. Start signing in again for a new one.' : errorMessage(caught)
      device = null
    }
    pending = false
    handle.update()
  }

  return () => {
    if (approved) {
      return (
        <div class="auth-card">
          <div class="success-mark">
            <Icon name="check" size={18} />
          </div>
          <h1>Signed in</h1>
          <p class="auth-sub">
            <span class="mono">{approved}</span> can now use this server. You can close this page and go back to the app or terminal you started from.
          </p>
          <a class="btn" href="/sandboxes">
            Go to dashboard
          </a>
        </div>
      )
    }
    if (declined) {
      return (
        <div class="auth-card">
          <h1>Request ignored</h1>
          <p class="auth-sub">Nothing was authorized. The code expires on its own in a few minutes.</p>
          <a class="btn" href="/sandboxes">
            Go to dashboard
          </a>
        </div>
      )
    }
    if (!device) {
      return (
        <div class="auth-card">
          <h1>Approve a sign-in</h1>
          <p class="auth-sub">
            Type the code shown by the ent app or by <code>ent login</code> in your terminal. If you did not just start signing in yourself, close this page.
          </p>
          <form
            class="stack"
            mix={on('submit', (event) => {
              event.preventDefault()
              lookUp(String(new FormData(event.currentTarget).get('code') ?? ''))
            })}
          >
            <label class="field">
              <span class="label">Code</span>
              <input class="input mono" name="code" placeholder="XXXX-XXXX-XXXX" required autofocus autocomplete="off" autocapitalize="characters" spellcheck={false} />
            </label>
            <ErrorText message={error} />
            <button type="submit" class="btn btn-primary" disabled={pending}>
              {pending && <Spinner />}
              Continue
            </button>
          </form>
        </div>
      )
    }
    let current = device
    return (
      <div class="auth-card">
        <h1>Approve this sign-in?</h1>
        <p class="auth-sub">
          <strong class="mono">{current.name}</strong> asked to sign in
          {handle.props.login ? (
            <>
              {' '}as <strong>@{handle.props.login}</strong>
            </>
          ) : null}
          . The name comes from the app or computer that asked.
        </p>
        <div class="device-code" aria-label="Device code">
          {current.userCode.split('-').map((group, index) => (
            <span key={index}>{group}</span>
          ))}
        </div>
        <div class="stack">
          <div class="callout warn">
            <Icon name="alert" />
            <span>This grants full access to your ent account and sandboxes. Only approve if you started this sign-in yourself.</span>
          </div>
          <ErrorText message={error} />
          <button type="button" class="btn btn-primary btn-lg" disabled={pending} mix={on('click', () => approve(current))}>
            {pending && <Spinner />}
            Approve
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
      </div>
    )
  }
})
