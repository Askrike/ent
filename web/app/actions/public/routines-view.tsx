import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { formatDuration, timeAgo, timeUntil } from './format.ts'
import { Icon } from './icons.tsx'
import { subscribe, upsert } from './live.ts'
import { pollWhileVisible } from './poll.ts'
import { NewRoutineDialog, RunPill, When, rememberWebhookUrls, triggerIcons } from './routine-parts.tsx'
import { describeWhen, describeWhere, finishedBadly, formatInstant, routineHref, zoneName } from './routine-format.ts'
import { toast } from './toast.ts'
import type { Routine, RoutinesHealth } from './types.ts'
import { ConfirmDialog, Spinner, StatTile, Switch } from './ui.tsx'

function byName(a: Routine, b: Routine) {
  return a.name.localeCompare(b.name)
}

function nextOf(routines: Routine[]) {
  let times = routines
    .filter((routine) => routine.status === 'active' && routine.nextFireAt)
    .map((routine) => Date.parse(routine.nextFireAt!))
    .filter((time) => !Number.isNaN(time))
  return times.length ? new Date(Math.min(...times)).toISOString() : undefined
}

export function needsAttention(routine: Routine) {
  return routine.status !== 'suggested' && (finishedBadly(routine.lastRun) || (routine.status === 'paused' && Boolean(routine.statusReason)))
}

export async function setRoutineStatus(routine: Routine, status: 'active' | 'paused') {
  return api<Routine>(`/api/v1/routines/${encodeURIComponent(routine.id)}`, { method: 'PATCH', body: { status } })
}

function HealthLine(handle: Handle<{ health: RoutinesHealth | null; now: number }>) {
  return () => {
    let { health, now } = handle.props
    if (!health) {
      return (
        <p class="routines-health" data-state="unknown">
          <span class="live-dot" />
          Scheduler status unavailable
        </p>
      )
    }
    let tick = health.lastTick ? Math.max(0, Math.round((now - Date.parse(health.lastTick)) / 1000)) : null
    let state = health.automationPaused ? 'paused' : !health.running || (health.stuck?.length ?? 0) > 0 ? 'trouble' : 'live'
    return (
      <p class="routines-health" data-state={state}>
        <span class="live-dot" />
        {health.automationPaused ? 'All automation paused' : health.running ? 'Scheduler running' : 'Scheduler stopped'}
        {tick !== null && <span title={health.lastTick}> · last tick {tick < 60 ? `${tick} s` : formatDuration(tick)} ago</span>}
        <span>
          {' · '}
          {health.jobsReady === 1 ? '1 job waiting' : `${health.jobsReady} jobs waiting`}
        </span>
        {(health.stuck?.length ?? 0) > 0 && <span class="warn-text"> · {health.stuck!.length} stuck</span>}
      </p>
    )
  }
}

function LastRun(handle: Handle<{ routine: Routine; now: number; zone: string }>) {
  return () => {
    let { routine, now, zone } = handle.props
    let last = routine.lastRun
    if (!last) return <span class="faint">Never run</span>
    let at = last.finishedAt ?? last.startedAt ?? last.scheduledFor ?? last.createdAt
    return (
      <span class="routine-last" title={formatInstant(at, zone)}>
        <span class="faint">last</span>
        <RunPill status={last.status} />
        <span class="faint">{timeAgo(at, now)}</span>
      </span>
    )
  }
}

