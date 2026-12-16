import { on, ref } from 'remix/component'
import type { Handle, RemixNode } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { timeAgo } from './format.ts'
import { Icon, type IconName } from './icons.tsx'
import { subscribe } from './live.ts'
import { loginInput, loginOutcome, movedToBackground, siteName, type LoginOutcome } from './session-format.ts'
import { every, pollWhileVisible } from './poll.ts'
import { toast } from './toast.ts'
import type { ConsoleState } from './terminal-session.ts'
import { AddFieldLink, LoginFieldInput } from './login-fields.tsx'
import { collapsedByDefault, fieldValues, fieldsTitle, loginAccount, requestFields, servesRequest } from './saved-logins.ts'
import type { LoginField, SavedLogin, ScreenRect, SessionEvent, SiteLoginAnswer, SiteLoginRequest } from './types.ts'
import { CopyButton, ErrorText, InstallCli, Spinner, Switch, prefersAutofocus } from './ui.tsx'

type LoginWindow = ReturnType<typeof import('./login-window.ts').openLoginWindow>

const settledStates = new Set(['signed_in', 'declined', 'credentials'])

export function signinCommand(request: SiteLoginRequest) {
  let from = request.browser && request.state === 'importing' ? request.browser.split(' (')[0].toLowerCase() : ''
  return from ? `ent signin ${request.id} --from ${from}` : `ent signin ${request.id}`
}

const googleSites = new Set(['youtube.com', 'google.com', 'gmail.com'])

const remoteDesktopLabel = 'Sign in on a remote desktop'

function hereDescription(site: string) {
  return googleSites.has(siteName(site))
    ? 'The sandbox’s own Chrome, live in this card. The surest way for Google accounts'
    : 'The sandbox’s own Chrome, live in this card. No permissions needed'
}

function enterFieldsLabel(fields: LoginField[]) {
  let title = fieldsTitle(fields)
  return title.startsWith('Enter ') ? title : `Enter ${title.charAt(0).toLowerCase()}${title.slice(1)}`
}

function otherBrowsers(request: SiteLoginRequest) {
  let locked = new Set(request.needsAccess ?? [])
  let names = [...(request.alternatives ?? []), ...(request.terminals ?? []).filter((browser) => !locked.has(browser))]
  return [...new Set(names)].filter((browser) => browser !== request.browser)
}

export function loginPageHref(request: Pick<SiteLoginRequest, 'id' | 'sandboxName' | 'sandboxId'>) {
  return `/sandboxes/${encodeURIComponent(request.sandboxName || request.sandboxId)}/logins/${encodeURIComponent(request.id)}`
}

function requestPath(request: Pick<SiteLoginRequest, 'id' | 'sandboxId'>) {
  return `/api/v1/sandboxes/${encodeURIComponent(request.sandboxId)}/login-requests/${encodeURIComponent(request.id)}`
}

function methodPhrase(request: Pick<SiteLoginRequest, 'method' | 'browser'>) {
  if (request.method === 'here') return 'in the sandbox’s Chrome'
  if (request.method === 'import') return request.browser ? `with cookies from ${request.browser}` : 'with cookies from your browser'
  if (request.method === 'password') return 'with your saved login'
  return ''
}

function LoginHead(handle: Handle<{ icon: IconName; title: string; site: string; tone?: 'accent' | 'success' | 'danger' | 'muted'; busy?: boolean }>) {
  return () => {
    let { icon, title, site, tone = 'accent', busy } = handle.props
    return (
      <div class="login-head" data-tone={tone}>
        <span class="login-site-mark" aria-hidden="true">
          {busy ? <Spinner size={14} /> : <Icon name={icon} size={15} />}
        </span>
        <div class="login-head-text">
          <span class="login-title">{title}</span>
          <span class="login-site">{siteName(site)}</span>
        </div>
      </div>
    )
  }
}

export function LoginSettled(handle: Handle<{ outcome: LoginOutcome; site: string; detail?: string; method?: string }>) {
  return () => {
    let { outcome, site, detail, method } = handle.props
    if (outcome === 'declined') {
      return (
        <div class="login-done muted-card" data-outcome="declined">
          <Icon name="x" size={14} />
          <span>
            You declined to sign in to <strong>{siteName(site)}</strong>
          </span>
        </div>
      )
    }
    if (outcome === 'failed') {
      return (
        <div class="login-done" data-outcome="failed">
          <Icon name="alert" size={14} />
          <span class="login-done-text">
            Sign-in to <strong>{siteName(site)}</strong> didn’t work
            {detail && <span class="login-done-detail">{detail}</span>}
          </span>
        </div>
      )
    }
    return (
      <div class="login-done" data-outcome={outcome}>
        <Icon name={outcome === 'credentials' ? 'key' : 'circleCheck'} size={14} />
        <span class="login-done-text">
          {outcome === 'credentials' ? 'Login handed to Claude for ' : 'Signed in to '}
          <strong>{siteName(site)}</strong>
          {(method || detail) && <span class="login-done-detail">{method || detail}</span>}
        </span>
      </div>
    )
  }
}

