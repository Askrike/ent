import { clientEntry, navigate, on } from 'remix/component'
import type { Handle, RemixNode } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { subscribe, upsert } from './live.ts'
import { every, pollWhileVisible } from './poll.ts'
import { NewRoutineDialog, RunPill, When, rememberWebhookUrls } from './routine-parts.tsx'
import { activeRun, describeWhen, describeWhere, finishedBadly, formatInstant, lowerFirst, routineHref, routineLabel, upperFirst, zoneLabel } from './routine-format.ts'
import { dismissErrorToasts, toast } from './toast.ts'
import type { Routine, RoutinesHealth, Run } from './types.ts'
import { ConfirmDialog, MoreMenu, Spinner, Switch, slowAfterMs } from './ui.tsx'

function statusRank(routine: Routine) {
  return routine.status === 'active' || routine.status === 'suggested' ? 0 : routine.status === 'paused' ? 1 : 2
}

function sortedBy(rank: (routine: Routine) => number) {
  return (a: Routine, b: Routine) => rank(a) - rank(b) || routineLabel(a).localeCompare(routineLabel(b))
}

export function needsAttention(routine: Routine) {
  return routine.status !== 'suggested' && (finishedBadly(routine.lastRun) || (routine.status === 'paused' && Boolean(routine.statusReason)))
}

export async function setRoutineStatus(routine: Routine, status: 'active' | 'paused') {
  return api<Routine>(`/api/v1/routines/${encodeURIComponent(routine.id)}`, { method: 'PATCH', body: { status } })
}

function schedulerTrouble(health: RoutinesHealth | null) {
  if (!health) return null
  if (!health.running) return 'The scheduler is stopped, so no routine runs until it is back.'
  if ((health.stuck?.length ?? 0) > 0) return `${health.stuck!.length === 1 ? 'One trigger is' : `${health.stuck!.length} triggers are`} stuck and did not fire on time.`
  if (health.lagSeconds > 300) return 'The scheduler is running late, so runs may start a few minutes after their time.'
  return null
}

function LastRun(handle: Handle<{ routine: Routine; now: number; zone: string; reminder?: boolean }>) {
  return () => {
    let { routine, now, zone, reminder } = handle.props
    let last = routine.lastRun
    if (!last) return reminder ? null : <span class="faint">Never run</span>
    let at = last.finishedAt ?? last.startedAt ?? last.scheduledFor ?? last.createdAt
    return (
      <span class="routine-last" title={formatInstant(at, zone)}>
        <RunPill status={last.status} />
        <span class="faint">{timeAgo(at, now)}</span>
      </span>
    )
  }
}

function NextRun(handle: Handle<{ routine: Routine; now: number; zone: string }>) {
  return () => {
    let { routine, now, zone } = handle.props
    if (routine.status === 'done') return <span class="faint">Done</span>
    if (routine.status === 'expired') return <span class="faint">Ended</span>
    if (routine.status !== 'active') return <span class="faint">—</span>
    if (routine.nextFireAt) return <When iso={routine.nextFireAt} zone={zone} now={now} prefix="Next " />
    if (routine.triggers?.some((trigger) => trigger.kind === 'github')) return <span>Runs on GitHub events</span>
    if (routine.triggers?.some((trigger) => trigger.kind === 'webhook')) return <span>Runs when called</span>
    let triggers = routine.triggers ?? []
    if (triggers.length > 0 && triggers.every((trigger) => trigger.kind === 'once' && trigger.lastFireAt)) return <span class="faint">No more runs</span>
    return <span class="faint">Run by hand</span>
  }
}

function isReminder(routine: Routine) {
  let triggers = routine.triggers ?? []
  return triggers.length > 0 && triggers.every((trigger) => trigger.kind === 'once')
}

function isFinished(routine: Routine) {
  return routine.status === 'done' || routine.status === 'expired'
}

function reminderTime(routine: Routine) {
  let at = routine.nextFireAt ?? routine.triggers?.find((trigger) => trigger.at)?.at ?? routine.lastRun?.createdAt
  return at ? Date.parse(at) : 0
}

function routineGroups(listed: Routine[], rank: (routine: Routine) => number) {
  let reminders = listed.filter(isReminder)
  let recurring = listed.filter((routine) => !isReminder(routine))
  let upcoming = reminders.filter((routine) => !isFinished(routine)).sort((a, b) => rank(a) - rank(b) || reminderTime(a) - reminderTime(b))
  let finished = reminders.filter(isFinished).sort((a, b) => reminderTime(b) - reminderTime(a))
  let titled = upcoming.length > 0 && recurring.length > 0
  return [
    { key: 'routines', label: 'Routines', routines: recurring, titled, folded: false },
    { key: 'reminders', label: 'Reminders', routines: upcoming, titled, folded: false },
    { key: 'finished', label: finished.length === 1 ? '1 finished reminder' : `${finished.length} finished reminders`, routines: finished, titled: true, folded: true },
  ].filter((group) => group.routines.length > 0)
}

