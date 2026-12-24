import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { AppMark } from './app-card.tsx'
import {
  accountLabel,
  accountName,
  accountNameLimit,
  accountToolPrefix,
  appActions,
  appCategories,
  appConnections,
  appStatus,
  authorizeHref,
  connectionActions,
  connectionKey,
  groupApps,
  hostOf,
  listsAccounts,
  pinnedGroups,
  rememberApps,
  settingsReturn,
  takesPersonalKey,
  validAccountName,
} from './app-catalog.ts'
import type { AppGroup } from './app-catalog.ts'
import { Icon } from './icons.tsx'
import { subscribe } from './live.ts'
import { settingsTabQueryEvent } from './settings-search.tsx'
import { SettingsTabs } from './settings-tabs.tsx'
import { SlackCard } from './slack-card.tsx'
import { slackCardShown, slackMatches } from './slack-format.ts'
import { toast } from './toast.ts'
import type { App, AppConnection, AppRequest, AppsList, Sandbox, SlackStatus, PageRef } from './types.ts'
import { ConfirmDialog, ErrorText, Spinner, prefersAutofocus } from './ui.tsx'
import { leaveDocument } from './quiet-back.ts'

function addPanel(appId: string) {
  return `${appId}+add`
}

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
  function AppsView(handle: Handle<{ list: AppsList; admin: boolean; focus: string; request?: AppRequest; slack?: SlackStatus | null; sandboxes?: Sandbox[]; pages?: PageRef[] }>) {
    let list = handle.props.list
    let query = ''
    let category = ''
    let focus = handle.props.focus
    let request = handle.props.request
    let focusedApp = list.apps.find((app) => app.id === focus)
    let requestedAccount = request?.state === 'asking' && request.appId === focusedApp?.id ? request.account : undefined
    let requestedConnection = focusedApp && appConnections(focusedApp).find((connection) => (connection.account ?? '') === (requestedAccount ?? ''))
    let keyOpen = new Set<string>(
      focusedApp && takesPersonalKey(focusedApp) && (requestedConnection ? requestedConnection.status !== 'connected' : !requestedAccount && appConnections(focusedApp).length === 0)
        ? [connectionKey(focusedApp.id, requestedAccount)]
        : [],
    )
    let addingAccount = new Map<string, string>(focusedApp && requestedAccount && !requestedConnection ? [[focusedApp.id, requestedAccount]] : [])
    let busy = new Set<string>()
    let errors = new Map<string, string>()
    let disconnecting: { app: App; account?: string } | null = null
    let leavingFor = ''

    async function reload() {
      try {
        list = await api<AppsList>('/api/v1/apps')
        rememberApps(list.apps)
        handle.update()
      } catch {}
    }

    handle.queueTask(() => {
      window.addEventListener(
        settingsTabQueryEvent,
        (event) => {
          query = String((event as CustomEvent<string>).detail ?? '')
          handle.update()
        },
        { signal: handle.signal },
      )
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
      window.addEventListener(
        'pageshow',
        () => {
          if (!leavingFor) return
          leavingFor = ''
          handle.update()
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
      else {
        set.add(id)
        focusPanel(id)
      }
      errors.delete(id)
      handle.update()
    }

    function focusPanel(panel: string) {
      if (!prefersAutofocus()) return
      handle.queueTask(() => document.querySelector<HTMLInputElement>(`[data-panel="${CSS.escape(panel)}"] input`)?.focus())
    }

    function saveKey(app: App, form: HTMLFormElement, account?: string) {
      let key = String(new FormData(form).get('key') ?? '').trim()
      return run(app, async () => {
        replace(await api<App>(`${appPath(app)}/key`, { method: 'POST', body: { key, account } }))
        keyOpen.delete(connectionKey(app.id, account))
        addingAccount.delete(app.id)
        toast.success(`Connected ${accountLabel(app.name, account)}`, 'Claude can use it in your sandboxes now, also in sessions that are already running.')
      })
    }

    function accountProblem(app: App, name: string) {
      if (!name) return 'Give the account a name.'
      if (!validAccountName(name)) return `Use up to ${accountNameLimit} lowercase letters and digits, starting with a letter.`
      if (appConnections(app).some((connection) => (connection.account ?? '') === name)) return `You already have a ${app.name} account called ${name}.`
      return null
    }

    function addAccount(app: App, form: HTMLFormElement) {
      let name = accountName(String(new FormData(form).get('account') ?? ''))
      let problem = accountProblem(app, name)
      if (problem) {
        errors.set(app.id, problem)
        handle.update()
        return
      }
      if (takesPersonalKey(app)) return saveKey(app, form, name)
      leavingFor = `add:${app.id}`
      handle.update()
      leaveDocument(authorizeHref(app.id, { account: name, request: requestFor(app, name), returnTo: settingsReturn(app.id) }))
    }

    async function confirm() {
      if (!disconnecting) return
      let { app, account } = disconnecting
      let label = accountLabel(app.name, account)
      try {
        let query = account ? `?account=${encodeURIComponent(account)}` : ''
        await api(`${appPath(app)}/connection${query}`, { method: 'DELETE' })
        toast.success(`Disconnected ${label}`, 'Claude in your sandboxes no longer has its tools.')
        disconnecting = null
        await reload()
      } catch (caught) {
        toast.error(`Could not disconnect ${label}`, errorMessage(caught))
      } finally {
        handle.update()
      }
    }

    function requestFor(app: App, account?: string) {
      return request && request.appId === app.id && request.state === 'asking' && (request.account ?? '') === (account ?? '') ? request.id : undefined
    }

    function Actions(app: App, actions: string[], connection?: AppConnection) {
      let account = connection?.account
      let key = connectionKey(app.id, account)
      return actions.map((action) => {
        if (action === 'connect' || action === 'reconnect') {
          return (
            <a
              key={action}
              class="btn btn-sm btn-primary"
              href={authorizeHref(app.id, { request: requestFor(app, account), account, returnTo: settingsReturn(app.id) })}
              data-rmx-document=""
              aria-busy={leavingFor === key ? 'true' : undefined}
              mix={on('click', (event) => {
                if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
                leavingFor = key
                handle.update()
              })}
            >
              {leavingFor === key && <Spinner />}
              {action === 'reconnect' ? 'Sign in again' : 'Connect'}
            </a>
          )
        }
        if (action === 'key') {
          return (
            <button key={action} type="button" class={keyOpen.has(key) ? 'btn btn-sm' : 'btn btn-sm btn-primary'} aria-expanded={keyOpen.has(key) ? 'true' : 'false'} mix={on('click', () => toggle(keyOpen, key))}>
              {connection ? 'New key' : 'Connect'}
            </button>
          )
        }
        if (action === 'add') {
          let open = addingAccount.has(app.id)
          return (
            <button
              key={action}
              type="button"
              class="btn btn-sm btn-ghost"
              aria-expanded={open ? 'true' : 'false'}
              mix={on('click', () => {
                if (open) addingAccount.delete(app.id)
                else {
                  addingAccount.set(app.id, '')
                  focusPanel(addPanel(app.id))
                }
                errors.delete(app.id)
                handle.update()
              })}
            >
              Add account
            </button>
          )
        }
        return (
          <button
            key={action}
            type="button"
            class="btn btn-sm btn-ghost"
            mix={on('click', () => {
              disconnecting = { app, account }
              handle.update()
            })}
          >
            Disconnect
          </button>
        )
      })
    }

    function closeOnEscape(event: KeyboardEvent, app: App, close: () => void) {
      if (event.key !== 'Escape' || event.defaultPrevented || event.isComposing) return
      event.preventDefault()
      let opener = document.getElementById(`app-${app.id}`)?.querySelector<HTMLElement>('[aria-expanded="true"]')
      close()
      errors.delete(app.id)
      handle.update()
      handle.queueTask(() => opener?.focus({ preventScroll: true }))
    }

    function AccountRow(app: App, connection: AppConnection) {
      let key = connectionKey(app.id, connection.account)
      return (
        <li key={key} class="app-account">
          <div class="app-account-main">
            <div class="app-account-text">
              <span class="app-account-name">{connection.account ?? 'default'}</span>
              {connection.identity && <span class="app-account-identity">{connection.identity}</span>}
            </div>
            <div class="app-row-actions">
              {connection.status === 'needs_reauth' && <span class="badge warn">Needs sign-in again</span>}
              {Actions(app, connectionActions(app, connection), connection)}
            </div>
          </div>
          {connection.error && <div class="app-row-note">{connection.error}</div>}
          {keyOpen.has(key) && takesPersonalKey(app) && KeyForm(app, connection.account)}
        </li>
      )
    }

    function AddAccountForm(app: App) {
      let draft = addingAccount.get(app.id) ?? ''
      let name = accountName(draft)
      return (
        <form
          class="app-panel"
          data-panel={addPanel(app.id)}
          mix={[
            on('submit', (event) => {
              event.preventDefault()
              addAccount(app, event.currentTarget)
            }),
            on('keydown', (event) => closeOnEscape(event, app, () => addingAccount.delete(app.id))),
          ]}
        >
          <label class="field">
            <span class="label">Name for the other {app.name} account</span>
            <div class="row app-panel-row">
              <input
                class="input"
                name="account"
                aria-label={`Name for the other ${app.name} account`}
                type="text"
                required
                maxLength={accountNameLimit}
                autocomplete="off"
                autocapitalize="none"
                spellcheck={false}
                autofocus={prefersAutofocus()}
                placeholder="work"
                value={draft}
                mix={on('input', (event) => {
                  addingAccount.set(app.id, event.currentTarget.value)
                  errors.delete(app.id)
                  handle.update()
                })}
              />
              {!takesPersonalKey(app) && (
                <button type="submit" class="btn btn-primary" aria-busy={leavingFor === `add:${app.id}` ? 'true' : undefined}>
                  {leavingFor === `add:${app.id}` && <Spinner />}
                  Connect
                </button>
              )}
            </div>
          </label>
          {takesPersonalKey(app) && (
            <label class="field">
              <span class="label">Its {app.name} key</span>
              <div class="row app-panel-row">
                <input class="input mono" name="key" aria-label={`Its ${app.name} key`} type="password" required autocomplete="off" spellcheck={false} placeholder="Paste the key" />
                <button type="submit" class="btn btn-primary" disabled={busy.has(app.id)}>
                  {busy.has(app.id) && <Spinner />}
                  Save
                </button>
              </div>
            </label>
          )}
          <ErrorText message={errors.get(app.id)} />
          <span class="hint">
            {validAccountName(name)
              ? `Claude gets this account’s tools as ${accountToolPrefix(app.id, name)}…, next to the ones it already has.`
              : 'A short name such as work or personal. Claude gets this account’s tools under that name, next to the ones it already has.'}
          </span>
        </form>
      )
    }

    function KeyForm(app: App, account?: string) {
      return (
        <form
          class="app-panel"
          data-panel={connectionKey(app.id, account)}
          mix={[
            on('submit', (event) => {
              event.preventDefault()
              saveKey(app, event.currentTarget, account)
            }),
            on('keydown', (event) => closeOnEscape(event, app, () => keyOpen.delete(connectionKey(app.id, account)))),
          ]}
        >
          <label class="field">
            <span class="label">Your {accountLabel(app.name, account)} key</span>
            <div class="row app-panel-row">
              <input class="input mono" name="key" aria-label={`Your ${accountLabel(app.name, account)} key`} type="password" required autocomplete="off" spellcheck={false} autofocus={prefersAutofocus()} placeholder="Paste the key" />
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
      let connections = appConnections(app)
      let accounts = listsAccounts(app)
      let single = accounts ? undefined : connections[0]
      let open = addingAccount.has(app.id) || (keyOpen.has(app.id) && takesPersonalKey(app) && !accounts)
      return (
        <li
          key={app.id}
          id={`app-${app.id}`}
          class="app-tile"
          data-focused={app.id === focus ? '' : undefined}
          data-open={open ? '' : undefined}
          data-connected={app.enabled && connections.some((connection) => connection.status === 'connected') ? '' : undefined}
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
            {single?.identity && <p class="app-account-identity">{single.identity}</p>}
            {single?.error && <div class="app-row-note">{single.error}</div>}
            {accounts && <ul class="app-accounts">{connections.map((connection) => AccountRow(app, connection))}</ul>}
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
                {Actions(app, appActions(app), single)}
              </div>
            </div>
          </div>
          {!open && <ErrorText message={errors.get(app.id)} />}
          {keyOpen.has(app.id) && takesPersonalKey(app) && !accounts && KeyForm(app)}
          {addingAccount.has(app.id) && AddAccountForm(app)}
        </li>
      )
    }

    function CategoryChips(everyGroup: ReturnType<typeof groupApps>, groups: ReturnType<typeof groupApps>) {
      if (everyGroup.length < 2) return null
      let total = groups.reduce((sum, group) => sum + group.apps.length, 0)
      if (query && total === 0) return null
      let counts = new Map(appCategories(groups).map((entry) => [entry.key, entry.count]))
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
          {appCategories(everyGroup).map((entry) => chip(entry.key, entry.title, counts.get(entry.key) ?? 0))}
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
              {request.state === 'connected'
                ? `${accountLabel(request.appName, request.account)} is connected. Claude in ${request.sandboxName} carries on by itself.`
                : `The request from ${request.sandboxName} to connect ${accountLabel(request.appName, request.account)} is ${request.state}.`}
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
              <span class="login-site">{accountLabel(request.appName, request.account)}</span>
            </div>
          </div>
          {request.reason && <p class="login-reason">{request.reason}</p>}
        </div>
      )
    }

    return () => {
      let everyGroup = groupApps(list.apps)
      let allGroups = query ? groupApps(list.apps, query) : everyGroup
      if (category && !everyGroup.some((group) => group.key === category)) category = ''
      let groups = category ? allGroups.filter((group) => group.key === category) : withAllApps(allGroups)
      let slackShown = !category && !!handle.props.slack && slackCardShown(handle.props.slack) && slackMatches(query)
      return (
        <div class="page">
          <div class="page-header settings-header">
            <h1 class="page-title">Settings</h1>
          </div>
          <SettingsTabs current="apps" admin={handle.props.admin} pages={handle.props.pages} />
          <div class="page-header settings-intro apps-intro">
            <p class="page-subtitle">Apps Claude can use in your sandboxes. Connect one here, or Claude asks you in the chat when a task needs it. Sign-ins stay encrypted on your ent server and Claude never sees them.</p>
          </div>
          {RequestBanner()}
          {CategoryChips(everyGroup, allGroups)}
          {slackShown && <SlackCard status={handle.props.slack!} sandboxes={handle.props.sandboxes ?? []} />}
          {groups.length === 0 && slackShown ? null : groups.length === 0 ? (
            <div class="card logins-empty">
              <Icon name="plug" size={20} />
              <p>{query ? `No app matches “${query}”` : 'No apps yet'}</p>
              <span>
                {query
                  ? list.admin
                    ? 'Try another name, or turn the app on in Admin → Apps.'
                    : 'Try another name, or ask an admin to turn on the app you need.'
                  : list.admin
                    ? 'Turn apps on in Admin → Apps.'
                    : 'Ask an admin to turn on the app you need.'}
              </span>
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
            <p class="hint apps-admin-hint">
              Turn apps on or off for everyone, set them up and add custom apps in{' '}
              <a class="link" href="/admin/apps">
                Admin → Apps
              </a>
              .
            </p>
          )}

          <ConfirmDialog
            open={disconnecting !== null}
            title={`Disconnect ${disconnecting ? accountLabel(disconnecting.app.name, disconnecting.account) : ''}?`}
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
