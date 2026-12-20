import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { filtersSearch, formatHours, seenRanges, signedUpRanges, userSorts, usersApiPath, type UserFilters, type UserSort } from './admin-format.ts'
import { AdminTabs, UserStatusBadge } from './admin-parts.tsx'
import { api, errorMessage } from './api.ts'
import { formatDate, formatMemory, timeAgo } from './format.ts'
import { Avatar, Icon } from './icons.tsx'
import { defaultQuota, hasQuota } from './quota.tsx'
import { replaceUrl } from './replace-url.ts'
import type { AdminUserPage, Quota, User, PageRef } from './types.ts'
import { CodeBlock, Dialog, ErrorText, Spinner, prefersAutofocus } from './ui.tsx'

function readLimit(data: FormData, name: string, scale = 1) {
  let raw = String(data.get(name) ?? '').trim()
  if (raw === '') return 0
  let value = Number(raw)
  if (!Number.isFinite(value) || value < 0) throw new Error('Limits must be positive numbers, or empty for no limit.')
  return Math.round(value * scale)
}

export function readQuota(data: FormData): Quota {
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

export function quotaSummary(quota: Quota) {
  if (!hasQuota(quota)) return 'No limit'
  let parts = [quota.cpus ? `${quota.cpus} vCPU` : '', quota.memoryMB ? formatMemory(quota.memoryMB) : '', quota.diskGB ? `${quota.diskGB} GB disk` : '']
  return parts.filter(Boolean).join(' · ')
}

export function QuotaFields(handle: Handle<{ quota: Quota; autofocus?: boolean }>) {
  return () => {
    let { quota, autofocus } = handle.props
    return (
      <>
        <div class="quota-fields">
          <label class="field">
            <span class="label">vCPU</span>
            <input class="input" name="cpus" type="number" min="0" step="1" autofocus={autofocus} defaultValue={limitValue(quota.cpus)} placeholder="No limit" />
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
      </>
    )
  }
}

export const UsersView = clientEntry(
  import.meta.url,
  function UsersView(handle: Handle<{ page: AdminUserPage; filters: UserFilters; zone: string; now: number; pages?: PageRef[] }>) {
    let page = handle.props.page
    let filters = handle.props.filters
    let now = handle.props.now
    let loading = false
    let loadError: string | null = null
    let adding = false
    let pending = false
    let error: string | null = null
    let welcoming: string | null = null
    let setupCommand = ''
    let windowsSetupCommand = ''
    let searchTimer: ReturnType<typeof setTimeout> | undefined
    let requested = 0

    handle.queueTask(() => {
      now = Date.now()
      setupCommand = `curl -fsSL ${location.origin}/install-cli.sh | sh`
      windowsSetupCommand = `irm ${location.origin}/install-cli.ps1 | iex`
      handle.update()
    })

    async function load(next: UserFilters) {
      filters = next
      replaceUrl(`/users${filtersSearch(filters)}`)
      let ticket = ++requested
      loading = true
      handle.update()
      try {
        let fresh = await api<AdminUserPage>(usersApiPath(filters))
        if (ticket !== requested) return
        page = fresh
        loadError = null
      } catch (caught) {
        if (ticket !== requested) return
        loadError = errorMessage(caught)
      }
      loading = false
      now = Date.now()
      handle.update()
    }

    function change(patch: Partial<UserFilters>) {
      load({ ...filters, page: 1, ...patch })
    }

    async function add(form: HTMLFormElement) {
      let data = new FormData(form)
      error = null
      pending = true
      handle.update()
      try {
        let quota = readQuota(data)
        let login = String(data.get('login') ?? '').trim().replace(/^@/, '')
        if (!login) throw new Error('Enter a GitHub username.')
        let created = await api<User>('/api/v1/users', { method: 'POST', body: { login, quota } })
        adding = false
        welcoming = created.login
        load(filters)
      } catch (caught) {
        error = errorMessage(caught)
      }
      pending = false
      handle.update()
    }

    function sortBy(key: UserSort) {
      if (filters.sort === key) change({ order: filters.order === 'asc' ? 'desc' : 'asc' })
      else change({ sort: key, order: key === 'login' ? 'asc' : 'desc' })
    }

    function SortHeader(key: UserSort, label: string, extra = '') {
      let active = filters.sort === key
      return (
        <th class={extra} aria-sort={active ? (filters.order === 'asc' ? 'ascending' : 'descending') : undefined}>
          <button type="button" class="th-sort" data-active={active ? '' : undefined} mix={on('click', () => sortBy(key))}>
            {label}
            {active && <Icon name={filters.order === 'asc' ? 'arrowUp' : 'arrowDown'} size={12} />}
          </button>
        </th>
      )
    }

    return () => {
      let first = page.total === 0 ? 0 : page.offset + 1
      let last = page.offset + page.users.length
      let filtered = Boolean(filters.q || filters.status || filters.signedUp || filters.seen)
      return (
        <div class="page admin-page">
          <AdminTabs current="users" pages={handle.props.pages} />
          <div class="page-header settings-intro">
            <p class="page-subtitle">Everyone who can sign in with GitHub, what they run, and how much of your workers each of them may use.</p>
            <button
              type="button"
              class="btn btn-primary"
              mix={on('click', () => {
                adding = true
                error = null
                handle.update()
              })}
            >
              <Icon name="plus" size={15} />
              Add user
            </button>
          </div>

          <div class="filter-bar" role="search">
            <label class="filter-search">
              <Icon name="search" size={14} />
              <input
                class="input"
                type="search"
                name="q"
                aria-label="Search by GitHub login or name"
                placeholder="Search login or name"
                defaultValue={filters.q}
                autocomplete="off"
                autocapitalize="off"
                spellcheck={false}
                mix={on('input', (event) => {
                  let value = event.currentTarget.value.trim()
                  clearTimeout(searchTimer)
                  searchTimer = setTimeout(() => change({ q: value }), 250)
                })}
              />
            </label>
            <select class="select" aria-label="Status" mix={on('change', (event) => change({ status: event.currentTarget.value as UserFilters['status'] }))}>
              <option value="" selected={filters.status === ''}>
                Any status
              </option>
              <option value="active" selected={filters.status === 'active'}>
                Active
              </option>
              <option value="invited" selected={filters.status === 'invited'}>
                Invited
              </option>
              <option value="suspended" selected={filters.status === 'suspended'}>
                Suspended
              </option>
            </select>
            <select class="select" aria-label="Signed up" mix={on('change', (event) => change({ signedUp: event.currentTarget.value }))}>
              {signedUpRanges.map((range) => (
                <option key={range.key} value={range.key} selected={filters.signedUp === range.key}>
                  {range.key ? `Signed up: ${range.label.toLowerCase()}` : 'Signed up: any time'}
                </option>
              ))}
            </select>
            <select class="select" aria-label="Last seen" mix={on('change', (event) => change({ seen: event.currentTarget.value }))}>
              {seenRanges.map((range) => (
                <option key={range.key} value={range.key} selected={filters.seen === range.key}>
                  {range.key ? `Seen: ${range.label.toLowerCase()}` : 'Seen: any time'}
                </option>
              ))}
            </select>
            <select class="select" aria-label="Sort by" mix={on('change', (event) => change({ sort: event.currentTarget.value as UserSort, order: event.currentTarget.value === 'login' ? 'asc' : 'desc' }))}>
              {userSorts.map((sort) => (
                <option key={sort.key} value={sort.key} selected={filters.sort === sort.key}>
                  Sort: {sort.label.toLowerCase()}
                </option>
              ))}
            </select>
            {loading && <Spinner />}
          </div>
          <ErrorText message={loadError} />

          <div class="card table-card">
            <table class="table users-table">
              <thead>
                <tr>
                  {SortHeader('login', 'User', 'user-col')}
                  <th class="role-col">Status</th>
                  {SortHeader('created', 'Signed up', 'hide-md')}
                  {SortHeader('seen', 'Last seen', 'hide-sm')}
                  {SortHeader('running', 'Sandboxes', 'hide-sm num')}
                  {SortHeader('hours', 'Hours (30d)', 'num')}
                  <th class="hide-md">Quota</th>
                </tr>
              </thead>
              <tbody>
                {page.users.map((user) => (
                  <tr key={user.id} class="clickable-row">
                    <td class="user-col">
                      <div class="user-cell">
                        <Avatar login={user.login} avatarUrl={user.avatarUrl} size={28} />
                        <div style={{ minWidth: 0 }}>
                          <a class="name row-link" href={`/users/${encodeURIComponent(user.id)}`}>
                            {user.login || 'admin'}
                          </a>
                          {user.name && <div class="sub truncate">{user.name}</div>}
                          <span class="user-role">
                            <UserStatusBadge status={user.status} admin={user.admin} />
                          </span>
                        </div>
                        {user.openFlags > 0 && (
                          <span class="badge danger" title={`${user.openFlags} open ${user.openFlags === 1 ? 'flag' : 'flags'}`}>
                            <Icon name="alert" size={11} />
                            {user.openFlags}
                          </span>
                        )}
                      </div>
                    </td>
                    <td class="role-col">
                      <UserStatusBadge status={user.status} admin={user.admin} />
                    </td>
                    <td class="hide-md muted small nowrap" title={formatDate(user.createdAt, handle.props.zone)}>
                      {timeAgo(user.createdAt, now)}
                    </td>
                    <td class="hide-sm muted small nowrap">{user.lastSeenAt ? timeAgo(user.lastSeenAt, now) : 'Never'}</td>
                    <td class="hide-sm num nowrap">
                      {user.running > 0 ? <strong>{user.running}</strong> : user.running}
                      <span class="faint"> / {user.sandboxes}</span>
                    </td>
                    <td class="num nowrap">{formatHours(user.runningHours30d)}</td>
                    <td class="hide-md muted small">{user.admin ? 'No limit' : quotaSummary(user.quota)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            {page.users.length === 0 && (
              <div class="empty">
                <p>{filtered ? 'Nobody matches these filters.' : 'No users yet.'}</p>
                {filtered && (
                  <button
                    type="button"
                    class="btn btn-sm"
                    mix={on('click', () => {
                      for (let input of document.querySelectorAll<HTMLInputElement>('.filter-search input')) input.value = ''
                      change({ q: '', status: '', signedUp: '', seen: '' })
                    })}
                  >
                    Clear filters
                  </button>
                )}
              </div>
            )}
          </div>
          {page.total > 0 && <div class="pager">
            <span class="muted small">
              {first}–{last} of {page.total.toLocaleString()}
            </span>
            <span class="spacer" />
            <button type="button" class="btn btn-sm" disabled={filters.page <= 1 || loading} mix={on('click', () => load({ ...filters, page: filters.page - 1 }))}>
              <Icon name="chevronLeft" size={13} />
              Previous
            </button>
            <button type="button" class="btn btn-sm" disabled={last >= page.total || loading} mix={on('click', () => load({ ...filters, page: filters.page + 1 }))}>
              Next
              <Icon name="chevronRight" size={13} />
            </button>
          </div>}
          {page.total <= 1 && !filtered && (
            <p class="hint" style={{ marginTop: '14px' }}>
              Add someone by their GitHub username, then send them the one-line setup command ent shows you. It installs the ent CLI and walks them through signing in with GitHub and connecting Claude.
            </p>
          )}

          <Dialog
            open={adding}
            onClose={() => {
              if (pending) return
              adding = false
              handle.update()
            }}
            icon="users"
            title="Add user"
            description="They sign in with this GitHub account. New users start with these limits. Clear a field for no limit."
            footer={
              <>
                <button
                  type="button"
                  class="btn btn-ghost"
                  mix={on('click', () => {
                    adding = false
                    handle.update()
                  })}
                >
                  Cancel
                </button>
                <button type="submit" form="user-form" class="btn btn-primary" disabled={pending}>
                  {pending ? <Spinner /> : <Icon name="plus" size={14} />}
                  Add user
                </button>
              </>
            }
          >
            <form
              id="user-form"
              class="stack"
              mix={on('submit', (event) => {
                event.preventDefault()
                add(event.currentTarget)
              })}
            >
              <label class="field">
                <span class="label">GitHub username</span>
                <input class="input" name="login" required autofocus={prefersAutofocus()} autocomplete="off" autocapitalize="off" spellcheck={false} placeholder="octocat" />
              </label>
              <QuotaFields quota={page.inviteQuota ?? defaultQuota} />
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
                autofocus={prefersAutofocus()}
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
                <span class="hint">The command is the same for everyone and holds no secret. Only GitHub accounts you added here can sign in.</span>
              </div>
            )}
          </Dialog>
        </div>
      )
    }
  },
)

