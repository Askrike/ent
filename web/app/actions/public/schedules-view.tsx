import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { timeAgo, timeUntil } from './format.ts'
import { Icon, type IconName } from './icons.tsx'
import { pollWhileVisible } from './poll.ts'
import type { Schedule, ScheduleKind } from './types.ts'
import { CodeBlock, Spinner, StatTile, moveRovingFocus } from './ui.tsx'

type Range = 'day' | 'week'

const ranges: { key: Range; label: string; hours: number }[] = [
  { key: 'day', label: 'Next 24 hours', hours: 24 },
  { key: 'week', label: 'Next 7 days', hours: 24 * 7 },
]

const kindIcons: Record<ScheduleKind, IconName> = {
  claude: 'bot',
  crontab: 'clock',
  timer: 'layers',
}

const kindLabels: Record<ScheduleKind, string> = {
  claude: 'Claude cron',
  crontab: 'crontab',
  timer: 'systemd timer',
}

const denseRunLimit = 48
const hour = 3600_000

const viewerZone = Intl.DateTimeFormat().resolvedOptions().timeZone

function sameZone(zone: string | undefined) {
  if (!zone) return true
  let normalize = (value: string) => (value === 'Etc/UTC' || value === 'UTC' || value === 'Etc/GMT' ? 'UTC' : value)
  return normalize(zone) === normalize(viewerZone)
}

function clockTime(iso: string, zone?: string) {
  return new Date(iso).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', timeZone: zone })
}

