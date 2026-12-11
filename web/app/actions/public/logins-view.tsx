import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { siteName } from './session-format.ts'
import { SettingsTabs } from './settings-tabs.tsx'
import { toast } from './toast.ts'
import type { Sandbox, SavedLogin } from './types.ts'
import { ConfirmDialog } from './ui.tsx'

type Pending = { kind: 'delete'; login: SavedLogin } | { kind: 'revoke'; login: SavedLogin; sandboxId: string }

export const LoginsView = clientEntry(
  import.meta.url,
  function LoginsView(handle: Handle<{ logins: SavedLogin[]; sandboxes: Sandbox[]; admin: boolean; now: number }>) {
    let logins = [...handle.props.logins].sort((a, b) => a.site.localeCompare(b.site) || a.username.localeCompare(b.username))
    let now = handle.props.now
    let pending: Pending | null = null

    handle.queueTask(() => {
      now = Date.now()
      handle.update()
    })

    function sandboxName(id: string) {
      return handle.props.sandboxes.find((sandbox) => sandbox.id === id)?.name ?? id
    }

    async function confirm() {
      if (!pending) return
      let current = pending
      try {
        if (current.kind === 'delete') {
          await api(`/api/v1/logins/${encodeURIComponent(current.login.id)}`, { method: 'DELETE' })
          logins = logins.filter((login) => login.id !== current.login.id)
          toast.success(`Deleted the ${siteName(current.login.site)} login`, 'No sandbox can use it any more.')
        } else {
          await api(`/api/v1/logins/${encodeURIComponent(current.login.id)}/sandboxes/${encodeURIComponent(current.sandboxId)}`, { method: 'DELETE' })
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

    return () => (
      <div class="page">
        <div class="page-header">
          <div>
            <h1 class="page-title">Settings</h1>
            <p class="page-subtitle">Usernames and passwords you saved when Claude asked you to sign in. They stay encrypted on your båt server and Claude never sees them.</p>
          </div>
        </div>
        <SettingsTabs current="logins" admin={handle.props.admin} />

        {logins.length === 0 ? (
          <div class="card logins-empty">
            <Icon name="key" size={20} />
            <p>No saved logins yet</p>
            <span>When Claude hits a sign-in wall it asks you. Pick “Username and password” and keep “Save to båt Logins” on, and the login shows up here.</span>
          </div>
        ) : (
          <div class="card table-card">
            <table class="table logins-table">
              <thead>
                <tr>
                  <th>Site</th>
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
                    <td>
                      <div class="login-row-site">
                        <span class="login-site-mark small" aria-hidden="true">
                          <Icon name="globe" size={13} />
                        </span>
                        <div style={{ minWidth: 0 }}>
                          <div class="name">{siteName(login.site)}</div>
                          <div class="sub truncate">
                            {login.username}
                            {login.hasTotp && <span class="badge login-badge">2FA</span>}
                          </div>
                        </div>
                      </div>
                    </td>
                    <td>
                      {login.sandboxes.length === 0 ? (
                        <span class="muted small">No sandbox</span>
                      ) : (
                        <div class="login-grants">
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
                        </div>
                      )}
                    </td>
                    <td class="hide-sm muted small nowrap">{login.refreshedAt ? timeAgo(login.refreshedAt, now) : `Saved ${timeAgo(login.createdAt, now)}`}</td>
                    <td class="actions">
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

        <ConfirmDialog
          open={pending !== null}
          title={pending?.kind === 'delete' ? `Delete the ${siteName(pending.login.site)} login?` : `Revoke ${pending ? sandboxName(pending.kind === 'revoke' ? pending.sandboxId : '') : ''}?`}
          body={
            pending?.kind === 'delete'
              ? `båt forgets ${pending.login.username} and its password${pending.login.hasTotp ? ' and 2FA secret' : ''}. Sandboxes that are signed in stay signed in until the site signs them out.`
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
