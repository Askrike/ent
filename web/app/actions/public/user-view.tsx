import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { formatBytes, formatHours, githubAge, userAgentLabel } from './admin-format.ts'
import { AdminTabs, DayBars, FlagList, SuspendDialog, UserStatusBadge } from './admin-parts.tsx'
import { api, errorMessage } from './api.ts'
import { formatDate, formatMemory, timeAgo } from './format.ts'
import { Avatar, Icon } from './icons.tsx'
import { hasQuota, QuotaMeters } from './quota.tsx'
import { toast } from './toast.ts'
import { pageApiPath, pagesAt } from './page-format.ts'
import { PageSections } from './page-sections.tsx'
import type { AdminPanel, AdminUser, AdminUserDetail, ExtensionPage, PageRef } from './types.ts'
import { CodeBlock, Dialog, ErrorText, SandboxStatusPill, Spinner, prefersAutofocus } from './ui.tsx'
import { QuotaFields, quotaSummary, readQuota } from './users-view.tsx'
import { leaveDocument } from './quiet-back.ts'

function PersonPage(handle: Handle<{ userId: string; page: PageRef }>) {
  let loaded: ExtensionPage | null = null
  let failed: string | null = null
  handle.queueTask(async () => {
    try {
      loaded = await api<ExtensionPage>(pageApiPath({ extension: handle.props.page.extension, id: handle.props.page.id, place: 'admin-user', subject: handle.props.userId }))
    } catch (caught) {
      failed = errorMessage(caught)
    }
    handle.update()
  })
  return () => {
    let { page, userId } = handle.props
    return (
      <>
        <div class="section-title">
          <h2>{loaded?.title || page.title}</h2>
        </div>
        {failed ? (
          <div class="callout danger" role="alert">
            <Icon name="alert" />
            <span>{failed}</span>
          </div>
        ) : loaded ? (
          <PageSections page={loaded} target={{ extension: page.extension, id: page.id, place: 'admin-user', subject: userId }} nested />
        ) : (
          <section class="card">
            <div class="card-body">
              <Spinner />
            </div>
          </section>
        )}
      </>
    )
  }
}

function ExtensionPanels(handle: Handle<{ userId: string }>) {
  let panels: AdminPanel[] | null = null
  let failed = false
  handle.queueTask(async () => {
    try {
      panels = await api<AdminPanel[]>(`/api/v1/admin/users/${encodeURIComponent(handle.props.userId)}/panels`)
    } catch {
      failed = true
    }
    handle.update()
  })
  return () => {
    if (failed) {
      return (
        <section class="card">
          <div class="card-body muted">Could not load this user’s extra panels.</div>
        </section>
      )
    }
    if (!panels) {
      return (
        <section class="card">
          <div class="card-body">
            <Spinner />
          </div>
        </section>
      )
    }
    return (
      <>
        {panels.map((panel) => (
          <section class="card" key={panel.title}>
            <div class="card-header">
              <h2 class="card-title">
                <Icon name="wallet" size={15} />
                {panel.title}
              </h2>
              {panel.link && (
                <a class="btn btn-sm btn-ghost" href={panel.link.href} target="_blank" rel="noopener">
                  {panel.link.label}
                  <Icon name="external" size={12} />
                </a>
              )}
            </div>
            <div class="card-body">
              {panel.error ? (
                <p class="muted">{panel.error}</p>
              ) : (
                <dl class="facts">
                  {panel.rows.map((row) => (
                    <>
                      <dt>{row.label}</dt>
                      <dd>{row.value}</dd>
                    </>
                  ))}
                </dl>
              )}
            </div>
          </section>
        ))}
      </>
    )
  }
}