export const RoutinesView = clientEntry(
  import.meta.url,
  function RoutinesView(handle: Handle<{ routines: Routine[]; health: RoutinesHealth | null; zone: string; currentUser: string; now: number }>) {
    let routines = [...handle.props.routines].sort(byName)
    let health = handle.props.health
    let now = handle.props.now
    let newOpen = false
    let confirmStop = false
    let automationBusy = false
    let busy = new Set<string>()

    async function reload() {
      try {
        routines = ((await api<Routine[]>('/api/v1/routines')) ?? []).sort(byName)
        handle.update()
      } catch {}
    }

    async function loadHealth(signal?: AbortSignal) {
      try {
        health = await api<RoutinesHealth>('/api/v1/routines/health', { signal })
      } catch {}
      now = Date.now()
      handle.update()
    }

    handle.queueTask(() => {
      now = Date.now()
      subscribe((event) => {
        if (event.type === 'routine') routines = upsert(routines, event.routine, byName)
        else if (event.type === 'routine.deleted') routines = routines.filter((routine) => routine.id !== event.deleted)
        else if (event.type === 'run') {
          let run = event.run
          routines = routines.map((routine) =>
            routine.id === run.routineId && (!routine.lastRun || routine.lastRun.id === run.id || Date.parse(run.createdAt) >= Date.parse(routine.lastRun.createdAt))
              ? { ...routine, lastRun: run }
              : routine,
          )
        } else if (event.type === 'resync') {
          reload()
          loadHealth()
          return
        } else return
        now = Date.now()
        handle.update()
      }, handle.signal)
      pollWhileVisible(15_000, loadHealth, handle.signal, { immediate: false })
      let timer = setInterval(() => {
        now = Date.now()
        handle.update()
      }, 5_000)
      handle.signal.addEventListener('abort', () => clearInterval(timer))
    })

    async function toggle(routine: Routine, enabled: boolean) {
      busy.add(routine.id)
      handle.update()
      try {
        let updated = await setRoutineStatus(routine, enabled ? 'active' : 'paused')
        routines = upsert(routines, { ...routine, ...updated }, byName)
      } catch (caught) {
        toast.error(`Could not ${enabled ? 'resume' : 'pause'} ${routine.name}`, errorMessage(caught))
      }
      busy.delete(routine.id)
      handle.update()
    }

    async function addSuggestion(routine: Routine) {
      busy.add(routine.id)
      handle.update()
      try {
        let updated = await setRoutineStatus(routine, 'active')
        routines = upsert(routines, { ...routine, ...updated }, byName)
        toast.success(`Added ${routine.name}`, 'It runs on its schedule from now on.')
      } catch (caught) {
        toast.error(`Could not add ${routine.name}`, errorMessage(caught))
      }
      busy.delete(routine.id)
      handle.update()
    }

    async function dismiss(routine: Routine) {
      busy.add(routine.id)
      handle.update()
      try {
        await api(`/api/v1/routines/${encodeURIComponent(routine.id)}`, { method: 'DELETE' })
        routines = routines.filter((candidate) => candidate.id !== routine.id)
      } catch (caught) {
        toast.error(`Could not dismiss ${routine.name}`, errorMessage(caught))
      }
      busy.delete(routine.id)
      handle.update()
    }

    async function automation(action: 'pause' | 'resume' | 'stop') {
      automationBusy = true
      handle.update()
      try {
        await api(`/api/v1/automation/${action}`, { method: 'POST' })
        toast.success(
          action === 'pause' ? 'All automation paused' : action === 'resume' ? 'Automation resumed' : 'Everything stopped',
          action === 'pause'
            ? 'Runs that come due are recorded as skipped until you resume.'
            : action === 'resume'
              ? 'Routines run again from their next time.'
              : 'Runs were cancelled and their turns interrupted. Your own sessions were left alone.',
        )
        await loadHealth()
        await reload()
      } catch (caught) {
        toast.error('Could not change automation', errorMessage(caught))
      }
      automationBusy = false
      handle.update()
    }

    function openNew() {
      newOpen = true
      handle.update()
    }

    return () => {
      let { zone } = handle.props
      let suggested = routines.filter((routine) => routine.status === 'suggested')
      let listed = routines.filter((routine) => routine.status !== 'suggested')
      let active = listed.filter((routine) => routine.status === 'active')
      let attention = listed.filter(needsAttention).length
      let next = nextOf(routines)
      let paused = Boolean(health?.automationPaused)
      return (
        <div class="page routines-page">
          <div class="page-header routines-header">
            <div>
              <h1 class="page-title">Routines</h1>
              <p class="page-subtitle">Work båt runs for you on a schedule or when something happens.</p>
              <HealthLine health={health} now={now} />
            </div>
            <div class="row routines-actions">
              {paused ? (
                <button type="button" class="btn" disabled={automationBusy} mix={on('click', () => automation('resume'))}>
                  {automationBusy ? <Spinner /> : <Icon name="play" size={14} />}
                  Resume
                </button>
              ) : (
                <button type="button" class="btn" disabled={automationBusy} mix={on('click', () => automation('pause'))}>
                  {automationBusy ? <Spinner /> : <Icon name="pause" size={14} />}
                  Pause all
                </button>
              )}
              <button
                type="button"
                class="btn btn-danger"
                aria-label="Stop everything"
                disabled={automationBusy}
                mix={on('click', () => {
                  confirmStop = true
                  handle.update()
                })}
              >
                <Icon name="stop" size={14} />
                <span class="hide-sm">Stop everything</span>
              </button>
              <button type="button" class="btn btn-primary" mix={on('click', openNew)}>
                <Icon name="plus" size={15} />
                New routine
              </button>
            </div>
          </div>

          {paused && (
            <div class="callout warn routines-paused">
              <Icon name="pause" />
              <span>
                <strong>All automation is paused.</strong> Routines keep their schedule, and every run that comes due is recorded as skipped until you resume.
              </span>
            </div>
          )}

          {routines.length > 0 && (
            <div class="stat-tiles routines-stats">
              <StatTile label="Active">{active.length}</StatTile>
              <StatTile label="Next run">
                {next ? (
                  <time dateTime={next} title={formatInstant(next, zone)}>
                    {timeUntil(next, now)}
                  </time>
                ) : (
                  '—'
                )}
              </StatTile>
              <StatTile label="Runs today">{health?.runsToday ?? listed.reduce((sum, routine) => sum + (routine.runsToday ?? 0), 0)}</StatTile>
              <StatTile label="Needs attention">
                <span class={attention > 0 ? 'stat-number warn-text' : 'stat-number'}>{attention}</span>
              </StatTile>
            </div>
          )}

          {suggested.length > 0 && (
            <section class="card routines-suggested" aria-labelledby="suggested-title">
              <div class="card-header">
                <h2 class="card-title" id="suggested-title">
                  <Icon name="sparkles" size={15} />
                  Suggested by Claude
                </h2>
                <span class="hint">Nothing runs until you add it</span>
              </div>
              <ul class="routine-list">
                {suggested.map((routine) => (
                  <li key={routine.id} class="routine-row">
                    <span class="routine-row-icon">
                      <Icon name={triggerIcons[routine.triggers?.[0]?.kind ?? 'cron']} size={14} />
                    </span>
                    <div class="routine-row-main">
                      <div class="routine-row-title">
                        <a class="name mono" href={routineHref(routine)}>
                          {routine.name}
                        </a>
                        <span class="routine-chip">{describeWhen(routine, zone, now)}</span>
                        <span class="routine-chip">{describeWhere(routine)}</span>
                      </div>
                      <div class="routine-row-prompt truncate" title={routine.prompt}>
                        {routine.prompt}
                      </div>
                      {routine.createdIn && (
                        <div class="sub">
                          From{' '}
                          <a class="link" href={`/sandboxes/${encodeURIComponent(routine.createdIn.sandboxName)}/sessions/${encodeURIComponent(routine.createdIn.claudeId)}`}>
                            {routine.createdIn.title || 'a session'}
                          </a>{' '}
                          in {routine.createdIn.sandboxName}
                        </div>
                      )}
                    </div>
                    <div class="row routine-row-actions">
                      <button type="button" class="btn btn-sm" disabled={busy.has(routine.id)} mix={on('click', () => dismiss(routine))}>
                        Dismiss
                      </button>
                      <button type="button" class="btn btn-sm btn-primary" disabled={busy.has(routine.id)} mix={on('click', () => addSuggestion(routine))}>
                        {busy.has(routine.id) ? <Spinner size={13} /> : <Icon name="plus" size={13} />}
                        Add
                      </button>
                    </div>
                  </li>
                ))}
              </ul>
            </section>
          )}

          {listed.length === 0 && suggested.length === 0 ? (
            <div class="card empty">
              <div class="empty-icon">
                <Icon name="repeat" size={24} />
              </div>
              <h2>No routines yet</h2>
              <p>A routine sends Claude a prompt on a schedule, once at a set time, or when a webhook is called, in a session you pick or a fresh one.</p>
              <button type="button" class="btn btn-primary" mix={on('click', openNew)}>
                <Icon name="plus" size={15} />
                New routine
              </button>
              <p class="hint">You can also ask Claude in any session, like “check CI at 4pm and merge if it’s green”.</p>
            </div>
          ) : (
            listed.length > 0 && (
              <section class="card" aria-labelledby="routines-title">
                <div class="card-header">
                  <h2 class="card-title" id="routines-title">
                    All routines
                  </h2>
                  <span class="hint" title={zone}>
                    Times in {zone} ({zoneName(zone)})
                  </span>
                </div>
                <ul class="routine-list">
                  {listed.map((routine) => {
                    let finished = routine.status === 'done' || routine.status === 'expired'
                    let enabled = routine.status === 'active'
                    return (
                      <li key={routine.id} class="routine-row" data-off={enabled ? undefined : ''}>
                        <span class="routine-row-icon">
                          <Icon name={triggerIcons[routine.triggers?.[0]?.kind ?? 'cron']} size={14} />
                        </span>
                        <div class="routine-row-main">
                          <div class="routine-row-title">
                            <a class="name mono" href={routineHref(routine)} data-rmx-prefetch="intent">
                              {routine.name}
                            </a>
                            {routine.status === 'paused' && <span class="badge">{routine.statusReason ? 'Paused · ' + routine.statusReason : 'Paused'}</span>}
                            {finished && <span class="badge">{routine.status === 'done' ? 'Done' : 'Expired'}</span>}
                            <span class="routine-chip">{describeWhen(routine, zone, now)}</span>
                            <span class="routine-chip">{describeWhere(routine)}</span>
                            {routine.owner && routine.owner !== handle.props.currentUser && (
                              <span class="owner-label">
                                <Icon name="user" size={11} />
                                {routine.owner}
                              </span>
                            )}
                          </div>
                          <div class="routine-row-prompt truncate" title={routine.prompt}>
                            {routine.prompt}
                          </div>
                          <div class="routine-row-compact">
                            <LastRun routine={routine} now={now} zone={zone} />
                          </div>
                        </div>
                        <div class="routine-row-times">
                          <span class="routine-next">
                            {enabled && routine.nextFireAt ? (
                              <When iso={routine.nextFireAt} zone={zone} now={now} />
                            ) : enabled && routine.triggers?.some((trigger) => trigger.kind === 'webhook') ? (
                              'on event'
                            ) : (
                              <span class="faint">—</span>
                            )}
                          </span>
                          <LastRun routine={routine} now={now} zone={zone} />
                        </div>
                        <div class="routine-row-toggle">
                          <Switch
                            checked={enabled}
                            label={`${enabled ? 'Pause' : 'Resume'} ${routine.name}`}
                            disabled={busy.has(routine.id) || finished}
                            onChange={(enabled) => toggle(routine, enabled)}
                          />
                        </div>
                      </li>
                    )
                  })}
                </ul>
              </section>
            )
          )}

          <NewRoutineDialog
            open={newOpen}
            zone={zone}
            onClose={() => {
              newOpen = false
              handle.update()
            }}
            onCreated={(routine) => {
              newOpen = false
              rememberWebhookUrls(routine)
              routines = upsert(routines, routine, byName)
              handle.update()
              location.assign(routineHref(routine))
            }}
          />
          <ConfirmDialog
            open={confirmStop}
            title="Stop everything?"
            body="All automation is paused, every turn a routine started is interrupted, pending routine messages are cancelled, and sandboxes that runs created are stopped. Sessions you started yourself are left alone."
            confirmLabel="Stop everything"
            confirmIcon="stop"
            onClose={() => {
              confirmStop = false
              handle.update()
            }}
            onConfirm={async () => {
              confirmStop = false
              await automation('stop')
            }}
          />
        </div>
      )
    }
  },
)
