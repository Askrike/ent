import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { grantableSandboxes, loginChanges, newLoginBody, ownSandboxes, sortLogins } from './saved-logins.ts'
import { siteName } from './session-format.ts'
import { SettingsTabs } from './settings-tabs.tsx'
import { toast } from './toast.ts'
import type { Sandbox, SavedLogin } from './types.ts'
import { ConfirmDialog, Dialog, ErrorText, Spinner, prefersAutofocus } from './ui.tsx'

type Pending = { kind: 'delete'; login: SavedLogin } | { kind: 'revoke'; login: SavedLogin; sandboxId: string }

type Editing = { mode: 'add' } | { mode: 'edit'; login: SavedLogin } | { mode: 'grant'; login: SavedLogin }

function loginPath(login: SavedLogin) {
  return `/api/v1/logins/${encodeURIComponent(login.id)}`
}

function SandboxPicks(handle: Handle<{ sandboxes: Sandbox[] }>) {
  return () =>
    handle.props.sandboxes.length === 0 ? (
      <span class="hint">You have no sandboxes yet. Save it now and let a sandbox use it later from this page.</span>
    ) : (
      <div class="login-sandbox-picks">
        {handle.props.sandboxes.map((sandbox) => (
          <label key={sandbox.id} class="check">
            <input type="checkbox" name="sandboxes" value={sandbox.id} />
            <span class="mono">{sandbox.name}</span>
          </label>
        ))}
      </div>
    )
}