function LiveWindow(handle: Handle<{ sandboxId: string; rect: ScreenRect; full?: boolean }>) {
  let session: LoginWindow | null = null
  let state: ConsoleState = { kind: 'connecting' }
  let typing = ''
  let keyboard = false
  let typed: HTMLInputElement | null = null
  let shownRect = handle.props.rect

  async function mount(node: HTMLElement) {
    if (session || handle.signal.aborted) return
    try {
      let { openLoginWindow } = await import('./login-window.ts')
      if (handle.signal.aborted || session) return
      session = openLoginWindow(node, handle.props.sandboxId, handle.props.rect, (next) => {
        state = next
        handle.update()
      })
    } catch (error) {
      state = { kind: 'error', message: errorMessage(error) }
      handle.update()
    }
  }

  handle.signal.addEventListener('abort', () => {
    session?.dispose()
    session = null
  })

  function send(event: InputEvent & { currentTarget: HTMLInputElement }) {
    let value = event.currentTarget.value
    if (value) session?.typeText(value)
    event.currentTarget.value = ''
    typing = ''
  }

  return () => {
    let { rect, full } = handle.props
    if (session && (rect.x !== shownRect.x || rect.y !== shownRect.y || rect.width !== shownRect.width || rect.height !== shownRect.height)) {
      shownRect = rect
      session.move(rect)
    }
    let connected = state.kind === 'connected'
    return (
      <div class="login-live" data-full={full ? '' : undefined} data-keyboard-capture="">
        <div class="login-live-frame" style={{ aspectRatio: `${rect.width} / ${rect.height}`, maxWidth: `${rect.width}px` }}>
          <div class="login-live-screen" mix={ref((node) => mount(node))} />
          {!connected && (
            <div class="login-live-overlay">
              {state.kind === 'connecting' ? (
                <>
                  <Spinner size={16} />
                  <span>Connecting to the sandbox’s Chrome…</span>
                </>
              ) : (
                <>
                  <Icon name="alert" size={16} />
                  <span>{state.kind === 'closed' ? state.reason : state.kind === 'error' ? state.message : 'Disconnected'}</span>
                  <button type="button" class="btn btn-sm" mix={on('click', () => session?.reconnect())}>
                    Reconnect
                  </button>
                </>
              )}
            </div>
          )}
        </div>
        <div class="login-live-tools">
          <button
            type="button"
            class="btn btn-ghost btn-sm"
            aria-pressed={keyboard ? 'true' : 'false'}
            mix={on('click', () => {
              keyboard = !keyboard
              handle.update()
              if (keyboard) handle.queueTask(() => typed?.focus())
            })}
          >
            <Icon name="keyboard" size={14} />
            Keyboard
          </button>
          <span class="login-live-hint">Tap or click inside to use the page. It is the sandbox’s own Chrome.</span>
        </div>
        {keyboard && (
          <input
            class="input login-live-type"
            type="text"
            inputMode="text"
            autocomplete="off"
            autocapitalize="off"
            spellcheck={false}
            aria-label="Type into the sandbox’s Chrome"
            placeholder="Type here, it goes to the focused field"
            value={typing}
            mix={[
              ref((node) => (typed = node as HTMLInputElement)),
              on('input', (event) => send(event as unknown as InputEvent & { currentTarget: HTMLInputElement })),
              on('keydown', (event) => {
                if (event.isComposing) return
                if (session?.pressKey(event.key)) event.preventDefault()
              }),
            ]}
          />
        )}
      </div>
    )
  }
}

