import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { AppMark } from './app-card.tsx'
import { appActions, appCategories, appStatus, authorizeHref, groupApps, pinnedGroups, hostOf, settingsReturn, takesPersonalKey } from './app-catalog.ts'
import type { AppGroup } from './app-catalog.ts'
import { Icon } from './icons.tsx'
import { subscribe } from './live.ts'
import { SettingsTabs } from './settings-tabs.tsx'
import { SlackCard } from './slack-card.tsx'
import { slackCardShown, slackMatches } from './slack-format.ts'
import { toast } from './toast.ts'
import type { App, AppRequest, AppsList, Sandbox, SlackStatus } from './types.ts'
import { ConfirmDialog, ErrorText, Spinner, prefersAutofocus } from './ui.tsx'


function appPath(app: App) {
  return `/api/v1/apps/${encodeURIComponent(app.id)}`
}

function withAllApps(groups: AppGroup[]): AppGroup[] {
  let pinned = groups.filter((group) => pinnedGroups.includes(group.key))
  let rest = groups
    .filter((group) => !pinnedGroups.includes(group.key))
    .flatMap((group) => group.apps)
    .sort((a, b) => a.name.localeCompare(b.name))
  if (rest.length === 0) return pinned
  return [...pinned, { key: 'all', title: pinned.length ? 'More apps' : 'All apps', apps: rest }]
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
    let busy = new Set<string>()
    let errors = new Map<string, string>()
    let disconnecting: App | null = null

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

    async function confirm() {
      if (!disconnecting) return
      let app = disconnecting
      try {
        await api(`${appPath(app)}/connection`, { method: 'DELETE' })
        toast.success(`Disconnected ${app.name}`, 'Claude in your sandboxes no longer has its tools.')
        disconnecting = null
        await reload()
      } catch (caught) {
        toast.error(`Could not disconnect ${app.name}`, errorMessage(caught))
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
              disconnecting = app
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

    function Tile(app: App) {
      let status = appStatus(app)
      let open = keyOpen.has(app.id) && takesPersonalKey(app)
      return (
        <li
          key={app.id}
          id={`app-${app.id}`}
          class="app-tile"
          data-focused={app.id === focus ? '' : undefined}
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
            </div>
            {app.description && <p class="app-tile-desc">{app.description}</p>}
            {app.connection?.error && <div class="app-row-note">{app.connection.error}</div>}
            <div class="app-tile-foot">
              {status ? (
                <span class={`badge ${status.tone === 'muted' ? '' : status.tone}`} title={app.needsAdmin || undefined}>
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
        </li>
      )
    }

    function CategoryChips(groups: ReturnType<typeof groupApps>) {
      if (groups.length < 2) return null
      let total = groups.reduce((sum, group) => sum + group.apps.length, 0)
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
          {chip('', 'All', total)}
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
          {!category && handle.props.slack && slackCardShown(handle.props.slack) && slackMatches(query) && <SlackCard status={handle.props.slack} sandboxes={handle.props.sandboxes ?? []} />}
          {groups.length === 0 ? (
            <div class="card logins-empty">
              <Icon name="plug" size={20} />
              <p>{query ? `No app matches “${query}”` : 'No apps yet'}</p>
              <span>{list.admin ? 'Turn apps on in Admin → Apps.' : 'Ask an admin to turn on the app you need.'}</span>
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
          {list.admin && (
            <p class="hint">
              Turn apps on or off for everyone, set them up and add custom apps in{' '}
              <a class="link" href="/admin/apps">
                Admin → Apps
              </a>
              .
            </p>
          )}

          <ConfirmDialog
            open={disconnecting !== null}
            title={`Disconnect ${disconnecting?.name ?? ''}?`}
            body="Claude in your sandboxes loses its tools, also in running sessions. You can connect it again any time."
            confirmLabel="Disconnect"
            confirmIcon="x"
            onConfirm={confirm}
            onClose={() => {
              disconnecting = null
              handle.update()
            }}
          />
        </div>
      )
    }
  },
)
