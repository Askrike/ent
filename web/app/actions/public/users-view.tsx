import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { SettingsTabs } from './settings-tabs.tsx'
import { api, errorMessage } from './api.ts'
import { percent, timeAgo } from './format.ts'
import { Avatar, Icon } from './icons.tsx'
import { defaultQuota, resources, usageText } from './quota.tsx'
import { toast } from './toast.ts'
import type { Quota, User } from './types.ts'
import { CodeBlock, ConfirmDialog, Dialog, ErrorText, Spinner, prefersAutofocus } from './ui.tsx'

type Editing = { mode: 'add' } | { mode: 'edit'; user: User }

function byRole(a: User, b: User) {
  return Number(b.admin) - Number(a.admin) || a.login.localeCompare(b.login)
}

function roleOf(user: User) {
  if (user.admin) return { label: 'Admin', tone: 'success' }
  if (!user.lastLoginAt) return { label: 'Invited', tone: 'warn' }
  return { label: 'Member', tone: '' }
}

function readLimit(data: FormData, name: string, scale = 1) {
  let raw = String(data.get(name) ?? '').trim()
  if (raw === '') return 0
  let value = Number(raw)
  if (!Number.isFinite(value) || value < 0) throw new Error('Limits must be positive numbers, or empty for no limit.')
  return Math.round(value * scale)
}

function readQuota(data: FormData): Quota {
  return {
    cpus: readLimit(data, 'cpus'),
    memoryMB: readLimit(data, 'memoryGB', 1024),
    diskGB: readLimit(data, 'diskGB'),
  }
}

function limitValue(value: number, scale = 1) {
  if (!value) return ''
  let scaled = value / scale
  return String(Number.isInteger(scaled) ? scaled : Number(scaled.toFixed(1)))
}

function QuotaCell(handle: Handle<{ used: number; limit: number; resource: (typeof resources)[number] }>) {
  return () => {
    let { used, limit, resource } = handle.props
    let pct = percent(used, limit)
    let tone = limit > 0 && used > limit ? 'danger' : pct >= 90 ? 'danger' : pct >= 75 ? 'warn' : undefined
    return (
      <div class="quota-cell">
        <span class="quota-cell-text">{usageText(resource, used, limit)}</span>
        {limit > 0 && (
          <div class="bar" data-tone={tone} role="meter" aria-valuenow={Math.round(pct)} aria-valuemin={0} aria-valuemax={100} aria-label={resource.label}>
            <span style={{ width: `${pct}%` }} />
          </div>
        )}
      </div>
    )
  }
}