function dayAndTime(iso: string, zone?: string) {
  return new Date(iso).toLocaleString(undefined, { weekday: 'short', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', timeZone: zone })
}

function zoneName(zone: string) {
  return zone === 'Etc/UTC' ? 'UTC' : zone
}

function scheduleTitle(schedule: Schedule) {
  return schedule.summary || schedule.expression || 'Unknown schedule'
}

function scheduleHref(schedule: Schedule) {
  if (schedule.kind !== 'claude' || !schedule.sessionId) return null
  return `/sandboxes/${encodeURIComponent(schedule.sandboxId)}/sessions/${encodeURIComponent(schedule.sessionId)}`
}

function axisTicks(start: number, range: Range) {
  let ticks: { at: number; label: string }[] = []
  let first = new Date(start)
  if (range === 'day') {
    first.setMinutes(0, 0, 0)
    first.setHours(Math.ceil((first.getHours() + 1) / 3) * 3)
    for (let at = first.getTime(); at < start + 24 * hour; at += 3 * hour) {
      ticks.push({ at, label: new Date(at).toLocaleTimeString(undefined, { hour: 'numeric' }) })
    }
  } else {
    first.setHours(24, 0, 0, 0)
    for (let at = first.getTime(); at < start + 7 * 24 * hour; at = new Date(at).setDate(new Date(at).getDate() + 1)) {
      ticks.push({ at, label: new Date(at).toLocaleDateString(undefined, { weekday: 'short', day: 'numeric' }) })
    }
  }
  return ticks
}

function Timeline(handle: Handle<{ schedules: Schedule[]; now: number; range: Range }>) {
  return () => {
    let { schedules, now, range } = handle.props
    let span = (ranges.find((item) => item.key === range)?.hours ?? 24) * hour
    let end = now + span
    let position = (at: number) => `${(((at - now) / span) * 100).toFixed(3)}%`
    let lanes = schedules
      .filter((schedule) => schedule.state === 'active')
      .map((schedule) => ({ schedule, runs: schedule.upcoming.map((iso) => Date.parse(iso)).filter((at) => at >= now && at < end) }))
      .filter((lane) => lane.runs.length > 0)
    let ticks = axisTicks(now, range)

    if (lanes.length === 0) {
      return (
        <div class="timeline-empty">
          <Icon name="clock" size={16} />
          Nothing runs in the {range === 'day' ? 'next 24 hours' : 'next 7 days'}.
        </div>
      )
    }

    return (
      <div class="timeline">
        <div class="timeline-row timeline-axis">
          <div class="timeline-label" />
          <div class="timeline-track">
            {ticks.map((tick) => (
              <span key={tick.at} class="timeline-tick" style={{ left: position(tick.at) }}>
                {tick.label}
              </span>
            ))}
          </div>
        </div>
        {lanes.map(({ schedule, runs }) => {
          let dense = runs.length > denseRunLimit || Boolean(schedule.moreUpcoming)
          let bandEnd = schedule.moreUpcoming ? end : runs[runs.length - 1]
          let href = scheduleHref(schedule)
          return (
            <div key={schedule.id} class="timeline-row">
              <div class="timeline-label">
                <Icon name={kindIcons[schedule.kind]} size={13} />
                <span class="truncate" title={schedule.command}>
                  {href ? <a href={href}>{scheduleTitle(schedule)}</a> : scheduleTitle(schedule)}
                </span>
              </div>
              <div class="timeline-track" data-kind={schedule.kind}>
                {ticks.map((tick) => (
                  <span key={tick.at} class="timeline-grid" style={{ left: position(tick.at) }} />
                ))}
                {dense ? (
                  <span
                    class="timeline-band"
                    title={`${schedule.moreUpcoming ? 'Runs continuously' : `${runs.length} runs`} from ${dayAndTime(new Date(runs[0]).toISOString())}`}
                    style={{ left: position(runs[0]), width: `calc(${position(bandEnd)} - ${position(runs[0])} + 3px)` }}
                  />
                ) : (
                  runs.map((at) => <span key={at} class="timeline-run" title={dayAndTime(new Date(at).toISOString())} style={{ left: position(at) }} />)
                )}
              </div>
            </div>
          )
        })}
        <div class="timeline-now-label">now</div>
      </div>
    )
  }
}

function ScheduleRow(handle: Handle<{ schedule: Schedule; now: number }>) {
  return () => {
    let { schedule, now } = handle.props
    let href = scheduleHref(schedule)
    let differentZone = !sameZone(schedule.timezone)
    return (
      <article class="schedule-row" data-state={schedule.state}>
        <div class="schedule-kind" title={kindLabels[schedule.kind]}>
          <Icon name={kindIcons[schedule.kind]} size={15} />
        </div>
        <div class="schedule-main">
          <div class="schedule-head">
            <span class="schedule-title">{scheduleTitle(schedule)}</span>
            {schedule.summary && schedule.expression && <code class="chip">{schedule.expression}</code>}
            {schedule.state === 'orphaned' && <span class="badge warn">Will not run</span>}
            {schedule.state === 'inactive' && <span class="badge">Inactive</span>}
            {!schedule.recurring && <span class="badge">Once</span>}
          </div>
          <div class="schedule-command" title={schedule.command}>
            {schedule.command || '(no command)'}
          </div>
          <div class="schedule-meta">
            <span>{kindLabels[schedule.kind]}</span>
            {schedule.name && <span class="schedule-name">{schedule.name}</span>}
            <a href={`/sandboxes/${encodeURIComponent(schedule.sandboxName || schedule.sandboxId)}`}>
              <Icon name="sandbox" size={12} />
              {schedule.sandboxName}
            </a>
            {href && (
              <a href={href}>
                <Icon name="message" size={12} />
                {schedule.sessionTitle || 'Claude session'}
              </a>
            )}
            {schedule.owner && schedule.kind !== 'claude' && <span>as {schedule.owner}</span>}
            {schedule.source && schedule.kind !== 'claude' && <span class="mono">{schedule.source}</span>}
            {schedule.expiresAt && <span>expires {timeUntil(schedule.expiresAt, now)}</span>}
          </div>
          {schedule.stateReason && (
            <div class="schedule-reason">
              <Icon name="alert" size={13} />
              {schedule.stateReason}
            </div>
          )}
        </div>
        <div class="schedule-times">
          <div>
            <span class="schedule-times-label">Next</span>
            {schedule.nextRunAt ? (
              <span title={dayAndTime(schedule.nextRunAt)}>
                {timeUntil(schedule.nextRunAt, now)}
                <small>
                  {dayAndTime(schedule.nextRunAt)}
                  {differentZone && schedule.timezone ? ` · ${clockTime(schedule.nextRunAt, schedule.timezone)} ${zoneName(schedule.timezone)} in the sandbox` : ''}
                </small>
              </span>
            ) : (
              <span class="muted">—</span>
            )}
          </div>
          <div>
            <span class="schedule-times-label">Last</span>
            {schedule.lastRunAt ? <span title={dayAndTime(schedule.lastRunAt)}>{timeAgo(schedule.lastRunAt, now)}</span> : <span class="muted">{schedule.kind === 'claude' || schedule.kind === 'timer' ? 'not yet' : 'unknown'}</span>}
          </div>
        </div>
      </article>
    )
  }
}

const cacheKey = 'bat-schedules'

interface ScanCache {
  scannedAt: number
  schedules: Schedule[]
}

function readCache(): ScanCache | null {
  try {
    let cached = JSON.parse(sessionStorage.getItem(cacheKey) ?? 'null') as ScanCache | null
    return cached && Array.isArray(cached.schedules) && typeof cached.scannedAt === 'number' ? cached : null
  } catch {
    return null
  }
}

function writeCache(cache: ScanCache) {
  try {
    sessionStorage.setItem(cacheKey, JSON.stringify(cache))
  } catch {}
}

export const SchedulesView = clientEntry(import.meta.url, function SchedulesView(handle: Handle<{ now: number }>) {
  let schedules: Schedule[] | null = null
  let scannedAt: number | null = null
  let error = ''
  let now = handle.props.now
  let range: Range = 'day'
  let refreshing = false

  async function load(signal?: AbortSignal) {
    refreshing = true
    handle.update()
    try {
      schedules = (await api<Schedule[]>('/api/v1/schedules', { signal })) ?? []
      scannedAt = Date.now()
      writeCache({ scannedAt, schedules })
      error = ''
    } catch (failure) {
      if (signal?.aborted) return
      error = errorMessage(failure)
    }
    refreshing = false
    now = Date.now()
    handle.update()
  }

  handle.queueTask(() => {
    now = Date.now()
    let cached = readCache()
    if (cached) {
      schedules = cached.schedules
      scannedAt = cached.scannedAt
    }
    pollWhileVisible(60_000, load, handle.signal)
  })

  return () => {
    let list = schedules ?? []
    let active = list.filter((schedule) => schedule.state === 'active')
    let orphaned = list.filter((schedule) => schedule.state === 'orphaned')
    let sandboxes = new Set(list.map((schedule) => schedule.sandboxId))
    let nextRun = active.map((schedule) => schedule.nextRunAt).filter((iso): iso is string => Boolean(iso)).sort()[0]
    let zones = [...new Set(list.map((schedule) => schedule.timezone).filter((zone): zone is string => Boolean(zone) && !sameZone(zone)))]

    return (
      <div class="page schedules-page">
        <div class="page-header">
          <div>
            <h1 class="page-title">Schedules</h1>
            <p class="page-subtitle">Work set to run later in your sandboxes: Claude’s cron jobs, crontab entries and systemd timers.</p>
          </div>
          <div class="row">
            {schedules !== null && <span class="hint">{refreshing ? 'Scanning sandboxes…' : scannedAt ? `Scanned ${timeAgo(new Date(scannedAt).toISOString(), now)}` : ''}</span>}
            <button type="button" class="btn" disabled={refreshing} mix={on('click', () => load())}>
              {refreshing ? <Spinner size={14} /> : <Icon name="restart" size={14} />}
              Refresh
            </button>
          </div>
        </div>

        {error && (
          <div class="callout warn schedules-callout">
            <Icon name="alert" />
            <span>{error}</span>
          </div>
        )}

        {schedules === null ? (
          !error && (
            <div class="card empty">
              <Spinner size={20} />
              <p>Looking for scheduled work in your running sandboxes…</p>
            </div>
          )
        ) : list.length === 0 ? (
          <div class="card empty">
            <div class="empty-icon">
              <Icon name="clock" size={24} />
            </div>
            <h2>Nothing scheduled</h2>
            <p>Ask Claude to do something on a schedule, like “every day at 1am, check for dependency updates”, and it shows up here. Crontab entries and systemd timers you add in a sandbox show up too.</p>
            <CodeBlock code={'bat schedules --all'} />
          </div>
        ) : (
          <>
            <div class="stat-tiles schedules-stats">
              <StatTile label="Active">
                {active.length}
                <span>in {sandboxes.size === 1 ? '1 sandbox' : `${sandboxes.size} sandboxes`}</span>
              </StatTile>
              <StatTile label="Next run">{nextRun ? timeUntil(nextRun, now) : '—'}</StatTile>
              <StatTile label="Will not run">{orphaned.length}</StatTile>
            </div>

            {orphaned.length > 0 && (
              <div class="callout warn schedules-callout">
                <Icon name="alert" />
                <span>
                  <strong>
                    {orphaned.length === 1 ? '1 Claude job will not run' : `${orphaned.length} Claude jobs will not run`}
                  </strong>{' '}
                  because the session that made {orphaned.length === 1 ? 'it' : 'them'} stopped. Claude’s cron jobs live only as long as their session. Open the session and ask Claude to schedule it again, or use crontab for work that must survive restarts.
                </span>
              </div>
            )}

            {zones.length > 0 && (
              <div class="callout schedules-callout">
                <Icon name="info" />
                <span>
                  Times are shown in your time zone ({zoneName(viewerZone)}). {zones.length === 1 ? 'A sandbox runs' : 'Sandboxes run'} on {zones.map(zoneName).join(', ')}, so a job Claude set for “1am” runs at 1am {zones.map(zoneName).join('/')} unless you said otherwise.
                </span>
              </div>
            )}

            <section class="card schedules-timeline-card">
              <div class="card-header">
                <span class="card-title">
                  <Icon name="activity" size={15} />
                  Timeline
                </span>
                <div
                  class="segmented"
                  role="tablist"
                  aria-label="Timeline range"
                  mix={on('keydown', (event) => {
                    let next = moveRovingFocus(event, '[role="tab"]')
                    let picked = ranges.find((item) => item.key === next?.dataset.range)
                    if (!picked) return
                    range = picked.key
                    handle.update()
                  })}
                >
                  {ranges.map((item) => (
                    <button
                      key={item.key}
                      type="button"
                      role="tab"
                      class="segmented-option"
                      id={`timeline-range-${item.key}`}
                      aria-controls="timeline-panel"
                      aria-selected={range === item.key ? 'true' : 'false'}
                      tabIndex={range === item.key ? 0 : -1}
                      data-range={item.key}
                      mix={on('click', () => {
                        range = item.key
                        handle.update()
                      })}
                    >
                      {item.label}
                    </button>
                  ))}
                </div>
              </div>
              <div class="card-body" role="tabpanel" id="timeline-panel" aria-labelledby={`timeline-range-${range}`}>
                <Timeline schedules={list} now={now} range={range} />
              </div>
            </section>

            <section class="card schedule-list">
              {list.map((schedule) => (
                <ScheduleRow key={schedule.id} schedule={schedule} now={now} />
              ))}
            </section>
          </>
        )}
      </div>
    )
  }
})
