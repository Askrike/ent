import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { AdminTabs } from './admin-parts.tsx'
import { api, errorMessage } from './api.ts'
import { AppMark } from './app-card.tsx'
import { adminAppGroups, adminGroupOf, appSettingsBody, authorizeHref, customAppBody, hostOf, matchesQuery, takesClient, takesSharedKey } from './app-catalog.ts'
import { Icon } from './icons.tsx'
import { subscribe } from './live.ts'
import { toast } from './toast.ts'
import type { AdminGroupKey } from './app-catalog.ts'
import type { App, AppAuthKind, AppRequest, AppsList, PageRef } from './types.ts'
import { ConfirmDialog, CopyButton, Dialog, ErrorText, Spinner, Switch, prefersAutofocus } from './ui.tsx'

function adminPath(app: App) {
  return `/api/v1/admin/apps/${encodeURIComponent(app.id)}`
}

export const AdminAppsView = clientEntry(
  import.meta.url,
  function AdminAppsView(handle: Handle<{ list: AppsList; focus: string; request?: AppRequest; pages?: PageRef[] }>) {
    let list = handle.props.list
    let query = ''
    let focus = handle.props.focus
    let request = handle.props.request
    let managing = new Set<string>(focus && list.apps.some((app) => app.id === focus && app.enabled && app.needsAdmin) ? [focus] : [])
    let busy = new Set<string>()
    let errors = new Map<string, string>()
    let pinned = new Map<string, AdminGroupKey>()
    let removing: App | null = null
    let adding = Boolean(request && request.state === 'asking' && request.authKind === 'custom')
    let addKind: AppAuthKind = 'oauth'
    let addShared = false
    let addError: string | null = null
    let saving = false

    async function reload() {
      try {
        list = await api<AppsList>('/api/v1/admin/apps')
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

    function toggleManaging(id: string) {
      if (managing.has(id)) return closePanel(id)
      managing.add(id)
      errors.delete(id)
      handle.update()
    }

    function keepFocusInTile(id: string, selector: string, change: () => void) {
      let tile = document.getElementById(`app-${id}`)
      let active = document.activeElement
      let focusWasHere = !active || active === document.body || Boolean(tile?.contains(active))
      change()
      handle.update()
      if (!focusWasHere) return
      handle.queueTask(() => {
        let target = document.getElementById(`app-${id}`)?.querySelector<HTMLElement>(selector)
        if (target && document.activeElement !== target) target.focus({ preventScroll: true })
      })
    }

    function closePanel(id: string) {
      keepFocusInTile(id, '[aria-expanded]', () => {
        managing.delete(id)
        errors.delete(id)
      })
    }

    function setEnabled(app: App, enabled: boolean) {
      if (busy.has(app.id)) return
      if (!pinned.has(app.id)) pinned.set(app.id, adminGroupOf(app))
      keepFocusInTile(app.id, '[role=switch]', () => replace({ ...app, enabled }))
      return run(app, async () => {
        try {
          let saved = await api<App>(adminPath(app), { method: 'PUT', body: { enabled } })
          keepFocusInTile(app.id, '[role=switch]', () => replace(saved))
        } catch (caught) {
          keepFocusInTile(app.id, '[role=switch]', () => replace({ ...app, enabled: app.enabled }))
          throw caught
        }
        toast.success(enabled ? `Turned ${app.name} on` : `Turned ${app.name} off`, enabled ? 'Everyone on this server can connect it.' : 'Nobody can connect or use it until you turn it on again.')
      })
    }

    function saveSettings(app: App, form: HTMLFormElement) {
      let body = appSettingsBody(app, new FormData(form))
      if (Object.keys(body).length === 0) return closePanel(app.id)
      return run(app, async () => {
        replace(await api<App>(adminPath(app), { method: 'PUT', body }))
        closePanel(app.id)
        toast.success(`Saved ${app.name}`)
      })
    }

    async function addApp(form: HTMLFormElement) {
      saving = true
      addError = null
      handle.update()
      try {
        let body = { ...customAppBody(new FormData(form)), ...(request?.authKind === 'custom' && request.state === 'asking' ? { requestId: request.id } : {}) }
        let created = await api<App>('/api/v1/admin/apps', { method: 'POST', body })
        list = { ...list, apps: [...list.apps.filter((app) => app.id !== created.id), created] }
        adding = false
        focus = created.id
        if (created.warning) toast.error(`${created.name} is not answering`, created.warning)
        else toast.success(`Added ${created.name}`, created.ready ? 'Everyone on this server, you included, can connect it in Settings → Apps.' : `Press the gear on ${created.name} to finish setting it up.`)
      } catch (caught) {
        addError = errorMessage(caught)
      }
      saving = false
      handle.update()
    }

    async function remove() {
      if (!removing) return
      let app = removing
      try {
        await api(adminPath(app), { method: 'DELETE' })
        list = { ...list, apps: list.apps.filter((candidate) => candidate.id !== app.id) }
        toast.success(`Removed ${app.name}`)
        removing = null
        await reload()
      } catch (caught) {
        toast.error(`Could not remove ${app.name}`, errorMessage(caught))
      } finally {
        handle.update()
      }
    }

    function SetupPanel(app: App) {
      return (
        <form
          class="app-panel app-admin"
          mix={[
            on('submit', (event) => {
              event.preventDefault()
              saveSettings(app, event.currentTarget)
            }),
            on('keydown', (event) => {
              if (event.key !== 'Escape' || event.defaultPrevented) return
              event.preventDefault()
              closePanel(app.id)
            }),
          ]}
        >
          {app.source === 'custom' && (
            <div class="field">
              <span class="label">MCP server URL</span>
              <div class="row app-panel-row">
                <input class="input mono" type="text" readonly value={app.mcpUrl} aria-label="MCP server URL" />
                <CopyButton value={app.mcpUrl} name="Copy the MCP server URL" />
              </div>
              <span class="hint">To use another URL, remove the app and add it again.</span>
            </div>
          )}
          {takesClient(app) && (
            <>
              <p class="hint">
                {app.needsAdmin || app.auth.needsClient
                  ? `${app.name} does not let ent register itself, so create an OAuth app there with this redirect URL and enter its client ID and secret below.`
                  : 'Optional: ent registers itself with most sign-in servers. Enter your own OAuth app to use it instead, with this redirect URL.'}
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
          {!takesClient(app) && !takesSharedKey(app) && app.source !== 'file' && <p class="hint">{app.name} needs no setup. Turn it on and people connect it themselves.</p>}
          <ErrorText message={errors.get(app.id)} />
          <div class="row app-panel-foot">
            {app.source === 'custom' && (
              <button
                type="button"
                class="btn btn-sm btn-danger"
                mix={on('click', () => {
                  removing = app
                  handle.update()
                })}
              >
                <Icon name="trash" size={13} />
                Remove
              </button>
            )}
            <span class="spacer" />
            <button type="button" class="btn btn-sm btn-ghost" mix={on('click', () => toggleManaging(app.id))}>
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
      let open = managing.has(app.id)
      return (
        <li key={app.id} id={`app-${app.id}`} class="app-tile" data-focused={app.id === focus ? '' : undefined} data-off={app.enabled ? undefined : ''} data-open={open ? '' : undefined}>
          <div class="app-tile-main">
            <div class="app-tile-head">
              <AppMark id={app.id} name={app.name} large />
              <div class="app-tile-title">
                <span class="name">{app.name}</span>
                <span class="app-tile-category">{app.source === 'custom' ? 'Custom app' : app.category || 'Other'}</span>
              </div>
              <div class="app-tile-admin">
                <button
                  type="button"
                  class="icon-btn"
                  title={`Set up ${app.name}`}
                  aria-label={`Set up ${app.name}`}
                  aria-expanded={open ? 'true' : 'false'}
                  mix={on('click', () => toggleManaging(app.id))}
                >
                  <Icon name="settings" size={14} />
                </button>
                <Switch checked={app.enabled} label={`${app.name} is ${app.enabled ? 'on' : 'off'} for everyone`} onChange={(checked) => setEnabled(app, checked)} />
              </div>
            </div>
            {app.description && <p class="app-tile-desc">{app.description}</p>}
            {app.enabled && app.needsAdmin && (
              <div class="app-tile-foot">
                <span class="badge warn" title={app.needsAdmin}>
                  Needs setup
                </span>
                <span />
              </div>
            )}
          </div>
          {!open && <ErrorText message={errors.get(app.id)} />}
          {open && SetupPanel(app)}
        </li>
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
      let app = list.apps.find((candidate) => candidate.id === request!.appId)
      let ready = app?.ready
      return (
        <div class="login app-request-banner" data-state="asking">
          <div class="login-head">
            <AppMark id={request.appId} name={request.appName} />
            <div class="login-head-text">
              <span class="login-title">Claude in {request.sandboxName} wants to connect</span>
              <span class="login-site">{request.appName}</span>
            </div>
            {ready && app && (
              <a class="btn btn-sm btn-primary" href={app.auth.kind === 'oauth' ? authorizeHref(app.id, { request: request.id }) : `/settings/apps?connect=${encodeURIComponent(app.id)}&request=${encodeURIComponent(request.id)}`} data-rmx-document={app.auth.kind === 'oauth' ? '' : undefined}>
                Connect
              </a>
            )}
          </div>
          {request.reason && <p class="login-reason">{request.reason}</p>}
          {!ready && <p class="hint">{app ? (app.enabled ? `Set up ${app.name} below, then connect it.` : `Turn ${app.name} on below, then connect it.`) : `Add ${request.appName} as a custom app, then connect it.`}</p>}
        </div>
      )
    }

    function AddFields() {
      return (
        <>
          <label class="field">
            <span class="label">Name</span>
            <input class="input" name="name" type="text" required autofocus={prefersAutofocus()} autocomplete="off" placeholder="Acme CRM" defaultValue={request?.authKind === 'custom' ? request.appName : ''} />
          </label>
          <label class="field">
            <span class="label">MCP server URL</span>
            <input class="input mono" name="mcpUrl" type="text" required inputMode="url" autocomplete="off" spellcheck={false} placeholder="https://mcp.example.com/mcp" />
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

    return () => {
      let shown = list.apps.filter((app) => matchesQuery(app, query))
      let groups = adminAppGroups(shown, pinned)
      let onCount = list.apps.filter((app) => app.enabled).length
      return (
        <div class="page">
          <AdminTabs current="apps" pages={handle.props.pages} />
          <div class="page-header settings-intro apps-intro">
            <p class="page-subtitle">
              Choose which apps people on this server can connect for Claude, and set up the ones that need an OAuth app or a shared key. {onCount} of {list.apps.length} are on.
            </p>
            <div class="row apps-admin-tools">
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
          </div>
          {RequestBanner()}
          {(list.fileErrors ?? []).map((problem) => (
            <ErrorText key={problem} message={problem} />
          ))}
          {groups.length === 0 ? (
            <div class="card logins-empty">
              <Icon name="plug" size={20} />
              <p>{query ? `No app matches “${query}”` : 'No apps yet'}</p>
              <span>Add any remote MCP server as a custom app.</span>
            </div>
          ) : (
            groups.map((group) => (
              <section key={group.key} class="app-group" aria-labelledby={`admin-apps-${group.key}`}>
                <h2 class="app-group-title" id={`admin-apps-${group.key}`}>
                  {group.title}
                  <span class="faint">{group.apps.length}</span>
                </h2>
                {group.key === 'setup' && <p class="hint app-group-hint">Members don’t see these until you set them up. Press the gear on each one.</p>}
                {group.key === 'off' && <p class="hint app-group-hint">Members don’t see apps that are off.</p>}
                <ul class="app-grid">{group.apps.map(Tile)}</ul>
              </section>
            ))
          )}
          {list.appsDir && (
            <p class="hint">
              You can also drop JSON app files into <code>{list.appsDir}</code> on the control plane.
            </p>
          )}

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
                  {saving ? 'Checking it answers…' : 'Add app'}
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
            open={removing !== null}
            title={`Remove ${removing?.name ?? ''}?`}
            body="Claude loses its tools in every sandbox and everyone’s sign-in to it is deleted, so if you add it again, people connect it again. To pause it instead, turn it off."
            confirmLabel="Remove app"
            confirmIcon="trash"
            onConfirm={remove}
            onClose={() => {
              removing = null
              handle.update()
            }}
          />
        </div>
      )
    }
  },
)
