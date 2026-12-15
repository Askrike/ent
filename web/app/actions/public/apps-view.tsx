import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { AppMark } from './app-card.tsx'
import {
  appActions,
  appCategories,
  appSettingsBody,
  appStatus,
  authorizeHref,
  customAppBody,
  groupApps,
  hostOf,
  settingsReturn,
  takesClient,
  takesPersonalKey,
  takesSharedKey,
} from './app-catalog.ts'
import type { AppGroup } from './app-catalog.ts'
import { Icon } from './icons.tsx'
import { subscribe } from './live.ts'
import { SettingsTabs } from './settings-tabs.tsx'
import { SlackCard } from './slack-card.tsx'
import { slackMatches } from './slack-format.ts'
import { toast } from './toast.ts'
import type { App, AppAuthKind, AppRequest, AppsList, Sandbox, SlackStatus } from './types.ts'
import { ConfirmDialog, CopyButton, Dialog, ErrorText, Spinner, Switch, prefersAutofocus } from './ui.tsx'

type Pending = { kind: 'disconnect'; app: App } | { kind: 'remove'; app: App }

function appPath(app: App) {
  return `/api/v1/apps/${encodeURIComponent(app.id)}`
}

function adminPath(app: App) {
  return `/api/v1/admin/apps/${encodeURIComponent(app.id)}`
}

function withAllApps(groups: AppGroup[]): AppGroup[] {
  let connected = groups.filter((group) => group.key === 'connected')
  let rest = groups
    .filter((group) => group.key !== 'connected')
    .flatMap((group) => group.apps)
    .sort((a, b) => a.name.localeCompare(b.name))
  if (rest.length === 0) return connected
  return [...connected, { key: 'all', title: connected.length ? 'More apps' : 'All apps', apps: rest }]
}