function PasswordForm(
  handle: Handle<{
    site: string
    fields: LoginField[]
    saved: SavedLogin[]
    others: SavedLogin[]
    busy: boolean
    autofocus: boolean
    meta: RemixNode
    onSubmit: (answer: SiteLoginAnswer) => void
    onDecline: () => void
    onInvalid: (message: string) => void
  }>,
) {
  let save = true
  let opened = new Set<string>()

  return () => {
    let { site, fields, saved, others, busy, autofocus, meta, onSubmit, onDecline, onInvalid } = handle.props
    let firstRequired = fields.find((entry) => !entry.optional)?.name
    return (
      <form
        class="login-form"
        autocomplete="on"
        mix={on('submit', (event) => {
          event.preventDefault()
          try {
            onSubmit({ action: 'password', values: fieldValues(fields, new FormData(event.currentTarget)), save })
          } catch (caught) {
            onInvalid(errorMessage(caught))
          }
        })}
      >
        {(saved.length > 0 || others.length > 0) && (
          <div class="login-saved">
            {saved.map((login) => (
              <button
                key={login.id}
                type="button"
                class="login-route compact"
                disabled={busy}
                mix={on('click', () => onSubmit({ action: 'password', loginId: login.id }))}
              >
                <span class="login-route-icon">
                  <Icon name="key" size={14} />
                </span>
                <span class="login-route-body">
                  <span class="login-route-label">Use saved login</span>
                  <span class="login-route-description">{loginAccount(login)}</span>
                </span>
                <Icon name="chevronRight" size={14} class="login-route-chevron" />
              </button>
            ))}
            {others.length > 0 && (
              <label class="field">
                <span class="label">{saved.length > 0 ? 'Or a login saved for another site' : 'Use a login saved for another site'}</span>
                <select
                  class="select"
                  disabled={busy}
                  mix={on('change', (event) => {
                    let loginId = event.currentTarget.value
                    if (loginId) onSubmit({ action: 'password', loginId })
                  })}
                >
                  <option value="">Pick a login…</option>
                  {others.map((login) => (
                    <option key={login.id} value={login.id}>
                      {siteName(login.site)} · {loginAccount(login)}
                    </option>
                  ))}
                </select>
                <span class="hint">ent remembers that it also signs in on {siteName(site)}.</span>
              </label>
            )}
            <div class="login-or">or enter another</div>
          </div>
        )}
        <input type="hidden" name="site" value={siteName(site)} autocomplete="url" />
        {fields.map((entry) =>
          collapsedByDefault(entry) && !opened.has(entry.name)
            ? AddFieldLink(`Add a ${entry.label}`, () => {
                opened.add(entry.name)
                handle.update()
              })
            : LoginFieldInput(entry, { disabled: busy, required: !entry.optional, optionalNote: entry.optional, autofocus: autofocus && entry.name === firstRequired && saved.length === 0 && prefersAutofocus() }),
        )}
        <label class="check login-save">
          <Switch
            checked={save}
            label="Save in your ent password manager"
            onChange={(checked) => {
              save = checked
              handle.update()
            }}
          />
          <span>
            Save in your ent password manager <span class="faint">so Claude can sign in again by itself</span>
          </span>
        </label>
        <p class="login-privacy">
          <Icon name="shield" size={13} />
          <span>Encrypted on your ent server. Claude never sees these; it can only have ent type them into the sandbox’s Chrome.</span>
        </p>
        <div class="login-footer">
          <span class="login-meta">{meta}</span>
          <div class="login-actions">
            <button type="button" class="btn btn-ghost btn-sm" disabled={busy} mix={on('click', onDecline)}>
              Not now
            </button>
            <button type="submit" class="btn btn-primary btn-sm" disabled={busy}>
              {busy ? <Spinner size={13} /> : <Icon name="lock" size={13} />}
              Sign in
            </button>
          </div>
        </div>
      </form>
    )
  }
}