export const UsersView = clientEntry(import.meta.url, function UsersView(handle: Handle<{ users: User[]; currentUserId: string; now: number }>) {
  let users = [...handle.props.users].sort(byRole)
  let now = handle.props.now
  let editing: Editing | null = null
  let removing: User | null = null
  let welcoming: string | null = null
  let setupCommand = ''
  let windowsSetupCommand = ''
  let pending = false
  let error: string | null = null

  handle.queueTask(() => {
    now = Date.now()
    handle.update()
  })

  function open(next: Editing) {
    editing = next
    error = null
    handle.update()
  }

  function close() {
    if (pending) return
    editing = null
    handle.update()
  }

  async function save(form: HTMLFormElement) {
    let target = editing
    if (!target) return
    let data = new FormData(form)
    error = null
    pending = true
    handle.update()
    try {
      let quota = readQuota(data)
      if (target.mode === 'add') {
        let login = String(data.get('login') ?? '').trim().replace(/^@/, '')
        if (!login) throw new Error('Enter a GitHub username.')
        let created = await api<User>('/api/v1/users', { method: 'POST', body: { login, quota } })
        users = [...users.filter((user) => user.id !== created.id), created].sort(byRole)
        welcoming = created.login
      } else {
        let updated = await api<User>(`/api/v1/users/${encodeURIComponent(target.user.id)}`, { method: 'PATCH', body: { quota } })
        users = users.map((user) => (user.id === updated.id ? updated : user)).sort(byRole)
        toast.success(`Updated ${updated.login}`)
      }
      editing = null
    } catch (caught) {
      error = errorMessage(caught)
    }
    pending = false
    handle.update()
  }

  handle.queueTask(() => {
    setupCommand = `curl -fsSL ${location.origin}/install-cli.sh | sh`
    windowsSetupCommand = `irm ${location.origin}/install-cli.ps1 | iex`
  })

  return () => {
    let quota = editing?.mode === 'edit' ? editing.user.quota : defaultQuota
    return (
      <div class="page">
        <div class="page-header settings-header">
          <h1 class="page-title">Settings</h1>
        </div>
        <SettingsTabs current="users" />
        <div class="page-header settings-intro">
          <p class="page-subtitle">People who can sign in with GitHub, and how much of your workers each of them may use.</p>
          <button type="button" class="btn btn-primary" mix={on('click', () => open({ mode: 'add' }))}>
            <Icon name="plus" size={15} />
            Add user
          </button>
        </div>

        <div class="card table-card">
          <table class="table users-table">
            <thead>
              <tr>
                <th class="user-col">User</th>
                <th class="role-col">Role</th>
                {resources.map((resource) => (
                  <th key={resource.key} class="hide-md">
                    {resource.label}
                  </th>
                ))}
                <th class="hide-sm num">Sandboxes</th>
                <th class="hide-sm">Last sign-in</th>
                <th class="actions">
                  <span class="faint">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {users.map((user) => {
                let role = roleOf(user)
                return (
                  <tr key={user.id}>
                    <td class="user-col">
                      <div class="user-cell">
                        <Avatar login={user.login} avatarUrl={user.avatarUrl} size={28} />
                        <div style={{ minWidth: 0 }}>
                          <a class="name" href={`https://github.com/${encodeURIComponent(user.login)}`} target="_blank" rel="noopener">
                            {user.login || 'admin'}
                          </a>
                          {user.name && <div class="sub truncate">{user.name}</div>}
                          <span class={role.tone ? `badge ${role.tone} user-role` : 'badge user-role'}>{role.label}</span>
                        </div>
                      </div>
                    </td>
                    <td class="role-col">
                      <span class={role.tone ? `badge ${role.tone}` : 'badge'}>{role.label}</span>
                    </td>
                    {resources.map((resource) => (
                      <td key={resource.key} class="hide-md">
                        <QuotaCell resource={resource} used={user.usage[resource.key]} limit={user.admin ? 0 : user.quota[resource.key]} />
                      </td>
                    ))}
                    <td class="hide-sm num">{user.usage.sandboxes}</td>
                    <td class="hide-sm muted small nowrap">{user.lastLoginAt ? timeAgo(user.lastLoginAt, now) : 'Never'}</td>
                    <td class="actions">
                      {!user.admin && (
                        <div class="row" style={{ justifyContent: 'flex-end', gap: '2px' }}>
                          <button
                            type="button"
                            class="icon-btn"
                            title="Setup command"
                            aria-label={`Setup command for ${user.login}`}
                            mix={on('click', () => {
                              welcoming = user.login
                              handle.update()
                            })}
                          >
                            <Icon name="link" size={14} />
                          </button>
                          <button
                            type="button"
                            class="icon-btn"
                            title="Edit quota"
                            aria-label={`Edit quota for ${user.login}`}
                            mix={on('click', () => open({ mode: 'edit', user }))}
                          >
                            <Icon name="pencil" size={14} />
                          </button>
                          <button
                            type="button"
                            class="icon-btn danger"
                            title="Remove user"
                            aria-label={`Remove ${user.login}`}
                            disabled={user.id === handle.props.currentUserId}
                            mix={on('click', () => {
                              removing = user
                              handle.update()
                            })}
                          >
                            <Icon name="trash" size={14} />
                          </button>
                        </div>
                      )}
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
        {users.length <= 1 && (
          <p class="hint" style={{ marginTop: '14px' }}>
            Add someone by their GitHub username, then send them the one-line setup command ent shows you. It installs the ent CLI and walks them through signing in with GitHub and connecting Claude.
          </p>
        )}

        <Dialog
          open={editing !== null}
          onClose={close}
          icon={editing?.mode === 'edit' ? 'pencil' : 'users'}
          title={editing?.mode === 'edit' ? `Quota for ${editing.user.login}` : 'Add user'}
          description={
            editing?.mode === 'edit'
              ? 'Limits apply to new and restarted sandboxes. Sandboxes that are already running keep running.'
              : 'They sign in with this GitHub account. New users start with these limits. Clear a field for no limit.'
          }
          footer={
            <>
              <button type="button" class="btn btn-ghost" mix={on('click', close)}>
                Cancel
              </button>
              <button type="submit" form="user-form" class="btn btn-primary" disabled={pending}>
                {pending ? <Spinner /> : editing?.mode !== 'edit' && <Icon name="plus" size={14} />}
                {editing?.mode === 'edit' ? 'Save quota' : 'Add user'}
              </button>
            </>
          }
        >
          <form
            id="user-form"
            class="stack"
            mix={on('submit', (event) => {
              event.preventDefault()
              save(event.currentTarget)
            })}
          >
            {editing?.mode === 'add' && (
              <label class="field">
                <span class="label">GitHub username</span>
                <input class="input" name="login" required autofocus={prefersAutofocus()} autocomplete="off" autocapitalize="off" spellcheck={false} placeholder="octocat" />
              </label>
            )}
            <div class="quota-fields">
              <label class="field">
                <span class="label">vCPU</span>
                <input class="input" name="cpus" type="number" min="0" step="1" defaultValue={limitValue(quota.cpus)} placeholder="No limit" />
              </label>
              <label class="field">
                <span class="label">Memory (GB)</span>
                <input class="input" name="memoryGB" type="number" min="0" step="0.5" defaultValue={limitValue(quota.memoryMB, 1024)} placeholder="No limit" />
              </label>
              <label class="field">
                <span class="label">Disk (GB)</span>
                <input class="input" name="diskGB" type="number" min="0" step="1" defaultValue={limitValue(quota.diskGB)} placeholder="No limit" />
              </label>
            </div>
            <span class="hint">vCPU and memory count running sandboxes. Disk counts every sandbox, including stopped ones.</span>
            <ErrorText message={error} />
          </form>
        </Dialog>

        <Dialog
          open={welcoming !== null}
          onClose={() => {
            welcoming = null
            handle.update()
          }}
          icon="link"
          title={`Send this to ${welcoming ?? ''}`}
          description="They paste it into a terminal on their Mac, Linux or Windows machine. It installs the ent CLI, has them sign in with GitHub as this user, connects Claude and starts their first sandbox."
          footer={
            <button
              type="button"
              class="btn btn-primary"
              mix={on('click', () => {
                welcoming = null
                handle.update()
              })}
            >
              Done
            </button>
          }
        >
          {welcoming && (
            <div class="stack">
              <CodeBlock code={setupCommand} hero wrap />
              <span class="hint">On Windows, in PowerShell:</span>
              <CodeBlock code={windowsSetupCommand} wrap />
              <span class="hint">
                The command is the same for everyone and holds no secret. Only GitHub accounts you added here can sign in.
              </span>
            </div>
          )}
        </Dialog>

        <ConfirmDialog
          open={removing !== null}
          title={`Remove ${removing?.login ?? 'user'}?`}
          body={
            removing && removing.usage.sandboxes > 0
              ? `They can no longer sign in, their API tokens stop working, and their ${removing.usage.sandboxes === 1 ? 'sandbox is' : `${removing.usage.sandboxes} sandboxes are`} permanently deleted, including any uncommitted work.`
              : 'They can no longer sign in and their API tokens stop working.'
          }
          confirmLabel="Remove user"
          onClose={() => {
            removing = null
            handle.update()
          }}
          onConfirm={async () => {
            let target = removing
            if (!target) return
            try {
              await api(`/api/v1/users/${encodeURIComponent(target.id)}`, { method: 'DELETE' })
              users = users.filter((user) => user.id !== target.id)
              removing = null
              toast.success(`Removed ${target.login}`)
            } catch (caught) {
              toast.error('Could not remove user', errorMessage(caught))
            }
            handle.update()
          }}
        />
      </div>
    )
  }
})
