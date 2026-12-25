import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { accountLabel, appSettingsBody, authorizeHref, customAppBody, hostOf, takesClient, takesPersonalKey, takesSharedKey } from './app-catalog.ts'
import { Icon } from './icons.tsx'
import { subscribe } from './live.ts'
import { toast } from './toast.ts'
import type { App, AppAuthKind, AppRequest, AppsList } from './types.ts'
import { CopyButton, ErrorText, Spinner, prefersAutofocus } from './ui.tsx'

function adminPath(id: string) {
  return `/api/v1/admin/apps/${encodeURIComponent(id)}`
}

function RedirectField(redirectUrl: string) {
  return (
    <div class="field">
      <span class="label">Redirect URL</span>
      <div class="row app-panel-row">
        <input class="input mono" type="text" readonly value={redirectUrl} aria-label="Redirect URL" />
        <CopyButton value={redirectUrl} name="Copy the redirect URL" />
      </div>
    </div>
  )
}

export function AppSetup(handle: Handle<{ request: AppRequest }>) {
  let list: AppsList | null = null
  let loadError: string | null = null
  let busy = false
  let error: string | null = null
  let addKind: AppAuthKind = 'oauth'
  let addShared = false

  async function load() {
    try {
      let mine = await api<AppsList>('/api/v1/apps', { signal: handle.signal })
      list = mine.admin ? await api<AppsList>('/api/v1/admin/apps', { signal: handle.signal }) : mine
      loadError = null
    } catch (caught) {
      if (handle.signal.aborted) return
      loadError = errorMessage(caught)
    }
    handle.update()
  }

  handle.queueTask(() => {
    load()
    subscribe((event) => {
      if (event.type === 'apps' || event.type === 'resync') load()
    }, handle.signal)
    window.addEventListener(
      'message',
      (message) => {
        if (message.origin === location.origin && message.data?.type === 'ent-app-connected') load()
      },
      { signal: handle.signal },
    )
  })

  async function run(work: () => Promise<void>) {
    busy = true
    error = null
    handle.update()
    try {
      await work()
      await load()
    } catch (caught) {
      error = errorMessage(caught)
    }
    busy = false
    handle.update()
  }

  function submit(work: (form: HTMLFormElement) => Promise<void>) {
    return on('submit', (event: SubmitEvent & { currentTarget: HTMLFormElement }) => {
      event.preventDefault()
      let form = event.currentTarget
      run(() => work(form))
    })
  }

  function SaveButton(label: string, busyLabel = label) {
    return (
      <button type="submit" class="btn btn-primary" disabled={busy}>
        {busy && <Spinner />}
        {busy ? busyLabel : label}
      </button>
    )
  }

  function AddApp(redirectUrl: string) {
    let request = handle.props.request
    return (
      <form
        class="stack app-setup"
        mix={submit(async (form) => {
          let created = await api<App>('/api/v1/admin/apps', { method: 'POST', body: { ...customAppBody(new FormData(form)), requestId: request.id } })
          if (created.warning) toast.error(`${created.name} is not answering`, created.warning)
          else toast.success(`Added ${created.name}`, created.ready ? 'Everyone on this server can connect it now.' : created.needsAdmin)
        })}
      >
        <p class="hint">ent has no app called {request.appName} yet. Add it with the address of its MCP server, and everyone on this server can connect it.</p>
        <div class="app-panel-grid">
          <label class="field">
            <span class="label">Name</span>
            <input class="input" name="name" type="text" required autocomplete="off" defaultValue={request.appName} />
          </label>
          <label class="field">
            <span class="label">MCP server URL</span>
            <input class="input mono" name="mcpUrl" type="text" required inputMode="url" autocomplete="off" spellcheck={false} autofocus={prefersAutofocus()} placeholder="https://mcp.example.com/mcp" />
          </label>
        </div>
        <label class="field">
          <span class="label">Sign-in</span>
          <select
            class="select"
            name="authKind"
            mix={on('change', (event) => {
              addKind = event.currentTarget.value as AppAuthKind
              handle.update()
            })}
          >
            <option value="oauth" selected={addKind === 'oauth'}>
              OAuth: each person signs in
            </option>
            <option value="key" selected={addKind === 'key'}>
              API key
            </option>
            <option value="none" selected={addKind === 'none'}>
              None
            </option>
          </select>
        </label>
        {addKind === 'oauth' && (
          <>
            <span class="hint">Leave the client empty when the server lets ent register itself. Otherwise create an OAuth app there with this redirect URL.</span>
            {RedirectField(redirectUrl)}
            <div class="app-panel-grid">
              <label class="field">
                <span class="label">
                  Client ID <span class="faint">(optional)</span>
                </span>
                <input class="input mono" name="clientId" type="text" autocomplete="off" spellcheck={false} />
              </label>
              <label class="field">
                <span class="label">
                  Client secret <span class="faint">(optional)</span>
                </span>
                <input class="input mono" name="clientSecret" type="password" autocomplete="off" />
              </label>
            </div>
          </>
        )}
        {addKind === 'key' && (
          <>
            <div class="app-panel-grid">
              <label class="field">
                <span class="label">Header</span>
                <input class="input mono" name="header" type="text" autocomplete="off" spellcheck={false} placeholder="Authorization" />
              </label>
              <label class="field">
                <span class="label">Prefix</span>
                <input class="input mono" name="prefix" type="text" autocomplete="off" spellcheck={false} placeholder="Bearer " />
              </label>
            </div>
            <label class="check">
              <input
                type="checkbox"
                name="shared"
                checked={addShared}
                mix={on('change', (event) => {
                  addShared = event.currentTarget.checked
                  handle.update()
                })}
              />
              One shared key for everyone
            </label>
            {addShared && (
              <label class="field">
                <span class="label">Shared key</span>
                <input class="input mono" name="sharedKey" type="password" autocomplete="off" />
              </label>
            )}
          </>
        )}
        <ErrorText message={error} />
        <div class="row">{SaveButton(`Add ${request.appName}`, 'Checking it answers…')}</div>
      </form>
    )
  }

  function TurnOn(app: App) {
    return (
      <form
        class="stack app-setup"
        mix={submit(async () => {
          await api<App>(adminPath(app.id), { method: 'PUT', body: { enabled: true } })
          toast.success(`Turned ${app.name} on`, 'Everyone on this server can connect it.')
        })}
      >
        <p class="hint">{app.name} is turned off on this server. Turn it on so you and everyone else here can connect it.</p>
        <ErrorText message={error} />
        <div class="row">{SaveButton(`Turn on ${app.name}`)}</div>
      </form>
    )
  }

  function AdminSetup(app: App, redirectUrl: string) {
    return (
      <form
        class="stack app-setup"
        mix={submit(async (form) => {
          let body = appSettingsBody(app, new FormData(form))
          if (Object.keys(body).length === 0) throw new Error(takesClient(app) ? 'Enter the client ID of the OAuth app.' : 'Enter the shared key.')
          await api<App>(adminPath(app.id), { method: 'PUT', body })
          toast.success(`Saved ${app.name}`)
        })}
      >
        {takesClient(app) && <p class="hint">{app.name} does not let ent register itself, so create an OAuth app there with this redirect URL and enter its client ID and secret below.</p>}
        {takesClient(app) && (
          <>
            {RedirectField(redirectUrl)}
            {app.auth.setupUrl && (
              <a class="link small" href={app.auth.setupUrl} target="_blank" rel="noopener noreferrer">
                Create the OAuth app at {hostOf(app.auth.setupUrl)}
                <Icon name="external" size={12} />
              </a>
            )}
            {app.auth.setupHint && <span class="hint">{app.auth.setupHint}</span>}
            <div class="app-panel-grid">
              <label class="field">
                <span class="label">Client ID</span>
                <input class="input mono" name="clientId" type="text" required autocomplete="off" spellcheck={false} defaultValue={app.auth.clientId ?? ''} />
              </label>
              <label class="field">
                <span class="label">Client secret</span>
                <input class="input mono" name="clientSecret" type="password" autocomplete="off" placeholder={app.auth.hasClientSecret ? 'Saved · leave empty to keep' : 'Only if the app has one'} />
              </label>
            </div>
          </>
        )}
        {takesSharedKey(app) && (
          <label class="field">
            <span class="label">Shared key</span>
            <input class="input mono" name="sharedKey" type="password" required autocomplete="off" placeholder={`Everyone uses this ${app.name} key`} />
            <span class="hint">Everyone on this server uses this key, so nobody has to connect {app.name} themselves.</span>
          </label>
        )}
        <ErrorText message={error} />
        <div class="row">{SaveButton('Save')}</div>
      </form>
    )
  }

  function KeyForm(app: App) {
    return (
      <form
        class="stack app-setup"
        mix={submit(async (form) => {
          let key = String(new FormData(form).get('key') ?? '').trim()
          let request = handle.props.request
          await api<App>(`/api/v1/apps/${encodeURIComponent(app.id)}/key`, { method: 'POST', body: { key, account: request.account, requestId: request.id } })
          toast.success(`Connected ${accountLabel(app.name, request.account)}`)
        })}
      >
        <label class="field">
          <span class="label">Your {accountLabel(app.name, handle.props.request.account)} key</span>
          <div class="row app-panel-row">
            <input class="input mono" name="key" type="password" required autocomplete="off" spellcheck={false} autofocus={prefersAutofocus()} placeholder="Paste the key" />
            {SaveButton('Connect')}
          </div>
        </label>
        <ErrorText message={error} />
        {app.auth.setupHint && <span class="hint">{app.auth.setupHint}</span>}
        <span class="hint">
          ent checks it with {app.name} and keeps it encrypted on your ent server. Claude never sees it.
          {app.auth.keyUrl && (
            <>
              {' '}
              <a class="link" href={app.auth.keyUrl} target="_blank" rel="noopener noreferrer">
                Get a key from {hostOf(app.auth.keyUrl) || app.name}
                <Icon name="external" size={12} />
              </a>
            </>
          )}
        </span>
      </form>
    )
  }

  function ConnectButton(app: App) {
    let request = handle.props.request
    return (
      <div class="row app-setup">
        <a class="btn btn-primary" href={authorizeHref(app.id, { request: request.id, account: request.account })} target="_blank" rel="opener">
          <Icon name="plug" size={14} />
          {request.error ? 'Try again' : `Connect ${app.name}`}
        </a>
      </div>
    )
  }

  return () => {
    let request = handle.props.request
    if (loadError) return <ErrorText message={loadError} />
    if (!list) {
      return (
        <span class="hint reveal-late">
          <Spinner size={12} /> Checking {request.appName} on this server
        </span>
      )
    }
    let app = list.apps.find((candidate) => candidate.id === request.appId)
    if (!list.admin && !app?.ready) return <p class="hint">An admin of this ent server has to set up {app?.name ?? request.appName} first.</p>
    if (!app) return AddApp(list.redirectUrl)
    if (!app.enabled) return TurnOn(app)
    if (app.needsAdmin) return AdminSetup(app, list.redirectUrl)
    if (takesPersonalKey(app)) return KeyForm(app)
    if (app.auth.kind === 'oauth') return ConnectButton(app)
    return null
  }
}