export const LoginsView = clientEntry(
  import.meta.url,
  function LoginsView(handle: Handle<{ logins: SavedLogin[]; sandboxes: Sandbox[]; currentUserId: string; admin: boolean; now: number }>) {
    let logins = sortLogins(handle.props.logins)
    let own = ownSandboxes(handle.props.sandboxes, handle.props.currentUserId)
    let now = handle.props.now
    let pending: Pending | null = null
    let editing: Editing | null = null
    let withTotp = false
    let saving = false
    let error: string | null = null

    handle.queueTask(() => {
      now = Date.now()
      handle.update()
    })

    function sandboxName(id: string) {
      return handle.props.sandboxes.find((sandbox) => sandbox.id === id)?.name ?? id
    }

    function replace(next: SavedLogin) {
      logins = sortLogins(logins.map((login) => (login.id === next.id ? next : login)))
    }

    function open(next: Editing) {
      editing = next
      withTotp = false
      error = null
      handle.update()
    }

    function close() {
      if (saving) return
      editing = null
      handle.update()
    }

    async function save(form: HTMLFormElement) {
      let target = editing
      if (!target) return
      let data = new FormData(form)
      error = null
      saving = true
      handle.update()
      try {
        if (target.mode === 'add') {
          let created = await api<SavedLogin>('/api/v1/logins', { method: 'POST', body: newLoginBody(data) })
          logins = sortLogins([...logins, created])
          toast.success(`Saved the ${siteName(created.site)} login`, created.sandboxes.length > 0 ? undefined : 'Let a sandbox use it from Used by.')
        } else if (target.mode === 'edit') {
          let changes = loginChanges(target.login, data)
          if (Object.keys(changes).length > 0) {
            replace(await api<SavedLogin>(loginPath(target.login), { method: 'PATCH', body: changes }))
            toast.success(`Updated the ${siteName(target.login.site)} login`)
          }
        } else {
          let sandboxId = String(data.get('sandbox') ?? '')
          await api(`${loginPath(target.login)}/sandboxes/${encodeURIComponent(sandboxId)}`, { method: 'PUT' })
          let login = logins.find((entry) => entry.id === target.login.id) ?? target.login
          replace({ ...login, sandboxes: [...login.sandboxes, sandboxId] })
          toast.success(`${sandboxName(sandboxId)} can use it now`, 'Claude there can have Ent type this login when a site asks it to sign in.')
        }
        editing = null
      } catch (caught) {
        error = errorMessage(caught)
      }
      saving = false
      handle.update()
    }

    async function confirm() {
      if (!pending) return
      let current = pending
      try {
        if (current.kind === 'delete') {
          await api(loginPath(current.login), { method: 'DELETE' })
          logins = logins.filter((login) => login.id !== current.login.id)
          toast.success(`Deleted the ${siteName(current.login.site)} login`, 'No sandbox can use it any more.')
        } else {
          await api(`${loginPath(current.login)}/sandboxes/${encodeURIComponent(current.sandboxId)}`, { method: 'DELETE' })
          logins = logins.map((login) => (login.id === current.login.id ? { ...login, sandboxes: login.sandboxes.filter((id) => id !== current.sandboxId) } : login))
          toast.success(`${sandboxName(current.sandboxId)} can no longer use it`, 'Cookies already in that sandbox’s Chrome stay until they expire or you sign out there.')
        }
        pending = null
      } catch (error) {
        toast.error('Could not change the login', errorMessage(error))
      } finally {
        handle.update()
      }
    }

    function GrantButton(login: SavedLogin) {
      if (grantableSandboxes(login, own).length === 0) return null
      return (
        <button
          type="button"
          class="login-grant-add"
          title="Let another sandbox use it"
          aria-label={`Let another sandbox use the ${siteName(login.site)} login`}
          mix={on('click', () => open({ mode: 'grant', login }))}
        >
          <Icon name="plus" size={12} />
        </button>
      )
    }

    function dialogTitle(target: Editing | null) {
      if (target?.mode === 'edit') return `Edit the ${siteName(target.login.site)} login`
      if (target?.mode === 'grant') return `Use ${siteName(target.login.site)} in another sandbox`
      return 'Add login'
    }

    function dialogDescription(target: Editing | null) {
      if (target?.mode === 'edit') return 'Leave the password empty to keep the current one. Sandboxes that are signed in stay signed in.'
      if (target?.mode === 'grant') return `Claude in that sandbox can then have Ent type ${target.login.username} when the site asks it to sign in.`
      return 'Ent types it into a sandbox’s Chrome when Claude there has to sign in. Claude never sees it.'
    }

    function submitLabel(target: Editing | null) {
      if (target?.mode === 'edit') return 'Save'
      if (target?.mode === 'grant') return 'Allow'
      return 'Add login'
    }

    function TotpField(placeholder: string) {
      return (
        <label class="field">
          <span class="label">
            2FA secret <span class="faint">optional</span>
          </span>
          <input class="input mono" name="totp" type="text" autocomplete="off" autocapitalize="characters" spellcheck={false} placeholder={placeholder} />
          <span class="hint">The setup key behind the QR code. Ent makes the six-digit codes, so Claude can sign in again later.</span>
        </label>
      )
    }

    function AddTotpLink() {
      return (
        <button
          type="button"
          class="link login-add-totp"
          mix={on('click', () => {
            withTotp = true
            handle.update()
          })}
        >
          <Icon name="plus" size={12} />
          Add a 2FA secret
        </button>
      )
    }

    function FormFields(target: Editing) {
      if (target.mode === 'grant') {
        let choices = grantableSandboxes(target.login, own)
        return (
          <label class="field">
            <span class="label">Sandbox</span>
            <select class="select" name="sandbox" required>
              {choices.map((sandbox) => (
                <option key={sandbox.id} value={sandbox.id}>
                  {sandbox.name}
                </option>
              ))}
            </select>
          </label>
        )
      }
      if (target.mode === 'edit') {
        let { login } = target
        return (
          <>
            <label class="field">
              <span class="label">Username or email</span>
              <input
                class="input"
                name="username"
                type="text"
                required
                defaultValue={login.username}
                autocomplete="off"
                autocapitalize="off"
                spellcheck={false}
              />
            </label>
            <label class="field">
              <span class="label">
                New password <span class="faint">optional</span>
              </span>
              <input class="input" name="password" type="password" autocomplete="new-password" placeholder="Unchanged" />
            </label>
            {login.hasTotp ? (
              <>
                {TotpField('Unchanged')}
                <label class="check">
                  <input type="checkbox" name="removeTotp" />
                  Remove the 2FA secret
                </label>
              </>
            ) : withTotp ? (
              TotpField('JBSW Y3DP EHPK 3PXP')
            ) : (
              AddTotpLink()
            )}
          </>
        )
      }
      return (
        <>
          <label class="field">
            <span class="label">Site</span>
            <input
              class="input"
              name="site"
              type="text"
              required
              autofocus={prefersAutofocus()}
              autocomplete="off"
              autocapitalize="off"
              spellcheck={false}
              inputMode="url"
              placeholder="github.com"
            />
          </label>
          <label class="field">
            <span class="label">Username or email</span>
            <input class="input" name="username" type="text" required autocomplete="username" autocapitalize="off" spellcheck={false} />
          </label>
          <label class="field">
            <span class="label">Password</span>
            <input class="input" name="password" type="password" required autocomplete="current-password" />
          </label>
          {withTotp ? TotpField('JBSW Y3DP EHPK 3PXP') : AddTotpLink()}
          <div class="field">
            <span class="label">Sandboxes that may use it</span>
            <SandboxPicks sandboxes={own} />
          </div>
        </>
      )
    }

    return () => (
      <div class="page">
        <div class="page-header settings-header">
          <h1 class="page-title">Settings</h1>
        </div>
        <SettingsTabs current="logins" admin={handle.props.admin} />
        <div class="page-header settings-intro">
          <p class="page-subtitle">Logins Ent can type into your sandboxes’ Chrome when Claude has to sign in. They stay encrypted on your Ent server and Claude never sees them.</p>
          <button type="button" class="btn btn-primary" mix={on('click', () => open({ mode: 'add' }))}>
            <Icon name="plus" size={15} />
            Add login
          </button>
        </div>

        {logins.length === 0 ? (
          <div class="card logins-empty">
            <Icon name="key" size={20} />
            <p>No saved logins yet</p>
            <span>Add one here and pick the sandboxes that may use it. Logins you save when Claude asks you to sign in show up here too.</span>
          </div>
        ) : (
          <div class="card table-card">
            <table class="table logins-table">
              <thead>
                <tr>
                  <th class="login-site-col">Site</th>
                  <th>Used by</th>
                  <th class="hide-sm">Last refreshed</th>
                  <th class="actions">
                    <span class="faint">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {logins.map((login) => (
                  <tr key={login.id}>
                    <td class="login-site-col">
                      <div class="login-row-site">
                        <span class="login-site-mark small" aria-hidden="true">
                          <Icon name="globe" size={13} />
                        </span>
                        <div style={{ minWidth: 0 }}>
                          <div class="name truncate">{siteName(login.site)}</div>
                          <div class="sub truncate">
                            {login.username}
                            {login.hasTotp && <span class="badge login-badge">2FA</span>}
                          </div>
                        </div>
                      </div>
                    </td>
                    <td>
                      <div class="login-grants">
                        {login.sandboxes.length === 0 && <span class="muted small">No sandbox</span>}
                        {login.sandboxes.map((sandboxId) => (
                          <span key={sandboxId} class="login-grant">
                            <a class="mono" href={`/sandboxes/${encodeURIComponent(sandboxName(sandboxId))}`}>
                              {sandboxName(sandboxId)}
                            </a>
                            <button
                              type="button"
                              class="login-grant-revoke"
                              title={`Revoke ${sandboxName(sandboxId)}’s access`}
                              aria-label={`Revoke ${sandboxName(sandboxId)}’s access to ${siteName(login.site)}`}
                              mix={on('click', () => {
                                pending = { kind: 'revoke', login, sandboxId }
                                handle.update()
                              })}
                            >
                              <Icon name="x" size={11} />
                            </button>
                          </span>
                        ))}
                        {GrantButton(login)}
                      </div>
                    </td>
                    <td class="hide-sm muted small nowrap">{login.refreshedAt ? timeAgo(login.refreshedAt, now) : `Saved ${timeAgo(login.createdAt, now)}`}</td>
                    <td class="actions">
                      <div class="row" style={{ justifyContent: 'flex-end', gap: '2px' }}>
                        <button
                          type="button"
                          class="icon-btn"
                          title="Edit login"
                          aria-label={`Edit the ${siteName(login.site)} login`}
                          mix={on('click', () => open({ mode: 'edit', login }))}
                        >
                          <Icon name="pencil" size={14} />
                        </button>
                        <button
                          type="button"
                          class="icon-btn danger"
                          title="Delete login"
                          aria-label={`Delete the ${siteName(login.site)} login`}
                          mix={on('click', () => {
                            pending = { kind: 'delete', login }
                            handle.update()
                          })}
                        >
                          <Icon name="trash" size={14} />
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <p class="hint" style={{ marginTop: '14px' }}>
          A login only works in the sandboxes listed next to it. Revoking stops Claude there from typing it again; to sign the sandbox’s Chrome out too, sign out in its desktop.
        </p>

        <Dialog
          open={editing !== null}
          onClose={close}
          icon={editing?.mode === 'edit' ? 'pencil' : 'key'}
          title={dialogTitle(editing)}
          description={dialogDescription(editing)}
          footer={
            <>
              <button type="button" class="btn btn-ghost" disabled={saving} mix={on('click', close)}>
                Cancel
              </button>
              <button type="submit" form="login-form" class="btn btn-primary" disabled={saving}>
                {saving ? <Spinner /> : editing?.mode === 'add' && <Icon name="plus" size={14} />}
                {submitLabel(editing)}
              </button>
            </>
          }
        >
          {editing && (
            <form
              id="login-form"
              class="stack"
              mix={on('submit', (event) => {
                event.preventDefault()
                save(event.currentTarget)
              })}
            >
              {FormFields(editing)}
              <ErrorText message={error} />
            </form>
          )}
        </Dialog>

        <ConfirmDialog
          open={pending !== null}
          title={pending?.kind === 'delete' ? `Delete the ${siteName(pending.login.site)} login?` : `Revoke ${pending ? sandboxName(pending.kind === 'revoke' ? pending.sandboxId : '') : ''}?`}
          body={
            pending?.kind === 'delete'
              ? `Ent forgets ${pending.login.username} and its password${pending.login.hasTotp ? ' and 2FA secret' : ''}. Sandboxes that are signed in stay signed in until the site signs them out.`
              : 'Claude in that sandbox can no longer type this login. It stays saved for the other sandboxes.'
          }
          confirmLabel={pending?.kind === 'delete' ? 'Delete login' : 'Revoke'}
          confirmIcon={pending?.kind === 'delete' ? 'trash' : 'x'}
          onConfirm={confirm}
          onClose={() => {
            pending = null
            handle.update()
          }}
        />
      </div>
    )
  },
)