export function LoginPanel(handle: Handle<{ request: SiteLoginRequest; full?: boolean; now?: number; onChange?: (request: SiteLoginRequest) => void }>) {
  let request = handle.props.request
  let otherWays = googleSites.has(siteName(request.site))
  let formAfterFailure = false
  let busy = false
  let error: string | null = null
  let saved: SavedLogin[] = []
  let others: SavedLogin[] = []
  let now = handle.props.now ?? Date.now()

  function accept(next: SiteLoginRequest) {
    if (next.id !== request.id) return
    if (Date.parse(next.updatedAt) < Date.parse(request.updatedAt)) return
    if (next.state !== request.state) formAfterFailure = false
    request = next
    handle.props.onChange?.(request)
    handle.update()
  }

  handle.queueTask(() => {
    subscribe((event) => {
      if (event.type === 'login_request') accept(event.loginRequest)
    }, handle.signal)
    pollWhileVisible(
      () => (settledStates.has(request.state) ? 30_000 : 4_000),
      async (signal) => {
        if (settledStates.has(request.state)) return
        accept(await api<SiteLoginRequest>(requestPath(request), { signal }))
      },
      handle.signal,
      { immediate: false },
    )
    api<SavedLogin[]>('/api/v1/logins')
      .then((logins) => {
        saved = (logins ?? []).filter((login) => servesRequest(login, request))
        others = (logins ?? []).filter((login) => !saved.includes(login))
        handle.update()
      })
      .catch(() => {})
    every(30_000, handle.signal, () => {
      now = Date.now()
      handle.update()
    })
  })

  async function answer(body: SiteLoginAnswer) {
    if (busy) return
    busy = true
    error = null
    handle.update()
    try {
      accept(await api<SiteLoginRequest>(`${requestPath(request)}/answer`, { method: 'POST', body }))
    } catch (failure) {
      error = errorMessage(failure)
      if (body.action !== 'password') toast.error('Could not send that to the sandbox', error)
    } finally {
      busy = false
      handle.update()
    }
  }

  function route(icon: IconName, label: string, description: string, body: SiteLoginAnswer, key?: string) {
    return routeButton(icon, label, description, () => answer(body), key)
  }

  function routeButton(icon: IconName, label: string, description: string, onClick: () => void, key?: string) {
    return (
      <button key={key} type="button" class="login-route" disabled={busy} mix={on('click', onClick)}>
        <span class="login-route-icon">
          <Icon name={icon} size={15} />
        </span>
        <span class="login-route-body">
          <span class="login-route-label">{label}</span>
          <span class="login-route-description">{description}</span>
        </span>
        <Icon name="chevronRight" size={14} class="login-route-chevron" />
      </button>
    )
  }

  function importDescription(browser: string) {
    if ((request.needsAccess ?? []).includes(browser)) return 'Needs Full Disk Access for your terminal first. ent shows you how'
    return `ent on your computer copies only ${siteName(request.site)}’s cookies`
  }

  function fullDiskAccessSteps() {
    let app = request.app || 'your terminal app'
    let attached = (request.terminals ?? []).length > 0
    return (
      <>
        <ol class="login-steps">
          <li>Open System Settings → Privacy &amp; Security → Full Disk Access.</li>
          <li>Turn on {app}, then quit and reopen it.</li>
          <li>
            {attached ? (
              <>
                Run <code>ent claude -c</code> and pick {request.browser || 'Safari'} again.
              </>
            ) : (
              <>
                Run <code>{`ent signin ${request.id}`}</code> again.
              </>
            )}{' '}
            This stays open.
          </li>
        </ol>
        <p class="login-note">Anything run in {app} can then read all your files.</p>
      </>
    )
  }

  function otherRoutes() {
    let terminals = request.terminals ?? []
    let importLabel = terminals.length === 1 ? `Copy from ${terminals[0]}` : 'Copy from your browser'
    let importHint = `ent on your computer copies ${siteName(request.site)}’s cookies from a browser you’re signed in with`
    return (
      <details
        class="login-other"
        open={otherWays}
        mix={on('toggle', (event) => {
          otherWays = (event.currentTarget as HTMLDetailsElement).open
        })}
      >
        <summary>
          <Icon name="chevronRight" size={13} />
          <span class="login-other-title">Other ways to sign in</span>
          <span class="login-other-hint truncate">Remote desktop or your browser’s cookies</span>
        </summary>
        <div class="login-routes" role="group" aria-label="Other ways to sign in">
          {route('monitor', remoteDesktopLabel, hereDescription(request.site), { action: 'here' })}
          {terminals.length > 1
            ? terminals.map((browser) => route('download', `Copy from ${browser}`, importDescription(browser), { action: 'import', browser }, browser))
            : route('download', importLabel, terminals.length === 1 ? importDescription(terminals[0]) : importHint, { action: 'import', browser: terminals[0] })}
        </div>
      </details>
    )
  }

  function passwordForm(autofocus?: boolean) {
    return (
      <PasswordForm
        site={request.site}
        fields={requestFields(request)}
        saved={saved}
        others={others}
        busy={busy}
        autofocus={Boolean(autofocus)}
        meta={meta()}
        onSubmit={answer}
        onDecline={() => answer({ action: 'decline' })}
        onInvalid={(message) => {
          error = message
          handle.update()
        }}
      />
    )
  }

  function meta() {
    return (
      <>
        {request.sandboxName} · {timeAgo(request.createdAt, now)}
      </>
    )
  }

  function footer(children: RemixNode) {
    return (
      <div class="login-footer">
        <span class="login-meta">{meta()}</span>
        <div class="login-actions">{children}</div>
      </div>
    )
  }

  function another(label = 'Choose another way') {
    return (
      <button type="button" class="btn btn-ghost btn-sm" disabled={busy} mix={on('click', () => answer({ action: 'retry' }))}>
        {label}
      </button>
    )
  }

  return () => {
    let full = handle.props.full
    let site = request.site
    switch (request.state) {
      case 'signed_in':
        return <LoginSettled outcome="signed_in" site={site} method={methodPhrase(request)} />
      case 'credentials':
        return <LoginSettled outcome="credentials" site={site} detail={request.detail || 'Claude signs in with your saved login'} />
      case 'declined':
        return request.failure ? <LoginSettled outcome="failed" site={site} detail={request.failure} /> : <LoginSettled outcome="declined" site={site} />
      case 'failed':
        return (
          <div class="login" data-state="failed" data-full={full ? '' : undefined}>
            <LoginHead icon="alert" tone="danger" title="That sign-in didn’t work" site={site} />
            {request.detail && <p class="login-detail">{request.detail}</p>}
            {request.problem === 'full_disk_access' && fullDiskAccessSteps()}
            {formAfterFailure ? (
              <>
                {passwordForm(full)}
                <ErrorText message={error} />
                {otherRoutes()}
              </>
            ) : (
              <>
                <div class="login-routes" role="group" aria-label="Other ways to sign in">
                  {routeButton('key', enterFieldsLabel(requestFields(request)), 'Saved encrypted in ent. Claude never sees them', () => {
                    formAfterFailure = true
                    error = null
                    handle.update()
                  })}
                  {route('monitor', remoteDesktopLabel, hereDescription(site), { action: 'here' })}
                  {otherBrowsers(request).map((browser) =>
                    route('download', `Copy from ${browser}`, `ent on your computer copies only ${siteName(site)}’s cookies`, { action: 'import', browser }, browser),
                  )}
                  {otherBrowsers(request).length === 0 &&
                    (request.terminals ?? []).length === 0 &&
                    route('download', 'Copy from another browser', `Any other browser on your computer, with the ent CLI`, { action: 'import' })}
                </div>
                {footer(
                  <>
                    <button type="button" class="btn btn-ghost btn-sm" disabled={busy} mix={on('click', () => answer({ action: 'decline' }))}>
                      Give up
                    </button>
                    <button type="button" class="btn btn-primary btn-sm" disabled={busy} mix={on('click', () => answer({ action: 'retry' }))}>
                      {busy ? <Spinner size={13} /> : <Icon name="restart" size={13} />}
                      Try again
                    </button>
                  </>,
                )}
              </>
            )}
          </div>
        )
      case 'verifying':
        return (
          <div class="login" data-state="verifying" data-full={full ? '' : undefined}>
            <LoginHead icon="circleCheck" busy title={request.method === 'import' ? 'Copying cookies into the sandbox' : 'Checking that you’re signed in'} site={site} />
            <p class="login-detail">
              {request.method === 'import'
                ? request.detail || `Copying ${siteName(site)}’s cookies into the sandbox’s Chrome…`
                : `Making sure the sandbox’s Chrome is signed in to ${siteName(site)}…`}
            </p>
          </div>
        )
      case 'importing': {
        let attached = (request.terminals ?? []).length > 0
        return (
          <div class="login" data-state="importing" data-full={full ? '' : undefined}>
            <LoginHead icon="download" busy title="Waiting for your computer" site={site} />
            {attached ? (
              <p class="login-detail">
                ent on your computer is copying {siteName(site)}’s cookies{request.browser ? ` from ${request.browser}` : ''} into the sandbox’s Chrome. Your browser may ask
                you to allow it.
              </p>
            ) : (
              <>
                <p class="login-detail">Run this in a terminal on your computer. It copies only {siteName(site)}’s cookies from your browser into the sandbox’s Chrome.</p>
                <div class="login-command">
                  <code>
                    <span class="prompt">$ </span>
                    {signinCommand(request)}
                  </code>
                  <CopyButton value={signinCommand(request)} label="Copy" />
                </div>
                <InstallCli title="No ent CLI yet? Install it first" next="It signs you in to ent. When it finishes, run the command above." />
              </>
            )}
            {footer(another())}
          </div>
        )
      }
      case 'signing_in':
        return (
          <div class="login" data-state="signing_in" data-full={full ? '' : undefined}>
            <LoginHead icon="monitor" title="Sign in on the remote desktop" site={site} />
            {request.window ? (
              <LiveWindow sandboxId={request.sandboxId} rect={request.window} full={full} />
            ) : (
              <div class="login-live-pending">
                <Spinner size={14} />
                Opening {siteName(site)} in the sandbox’s Chrome…
              </div>
            )}
            {footer(
              <>
                {!full && (
                  <a class="btn btn-ghost btn-sm" href={loginPageHref(request)} title="Open the sign-in on its own page">
                    <Icon name="maximize" size={13} />
                    <span class="hide-sm">Full screen</span>
                  </a>
                )}
                {another('Another way')}
                <button type="button" class="btn btn-primary btn-sm" disabled={busy} mix={on('click', () => answer({ action: 'done' }))}>
                  {busy ? <Spinner size={13} /> : <Icon name="check" size={13} />}
                  I’m signed in
                </button>
              </>,
            )}
          </div>
        )
      default:
        return (
          <div class="login" data-state="asking" data-full={full ? '' : undefined} role="group" aria-label={`Claude asks you to sign in to ${siteName(site)}`}>
            <LoginHead icon="key" title="Claude needs you to sign in" site={site} />
            {request.reason && <p class="login-reason">{request.reason}</p>}
            {passwordForm(full)}
            <ErrorText message={error} />
            {otherRoutes()}
          </div>
        )
    }
  }
}