export const UserView = clientEntry(import.meta.url, function UserView(handle: Handle<{ detail: AdminUserDetail; currentUserId: string; zone: string; now: number; pages?: PageRef[] }>) {
  let detail = handle.props.detail
  let now = handle.props.now
  let suspending: { id: string; login: string } | null = null
  let editingQuota = false
  let deleting = false
  let changingRole = false
  let pending = false
  let error: string | null = null
  let confirmLogin = ''
  let welcoming = false
  let origin = ''

  handle.queueTask(() => {
    now = Date.now()
    origin = location.origin
    handle.update()
  })

  async function reload() {
    try {
      detail = await api<AdminUserDetail>(`/api/v1/admin/users/${encodeURIComponent(detail.id)}`)
      now = Date.now()
      handle.update()
    } catch {}
  }

  async function saveQuota(form: HTMLFormElement) {
    pending = true
    error = null
    handle.update()
    try {
      let quota = readQuota(new FormData(form))
      await api(`/api/v1/admin/users/${encodeURIComponent(detail.id)}`, { method: 'PATCH', body: { quota } })
      detail = { ...detail, quota }
      editingQuota = false
      toast.success(`Updated the quota of ${detail.login}`)
    } catch (caught) {
      error = errorMessage(caught)
    }
    pending = false
    handle.update()
  }

  async function setAdmin(admin: boolean) {
    pending = true
    error = null
    handle.update()
    try {
      let row = await api<AdminUser>(`/api/v1/admin/users/${encodeURIComponent(detail.id)}/admin`, { method: 'POST', body: { admin } })
      detail = { ...detail, ...row }
      changingRole = false
      toast.success(admin ? `${detail.login} is now an admin` : `${detail.login} is no longer an admin`)
    } catch (caught) {
      error = errorMessage(caught)
    }
    pending = false
    handle.update()
  }

  async function unsuspend() {
    pending = true
    handle.update()
    try {
      let row = await api<AdminUser>(`/api/v1/admin/users/${encodeURIComponent(detail.id)}/unsuspend`, { method: 'POST' })
      detail = { ...detail, ...row }
      toast.success(`${detail.login} can sign in again`, 'Their old sessions and tokens stay revoked.')
    } catch (caught) {
      toast.error('Could not unsuspend', errorMessage(caught))
    }
    pending = false
    handle.update()
  }

  async function remove() {
    pending = true
    error = null
    handle.update()
    try {
      await api(`/api/v1/admin/users/${encodeURIComponent(detail.id)}`, { method: 'DELETE', body: { confirm: confirmLogin } })
      toast.success(`Deleted ${detail.login}`)
      leaveDocument('/users')
      return
    } catch (caught) {
      error = errorMessage(caught)
    }
    pending = false
    handle.update()
  }

  async function stopSandbox(id: string, name: string) {
    try {
      await api(`/api/v1/sandboxes/${encodeURIComponent(id)}/stop`, { method: 'POST' })
      toast.success(`Stopping ${name}`)
      reload()
    } catch (caught) {
      toast.error(`Could not stop ${name}`, errorMessage(caught))
    }
  }

  return () => {
    let u = detail
    let age = githubAge(u.githubCreatedAt, now)
    let self = u.id === handle.props.currentUserId
    let zone = handle.props.zone
    let boxes = u.sandboxList.filter((sb) => !sb.template)
    return (
      <div class="page admin-page">
        <AdminTabs current="users" pages={handle.props.pages} />
        <nav class="breadcrumb" aria-label="Breadcrumb">
          <a href="/users">Users</a>
          <Icon name="chevronRight" size={12} />
          <span class="truncate">{u.login}</span>
        </nav>

        <div class="card user-profile">
          <Avatar login={u.login} avatarUrl={u.avatarUrl} size={56} />
          <div class="user-profile-main">
            <div class="row" style={{ flexWrap: 'wrap', gap: '8px' }}>
              <h2 class="user-profile-login">{u.login || 'admin'}</h2>
              <UserStatusBadge status={u.status} admin={u.admin} />
              {u.login && (
                <a class="link small" href={`https://github.com/${encodeURIComponent(u.login)}`} target="_blank" rel="noopener">
                  github.com/{u.login}
                  <Icon name="external" size={11} />
                </a>
              )}
            </div>
            {u.name && <div class="muted">{u.name}</div>}
            <div class="user-profile-facts small muted">
              <span title={formatDate(u.createdAt, zone)}>Signed up {timeAgo(u.createdAt, now)}</span>
              <span>Last seen {u.lastSeenAt ? timeAgo(u.lastSeenAt, now) : 'never'}</span>
              {age && <span class={age.young ? 'warn-text' : undefined}>{age.text}</span>}
              <span>{formatHours(u.runningHours30d)} running in 30 days</span>
            </div>
            {u.suspendedAt && (
              <div class="callout danger" style={{ marginTop: '12px' }}>
                <Icon name="lock" />
                <span>
                  Suspended {timeAgo(u.suspendedAt, now)}: {u.suspendReason}
                </span>
              </div>
            )}
          </div>
          {u.admin && !self && !u.owner && (
            <div class="user-profile-actions">
              <button
                type="button"
                class="btn"
                mix={on('click', () => {
                  changingRole = true
                  error = null
                  handle.update()
                })}
              >
                <Icon name="shield" size={14} />
                Remove admin
              </button>
            </div>
          )}
          {!u.admin && !self && (
            <div class="user-profile-actions">
              {u.status === 'active' && !u.suspendedAt && (
                <button
                  type="button"
                  class="btn"
                  mix={on('click', () => {
                    changingRole = true
                    error = null
                    handle.update()
                  })}
                >
                  <Icon name="shield" size={14} />
                  Make admin
                </button>
              )}
              <button
                type="button"
                class="btn btn-ghost"
                title="Setup command"
                mix={on('click', () => {
                  welcoming = true
                  handle.update()
                })}
              >
                <Icon name="link" size={14} />
                Setup command
              </button>
              {u.suspendedAt ? (
                <button type="button" class="btn" disabled={pending} mix={on('click', unsuspend)}>
                  <Icon name="circleCheck" size={14} />
                  Unsuspend
                </button>
              ) : (
                <button
                  type="button"
                  class="btn btn-danger"
                  mix={on('click', () => {
                    suspending = { id: u.id, login: u.login }
                    handle.update()
                  })}
                >
                  <Icon name="lock" size={14} />
                  Suspend
                </button>
              )}
              <button
                type="button"
                class="btn btn-ghost btn-danger"
                mix={on('click', () => {
                  deleting = true
                  confirmLogin = ''
                  error = null
                  handle.update()
                })}
              >
                <Icon name="trash" size={14} />
                Delete
              </button>
            </div>
          )}
        </div>

        <div class="grid-2 admin-grid">
          <section class="card card-body">
            <DayBars label="Running hours per day" days={u.hoursByDay} format={formatHours} />
          </section>
          <section class="card">
            <div class="card-header">
              <h2 class="card-title">
                <Icon name="layers" size={15} />
                Quota
              </h2>
              {!u.admin && (
                <button
                  type="button"
                  class="btn btn-sm btn-ghost"
                  mix={on('click', () => {
                    editingQuota = true
                    error = null
                    handle.update()
                  })}
                >
                  <Icon name="pencil" size={13} />
                  Edit
                </button>
              )}
            </div>
            <div class="card-body">{u.admin ? <p class="muted">Admins have no quota.</p> : <QuotaMeters quota={u.quota} usage={u.usage} />}</div>
          </section>
        </div>

        {u.flags.length > 0 && (
          <>
            <div class="section-title">
              <h2>Flags</h2>
            </div>
            <FlagList
              flags={u.flags}
              now={now}
              onChange={(flags) => {
                detail = { ...detail, flags }
                handle.update()
              }}
              onSuspend={(user) => {
                suspending = user
                handle.update()
              }}
            />
          </>
        )}

        {pagesAt(handle.props.pages, 'admin-user').map((page) => (
          <PersonPage key={`${u.id}:${page.extension}/${page.id}`} userId={u.id} page={page} />
        ))}

        <div class="section-title">
          <h2>Sandboxes</h2>
          <span class="faint small">
            {u.running} running of {boxes.length}
          </span>
        </div>
        {boxes.length === 0 ? (
          <p class="muted">No sandboxes.</p>
        ) : (
          <div class="card table-card">
            <table class="table admin-sandboxes">
              <thead>
                <tr>
                  <th>Sandbox</th>
                  <th>State</th>
                  <th class="hide-sm">Size</th>
                  <th class="hide-md">Worker</th>
                  <th class="hide-md">Created</th>
                  <th class="hide-sm">Last active</th>
                  <th class="hide-sm num">Sent (24h)</th>
                  <th class="actions">
                    <span class="faint">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {boxes.map((sb) => (
                  <tr key={sb.id}>
                    <td>
                      <a class="name truncate sandbox-name" href={`/sandboxes/${encodeURIComponent(sb.id)}`}>
                        {sb.name}
                      </a>
                    </td>
                    <td>
                      <SandboxStatusPill sandbox={sb} />
                    </td>
                    <td class="hide-sm muted small nowrap">
                      {sb.size} · {sb.cpus} vCPU · {formatMemory(sb.memoryMB)}
                    </td>
                    <td class="hide-md muted small">{sb.nodeName || '—'}</td>
                    <td class="hide-md muted small nowrap" title={formatDate(sb.createdAt, zone)}>
                      {timeAgo(sb.createdAt, now)}
                    </td>
                    <td class="hide-sm muted small nowrap">{sb.state === 'running' ? 'Now' : sb.lastActiveAt ? timeAgo(sb.lastActiveAt, now) : 'Never'}</td>
                    <td class="hide-sm num small nowrap">{formatBytes(sb.sentBytes24h)}</td>
                    <td class="actions">
                      {(sb.state === 'running' || sb.state === 'starting') && (
                        <button type="button" class="icon-btn" title="Stop" aria-label={`Stop ${sb.name}`} mix={on('click', () => stopSandbox(sb.id, sb.name))}>
                          <Icon name="stop" size={14} />
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}

        <div class={u.panels ? 'grid-2 admin-grid admin-grid-tail' : 'admin-grid-tail'}>
          <section class="card">
            <div class="card-header">
              <h2 class="card-title">
                <Icon name="key" size={15} />
                Sign-ins
              </h2>
              <span class="faint small">last {u.signIns.length}</span>
            </div>
            {u.signIns.length === 0 ? (
              <div class="card-body muted">No sign-ins recorded yet.</div>
            ) : (
              <ul class="sign-ins">
                {u.signIns.slice(0, 12).map((s) => (
                  <li key={`${s.at}-${s.ip}`}>
                    <span class="nowrap" title={formatDate(s.at, zone)}>
                      {timeAgo(s.at, now)}
                    </span>
                    <span class="badge">{s.method}</span>
                    <span class="mono small">{s.ip}</span>
                    <span class="muted small truncate" title={s.userAgent}>
                      {userAgentLabel(s.userAgent)}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </section>
          {u.panels && <ExtensionPanels userId={u.id} />}
        </div>

        <SuspendDialog
          user={suspending}
          onClose={() => {
            suspending = null
            handle.update()
          }}
          onSuspended={() => {
            suspending = null
            reload()
          }}
        />

        <Dialog
          open={welcoming}
          onClose={() => {
            welcoming = false
            handle.update()
          }}
          icon="link"
          title={`Send this to ${u.login}`}
          description="They paste it into a terminal on their Mac, Linux or Windows machine. It installs the ent CLI, has them sign in with GitHub as this user, connects Claude and starts their first sandbox."
          footer={
            <button
              type="button"
              class="btn btn-primary"
              autofocus={prefersAutofocus()}
              mix={on('click', () => {
                welcoming = false
                handle.update()
              })}
            >
              Done
            </button>
          }
        >
          <div class="stack">
            <CodeBlock code={`curl -fsSL ${origin}/install-cli.sh | sh`} hero wrap />
            <span class="hint">On Windows, in PowerShell:</span>
            <CodeBlock code={`irm ${origin}/install-cli.ps1 | iex`} wrap />
            <span class="hint">The command is the same for everyone and holds no secret.</span>
          </div>
        </Dialog>

        <Dialog
          open={editingQuota}
          onClose={() => {
            if (pending) return
            editingQuota = false
            handle.update()
          }}
          icon="pencil"
          title={`Quota for ${u.login}`}
          description="Limits apply to new and restarted sandboxes. Sandboxes that are already running keep running."
          footer={
            <>
              <button
                type="button"
                class="btn btn-ghost"
                mix={on('click', () => {
                  editingQuota = false
                  handle.update()
                })}
              >
                Cancel
              </button>
              <button type="submit" form="quota-form" class="btn btn-primary" disabled={pending}>
                {pending && <Spinner />}
                Save quota
              </button>
            </>
          }
        >
          <form
            id="quota-form"
            class="stack"
            mix={on('submit', (event) => {
              event.preventDefault()
              saveQuota(event.currentTarget)
            })}
          >
            <QuotaFields quota={u.quota} autofocus={prefersAutofocus()} />
            <ErrorText message={error} />
          </form>
        </Dialog>

        <Dialog
          open={changingRole}
          onClose={() => {
            if (pending) return
            changingRole = false
            handle.update()
          }}
          icon="shield"
          tone={u.admin ? undefined : 'danger'}
          title={u.admin ? `Remove ${u.login} as admin?` : `Make ${u.login} an admin?`}
          description={
            u.admin
              ? `They keep their account, sandboxes and data, but lose the Admin pages and access to everyone else’s sandboxes. ${hasQuota(u.quota) ? `Their quota goes back to ${quotaSummary(u.quota)}` : 'They will have no quota limit'}; set it under Quota afterwards.`
              : 'Admins can open every sandbox and session on this server, add, suspend and delete users, change server settings and workers, and make or remove other admins. Admins have no quota.'
          }
          footer={
            <>
              <button
                type="button"
                class="btn btn-ghost"
                autofocus={prefersAutofocus()}
                mix={on('click', () => {
                  changingRole = false
                  handle.update()
                })}
              >
                Cancel
              </button>
              <button type="button" class={u.admin ? 'btn btn-primary' : 'btn btn-danger-solid'} disabled={pending} mix={on('click', () => setAdmin(!u.admin))}>
                {pending ? <Spinner /> : <Icon name="shield" size={14} />}
                {u.admin ? 'Remove admin' : 'Make admin'}
              </button>
            </>
          }
        >
          <ErrorText message={error} />
        </Dialog>

        <Dialog
          open={deleting}
          onClose={() => {
            if (pending) return
            deleting = false
            handle.update()
          }}
          icon="trash"
          tone="danger"
          title={`Delete ${u.login}?`}
          description={`This permanently deletes their ${boxes.length === 1 ? 'sandbox' : `${boxes.length} sandboxes`} with any uncommitted work, and their routines, templates, tokens, saved logins and secrets. It cannot be undone; suspend them instead to keep their data.`}
          footer={
            <>
              <button
                type="button"
                class="btn btn-ghost"
                mix={on('click', () => {
                  deleting = false
                  handle.update()
                })}
              >
                Cancel
              </button>
              <button type="submit" form="delete-user-form" class="btn btn-danger-solid" disabled={pending || confirmLogin.trim().replace(/^@/, '').toLowerCase() !== u.login.toLowerCase()}>
                {pending ? <Spinner /> : <Icon name="trash" size={14} />}
                Delete user
              </button>
            </>
          }
        >
          <form
            id="delete-user-form"
            class="stack"
            mix={on('submit', (event) => {
              event.preventDefault()
              remove()
            })}
          >
            <label class="field">
              <span class="label">
                Type <strong>{u.login}</strong> to confirm
              </span>
              <input
                class="input"
                name="confirm"
                autocomplete="off"
                autocapitalize="off"
                spellcheck={false}
                autofocus={prefersAutofocus()}
                mix={on('input', (event) => {
                  confirmLogin = event.currentTarget.value
                  handle.update()
                })}
              />
            </label>
            <ErrorText message={error} />
          </form>
        </Dialog>
      </div>
    )
  }
})