function RoutineGroup(handle: Handle<{ label: string; titled: boolean; folded: boolean; children?: RemixNode }>) {
  return () => {
    let { label, titled, folded, children } = handle.props
    if (folded) {
      return (
        <details class="routine-group routine-group-folded">
          <summary class="section-head">
            <Icon name="chevronRight" size={13} />
            <span class="section-label">{label}</span>
          </summary>
          {children}
        </details>
      )
    }
    return (
      <section class="routine-group" aria-label={label}>
        {titled && (
          <div class="section-head">
            <h2 class="section-label">{label}</h2>
          </div>
        )}
        {children}
      </section>
    )
  }
}

export const RoutinesView = clientEntry(
  import.meta.url,
  function RoutinesView(handle: Handle<{ routines: Routine[]; health: RoutinesHealth | null; zone: string; currentUser: string; now: number }>) {
    let settledRanks = new Map<string, number>()
    let rankOf = (routine: Routine) => {
      if (!settledRanks.has(routine.id)) settledRanks.set(routine.id, statusRank(routine))
      return settledRanks.get(routine.id)!
    }
    let byLabel = sortedBy(rankOf)
    let routines = [...handle.props.routines].sort(byLabel)
    let health = handle.props.health
    let now = handle.props.now
    let newOpen = false
    let confirmStop = false
    let automationBusy = false
    let busy = new Set<string>()
    let pending = new Set<string>()
    let toggling = new Set<string>()

    async function reload() {
      try {
        let loaded = (await api<Routine[]>('/api/v1/routines')) ?? []
        settledRanks.clear()
        routines = loaded.sort(byLabel)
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
        if (event.type === 'routine') routines = upsert(routines, event.routine, byLabel)
        else if (event.type === 'routine.deleted') routines = routines.filter((routine) => routine.id !== event.deleted)
        else if (event.type === 'run') {
          let run = event.run
          routines = routines.map((routine) =>
            routine.id === run.routineId && (!routine.lastRun || routine.lastRun.id === run.id || (Date.parse(run.createdAt) >= Date.parse(routine.lastRun.createdAt) && (run.status !== 'skipped' || routine.lastRun.status === 'skipped')))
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
      every(15_000, handle.signal, () => {
        now = Date.now()
        handle.update()
      })
    })

    async function withBusy(routine: Routine, failure: string, work: () => Promise<void>) {
      if (pending.has(routine.id)) return
      pending.add(routine.id)
      let slowTimer = setTimeout(() => {
        busy.add(routine.id)
        handle.update()
      }, slowAfterMs)
      try {
        await work()
      } catch (caught) {
        toast.error(failure, errorMessage(caught))
      }
      clearTimeout(slowTimer)
      pending.delete(routine.id)
      busy.delete(routine.id)
      handle.update()
    }

    async function toggle(routine: Routine, enabled: boolean) {
      if (toggling.has(routine.id)) return
      let status: Routine['status'] = enabled ? 'active' : 'paused'
      toggling.add(routine.id)
      routines = routines.map((candidate) => (candidate.id === routine.id ? { ...candidate, status } : candidate))
      handle.update()
      try {
        let updated = await setRoutineStatus(routine, enabled ? 'active' : 'paused')
        routines = upsert(routines, { ...routine, ...updated }, byLabel)
        dismissErrorToasts(`Could not pause ${routineLabel(routine)}`, `Could not resume ${routineLabel(routine)}`)
      } catch (caught) {
        routines = routines.map((candidate) => (candidate.id === routine.id ? { ...candidate, status: routine.status } : candidate))
        toast.error(`Could not ${enabled ? 'resume' : 'pause'} ${routineLabel(routine)}`, errorMessage(caught))
      }
      toggling.delete(routine.id)
      handle.update()
    }

    function addSuggestion(routine: Routine) {
      return withBusy(routine, `Could not add ${routineLabel(routine)}`, async () => {
        let updated = await setRoutineStatus(routine, 'active')
        routines = upsert(routines, { ...routine, ...updated }, byLabel)
        toast.success(`Added ${routineLabel(routine)}`, 'It runs on its schedule from now on.')
      })
    }

    function dismiss(routine: Routine) {
      return withBusy(routine, `Could not dismiss ${routineLabel(routine)}`, async () => {
        await api(`/api/v1/routines/${encodeURIComponent(routine.id)}`, { method: 'DELETE' })
        routines = routines.filter((candidate) => candidate.id !== routine.id)
      })
    }

    function runNow(routine: Routine) {
      if (activeRun(routine.lastRun)) return
      return withBusy(routine, `Could not run ${routineLabel(routine)}`, async () => {
        let run = await api<Run>(`/api/v1/routines/${encodeURIComponent(routine.id)}/run`, { method: 'POST' })
        let seen = routines.find((known) => known.id === routine.id)?.lastRun
        if (run.status === 'skipped') toast.info(`Skipped: ${run.reason || 'a run is still going'}`)
        else if (seen?.id === run.id && seen.status === 'failed') toast.error(`Could not run ${routineLabel(routine)}`, upperFirst(seen.reason ?? ''), { href: routineHref(routine), label: 'View runs' })
        else toast.success(`Started ${routineLabel(routine)}`, undefined, { href: routineHref(routine), label: 'View runs' })
      })
    }

    async function automation(action: 'pause' | 'resume' | 'stop') {
      automationBusy = true
      handle.update()
      try {
        await api(`/api/v1/automation/${action}`, { method: 'POST' })
        toast.success(
          action === 'pause' ? 'All routines paused' : action === 'resume' ? 'Routines resumed' : 'Every routine run stopped',
          action === 'pause'
            ? 'Runs that come due are recorded as skipped until you resume.'
            : action === 'resume'
              ? 'Routines run again from their next time.'
              : 'Runs were cancelled and their turns interrupted. Your own sessions were left alone.',
        )
        await loadHealth()
        await reload()
      } catch (caught) {
        toast.error('Could not change routines', errorMessage(caught))
      }
      automationBusy = false
      handle.update()
    }

    function openNew() {
      newOpen = true
      handle.update()
    }

    function askStop() {
      confirmStop = true
      handle.update()
    }

    return () => {
      let { zone } = handle.props
      let suggested = routines.filter((routine) => routine.status === 'suggested')
      let listed = routines.filter((routine) => routine.status !== 'suggested')
      let running = listed.filter((routine) => activeRun(routine.lastRun)).length
      let paused = Boolean(health?.automationPaused)
      let trouble = schedulerTrouble(health)
      return (
        <div class="page page-narrow routines-page">
          <div class="page-header routines-header">
            <div>
              <h1 class="page-title">Routines</h1>
              <p class="page-subtitle">Things Claude does on its own: on a schedule, on a GitHub push, or when a link is called.</p>
            </div>
            <div class="row routines-actions">
              <MoreMenu
                label="More routine actions"
                items={[
                  paused
                    ? { label: 'Resume all routines', icon: 'play', disabled: automationBusy, onSelect: () => automation('resume') }
                    : { label: 'Pause all routines', icon: 'pause', disabled: automationBusy, onSelect: () => automation('pause') },
                  { label: 'Stop every run now', icon: 'stop', tone: 'danger', disabled: automationBusy, onSelect: askStop },
                ]}
              />
              <button type="button" class="btn btn-primary" mix={on('click', openNew)}>
                <Icon name="plus" size={15} />
                New routine
              </button>
            </div>
          </div>

          <p class="routines-running" aria-live="polite">
            {running > 0 && (
              <>
                <span class="live-dot" />
                {running === 1 ? '1 routine run in progress' : `${running} routine runs in progress`}
                <button type="button" class="btn btn-sm btn-ghost" disabled={automationBusy} mix={on('click', askStop)}>
                  <Icon name="stop" size={12} />
                  Stop
                </button>
              </>
            )}
          </p>

          {paused && (
            <div class="callout warn routines-paused">
              <Icon name="pause" />
              <span>
                <strong>All routines are paused.</strong> Each run that comes due is recorded as skipped until you resume.
              </span>
              <button type="button" class="btn btn-sm" disabled={automationBusy} mix={on('click', () => automation('resume'))}>
                {automationBusy ? <Spinner size={12} /> : <Icon name="play" size={12} />}
                Resume
              </button>
            </div>
          )}

          {trouble && !paused && (
            <div class="callout warn routines-paused" role="status">
              <Icon name="alert" />
              <span>{trouble}</span>
            </div>
          )}


          {suggested.length > 0 && (
            <ul class="card routine-list routines-suggested" aria-label="Suggested by Claude">
              {suggested.map((routine) => (
                <li key={routine.id} class="routine-row">
                  <div class="routine-row-main">
                    <div class="routine-row-title">
                      <a class="name" href={routineHref(routine)}>
                        {routineLabel(routine)}
                      </a>
                      <span class="badge accent">Suggested by Claude</span>
                    </div>
                    <div class="routine-row-sub">
                      {describeWhen(routine, zone, now)} · {describeWhere(routine)}
                      {routine.createdIn && (
                        <>
                          {' · from '}
                          <a class="link" href={`/sandboxes/${encodeURIComponent(routine.createdIn.sandboxName)}/sessions/${encodeURIComponent(routine.createdIn.claudeId)}`}>
                            {routine.createdIn.title ? `“${routine.createdIn.title}”` : 'a session'}
                          </a>
                        </>
                      )}
                    </div>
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
          )}

          {listed.length === 0 && suggested.length === 0 ? (
            <div class="card empty">
              <div class="empty-icon">
                <Icon name="repeat" size={24} />
              </div>
              <h2>No routines yet</h2>
              <p>A routine gives Claude something to do on a schedule, once at a set time, on each push or pull request in a GitHub repository, or each time a link is called.</p>
              <button type="button" class="btn btn-primary" mix={on('click', openNew)}>
                <Icon name="plus" size={15} />
                New routine
              </button>
              <p class="hint">You can also just tell Claude in any session, like “every weekday at 9, check CI and tell me what broke”.</p>
            </div>
          ) : (
            <>
              {routineGroups(listed, rankOf).map((group) => (
                <RoutineGroup key={group.key} label={group.label} titled={group.titled} folded={group.folded}>
                  <ul class="card routine-list">
                    {group.routines.map((routine) => {
                      let reminder = group.key !== 'routines'
                      let finished = routine.status === 'done' || routine.status === 'expired'
                      let enabled = routine.status === 'active'
                      let label = routineLabel(routine)
                      return (
                        <li key={routine.id} class="routine-row" data-off={enabled ? undefined : ''}>
                          <div class="routine-row-main">
                            <div class="routine-row-title">
                              <a class="name" href={routineHref(routine)} data-rmx-prefetch="intent">
                                {label}
                              </a>
                              {routine.status === 'paused' && (
                                <span class="badge" title={routine.statusReason || undefined}>
                                  Paused
                                </span>
                              )}
                              {needsAttention(routine) && <span class="badge warn">Needs a look</span>}
                              {routine.owner && routine.owner !== handle.props.currentUser && (
                                <span class="owner-label">
                                  <Icon name="user" size={11} />
                                  {routine.owner}
                                </span>
                              )}
                            </div>
                            <div class="routine-row-sub truncate" title={routine.prompt}>
                              {describeWhen(routine, zone, now)} · {lowerFirst(describeWhere(routine))}
                            </div>
                            <div class="routine-row-compact">
                              <NextRun routine={routine} now={now} zone={zone} />
                              <LastRun routine={routine} now={now} zone={zone} reminder={reminder} />
                            </div>
                          </div>
                          <div class="routine-row-times">
                            <span class="routine-next">
                              <NextRun routine={routine} now={now} zone={zone} />
                            </span>
                            <LastRun routine={routine} now={now} zone={zone} reminder={reminder} />
                          </div>
                          <div class="routine-row-toggle">
                            {!finished && !reminder && (
                              <button
                                type="button"
                                class="btn btn-sm btn-ghost routine-run-btn"
                                aria-disabled={busy.has(routine.id) || activeRun(routine.lastRun) ? 'true' : undefined}
                                aria-label={`Run ${label} now`}
                                mix={on('click', () => runNow(routine))}
                              >
                                <Icon name="play" size={12} />
                                Run now
                              </button>
                            )}
                            {!finished && (
                              <Switch
                                checked={enabled}
                                label={`${enabled ? 'Pause' : 'Resume'} ${label}`}
                                onChange={(enabled) => toggle(routine, enabled)}
                              />
                            )}
                          </div>
                        </li>
                      )

                    })}
                  </ul>
                </RoutineGroup>
              ))}
            </>
          )}

          {(listed.length > 0 || suggested.length > 0) && (
            <div class="routines-footer hint">
              <p>
                Times are in {zoneLabel(zone)}.{' '}
                <a class="link" href="/settings#timezone">
                  Change
                </a>
              </p>
              <p>You can also just tell Claude in any session, like “every weekday at 9, check CI and tell me what broke”.</p>
            </div>
          )}

          <NewRoutineDialog
            open={newOpen}
            zone={zone}
            onClose={() => {
              newOpen = false
              handle.update()
            }}
            onCreated={(routine) => {
              rememberWebhookUrls(routine)
              navigate(routineHref(routine), { history: 'replace' })
            }}
          />
          <ConfirmDialog
            open={confirmStop}
            title="Stop every routine run?"
            body="All routines are paused, every turn a routine started is interrupted, waiting routine messages are cancelled, and sandboxes that runs created are stopped. Sessions you started yourself are left alone."
            confirmLabel="Stop every run"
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
