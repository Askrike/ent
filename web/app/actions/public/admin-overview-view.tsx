import { clientEntry } from 'remix/component'
import type { Handle } from 'remix/component'

import { formatHours } from './admin-format.ts'
import { AdminTabs, DayBars, FlagList, SuspendDialog } from './admin-parts.tsx'
import { api } from './api.ts'
import { formatMemory } from './format.ts'
import { Avatar, Icon } from './icons.tsx'
import { subscribe } from './live.ts'
import { every } from './poll.ts'
import type { AdminOverview, PageRef } from './types.ts'
import { Meter, StatTile } from './ui.tsx'

const refreshMs = 30_000

export const AdminOverviewView = clientEntry(import.meta.url, function AdminOverviewView(handle: Handle<{ overview: AdminOverview; now: number; pages?: PageRef[] }>) {
  let overview = handle.props.overview
  let now = handle.props.now
  let suspending: { id: string; login: string } | null = null

  async function refresh() {
    try {
      overview = await api<AdminOverview>('/api/v1/admin/overview')
      now = Date.now()
      handle.update()
    } catch {}
  }

  handle.queueTask(() => {
    now = Date.now()
    every(refreshMs, handle.signal, refresh)
    subscribe((event) => {
      if (event.type === 'admin.flag' || event.type === 'resync') refresh()
    }, handle.signal)
    handle.update()
  })

  return () => {
    let o = overview
    let maxHours = Math.max(1, ...o.topUsers.map((u) => u.hours))
    return (
      <div class="page admin-page">
        <AdminTabs current="overview" pages={handle.props.pages} />

        <div class="stat-tiles admin-tiles">
          <StatTile label="Users">
            {o.users}
            {o.suspended > 0 && <span>{o.suspended} suspended</span>}
          </StatTile>
          <StatTile label="Active in 7 days">
            {o.active7d}
            <span>/ {o.active30d} in 30</span>
          </StatTile>
          <StatTile label="Sandboxes running">
            {o.running}
            <span>{o.startedToday} started today</span>
          </StatTile>
          <StatTile label="Created today">{o.createdToday}</StatTile>
        </div>

        <div class="grid-2 admin-grid">
          <section class="card card-body">
            <DayBars label="Sign-ups per day" days={o.signups} format={(v) => String(Math.round(v))} />
          </section>
          <section class="card card-body admin-capacity">
            <div class="meter-head">
              <span class="meter-label">In use on {o.workersOnline} of {o.workers} workers</span>
            </div>
            <Meter label="vCPU" icon="cpu" value={o.runningCPUs} max={o.capacityCPUs} display={o.capacityCPUs ? `${o.runningCPUs} / ${o.capacityCPUs}` : `${o.runningCPUs} in use`} />
            <Meter label="Memory" icon="memory" value={o.runningMemoryMB} max={o.capacityMemoryMB} display={o.capacityMemoryMB ? `${formatMemory(o.runningMemoryMB)} / ${formatMemory(o.capacityMemoryMB)}` : `${formatMemory(o.runningMemoryMB)} in use`} />
            <p class="hint">vCPUs share host threads, so more than 100% can run; memory is what limits how many sandboxes fit.</p>
          </section>
        </div>

        <div class="section-title">
          <h2>Flagged sandboxes</h2>
          <span class="faint small hide-sm" title="Change these with the --abuse-* server options">
            over {o.thresholds.egressGBPerDay} GB a day, {o.thresholds.cpuPercent}% CPU for {Math.round(o.thresholds.cpuMinutes / 60)}h, {o.thresholds.sandboxesPerHour} new an hour
          </span>
        </div>
        <FlagList
          flags={o.flags}
          now={now}
          showOwner
          onChange={(flags) => {
            overview = { ...overview, flags: flags.filter((f) => !f.dismissedAt) }
            handle.update()
          }}
          onSuspend={(user) => {
            suspending = user
            handle.update()
          }}
        />

        <div class="section-title">
          <h2>Most running hours this week</h2>
          <a class="link small" href="/users?sort=hours">
            All users
            <Icon name="chevronRight" size={12} />
          </a>
        </div>
        {o.topUsers.length === 0 ? (
          <p class="muted">No sandbox has run this week yet.</p>
        ) : (
          <ol class="card top-users">
            {o.topUsers.map((user) => (
              <li key={user.id}>
                <a class="user-cell" href={`/users/${encodeURIComponent(user.id)}`}>
                  <Avatar login={user.login} avatarUrl={user.avatarUrl} size={22} />
                  <span class="truncate">{user.login}</span>
                </a>
                <span class="top-users-bar" aria-hidden="true">
                  <span style={{ width: `${(user.hours / maxHours) * 100}%` }} />
                </span>
                <span class="num">{formatHours(user.hours)}</span>
              </li>
            ))}
          </ol>
        )}

        <SuspendDialog
          user={suspending}
          onClose={() => {
            suspending = null
            handle.update()
          }}
          onSuspended={() => {
            suspending = null
            refresh()
          }}
        />
      </div>
    )
  }
})
