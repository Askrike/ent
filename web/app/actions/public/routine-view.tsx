import { clientEntry, navigate, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { ApiError, api, errorMessage, failureMessage } from './api.ts'
import { timeUntil } from './format.ts'
import { Icon } from './icons.tsx'
import { guardUnsavedChanges } from './leave-guard.ts'
import { subscribe, upsert } from './live.ts'
import { announceRunStart, noticeRunUpdate } from './run-start.ts'
import { every, pollWhileVisible } from './poll.ts'
import { copyDraft, draftFromRoutine, draftProblem, draftToInput, type RoutineDraft } from './routine-draft.ts'
import {
  activeRun,
  attemptLabel,
  describeWhen,
  describeWhere,
  formatInstant,
  formatWhen,
  githubWorkflow,
  routineHref,
  routineLabel,
  routineSecretName,
  signingSecretName,
  runDuration,
  runSessionHref,
  tokenSecretName,
  webhookCurl,
  upperFirst,
  zoneLabel,
  foldSkippedRuns,
} from './routine-format.ts'
import { NewRoutineDialog, RoutineForm, RunPill, When, rememberWebhookUrls, takeWebhookUrl } from './routine-parts.tsx'
import { parseMarkdown } from './markdown.ts'
import { Markdown } from './session-markdown.tsx'
import { dismissErrorToasts, toast } from './toast.ts'
import type { Routine, RoutineTrigger, Run } from './types.ts'
import { CodeBlock, ConfirmDialog, CopyButton, ErrorText, MoreMenu, Spinner, Switch, slowAfterMs } from './ui.tsx'

const historyLimit = 20

function newestFirst(a: Run, b: Run) {
  return Date.parse(b.scheduledFor ?? b.createdAt) - Date.parse(a.scheduledFor ?? a.createdAt)
}

function retryable(run: Run) {
  return run.status === 'failed' || run.status === 'missed' || run.status === 'cancelled' || run.status === 'expired'
}

function RunRow(handle: Handle<{ run: Run; alsoSkipped?: number; zone: string; now: number; busy: boolean; ownSandbox?: string; onCancel: () => void; onRetry: () => void }>) {
  handle.queueTask(() => {
    every(1000, handle.signal, () => {
      if (activeRun(handle.props.run) && handle.props.run.startedAt) handle.update()
    })
  })
  let startingSince: number | null = null
  function startingNoteDue(run: Run) {
    if (run.status !== 'starting') {
      startingSince = null
      return true
    }
    if (startingSince === null) {
      startingSince = Date.now()
      let timer = setTimeout(() => handle.update(), slowAfterMs)
      handle.signal.addEventListener('abort', () => clearTimeout(timer))
    }
    return Date.now() - startingSince >= slowAfterMs
  }
  return () => {
    let { run, alsoSkipped, zone, now, busy, ownSandbox, onCancel, onRetry } = handle.props
    if (activeRun(run)) now = Math.max(now, Date.now())
    let link = runSessionHref(run)
    let at = run.scheduledFor ?? run.createdAt
    let duration = runDuration(run, now)
    let attempt = attemptLabel(run)
    let number = run.attempt ?? 1
    let note = activeRun(run) ? (startingNoteDue(run) ? upperFirst(run.stateDetail ?? '') : '') : run.summary || upperFirst(run.reason ?? '')
    return (
      <li class="run-row" id={`run-${run.id}`} data-status={run.status}>
        <div class="run-head">
          <RunPill status={run.status} />
          <span class="run-time nowrap">
            <When iso={at} zone={zone} now={now} />
            {duration && <span class="faint"> · {duration}</span>}
          </span>
          {attempt && (
            <span class="badge run-attempt" title={run.prevRunId ? 'A retry of an earlier attempt' : undefined}>
              {attempt}
            </span>
          )}
          {alsoSkipped ? <span class="badge" title={`Skipped ${alsoSkipped + 1} times in a row; the newest is shown`}>{alsoSkipped + 1} times</span> : null}
          {run.manual && <span class="badge">By hand</span>}
          {run.outcome === 'fail' && run.status === 'succeeded' && <span class="badge danger">Reported a problem</span>}
          <span class="spacer" />
          <span class="run-actions">
            {link && (
              <a class="link" href={link}>
                Open session
              </a>
            )}
            {activeRun(run) ? (
              <button type="button" class="btn btn-sm btn-ghost" aria-disabled={busy ? 'true' : undefined} mix={on('click', onCancel)}>
                Cancel
              </button>
            ) : (
              retryable(run) && (
                <button type="button" class="btn btn-sm btn-ghost" aria-disabled={busy ? 'true' : undefined} mix={on('click', onRetry)}>
                  {busy && <Spinner size={12} />}
                  {run.retryAt ? 'Retry now' : 'Run again'}
                </button>
              )
            )}
          </span>
        </div>
        {note && (
          <div class={run.status === 'failed' && !run.summary ? 'run-note run-note-text error-text' : 'run-note run-note-text'} title={run.summary && run.reason ? run.reason : undefined}>
            <Markdown blocks={parseMarkdown(note)} />
          </div>
        )}
        {run.retryAt && (
          <p class="run-note">
            Trying again <When iso={run.retryAt} zone={zone} now={now} /> as attempt {number + 1} of {Math.max(run.tries ?? 1, number + 1)}.
          </p>
        )}
        {(run.event || (run.sandboxName && run.sandboxName !== ownSandbox && !link)) && (
          <div class="run-meta">
            {run.sandboxName && run.sandboxName !== ownSandbox && !link && (
              <a href={`/sandboxes/${encodeURIComponent(run.sandboxName)}`}>
                <Icon name="sandbox" size={12} />
                {run.sandboxName}
              </a>
            )}
            {run.event && (
              <span class="run-event truncate" title={run.event}>
                {run.event}
              </span>
            )}
          </div>
        )}
      </li>
    )
  }
}

function rebaseDraft(draft: RoutineDraft, before: RoutineDraft, after: RoutineDraft): RoutineDraft {
  let rebased: RoutineDraft = { ...draft }
  for (let key of Object.keys(after) as (keyof RoutineDraft)[]) {
    if (JSON.stringify(draft[key]) === JSON.stringify(before[key])) Object.assign(rebased, { [key]: after[key] })
  }
  return rebased
}

function focusRunActions(runId: string) {
  let row = document.getElementById(`run-${runId}`)
  if (!row || row.contains(document.activeElement)) return
  let target = row.querySelector<HTMLElement>('.run-actions button:not([disabled]), .run-actions a')
  target?.focus()
}

function WebhookSetup(handle: Handle<{ routine: Routine; trigger: RoutineTrigger; url: string | null; baseUrl: string; onRotate: () => void }>) {
  let expanded = false
  let shownUrl: string | null = null
  let signed: boolean | null = null
  let secret: string | null = null
  let signingPending = false
  let signing = false
  let signingError: string | null = null

  async function setSigning(require: boolean) {
    if (signingPending) return
    let { routine, trigger } = handle.props
    signingPending = true
    signingError = null
    let slowTimer = setTimeout(() => {
      signing = true
      handle.update()
    }, slowAfterMs)
    try {
      let path = `/api/v1/routines/${encodeURIComponent(routine.id)}/triggers/${encodeURIComponent(trigger.id)}/signing`
      let result = await api<RoutineTrigger>(path, require ? { method: 'PUT', body: {} } : { method: 'DELETE' })
      signed = !!result.signed
      secret = result.secret ?? null
    } catch (caught) {
      signingError = errorMessage(caught)
    }
    clearTimeout(slowTimer)
    signingPending = false
    signing = false
    handle.update()
  }

  return () => {
    let { routine, trigger, url, baseUrl, onRotate } = handle.props
    let requiresSignature = signed ?? !!trigger.signed
    if (url && url !== shownUrl) {
      shownUrl = url
      expanded = true
    }
    return (
      <details
        class="card routine-webhook"
        open={expanded}
        mix={on('toggle', (event) => {
          expanded = event.currentTarget.open
        })}
      >
        <summary class="card-header">
          <h2 class="card-title">
            <Icon name="chevronRight" size={13} />
            Call it from GitHub Actions or a script
          </h2>
          <span class="hint hide-sm">{trigger.lastFireAt ? 'Its link has been called' : 'Not called yet'}</span>
        </summary>
        <div class="card-body stack hook-url">
          {url ? (
            <>
              <div class="callout warn">
                <Icon name="key" />
                <span>
                  <strong>This link is shown only now.</strong> Store it as the repository secret <code>{routineSecretName}</code>. Making a new link stops the old one.
                </span>
              </div>
              <div class="input-group">
                <input class="input mono" readOnly value={url} aria-label="Routine link" mix={on('focus', (event) => event.currentTarget.select())} />
                <CopyButton value={url} label="Copy" />
              </div>
              <div class="field">
                <span class="label">Try it with curl</span>
                <CodeBlock code={webhookCurl(url)} prompt={false} />
                <span class="hint">The same Idempotency-Key never starts two runs, so retries are safe. What you send is passed to Claude as untrusted data.</span>
              </div>
            </>
          ) : (
            <div class="row routine-webhook-hidden">
              <p class="muted small">The link is hidden. It is shown only when it is made.</p>
              <span class="spacer" />
              <button type="button" class="btn btn-sm" mix={on('click', onRotate)}>
                <Icon name="key" size={13} />
                Make a new link
              </button>
            </div>
          )}
          {secret && (
            <>
              <div class="callout warn">
                <Icon name="key" />
                <span>
                  <strong>This secret is shown only now.</strong> Store it as the repository secret <code>{signingSecretName}</code>. Calls without a matching{' '}
                  <code>X-Hub-Signature-256</code> header are refused.
                </span>
              </div>
              <div class="input-group">
                <input class="input mono" readOnly value={secret} aria-label="Webhook secret" mix={on('focus', (event) => event.currentTarget.select())} />
                <CopyButton value={secret} label="Copy" />
              </div>
            </>
          )}
          <div class="row routine-webhook-hidden">
            <p class="muted small">
              {requiresSignature
                ? 'Calls must be signed with the webhook secret, as GitHub signs its webhooks (X-Hub-Signature-256).'
                : 'Anyone with the link can call it. Require a signature so a leaked link alone is not enough.'}
            </p>
            <span class="spacer" />
            {requiresSignature && (
              <button type="button" class="btn btn-sm btn-ghost" disabled={signing} mix={on('click', () => setSigning(false))}>
                Stop requiring
              </button>
            )}
            <button type="button" class="btn btn-sm" disabled={signing} mix={on('click', () => setSigning(true))}>
              {signing ? <Spinner /> : <Icon name="key" size={13} />}
              {requiresSignature ? 'Make a new secret' : 'Require a signature'}
            </button>
          </div>
          <ErrorText message={signingError} />
          <div class="field">
            <span class="label">1. Store the link{requiresSignature ? ', its secret' : ''} and an ent API token as repository secrets</span>
            <CodeBlock code={`gh secret set ${routineSecretName}\n${requiresSignature ? `gh secret set ${signingSecretName}\n` : ''}gh secret set ${tokenSecretName}`} />
            <span class="hint">Make the token under Settings › API tokens. The workflow uses it only to read the run’s status, so a Read-only token is enough.</span>
          </div>
          <div class="field">
            <span class="label">2. Commit a GitHub Actions workflow</span>
            <CodeBlock code={githubWorkflow(baseUrl, routine.name, requiresSignature)} prompt={false} />
            <span class="hint">Runs the routine on every push, then waits for Claude and fails the check if the run fails.</span>
          </div>
        </div>
      </details>
    )
  }
}

export const RoutineView = clientEntry(
  import.meta.url,
  function RoutineView(handle: Handle<{ routine: Routine; runs: Run[]; zone: string; baseUrl: string; now: number }>) {
    let routine = handle.props.routine
    let runs = [...handle.props.runs].sort(newestFirst)
    let now = handle.props.now
    let ownZone = () => routine.timezone || handle.props.zone
    let draft: RoutineDraft = draftFromRoutine(routine, ownZone())
    let saved = JSON.stringify(draftToInput(draft, ownZone()))
    let saving = false
    let slowSave = false
    let saveError: string | null = null
    let saveErrorFromDraft = false
    let running = false
    let slowRun = false
    let formId = `routine-form-${handle.id}`
    let toggling = false
    let duplicateOpen = false
    let movingZone = false
    let deletingHere = false
    let leaving = false
    let confirm: 'delete' | 'rotate' | null = null
    let busyRuns = new Set<string>()
    let pendingRuns = new Set<string>()
    let revealed = new Map<string, string>()
    let base = `/api/v1/routines/${encodeURIComponent(routine.id)}`

    function dirty() {
      return JSON.stringify(draftToInput(draft, ownZone())) !== saved
    }

    function adopt(next: Routine, force = false) {
      for (let trigger of next.triggers ?? []) if (trigger.url) revealed.set(trigger.id, trigger.url)
      let keepDraft = !force && dirty()
      let before = draftFromRoutine(routine, ownZone())
      routine = { ...next, triggers: (next.triggers ?? []).map((trigger) => ({ ...trigger, url: undefined })) }
      let after = draftFromRoutine(routine, ownZone())
      saved = JSON.stringify(draftToInput(after, ownZone()))
      draft = keepDraft ? rebaseDraft(draft, before, after) : after
    }

    async function loadRuns(signal?: AbortSignal) {
      runs = ((await api<Run[]>(`${base}/runs?limit=50`, { signal })) ?? []).sort(newestFirst)
      now = Date.now()
      handle.update()
    }

    handle.queueTask(() => {
      now = Date.now()
      for (let trigger of routine.triggers ?? []) {
        let url = trigger.url ?? takeWebhookUrl(trigger.id)
        if (url) revealed.set(trigger.id, url)
      }
      handle.update()
      guardUnsavedChanges(() => !leaving && dirty(), 'Leave without saving? Your changes to this routine will be lost.', handle.signal)
      subscribe((event) => {
        if (event.type === 'run' && event.run.routineId === routine.id) {
          runs = upsert(runs, event.run, newestFirst)
          noticeRunUpdate(event.run)
        }
        else if (event.type === 'routine' && event.routine.id === routine.id) adopt(event.routine)
        else if (event.type === 'routine.deleted' && event.deleted === routine.id) {
          leaveDeleted()
          return
        } else if (event.type === 'resync') {
          loadRuns().catch((error) => {
            if (error instanceof ApiError && error.status === 404) leaveDeleted()
          })
          return
        } else return
        now = Date.now()
        handle.update()
      }, handle.signal)
      pollWhileVisible(() => (runs.some((run) => activeRun(run)) ? 10_000 : 60_000), loadRuns, handle.signal, { immediate: false })
      every(30_000, handle.signal, () => {
        now = Date.now()
        handle.update()
      })
    })

    async function save() {
      let problem = draftProblem(draft)
      if (problem) {
        saveError = problem
        saveErrorFromDraft = true
        handle.update()
        return
      }
      if (saving) return
      saving = true
      saveError = null
      saveErrorFromDraft = false
      let slowTimer = setTimeout(() => {
        slowSave = true
        handle.update()
      }, slowAfterMs)
      try {
        adopt(await api<Routine>(base, { method: 'PATCH', body: draftToInput(draft, ownZone()) }), true)
        toast.success('Routine saved')
      } catch (caught) {
        saveError = failureMessage('Could not save the routine', caught)
      }
      clearTimeout(slowTimer)
      saving = false
      slowSave = false
      handle.update()
      keepFocusInForm()
    }

    function zoneDiffers() {
      return !!routine.timezone && routine.timezone !== handle.props.zone && (routine.triggers ?? []).some((trigger) => trigger.kind === 'cron')
    }

    async function useOwnZone() {
      movingZone = true
      handle.update()
      try {
        adopt(await api<Routine>(base, { method: 'PATCH', body: { timezone: handle.props.zone } }), true)
        toast.success('Time zone changed', `Its times are now in ${zoneLabel(handle.props.zone)}.`)
      } catch (caught) {
        toast.error('Could not change the time zone', errorMessage(caught))
      }
      movingZone = false
      handle.update()
      keepFocusInForm()
    }

    function discard() {
      if (saving) return
      draft = draftFromRoutine(routine, ownZone())
      saveError = null
      saveErrorFromDraft = false
      handle.update()
      keepFocusInForm()
    }

    function keepFocusInForm() {
      handle.queueTask(() => {
        let active = document.activeElement
        if (!active || active === document.body || !active.isConnected || active.matches(':disabled')) document.getElementById(formId)?.focus({ preventScroll: true })
      })
    }

    async function runNow() {
      if (running) return
      running = true
      let slowTimer = setTimeout(() => {
        slowRun = true
        handle.update()
      }, slowAfterMs)
      try {
        let run = await api<Run>(`${base}/run`, { method: 'POST' })
        let seen = runs.find((known) => known.id === run.id)
        if (!seen) runs = upsert(runs, run, newestFirst)
        let linked = (routine.triggers ?? []).some((trigger) => trigger.kind === 'webhook' || trigger.kind === 'github')
        let fromGitHub = !(routine.triggers ?? []).some((trigger) => trigger.kind === 'webhook')
        let payloadNote = fromGitHub
          ? run.event
            ? 'Runs with the last GitHub event it received.'
            : 'Runs without a GitHub event, since none has arrived yet.'
          : run.event
            ? 'Runs with the last payload the link received.'
            : 'Runs without a payload, since the link has not received one yet.'
        if (run.status === 'skipped') toast.info(`Skipped: ${run.reason || 'a run is still going'}`)
        else announceRunStart(seen ?? run, routineLabel(routine), linked ? payloadNote : undefined, { href: '#runs-title', label: 'View runs' })
      } catch (caught) {
        toast.error(`Could not run ${routineLabel(routine)}`, errorMessage(caught))
      }
      clearTimeout(slowTimer)
      running = false
      slowRun = false
      handle.update()
    }

    async function setStatus(status: 'active' | 'paused') {
      if (toggling) return
      let previous = routine.status
      toggling = true
      if (previous !== 'suggested') routine = { ...routine, status }
      handle.update()
      try {
        adopt(await api<Routine>(base, { method: 'PATCH', body: { status } }))
        dismissErrorToasts(`Could not change ${routineLabel(routine)}`)
      } catch (caught) {
        routine = { ...routine, status: previous }
        toast.error(`Could not change ${routineLabel(routine)}`, errorMessage(caught))
      }
      toggling = false
      handle.update()
    }

    async function runAction(run: Run, action: 'cancel' | 'retry') {
      if (pendingRuns.has(run.id)) return
      let row = document.getElementById(`run-${run.id}`)
      let hadFocus = !!row?.contains(document.activeElement)
      pendingRuns.add(run.id)
      let slowTimer = setTimeout(() => {
        busyRuns.add(run.id)
        handle.update()
      }, slowAfterMs)
      try {
        let updated = await api<Run>(`/api/v1/runs/${encodeURIComponent(run.id)}/${action}`, { method: 'POST' })
        if (updated) runs = upsert(runs, updated, newestFirst)
      } catch (caught) {
        toast.error(action === 'cancel' ? 'Could not cancel the run' : 'Could not run it again', errorMessage(caught))
      }
      clearTimeout(slowTimer)
      pendingRuns.delete(run.id)
      busyRuns.delete(run.id)
      handle.update()
      if (hadFocus) handle.queueTask(() => focusRunActions(run.id))
    }

    async function rotate() {
      let webhook = routine.triggers.find((trigger) => trigger.kind === 'webhook')
      if (!webhook) return
      try {
        let trigger = await api<RoutineTrigger>(`${base}/triggers/${encodeURIComponent(webhook.id)}/rotate`, { method: 'POST' })
        if (trigger.url) revealed.set(trigger.id, trigger.url)
        confirm = null
        toast.success('New link made', 'The old link no longer works.')
      } catch (caught) {
        toast.error('Could not make a new link', errorMessage(caught))
      }
      handle.update()
    }

    function leaveTo(href: string, options?: { history: 'replace' }) {
      leaving = true
      navigate(href, options)
    }

    function leaveDeleted() {
      if (deletingHere) return
      toast.info(`${routineLabel(routine)} was deleted`)
      leaveTo('/routines')
    }

    async function remove() {
      deletingHere = true
      try {
        await api(base, { method: 'DELETE' })
        toast.success(`Deleted ${routineLabel(routine)}`)
        leaveTo('/routines')
      } catch (caught) {
        deletingHere = false
        toast.error(`Could not delete ${routineLabel(routine)}`, errorMessage(caught))
      }
    }

    function showOtherRoutine() {
      routine = handle.props.routine
      runs = [...handle.props.runs].sort(newestFirst)
      now = handle.props.now
      draft = draftFromRoutine(routine, ownZone())
      saved = JSON.stringify(draftToInput(draft, ownZone()))
      base = `/api/v1/routines/${encodeURIComponent(routine.id)}`
      saveError = null
      saveErrorFromDraft = false
      duplicateOpen = false
      deletingHere = false
      leaving = false
      confirm = null
      busyRuns = new Set()
      pendingRuns = new Set()
      revealed = new Map()
      for (let trigger of routine.triggers ?? []) {
        let url = trigger.url ?? takeWebhookUrl(trigger.id)
        if (url) revealed.set(trigger.id, url)
      }
    }

    return () => {
      if (handle.props.routine.id !== routine.id) showOtherRoutine()
      let { zone, baseUrl } = handle.props
      let label = routineLabel(routine)
      let webhook = routine.triggers?.find((trigger) => trigger.kind === 'webhook')
      let changed = dirty()
      let finished = routine.status === 'done' || routine.status === 'expired'
      let suggested = routine.status === 'suggested'
      let shown = foldSkippedRuns(runs).slice(0, historyLimit)
      let shownCount = shown.reduce((count, entry) => count + 1 + entry.alsoSkipped, 0)
      let ownSandbox = routine.action === 'start' && routine.place?.kind === 'sandbox' ? routine.placeName : routine.session?.sandboxName
      return (
        <div class="page routine-page">
          <nav class="breadcrumb" aria-label="Breadcrumb">
            <a href="/routines">Routines</a>
            <Icon name="chevronRight" size={13} />
            <span class="truncate">{label}</span>
          </nav>
          <div class="detail-header routine-detail-header">
            <div class="detail-title">
              <div style={{ minWidth: 0 }}>
                <div class="row">
                  <h1 class="truncate" title={label}>{label}</h1>
                  {suggested && <span class="badge accent">Suggested by Claude</span>}
                  {finished && <span class="badge">{routine.status === 'done' ? 'Done' : 'Ended'}</span>}
                </div>
                <div class="sub muted">
                  {describeWhen(routine, zone, now)} · {describeWhere(routine)}
                  {routine.status === 'active' && routine.nextFireAt && (
                    <>
                      {' · next '}
                      <time dateTime={routine.nextFireAt} title={formatInstant(routine.nextFireAt, zone)}>
                        {Date.parse(routine.nextFireAt) - now > 7 * 86_400_000 ? formatWhen(routine.nextFireAt, zone, now) : timeUntil(routine.nextFireAt, now)}
                      </time>
                    </>
                  )}
                </div>
                {routine.status === 'paused' && routine.statusReason && <div class="sub warn-text">Paused: {routine.statusReason}</div>}
              </div>
            </div>
            <div class="row routine-detail-actions">
              {suggested ? (
                <button type="button" class="btn btn-primary" disabled={toggling} mix={on('click', () => setStatus('active'))}>
                  {toggling ? <Spinner /> : <Icon name="plus" size={14} />}
                  Add routine
                </button>
              ) : (
                !finished && (
                  <span class="routine-active-toggle">
                    <Switch
                      checked={routine.status === 'active'}
                      label={routine.status === 'active' ? `Pause ${label}` : `Resume ${label}`}
                      onChange={(checked) => setStatus(checked ? 'active' : 'paused')}
                    />
                    <span>{routine.status === 'active' ? 'Active' : 'Paused'}</span>
                  </span>
                )
              )}
              <button type="button" class="btn" disabled={suggested} aria-disabled={slowRun ? 'true' : undefined} mix={on('click', runNow)}>
                {slowRun ? <Spinner /> : <Icon name="play" size={14} />}
                Run now
              </button>
              <MoreMenu
                label="More actions"
                items={[
                  {
                    label: 'Duplicate',
                    icon: 'copy',
                    onSelect: () => {
                      duplicateOpen = true
                      handle.update()
                    },
                  },
                  {
                    label: suggested ? 'Dismiss' : 'Delete',
                    icon: 'trash',
                    tone: 'danger',
                    onSelect: () => {
                      confirm = 'delete'
                      handle.update()
                    },
                  },
                ]}
              />
            </div>
          </div>

          <div class="routine-column">
            <section class="card" aria-label="Settings">
              <form
                id={formId}
                tabIndex={-1}
                mix={on('submit', (event) => {
                  event.preventDefault()
                  save()
                })}
              >
                <div class="card-body stack">
                  <RoutineForm
                    draft={draft}
                    zone={ownZone()}
                    now={now}
                    zoneAction={zoneDiffers() ? { zone: handle.props.zone, busy: movingZone || dirty(), onUse: useOwnZone } : undefined}
                    onChange={() => {
                      if (saveErrorFromDraft) {
                        saveError = draftProblem(draft)
                        saveErrorFromDraft = saveError !== null
                      }
                      handle.update()
                    }}
                  />
                  {routine.createdBy === 'claude' && routine.createdIn && (
                    <p class="hint">
                      Made by Claude in{' '}
                      <a class="link" href={`/sandboxes/${encodeURIComponent(routine.createdIn.sandboxName)}/sessions/${encodeURIComponent(routine.createdIn.claudeId)}`}>
                        {routine.createdIn.title ? `“${routine.createdIn.title}”` : 'a session'}
                      </a>
                      {routine.expiresAt && (
                        <>
                          {'. Ends '}
                          <When iso={routine.expiresAt} zone={zone} now={now} />
                        </>
                      )}
                      .
                    </p>
                  )}
                  <ErrorText message={saveError} />
                </div>
                <div class="card-footer">
                  {changed && (
                    <button type="button" class="btn btn-ghost" disabled={slowSave} mix={on('click', discard)}>
                      Discard
                    </button>
                  )}
                  <button type="submit" class="btn btn-primary" disabled={slowSave || !changed}>
                    {slowSave && <Spinner />}
                    Save
                  </button>
                </div>
              </form>
            </section>

            {webhook && (
              <WebhookSetup
                routine={routine}
                trigger={webhook}
                url={revealed.get(webhook.id) ?? null}
                baseUrl={baseUrl}
                onRotate={() => {
                  confirm = 'rotate'
                  handle.update()
                }}
              />
            )}

            <section class="card" aria-labelledby="runs-title">
              <div class="card-header">
                <h2 class="card-title" id="runs-title">
                  Run history
                </h2>
                {runs.length > 0 && <span class="hint">{runs.length > shownCount ? `last ${shownCount} runs` : runs.length === 1 ? '1 run' : `${runs.length} runs`}</span>}
              </div>
              {shown.length === 0 ? (
                <div class="card-body empty-inline">
                  <p class="muted">{suggested ? 'Nothing runs until you add it.' : 'No runs yet. Run now tries it once.'}</p>
                </div>
              ) : (
                <ol class="run-list">
                  {shown.map(({ run, alsoSkipped }) => (
                    <RunRow
                      key={run.id}
                      run={run}
                      alsoSkipped={alsoSkipped}
                      zone={zone}
                      now={now}
                      ownSandbox={ownSandbox}
                      busy={busyRuns.has(run.id)}
                      onCancel={() => runAction(run, 'cancel')}
                      onRetry={() => runAction(run, 'retry')}
                    />
                  ))}
                </ol>
              )}
            </section>
          </div>

          <NewRoutineDialog
            open={duplicateOpen}
            zone={ownZone()}
            initial={duplicateOpen ? copyDraft(draft, `${label} (copy)`) : null}
            onClose={() => {
              duplicateOpen = false
              handle.update()
            }}
            onCreated={(created) => {
              rememberWebhookUrls(created)
              leaveTo(routineHref(created), { history: 'replace' })
            }}
          />
          <ConfirmDialog
            open={confirm === 'rotate'}
            title="Make a new link?"
            body={`The current link stops working right away. Update the ${routineSecretName} secret wherever you use it.`}
            confirmLabel="Make a new link"
            confirmIcon="key"
            onConfirm={rotate}
            onClose={() => {
              confirm = null
              handle.update()
            }}
          />
          <ConfirmDialog
            open={confirm === 'delete'}
            title={suggested ? `Dismiss ${label}?` : `Delete ${label}?`}
            body={suggested ? 'The suggestion is removed and never runs.' : 'The routine stops and its run history is deleted. Sessions and sandboxes from earlier runs are kept.'}
            confirmLabel={suggested ? 'Dismiss' : 'Delete routine'}
            onConfirm={remove}
            onClose={() => {
              confirm = null
              handle.update()
            }}
          />
        </div>
      )
    }
  },
)