function findRequest(requests: SiteLoginRequest[], event: SessionEvent, site: string) {
  if (event.toolUseId) {
    let exact = requests.find((request) => request.toolUseId === event.toolUseId)
    if (exact) return exact
  }
  let since = Date.parse(event.time) - 5_000
  return [...requests].reverse().find((request) => !request.toolUseId && siteName(request.site) === siteName(site) && Date.parse(request.createdAt) >= since)
}

export function LoginToolCard(handle: Handle<{ event: SessionEvent; result?: SessionEvent; sandboxId: string; readOnly?: boolean }>) {
  let request: SiteLoginRequest | undefined
  let searching = true

  handle.queueTask(() => {
    if (handle.props.readOnly) return
    subscribe((event) => {
      if (request || event.type !== 'login_request') return
      let found = findRequest([event.loginRequest], handle.props.event, loginInput(handle.props.event.input).site)
      if (found) {
        request = found
        handle.update()
      }
    }, handle.signal)
    let look = async (signal: AbortSignal) => {
      if (request) return
      let requests = await api<SiteLoginRequest[]>(`/api/v1/sandboxes/${encodeURIComponent(handle.props.sandboxId)}/login-requests`, { signal })
      request = findRequest(requests ?? [], handle.props.event, loginInput(handle.props.event.input).site)
      searching = false
      handle.update()
    }
    look(handle.signal)
    pollWhileVisible(() => (request || (handle.props.result && !movedToBackground(handle.props.result.text)) ? 60_000 : 3_000), look, handle.signal)
  })

  return () => {
    let { event, readOnly } = handle.props
    let result = handle.props.result && !movedToBackground(handle.props.result.text) ? handle.props.result : undefined
    let input = loginInput(event.input)
    if (result) {
      let outcome = loginOutcome(result.text, result.isError)
      return (
        <LoginSettled
          outcome={outcome}
          site={request?.site || input.site}
          method={request && outcome === 'signed_in' ? methodPhrase(request) : undefined}
          detail={outcome === 'failed' ? request?.failure || result.text?.slice(0, 200) : outcome === 'credentials' ? request?.detail : undefined}
        />
      )
    }
    if (request)
      return (
        <LoginPanel
          request={request}
          onChange={(next) => {
            request = next
          }}
        />
      )
    if (readOnly) {
      return (
        <div class="login-done muted-card">
          <Icon name="key" size={14} />
          <span>
            Claude asked to sign in to <strong>{siteName(input.site)}</strong>
          </span>
        </div>
      )
    }
    if (!searching && handle.props.result && movedToBackground(handle.props.result.text)) {
      return (
        <div class="login-done muted-card">
          <Icon name="key" size={14} />
          <span>
            Sign-in request for <strong>{siteName(input.site)}</strong> ended
          </span>
        </div>
      )
    }
    return (
      <div class="login reveal-late" data-state="preparing">
        <LoginHead icon="key" busy title={searching ? 'Getting the sign-in ready' : 'Waiting for the sandbox'} site={input.site} />
        {input.reason && <p class="login-reason">{input.reason}</p>}
      </div>
    )
  }
}