export const AppsView = clientEntry(
  import.meta.url,
  function AppsView(handle: Handle<{ list: AppsList; admin: boolean; focus: string; request?: AppRequest; slack?: SlackStatus | null; sandboxes?: Sandbox[] }>) {
    let list = handle.props.list
    let query = ''
    let category = ''
    let focus = handle.props.focus
    let request = handle.props.request
    let focusedApp = list.apps.find((app) => app.id === focus)
    let keyOpen = new Set<string>(focusedApp && takesPersonalKey(focusedApp) && focusedApp.connection?.status !== 'connected' ? [focusedApp.id] : [])
    let managing = new Set<string>()
    let busy = new Set<string>()
    let errors = new Map<string, string>()
    let pending: Pending | null = null
    let adding = false
    let addKind: AppAuthKind = 'oauth'
    let addShared = false
    let addError: string | null = null
    let saving = false

    async function reload() {
      try {
        list = await api<AppsList>('/api/v1/apps')
        handle.update()
      } catch {}
    }

    handle.queueTask(() => {
      subscribe((event) => {
        if (event.type === 'apps' || event.type === 'resync') reload()
        if (event.type === 'app_request' && request && event.appRequest.id === request.id) {
          request = event.appRequest
          handle.update()
        }
      }, handle.signal)
      window.addEventListener(
        'message',
        (message) => {
          if (message.origin === location.origin && message.data?.type === 'ent-app-connected') reload()
        },
        { signal: handle.signal },
      )
      if (focus) document.getElementById(`app-${focus}`)?.scrollIntoView({ block: 'center' })
    })

    function replace(next: App) {
      list = { ...list, apps: list.apps.map((app) => (app.id === next.id ? { ...app, ...next } : app)) }
    }

    async function run(app: App, work: () => Promise<void>) {
      busy.add(app.id)
      errors.delete(app.id)
      handle.update()
      try {
        await work()
      } catch (caught) {
        errors.set(app.id, errorMessage(caught))
      }
      busy.delete(app.id)
      handle.update()
    }

    function toggle(set: Set<string>, id: string) {
      if (set.has(id)) set.delete(id)
      else set.add(id)
      errors.delete(id)
      handle.update()
    }

    function saveKey(app: App, form: HTMLFormElement) {
      let key = String(new FormData(form).get('key') ?? '').trim()
      return run(app, async () => {
        replace(await api<App>(`${appPath(app)}/key`, { method: 'POST', body: { key } }))
        keyOpen.delete(app.id)
        toast.success(`Connected ${app.name}`, 'Claude can use it in your sandboxes now, also in sessions that are already running.')
      })
    }

    function setEnabled(app: App, enabled: boolean) {
      return run(app, async () => {
        replace(await api<App>(adminPath(app), { method: 'PUT', body: { enabled } }))
        toast.success(enabled ? `Turned ${app.name} on` : `Turned ${app.name} off`, enabled ? 'Everyone on this server can connect it.' : 'Nobody can connect or use it until you turn it on again.')
      })
    }

    function saveSettings(app: App, form: HTMLFormElement) {
      let body = appSettingsBody(app, new FormData(form))
      if (Object.keys(body).length === 0) {
        managing.delete(app.id)
        handle.update()
        return
      }
      return run(app, async () => {
        replace(await api<App>(adminPath(app), { method: 'PUT', body }))
        managing.delete(app.id)
        toast.success(`Saved ${app.name}`)
      })
    }

    async function addApp(form: HTMLFormElement) {
      saving = true
      addError = null
      handle.update()
      try {
        let created = await api<App>('/api/v1/admin/apps', { method: 'POST', body: customAppBody(new FormData(form)) })
        list = { ...list, apps: [...list.apps.filter((app) => app.id !== created.id), created] }
        adding = false
        focus = created.id
        toast.success(`Added ${created.name}`, created.ready ? 'Everyone on this server can connect it now.' : created.needsAdmin)
      } catch (caught) {
        addError = errorMessage(caught)
      }
      saving = false
      handle.update()
    }

    async function confirm() {
      if (!pending) return
      let current = pending
      try {
        if (current.kind === 'disconnect') {
          await api(`${appPath(current.app)}/connection`, { method: 'DELETE' })
          toast.success(`Disconnected ${current.app.name}`, 'Claude in your sandboxes no longer has its tools.')
        } else {
          await api(adminPath(current.app), { method: 'DELETE' })
          list = { ...list, apps: list.apps.filter((app) => app.id !== current.app.id) }
          toast.success(`Removed ${current.app.name}`)
        }
        pending = null
        await reload()
      } catch (caught) {
        toast.error(current.kind === 'disconnect' ? `Could not disconnect ${current.app.name}` : `Could not remove ${current.app.name}`, errorMessage(caught))
      } finally {
        handle.update()
      }
    }

    function requestFor(app: App) {
      return request && request.appId === app.id && request.state === 'asking' ? request.id : undefined
    }

    function Actions(app: App) {
      let actions = appActions(app)
      return actions.map((action) => {
        if (action === 'connect' || action === 'reconnect') {
          return (
            <a key={action} class="btn btn-sm btn-primary" href={authorizeHref(app.id, { request: requestFor(app), returnTo: settingsReturn(app.id) })}>
              {action === 'reconnect' ? 'Sign in again' : 'Connect'}
            </a>
          )
        }
        if (action === 'key') {
          return (
            <button key={action} type="button" class={keyOpen.has(app.id) ? 'btn btn-sm' : 'btn btn-sm btn-primary'} aria-expanded={keyOpen.has(app.id) ? 'true' : 'false'} mix={on('click', () => toggle(keyOpen, app.id))}>
              {app.connection ? 'New key' : 'Connect'}
            </button>
          )
        }
        return (
          <button
            key={action}
            type="button"
            class="btn btn-sm btn-ghost"
            mix={on('click', () => {
              pending = { kind: 'disconnect', app }
              handle.update()
            })}
          >
            Disconnect
          </button>
        )
      })
    }

    function KeyForm(app: App) {
      return (
        <form
          class="app-panel"
          mix={on('submit', (event) => {
            event.preventDefault()
            saveKey(app, event.currentTarget)
          })}
        >
          <label class="field">
            <span class="label">Your {app.name} key</span>
            <div class="row app-panel-row">
              <input class="input mono" name="key" type="password" required autocomplete="off" spellcheck={false} autofocus={prefersAutofocus()} placeholder="Paste the key" />
              <button type="submit" class="btn btn-primary" disabled={busy.has(app.id)}>
                {busy.has(app.id) && <Spinner />}
                Save
              </button>
            </div>
          </label>
          <ErrorText message={errors.get(app.id)} />
          {app.auth.setupHint && <span class="hint">{app.auth.setupHint}</span>}
          <span class="hint">
            ent keeps it encrypted on your ent server and checks it with {app.name} first. Claude never sees it.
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

    function AdminPanel(app: App) {
      return (
        <form
          class="app-panel app-admin"
          mix={on('submit', (event) => {
            event.preventDefault()
            saveSettings(app, event.currentTarget)
          })}
        >
          {app.needsAdmin && app.enabled && <p class="app-row-note">{app.needsAdmin}</p>}
          {takesClient(app) && (
            <>
              <p class="hint">
                {app.needsAdmin || app.auth.needsClient
                  ? `${app.name} needs an OAuth app of your own.`
                  : 'Optional: ent registers itself with most sign-in servers. Enter your own OAuth app to use it instead.'}{' '}
                Use this redirect URL there.
              </p>
              <div class="field">
                <span class="label">Redirect URL</span>
                <div class="row app-panel-row">
                  <input class="input mono" type="text" readonly value={list.redirectUrl} aria-label="Redirect URL" />
                  <CopyButton value={list.redirectUrl} name="Copy the redirect URL" />
                </div>
                {app.auth.setupUrl && (
                  <a class="link small" href={app.auth.setupUrl} target="_blank" rel="noopener noreferrer">
                    Create the OAuth app at {hostOf(app.auth.setupUrl)}
                    <Icon name="external" size={12} />
                  </a>
                )}
                {app.auth.setupHint && <span class="hint">{app.auth.setupHint}</span>}
              </div>
              <div class="app-panel-grid">
                <label class="field">
                  <span class="label">Client ID</span>
                  <input class="input mono" name="clientId" type="text" autocomplete="off" spellcheck={false} defaultValue={app.auth.clientId ?? ''} />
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
              <input class="input mono" name="sharedKey" type="password" autocomplete="off" placeholder={app.auth.hasSharedKey ? 'Saved · leave empty to keep' : `Everyone uses this ${app.name} key`} />
              <span class="hint">Everyone on this server uses this key, so nobody has to connect {app.name} themselves.</span>
            </label>
          )}
          {app.source === 'file' && <p class="hint">This app comes from a JSON file in {list.appsDir || 'the apps folder'}. Edit or delete the file to change it.</p>}
          <ErrorText message={errors.get(app.id)} />
          <div class="row app-panel-foot">
            {app.source === 'custom' && (
              <button
                type="button"
                class="btn btn-sm btn-danger"
                mix={on('click', () => {
                  pending = { kind: 'remove', app }
                  handle.update()
                })}
              >
                <Icon name="trash" size={13} />
                Remove
              </button>
            )}
            <span class="spacer" />
            <button type="button" class="btn btn-sm btn-ghost" mix={on('click', () => toggle(managing, app.id))}>
              Cancel
            </button>
            {(takesClient(app) || takesSharedKey(app)) && (
              <button type="submit" class="btn btn-sm btn-primary" disabled={busy.has(app.id)}>
                {busy.has(app.id) && <Spinner />}
                Save
              </button>
            )}
          </div>
        </form>
      )
    }

    function Tile(app: App) {
      let status = appStatus(app)
      let manageable = list.admin
      let open = managing.has(app.id) || (keyOpen.has(app.id) && takesPersonalKey(app))
      return (
        <li
          key={app.id}
          id={`app-${app.id}`}
          class="app-tile"
          data-focused={app.id === focus ? '' : undefined}
          data-off={app.enabled ? undefined : ''}
          data-open={open ? '' : undefined}
          data-connected={app.connection?.status === 'connected' ? '' : undefined}
        >
          <div class="app-tile-main">
            <div class="app-tile-head">
              <AppMark id={app.id} name={app.name} large />
              <div class="app-tile-title">
                <span class="name">{app.name}</span>
                <span class="app-tile-category">{app.source === 'custom' ? 'Custom app' : app.category || 'Other'}</span>
              </div>
              {manageable && (
                <div class="app-tile-admin">
                  <button
                    type="button"
                    class="icon-btn"
                    title={`Set up ${app.name}`}
                    aria-label={`Set up ${app.name}`}
                    aria-expanded={managing.has(app.id) ? 'true' : 'false'}
                    mix={on('click', () => toggle(managing, app.id))}
                  >
                    <Icon name="settings" size={14} />
                  </button>
                  <Switch checked={app.enabled} label={`${app.name} is ${app.enabled ? 'on' : 'off'} for everyone`} disabled={busy.has(app.id)} onChange={(checked) => setEnabled(app, checked)} />
                </div>
              )}
            </div>
            {app.description && <p class="app-tile-desc">{app.description}</p>}
            {app.needsAdmin && app.enabled && !manageable && <p class="app-tile-hint">An admin has to set up {app.name} before anyone can connect it.</p>}
            {app.connection?.error && <div class="app-row-note">{app.connection.error}</div>}
            <div class="app-tile-foot">
              {status ? (
                <span class={`badge ${status.tone === 'muted' ? '' : status.tone}`} title={app.needsAdmin && app.enabled ? app.needsAdmin : undefined}>
                  {status.label}
                </span>
              ) : (
                <span />
              )}
              <div class="app-row-actions">
                {busy.has(app.id) && <Spinner />}
                {Actions(app)}
              </div>
            </div>
          </div>
          {!open && <ErrorText message={errors.get(app.id)} />}
          {keyOpen.has(app.id) && takesPersonalKey(app) && KeyForm(app)}
          {managing.has(app.id) && AdminPanel(app)}
        </li>
      )
    }

    function CategoryChips(groups: ReturnType<typeof groupApps>) {
      if (groups.length < 2) return null
      let total = groups.reduce((sum, group) => sum + (group.key === 'connected' ? 0 : group.apps.length), 0)
      let chip = (key: string, title: string, count: number) => (
        <button
          key={key}
          type="button"
          class="app-chip"
          aria-pressed={category === key ? 'true' : 'false'}
          mix={on('click', () => {
            category = key
            handle.update()
          })}
        >
          {title}
          <span class="app-chip-count">{count}</span>
        </button>
      )
      return (
        <div class="app-chips" role="group" aria-label="Filter apps by category">
          {chip('', 'All', total + (groups.find((group) => group.key === 'connected')?.apps.length ?? 0))}
          {appCategories(groups).map((entry) => chip(entry.key, entry.title, entry.count))}
        </div>
      )
    }

    function RequestBanner() {
      if (!request) return null
      if (request.state !== 'asking') {
        return (
          <div class="login-done app-request-banner" data-outcome={request.state}>
            <Icon name={request.state === 'connected' ? 'circleCheck' : 'x'} size={14} />
            <span class="login-done-text">
              {request.state === 'connected' ? `${request.appName} is connected. Claude in ${request.sandboxName} carries on by itself.` : `The request from ${request.sandboxName} to connect ${request.appName} is ${request.state}.`}
            </span>
          </div>
        )
      }
      return (
        <div class="login app-request-banner" data-state="asking">
          <div class="login-head">
            <AppMark id={request.appId} name={request.appName} />
            <div class="login-head-text">
              <span class="login-title">Claude in {request.sandboxName} wants to connect</span>
              <span class="login-site">{request.appName}</span>
            </div>
          </div>
          {request.reason && <p class="login-reason">{request.reason}</p>}
        </div>
      )
    }

    function AddFields() {
      return (
        <>
          <label class="field">
            <span class="label">Name</span>
            <input class="input" name="name" type="text" required autofocus={prefersAutofocus()} autocomplete="off" placeholder="Acme CRM" />
          </label>
          <label class="field">
            <span class="label">MCP server URL</span>
            <input class="input mono" name="mcpUrl" type="url" required inputMode="url" autocomplete="off" spellcheck={false} placeholder="https://mcp.example.com/mcp" />
          </label>
          <label class="field">
            <span class="label">
              Description <span class="faint">(optional)</span>
            </span>
            <input class="input" name="description" type="text" autocomplete="off" placeholder="Leads, contacts and deals." />
          </label>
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
              <span class="hint">Leave the client empty when the server lets ent register itself. Otherwise create an OAuth app with the redirect URL {list.redirectUrl}.</span>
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
              <label class="field">
                <span class="label">
                  Where people get a key <span class="faint">(optional)</span>
                </span>
                <input class="input mono" name="keyUrl" type="url" inputMode="url" autocomplete="off" spellcheck={false} placeholder="https://example.com/settings/api-keys" />
              </label>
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
          <ErrorText message={addError} />
        </>
      )
    }

    function AdminSection() {
      if (!list.admin) return null
      return (
        <section class="card settings-section app-admin-card" aria-labelledby="apps-admin-title">
          <div class="card-body stack">
            <div class="integration-head">
              <div class="integration-logo">
                <Icon name="shield" size={20} />
              </div>
              <div class="spacer">
                <h2 class="integration-title" id="apps-admin-title">
                  For admins
                </h2>
                <p class="muted small" style={{ marginTop: '4px' }}>
                  Turn apps on or off for everyone and set up their sign-in with the gear next to each app. Any remote MCP server can be added as a custom app.
                </p>
              </div>
              <button
                type="button"
                class="btn btn-sm"
                mix={on('click', () => {
                  adding = true
                  addKind = 'oauth'
                  addShared = false
                  addError = null
                  handle.update()
                })}
              >
                <Icon name="plus" size={14} />
                Add a custom app
              </button>
            </div>
            {list.appsDir && (
              <p class="hint">
                You can also drop JSON app files into <code>{list.appsDir}</code> on the control plane.
              </p>
            )}
            {(list.fileErrors ?? []).map((problem) => (
              <ErrorText key={problem} message={problem} />
            ))}
          </div>
        </section>
      )
    }

    return () => {
      let allGroups = groupApps(list.apps, query)
      if (category && !allGroups.some((group) => group.key === category)) category = ''
      let groups = category ? allGroups.filter((group) => group.key === category) : withAllApps(allGroups)
      return (
        <div class="page">
          <div class="page-header settings-header">
            <h1 class="page-title">Settings</h1>
          </div>
          <SettingsTabs current="apps" admin={handle.props.admin} />
          <div class="page-header settings-intro apps-intro">
            <p class="page-subtitle">Apps Claude can use in your sandboxes. Connect one here, or Claude asks you in the chat when a task needs it. Sign-ins stay encrypted on your ent server and Claude never sees them.</p>
            <label class="session-search apps-search">
              <Icon name="search" size={14} />
              <input
                type="search"
                placeholder="Search apps"
                aria-label="Search apps"
                value={query}
                mix={[
                  on('input', (event) => {
                    query = event.currentTarget.value
                    handle.update()
                  }),
                  on('keydown', (event) => {
                    if (event.key !== 'Escape') return
                    query = ''
                    event.currentTarget.value = ''
                    handle.update()
                  }),
                ]}
              />
            </label>
          </div>
          {RequestBanner()}
          {CategoryChips(allGroups)}
          {!category && handle.props.slack && slackMatches(query) && <SlackCard status={handle.props.slack} sandboxes={handle.props.sandboxes ?? []} />}
          {groups.length === 0 ? (
            <div class="card logins-empty">
              <Icon name="plug" size={20} />
              <p>{query ? `No app matches “${query}”` : 'No apps yet'}</p>
              <span>{list.admin ? 'Add any remote MCP server as a custom app below.' : 'Ask an admin to add the app you need.'}</span>
            </div>
          ) : (
            groups.map((group) => (
              <section key={group.key} class="app-group" aria-labelledby={`apps-${group.key}`}>
                <h2 class="app-group-title" id={`apps-${group.key}`}>
                  {group.title}
                  <span class="faint">{group.apps.length}</span>
                </h2>
                <ul class="app-grid">{group.apps.map(Tile)}</ul>
              </section>
            ))
          )}
          {AdminSection()}

          <Dialog
            open={adding}
            onClose={() => {
              if (saving) return
              adding = false
              handle.update()
            }}
            icon="plug"
            title="Add a custom app"
            description="Any remote MCP server over https. Everyone on this server can connect it once it is added."
            footer={
              <>
                <button
                  type="button"
                  class="btn btn-ghost"
                  disabled={saving}
                  mix={on('click', () => {
                    adding = false
                    handle.update()
                  })}
                >
                  Cancel
                </button>
                <button type="submit" form="custom-app-form" class="btn btn-primary" disabled={saving}>
                  {saving ? <Spinner /> : <Icon name="plus" size={14} />}
                  Add app
                </button>
              </>
            }
          >
            {adding && (
              <form
                id="custom-app-form"
                class="stack"
                mix={on('submit', (event) => {
                  event.preventDefault()
                  addApp(event.currentTarget)
                })}
              >
                {AddFields()}
              </form>
            )}
          </Dialog>

          <ConfirmDialog
            open={pending !== null}
            title={pending?.kind === 'remove' ? `Remove ${pending.app.name}?` : `Disconnect ${pending?.app.name ?? ''}?`}
            body={
              pending?.kind === 'remove'
                ? 'Nobody can connect it any more and Claude loses its tools in every sandbox.'
                : 'Claude in your sandboxes loses its tools, also in running sessions. You can connect it again any time.'
            }
            confirmLabel={pending?.kind === 'remove' ? 'Remove app' : 'Disconnect'}
            confirmIcon={pending?.kind === 'remove' ? 'trash' : 'x'}
            onConfirm={confirm}
            onClose={() => {
              pending = null
              handle.update()
            }}
          />
        </div>
      )
    }
  },
)
