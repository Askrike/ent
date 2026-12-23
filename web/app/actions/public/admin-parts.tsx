import { on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { chartMax, flagLabel, statusLabels, statusTones } from './admin-format.ts'
import { api, errorMessage } from './api.ts'
import { timeAgo } from './format.ts'
import { Icon, type IconName } from './icons.tsx'
import { toast } from './toast.ts'
import { pageHref, pagesAt } from './page-format.ts'
import type { AbuseFlag, AdminUser, DayCount, PageRef, UserStatus } from './types.ts'
import { Dialog, ErrorText, Spinner, prefersAutofocus, revealSelectedTab } from './ui.tsx'

export type AdminTab = 'overview' | 'users' | 'apps' | 'audit' | 'workers' | 'everyone'

const adminTabs: { key: AdminTab; href: string; label: string; icon: IconName }[] = [
  { key: 'overview', href: '/admin', label: 'Overview', icon: 'activity' },
  { key: 'users', href: '/users', label: 'Users', icon: 'users' },
  { key: 'apps', href: '/admin/apps', label: 'Apps', icon: 'plug' },
  { key: 'audit', href: '/admin/audit', label: 'Audit log', icon: 'listChecks' },
  { key: 'workers', href: '/workers', label: 'Workers', icon: 'server' },
  { key: 'everyone', href: '/everyone', label: 'Everyone else', icon: 'eye' },
]

export function AdminTabs(handle: Handle<{ current: AdminTab | string; pages?: PageRef[] }>) {
  let nav: HTMLElement | null = null
  handle.queueTask(() => revealSelectedTab(nav))
  return () => {
    let tabs = [
      ...adminTabs,
      ...pagesAt(handle.props.pages, 'admin').map((page) => ({ key: pageHref(page), href: pageHref(page), label: page.title, icon: 'fileText' as IconName })),
    ]
    return (
      <>
        <div class="page-header settings-header">
          <h1 class="page-title">Admin</h1>
        </div>
        <nav class="tabs tabs-scroll" aria-label="Admin pages" mix={ref((node) => (nav = node))}>
          {tabs.map((tab) => (
            <a key={tab.key} class="tab" href={tab.href} aria-current={tab.key === handle.props.current ? 'page' : undefined} data-rmx-prefetch="intent">
              <Icon name={tab.icon} size={15} />
              {tab.label}
            </a>
          ))}
        </nav>
      </>
    )
  }
}

export function UserStatusBadge(handle: Handle<{ status: UserStatus; admin?: boolean }>) {
  return () => {
    if (handle.props.admin) return <span class="badge success">Admin</span>
    let { status } = handle.props
    return <span class={`badge ${statusTones[status]}`}>{statusLabels[status]}</span>
  }
}

function dayName(day: string) {
  return new Date(`${day}T00:00:00Z`).toLocaleDateString([], { month: 'short', day: 'numeric', timeZone: 'UTC' })
}

export function DayBars(handle: Handle<{ label: string; days: DayCount[]; format: (value: number) => string }>) {
  let hovered: number | null = null
  return () => {
    let { label, days, format } = handle.props
    let ceiling = chartMax(days.map((d) => d.value))
    let total = days.reduce((sum, d) => sum + d.value, 0)
    let shown = hovered === null ? null : days[hovered]
    return (
      <figure class="day-bars">
        <figcaption class="meter-head">
          <span class="meter-label">{label}</span>
          <span class="meter-value">
            {shown ? (
              <>
                {format(shown.value)} <span>on {dayName(shown.day)}</span>
              </>
            ) : (
              <>
                {format(total)} <span>in {days.length} days</span>
              </>
            )}
          </span>
        </figcaption>
        <div class="day-bars-plot" role="img" aria-label={`${label}: ${format(total)} over ${days.length} days, most on one day ${format(Math.max(0, ...days.map((d) => d.value)))}`}>
          <span class="day-bars-ceiling">{format(ceiling)}</span>
          {days.map((d, index) => (
            <span
              key={d.day}
              class="day-bar"
              data-active={hovered === index ? '' : undefined}
              title={`${dayName(d.day)}: ${format(d.value)}`}
              mix={[
                on('pointerenter', () => {
                  hovered = index
                  handle.update()
                }),
                on('pointerleave', () => {
                  hovered = null
                  handle.update()
                }),
              ]}
            >
              <span style={{ height: `${d.value > 0 ? Math.max(3, (d.value / ceiling) * 100) : 0}%` }} />
            </span>
          ))}
        </div>
        <div class="day-bars-axis" aria-hidden="true">
          <span>{days.length ? dayName(days[0].day) : ''}</span>
          <span>Today</span>
        </div>
      </figure>
    )
  }
}

export function SuspendDialog(handle: Handle<{ user: { id: string; login: string } | null; onClose: () => void; onSuspended: (user: AdminUser) => void }>) {
  let pending = false
  let error: string | null = null

  async function submit(form: HTMLFormElement) {
    let target = handle.props.user
    if (!target) return
    let reason = String(new FormData(form).get('reason') ?? '').trim()
    if (!reason) {
      error = 'Give a reason. They see it when they try to sign in.'
      handle.update()
      return
    }
    pending = true
    error = null
    handle.update()
    try {
      let updated = await api<AdminUser>(`/api/v1/admin/users/${encodeURIComponent(target.id)}/suspend`, { method: 'POST', body: { reason } })
      toast.success(`Suspended ${target.login}`, 'Their sandboxes are stopping and every sign-in and token is revoked.')
      handle.props.onSuspended(updated)
    } catch (caught) {
      error = errorMessage(caught)
    }
    pending = false
    handle.update()
  }

  return () => {
    let user = handle.props.user
    return (
      <Dialog
        open={user !== null}
        onClose={() => {
          if (pending) return
          error = null
          handle.props.onClose()
        }}
        icon="alert"
        tone="danger"
        title={`Suspend ${user?.login ?? ''}?`}
        description="Their sandboxes stop, they are signed out everywhere, their API and sandbox tokens stop working, and their routines, webhooks and Slack requests are refused until you unsuspend them. Nothing is deleted."
        footer={
          <>
            <button type="button" class="btn btn-ghost" disabled={pending} mix={on('click', () => handle.props.onClose())}>
              Cancel
            </button>
            <button type="submit" form="suspend-form" class="btn btn-danger-solid" disabled={pending}>
              {pending ? <Spinner /> : <Icon name="lock" size={14} />}
              Suspend
            </button>
          </>
        }
      >
        <form
          id="suspend-form"
          class="stack"
          mix={on('submit', (event) => {
            event.preventDefault()
            submit(event.currentTarget)
          })}
        >
          <label class="field">
            <span class="label">Reason</span>
            <textarea class="textarea" name="reason" rows={3} maxLength={200} required autofocus={prefersAutofocus()} placeholder="Crypto mining is not allowed on this server." />
          </label>
          <span class="hint">Shown to them when they try to sign in, so keep it factual.</span>
          <ErrorText message={error} />
        </form>
      </Dialog>
    )
  }
}

export function FlagList(
  handle: Handle<{
    flags: AbuseFlag[]
    now: number
    showOwner?: boolean
    onChange: (flags: AbuseFlag[]) => void
    onSuspend: (user: { id: string; login: string }) => void
  }>,
) {
  let busy = new Set<number>()

  async function act(flag: AbuseFlag, work: () => Promise<unknown>, done: string) {
    busy.add(flag.id)
    handle.update()
    try {
      await work()
      toast.success(done)
    } catch (caught) {
      toast.error('That did not work', errorMessage(caught))
    }
    busy.delete(flag.id)
    handle.update()
  }

  return () => {
    let { flags, now, showOwner } = handle.props
    if (flags.length === 0) {
      return (
        <div class="card empty flags-empty">
          <div class="empty-icon">
            <Icon name="shield" size={22} />
          </div>
          <p>Nothing is flagged. Sandboxes that send a lot of traffic, keep their CPUs busy for hours, or appear in bursts show up here.</p>
        </div>
      )
    }
    return (
      <ul class="card flag-list">
        {flags.map((flag) => {
          let open = !flag.dismissedAt
          let running = flag.state === 'running' || flag.state === 'starting'
          return (
            <li key={flag.id} class="flag-row" data-dismissed={open ? undefined : ''}>
              <span class="flag-icon">
                <Icon name="alert" size={15} />
              </span>
              <div class="flag-main">
                <div class="row flag-title">
                  <strong>{flagLabel(flag.kind)}</strong>
                  {flag.sandboxGone ? (
                    <span class="muted truncate">{flag.sandboxName} (deleted)</span>
                  ) : (
                    <a class="link truncate" href={`/sandboxes/${encodeURIComponent(flag.sandboxId)}`}>
                      {flag.sandboxName}
                    </a>
                  )}
                  {showOwner && (
                    <a class="muted truncate" href={`/users/${encodeURIComponent(flag.userId)}`}>
                      @{flag.login}
                    </a>
                  )}
                  {flag.suspended && <span class="badge danger">Suspended</span>}
                </div>
                <div class="sub">
                  {flag.reason} · {open ? `seen ${timeAgo(flag.lastAt, now)}` : `dismissed ${timeAgo(flag.dismissedAt, now)}`}
                </div>
              </div>
              {open && (
                <div class="flag-actions">
                  {running && (
                    <button
                      type="button"
                      class="btn btn-sm"
                      disabled={busy.has(flag.id)}
                      mix={on('click', () =>
                        act(
                          flag,
                          async () => {
                            await api(`/api/v1/sandboxes/${encodeURIComponent(flag.sandboxId)}/stop`, { method: 'POST' })
                            handle.props.onChange(flags.map((f) => (f.sandboxId === flag.sandboxId ? { ...f, state: 'stopping' } : f)))
                          },
                          `Stopping ${flag.sandboxName}`,
                        ),
                      )}
                    >
                      <Icon name="stop" size={13} />
                      Stop sandbox
                    </button>
                  )}
                  {!flag.suspended && (
                    <button type="button" class="btn btn-sm btn-danger" mix={on('click', () => handle.props.onSuspend({ id: flag.userId, login: flag.login }))}>
                      <Icon name="lock" size={13} />
                      Suspend user
                    </button>
                  )}
                  <button
                    type="button"
                    class="btn btn-sm btn-ghost"
                    title="Dismiss for a day"
                    disabled={busy.has(flag.id)}
                    mix={on('click', () =>
                      act(
                        flag,
                        async () => {
                          let dismissed = await api<AbuseFlag>(`/api/v1/admin/flags/${flag.id}/dismiss`, { method: 'POST' })
                          handle.props.onChange(flags.map((f) => (f.id === flag.id ? dismissed : f)))
                        },
                        'Dismissed; it comes back if it keeps happening tomorrow',
                      ),
                    )}
                  >
                    Dismiss
                  </button>
                </div>
              )}
            </li>
          )
        })}
      </ul>
    )
  }
}
