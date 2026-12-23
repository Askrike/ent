import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { auditDetails } from './admin-format.ts'
import { AdminTabs } from './admin-parts.tsx'
import { api, errorMessage } from './api.ts'
import { formatDate, timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { replaceUrl } from './replace-url.ts'
import type { AuditEntry, AuditPage, PageRef } from './types.ts'
import { ErrorText, Spinner } from './ui.tsx'

export type AuditFilters = {
  actor: string
  action: string
  target: string
  since: string
}

export const auditRanges = [
  { key: '', label: 'Any time' },
  { key: '24h', label: 'Last 24 hours' },
  { key: '7d', label: 'Last 7 days' },
  { key: '30d', label: 'Last 30 days' },
]

export function auditFiltersFrom(params: URLSearchParams): AuditFilters {
  let since = params.get('since') ?? ''
  return {
    actor: (params.get('actor') ?? '').slice(0, 100),
    action: (params.get('action') ?? '').slice(0, 100),
    target: (params.get('target') ?? '').slice(0, 100),
    since: auditRanges.some((range) => range.key === since) ? since : '',
  }
}

export function auditQuery(filters: AuditFilters, before?: number) {
  let params = new URLSearchParams()
  for (let [key, value] of Object.entries(filters)) if (value) params.set(key, value)
  if (before) params.set('before', String(before))
  return params.toString()
}

function targetHref(entry: AuditEntry) {
  if (!entry.targetId) return null
  switch (entry.targetKind) {
    case 'user':
      return `/users/${encodeURIComponent(entry.targetId)}`
    case 'sandbox':
      return `/sandboxes/${encodeURIComponent(entry.targetId)}`
    case 'worker':
      return `/workers/${encodeURIComponent(entry.targetId)}`
  }
  return null
}

export const AuditView = clientEntry(import.meta.url, function AuditView(handle: Handle<{ page: AuditPage; filters: AuditFilters; zone: string; now: number; pages?: PageRef[] }>) {
  let entries = handle.props.page.entries
  let next = handle.props.page.next
  let actions = handle.props.page.actions
  let filters = handle.props.filters
  let now = handle.props.now
  let loading = false
  let error: string | null = null
  let typingTimer: ReturnType<typeof setTimeout> | undefined
  let requested = 0

  handle.queueTask(() => {
    now = Date.now()
    handle.update()
  })

  async function load(more: boolean) {
    let ticket = ++requested
    let firstNew = more ? entries.length : -1
    loading = true
    handle.update()
    try {
      let page = await api<AuditPage>(`/api/v1/admin/audit?${auditQuery(filters, more ? next : undefined)}`)
      if (ticket !== requested) return
      if (more && !page.next && document.activeElement?.closest('.pager')) {
        handle.queueTask(() => document.querySelectorAll<HTMLElement>('.audit-list > li')[firstNew]?.focus())
      }
      entries = more ? [...entries, ...page.entries] : page.entries
      next = page.next
      actions = page.actions
      error = null
    } catch (caught) {
      if (ticket === requested) error = errorMessage(caught)
    }
    loading = false
    now = Date.now()
    handle.update()
  }

  function change(patch: Partial<AuditFilters>) {
    filters = { ...filters, ...patch }
    let search = auditQuery(filters)
    replaceUrl(`/admin/audit${search ? `?${search}` : ''}`)
    load(false)
  }

  function typed(key: 'actor' | 'target') {
    return on('input', (event: Event & { currentTarget: HTMLInputElement }) => {
      let value = event.currentTarget.value.trim()
      clearTimeout(typingTimer)
      typingTimer = setTimeout(() => change({ [key]: value }), 250)
    })
  }

  return () => (
    <div class="page admin-page">
      <AdminTabs current="audit" pages={handle.props.pages} />
      <div class="page-header settings-intro">
        <p class="page-subtitle">Every change an admin made: quotas, suspensions, deletions, other people’s sandboxes, settings and workers.</p>
      </div>
      <div class="filter-bar" role="search">
        <label class="filter-search">
          <Icon name="user" size={14} />
          <input class="input" type="search" aria-label="Admin" placeholder="Admin" defaultValue={filters.actor} autocomplete="off" autocapitalize="off" spellcheck={false} mix={typed('actor')} />
        </label>
        <label class="filter-search">
          <Icon name="search" size={14} />
          <input class="input" type="search" aria-label="Target" placeholder="User, sandbox or worker" defaultValue={filters.target} autocomplete="off" autocapitalize="off" spellcheck={false} mix={typed('target')} />
        </label>
        <select class="select" aria-label="Action" mix={on('change', (event) => change({ action: event.currentTarget.value }))}>
          <option value="" selected={filters.action === ''}>
            Any action
          </option>
          {[...new Set(actions.map((action) => `${action.split('.')[0]}.`))].map((group) => (
            <option key={group} value={group} selected={filters.action === group}>
              All {group.slice(0, -1)} actions
            </option>
          ))}
          {actions.map((action) => (
            <option key={action} value={action} selected={filters.action === action}>
              {action}
            </option>
          ))}
        </select>
        <select class="select" aria-label="When" mix={on('change', (event) => change({ since: event.currentTarget.value }))}>
          {auditRanges.map((range) => (
            <option key={range.key} value={range.key} selected={filters.since === range.key}>
              {range.label}
            </option>
          ))}
        </select>
        {loading && <Spinner />}
      </div>
      <ErrorText message={error} />
      {entries.length === 0 ? (
        <div class="card empty">
          <div class="empty-icon">
            <Icon name="listChecks" size={22} />
          </div>
          <p>No admin actions {Object.values(filters).some(Boolean) ? 'match these filters' : 'yet'}.</p>
        </div>
      ) : (
        <ol class="card audit-list">
          {entries.map((entry) => {
            let href = targetHref(entry)
            let details = auditDetails(entry.details)
            return (
              <li key={entry.id} tabIndex={-1}>
                <span class="audit-when nowrap muted small" title={formatDate(entry.at, handle.props.zone)}>
                  {timeAgo(entry.at, now)}
                </span>
                <div class="audit-main">
                  <div class="row audit-line">
                    <strong>{entry.actorLogin || entry.actorId}</strong>
                    <code class="audit-action">{entry.action}</code>
                    {entry.targetLabel || entry.targetId ? (
                      href ? (
                        <a class="link truncate" href={href}>
                          {entry.targetLabel || entry.targetId}
                        </a>
                      ) : (
                        <span class="truncate">{entry.targetLabel || entry.targetId}</span>
                      )
                    ) : null}
                  </div>
                  {details && <div class="sub audit-details">{details}</div>}
                </div>
              </li>
            )
          })}
        </ol>
      )}
      {next && (
        <div class="pager">
          <span class="spacer" />
          <button
            type="button"
            class="btn btn-sm"
            aria-busy={loading ? 'true' : undefined}
            mix={on('click', () => {
              if (!loading) load(true)
            })}
          >
            Older entries
            <Icon name="chevronDown" size={13} />
          </button>
        </div>
      )}
    </div>
  )
})
