import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { timeUntil } from './format.ts'
import { Icon } from './icons.tsx'
import { subscribe, upsert } from './live.ts'
import { pollWhileVisible } from './poll.ts'
import { draftFromRoutine, draftProblem, draftToInput, type RoutineDraft } from './routine-draft.ts'
import {
  activeRun,
  attemptLabel,
  describeWhen,
  describeWhere,
  formatInstant,
  githubWorkflow,
  routineSecretName,
  runDuration,
  runSessionHref,
  tokenSecretName,
  webhookCurl,
} from './routine-format.ts'
import { PoliciesEditor, RoutineEditor, RunPill, When, takeWebhookUrl } from './routine-parts.tsx'
import { toast } from './toast.ts'
import type { Routine, RoutineTrigger, Run } from './types.ts'
import { CodeBlock, ConfirmDialog, CopyButton, ErrorText, Spinner } from './ui.tsx'

function newestFirst(a: Run, b: Run) {
  return Date.parse(b.scheduledFor ?? b.createdAt) - Date.parse(a.scheduledFor ?? a.createdAt)
}

function retryable(run: Run) {
  return run.status === 'failed' || run.status === 'missed' || run.status === 'cancelled' || run.status === 'expired'
}

const statusBadges: Record<Routine['status'], { label: string; tone?: string }> = {
  active: { label: 'On', tone: 'success' },
  paused: { label: 'Paused' },
  suggested: { label: 'Suggested', tone: 'accent' },
  done: { label: 'Done' },
  expired: { label: 'Expired' },
}

function RunRow(handle: Handle<{ run: Run; zone: string; now: number; busy: boolean; onCancel: () => void; onRetry: () => void }>) {
  return () => {
    let { run, zone, now, busy, onCancel, onRetry } = handle.props
    let link = runSessionHref(run)
    let at = run.scheduledFor ?? run.createdAt
    let duration = runDuration(run, now)
    let reasonIsNote = run.status === 'skipped' || run.status === 'missed' || run.status === 'expired' || run.status === 'cancelled'
    let attempt = attemptLabel(run)
    let number = run.attempt ?? 1
    return (
      <article class="run-row" id={`run-${run.id}`} data-status={run.status}>
        <div class="run-head">
          <RunPill status={run.status} />
          {attempt && <span class="badge run-attempt">{attempt}</span>}
          {run.manual && <span class="badge">Manual</span>}
          {run.outcome && run.outcome !== 'unknown' && <span class={run.outcome === 'pass' ? 'badge success' : run.outcome === 'fail' ? 'badge danger' : 'badge'}>{run.outcome}</span>}
          <span class="run-time nowrap">
            <When iso={at} zone={zone} now={now} />
            {duration && <span class="faint"> · ran {duration}</span>}
          </span>
          <span class="spacer" />
          {activeRun(run) ? (
            <button type="button" class="btn btn-sm" disabled={busy} mix={on('click', onCancel)}>
              Cancel
            </button>
          ) : (
            retryable(run) && (
              <button type="button" class="btn btn-sm" disabled={busy} mix={on('click', onRetry)}>
                {busy ? <Spinner size={12} /> : <Icon name="restart" size={12} />}
                {run.retryAt ? 'Retry now' : 'Run again'}
              </button>
            )
          )}
        </div>
        {activeRun(run) && run.stateDetail && <p class="run-note">{run.stateDetail}</p>}
        {run.reason && (reasonIsNote ? <p class="run-note">{run.reason}</p> : run.status === 'failed' ? (
          <div class="error-text">
            <Icon name="alert" size={14} />
            <span>{run.reason}</span>
          </div>
        ) : <p class="run-note">{run.reason}</p>)}
        {run.summary && <p class="run-summary">{run.summary}</p>}
        {run.retryAt && (
          <p class="run-note run-retry">
            <Icon name="restart" size={12} />
            <span>
              Trying again <When iso={run.retryAt} zone={zone} now={now} /> as attempt {number + 1} of {Math.max(run.tries ?? 1, number + 1)}
            </span>
          </p>
        )}
        {(link || run.sandboxName || run.event || run.prevRunId || run.nextRunId) && (
          <div class="run-meta">
            {run.prevRunId && (
              <a href={`#run-${run.prevRunId}`}>
                <Icon name="chevronLeft" size={12} />
                Attempt {number - 1}
              </a>
            )}
            {run.nextRunId && (
              <a href={`#run-${run.nextRunId}`}>
                Attempt {number + 1}
                <Icon name="chevronRight" size={12} />
              </a>
            )}
            {link && (
              <a href={link}>
                <Icon name="message" size={12} />
                Open Claude session
              </a>
            )}
            {run.sandboxName && (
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
            <span class="mono faint">{run.id}</span>
          </div>
        )}
      </article>
    )
  }
}

function WebhookCard(handle: Handle<{ routine: Routine; trigger: RoutineTrigger; url: string | null; baseUrl: string; onRotate: () => void }>) {
  return () => {
    let { routine, trigger, url, baseUrl, onRotate } = handle.props
    return (
      <section class="card" aria-labelledby="webhook-title">
        <div class="card-header">
          <h2 class="card-title" id="webhook-title">
            <Icon name="zap" size={15} />
            Webhook
          </h2>
          <button type="button" class="btn btn-sm" mix={on('click', onRotate)}>
            <Icon name="key" size={13} />
            Rotate URL
          </button>
        </div>
        <div class="card-body stack hook-url">
          {url ? (
            <>
              <div class="callout warn">
                <Icon name="key" />
                <span>
                  <strong>This URL is shown only now.</strong> Store it as the repository secret <code>{routineSecretName}</code>. Rotate makes a new one and the old URL stops working.
                </span>
              </div>
              <div class="input-group">
                <input class="input mono" readOnly value={url} aria-label="Webhook URL" mix={on('focus', (event) => event.currentTarget.select())} />
                <CopyButton value={url} label="Copy" />
              </div>
              <div class="field">
                <span class="label">Try it with curl</span>
                <CodeBlock code={webhookCurl(url)} prompt={false} />
                <span class="hint">The same Idempotency-Key never starts two runs, so retries are safe.</span>
              </div>
            </>
          ) : (
            <p class="muted small">
              The URL is hidden. It is shown only when the webhook is created or rotated{trigger.lastFireAt ? '' : ', and it has not been called yet'}.
            </p>
          )}
          <div class="field">
            <span class="label">1. Store the URL and a båt API token as repository secrets</span>
            <CodeBlock code={`gh secret set ${routineSecretName}\ngh secret set ${tokenSecretName}`} />
            <span class="hint">
              Make the token under Settings › API tokens. The workflow uses it only to read the run’s status.
            </span>
          </div>
          <details class="routine-policies">
            <summary>
              <Icon name="chevronRight" size={13} />
              2. Commit a GitHub Actions workflow
            </summary>
            <div class="field">
              <CodeBlock code={githubWorkflow(baseUrl, routine.name)} prompt={false} />
              <span class="hint">Fires the routine on every push with an Idempotency-Key, then polls the run until Claude is done and fails the check if the run fails.</span>
            </div>
          </details>
        </div>
      </section>
    )
  }
}

export const RoutineView = clientEntry(
  import.meta.url,
  function RoutineView(handle: Handle<{ routine: Routine; runs: Run[]; zone: string; baseUrl: string; now: number }>) {
    let routine = handle.props.routine
    let runs = [...handle.props.runs].sort(newestFirst)
    let now = handle.props.now
    let draft: RoutineDraft = draftFromRoutine(routine, handle.props.zone)
    let saved = JSON.stringify(draftToInput(draft, handle.props.zone))
    let saving = false
    let saveError: string | null = null
    let running = false
    let toggling = false
    let confirm: 'delete' | 'rotate' | null = null
    let busyRuns = new Set<string>()
    let revealed = new Map<string, string>()
    let base = `/api/v1/routines/${encodeURIComponent(routine.id)}`

    function dirty() {
      return JSON.stringify(draftToInput(draft, handle.props.zone)) !== saved
    }

    function adopt(next: Routine, force = false) {
      for (let trigger of next.triggers ?? []) if (trigger.url) revealed.set(trigger.id, trigger.url)
      let keepDraft = !force && dirty()
      routine = { ...next, triggers: (next.triggers ?? []).map((trigger) => ({ ...trigger, url: undefined })) }
      if (!keepDraft) {
        draft = draftFromRoutine(routine, handle.props.zone)
        saved = JSON.stringify(draftToInput(draft, handle.props.zone))
      }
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
      subscribe((event) => {
        if (event.type === 'run' && event.run.routineId === routine.id) runs = upsert(runs, event.run, newestFirst)
        else if (event.type === 'routine' && event.routine.id === routine.id) adopt(event.routine)
        else if (event.type === 'routine.deleted' && event.deleted === routine.id) {
          location.href = '/routines'
          return
        } else if (event.type === 'resync') {
          loadRuns().catch(() => {})
          return
        } else return
        now = Date.now()
        handle.update()
      }, handle.signal)
      pollWhileVisible(() => (runs.some((run) => activeRun(run)) ? 10_000 : 60_000), loadRuns, handle.signal, { immediate: false })
      let timer = setInterval(() => {
        now = Date.now()
        handle.update()
      }, 30_000)
      handle.signal.addEventListener('abort', () => clearInterval(timer))
    })

    async function save() {
      let problem = draftProblem(draft)
      if (problem) {
        saveError = problem
        handle.update()
        return
      }
      saving = true
      saveError = null
      handle.update()
      try {
        let input = draftToInput(draft, handle.props.zone)
        delete input.name
        adopt(await api<Routine>(base, { method: 'PATCH', body: input }), true)
        toast.success('Routine saved')
      } catch (caught) {
        saveError = errorMessage(caught)
      }
      saving = false
      handle.update()
    }

    async function runNow() {
      running = true
      handle.update()
      try {
        let run = await api<Run>(`${base}/run`, { method: 'POST' })
        runs = upsert(runs, run, newestFirst)
        toast.success(run.status === 'skipped' ? `Skipped: ${run.reason || 'a run is still going'}` : `Started ${routine.name}`)
      } catch (caught) {
        toast.error(`Could not run ${routine.name}`, errorMessage(caught))
      }
      running = false
      handle.update()
    }

    async function setStatus(status: 'active' | 'paused') {
      toggling = true
      handle.update()
      try {
        adopt(await api<Routine>(base, { method: 'PATCH', body: { status } }))
        toast.success(status === 'active' ? `${routine.name} is on` : `${routine.name} is paused`)
      } catch (caught) {
        toast.error(`Could not change ${routine.name}`, errorMessage(caught))
      }
      toggling = false
      handle.update()
    }

    async function runAction(run: Run, action: 'cancel' | 'retry') {
      busyRuns.add(run.id)
      handle.update()
      try {
        let updated = await api<Run>(`/api/v1/runs/${encodeURIComponent(run.id)}/${action}`, { method: 'POST' })
        if (updated) runs = upsert(runs, updated, newestFirst)
      } catch (caught) {
        toast.error(action === 'cancel' ? 'Could not cancel the run' : 'Could not run it again', errorMessage(caught))
      }
      busyRuns.delete(run.id)
      handle.update()
    }

    async function rotate() {
      let webhook = routine.triggers.find((trigger) => trigger.kind === 'webhook')
      if (!webhook) return
      try {
        let trigger = await api<RoutineTrigger>(`${base}/triggers/${encodeURIComponent(webhook.id)}/rotate`, { method: 'POST' })
        if (trigger.url) revealed.set(trigger.id, trigger.url)
        confirm = null
        toast.success('New webhook URL made', 'The old URL no longer works.')
      } catch (caught) {
        toast.error('Could not rotate the URL', errorMessage(caught))
      }
      handle.update()
    }

    async function remove() {
      try {
        await api(base, { method: 'DELETE' })
        location.href = '/routines'
      } catch (caught) {
        toast.error(`Could not delete ${routine.name}`, errorMessage(caught))
      }
    }

    return () => {
      let { zone, baseUrl } = handle.props
      let badge = statusBadges[routine.status] ?? { label: routine.status }
      let webhook = routine.triggers?.find((trigger) => trigger.kind === 'webhook')
      let changed = dirty()
      let finished = routine.status === 'done' || routine.status === 'expired'
      return (
        <div class="page routine-page">
          <nav class="breadcrumb" aria-label="Breadcrumb">
            <a href="/routines">Routines</a>
            <Icon name="chevronRight" size={13} />
            <span class="mono">{routine.name}</span>
          </nav>
          <div class="detail-header routine-detail-header">
            <div class="detail-title">
              <div style={{ minWidth: 0 }}>
                <div class="row">
                  <h1 class="truncate mono">{routine.name}</h1>
                  <span class={badge.tone ? `badge ${badge.tone}` : 'badge'}>{badge.label}</span>
                </div>
                <div class="sub muted">
                  {describeWhen(routine, zone, now)} · {describeWhere(routine)}
                  {routine.status === 'active' && routine.nextFireAt && (
                    <>
                      {' · next '}
                      <time dateTime={routine.nextFireAt} title={formatInstant(routine.nextFireAt, zone)}>
                        {timeUntil(routine.nextFireAt, now)}
                      </time>
                    </>
                  )}
                </div>
                {routine.status === 'paused' && routine.statusReason && <div class="sub warn-text">{routine.statusReason}</div>}
              </div>
            </div>
            <div class="row routine-detail-actions">
              <button type="button" class="btn btn-primary" disabled={running || routine.status === 'suggested'} mix={on('click', runNow)}>
                {running ? <Spinner /> : <Icon name="play" size={14} />}
                {runs.length === 0 ? 'Test run' : 'Run now'}
              </button>
              {routine.status === 'suggested' ? (
                <button type="button" class="btn" disabled={toggling} mix={on('click', () => setStatus('active'))}>
                  <Icon name="plus" size={14} />
                  Add
                </button>
              ) : routine.status === 'active' ? (
                <button type="button" class="btn" disabled={toggling} mix={on('click', () => setStatus('paused'))}>
                  <Icon name="pause" size={14} />
                  Pause
                </button>
              ) : (
                !finished && (
                  <button type="button" class="btn" disabled={toggling} mix={on('click', () => setStatus('active'))}>
                    <Icon name="play" size={14} />
                    Resume
                  </button>
                )
              )}
              <button
                type="button"
                class="btn btn-danger"
                mix={on('click', () => {
                  confirm = 'delete'
                  handle.update()
                })}
              >
                <Icon name="trash" size={14} />
                {routine.status === 'suggested' ? 'Dismiss' : 'Delete'}
              </button>
            </div>
          </div>

          <div class="routine-layout">
            <section class="card" aria-labelledby="runs-title">
              <div class="card-header">
                <h2 class="card-title" id="runs-title">
                  <Icon name="activity" size={15} />
                  Runs
                </h2>
                <span class="hint">Every firing, newest first</span>
              </div>
              {runs.length === 0 ? (
                <div class="card-body empty-inline">
                  <p class="muted">No runs yet. Test run fires it once now.</p>
                </div>
              ) : (
                <div class="run-list">
                  {runs.map((run) => (
                    <RunRow
                      key={run.id}
                      run={run}
                      zone={zone}
                      now={now}
                      busy={busyRuns.has(run.id)}
                      onCancel={() => runAction(run, 'cancel')}
                      onRetry={() => runAction(run, 'retry')}
                    />
                  ))}
                </div>
              )}
            </section>

            <div class="stack routine-side">
              <section class="card" aria-labelledby="settings-title">
                <form
                  mix={on('submit', (event) => {
                    event.preventDefault()
                    save()
                  })}
                >
                  <div class="card-header">
                    <h2 class="card-title" id="settings-title">
                      <Icon name="settings" size={15} />
                      Settings
                    </h2>
                    <span class="hint" title={zone}>
                      {zone}
                    </span>
                  </div>
                  <div class="card-body stack">
                    <RoutineEditor draft={draft} zone={zone} now={now} onChange={() => handle.update()} />
                    <PoliciesEditor draft={draft} onChange={() => handle.update()} />
                    {routine.createdBy === 'claude' && routine.createdIn && (
                      <p class="hint">
                        Made by Claude in{' '}
                        <a class="link" href={`/sandboxes/${encodeURIComponent(routine.createdIn.sandboxName)}/sessions/${encodeURIComponent(routine.createdIn.claudeId)}`}>
                          {routine.createdIn.title || 'a session'}
                        </a>
                        {routine.expiresAt && (
                          <>
                            {' · expires '}
                            <When iso={routine.expiresAt} zone={zone} now={now} />
                          </>
                        )}
                      </p>
                    )}
                    <ErrorText message={saveError} />
                  </div>
                  <div class="card-footer">
                    {changed && <span class="hint">Unsaved changes</span>}
                    <button type="submit" class="btn btn-primary" disabled={saving || !changed}>
                      {saving && <Spinner />}
                      Save
                    </button>
                  </div>
                </form>
              </section>

              {webhook && (
                <WebhookCard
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
            </div>
          </div>

          <ConfirmDialog
            open={confirm === 'rotate'}
            title={`Rotate the webhook URL of ${routine.name}?`}
            body={`A new URL is made and the current one stops working right away. Update the ${routineSecretName} secret wherever you use it.`}
            confirmLabel="Rotate URL"
            confirmIcon="key"
            onConfirm={rotate}
            onClose={() => {
              confirm = null
              handle.update()
            }}
          />
          <ConfirmDialog
            open={confirm === 'delete'}
            title={routine.status === 'suggested' ? `Dismiss ${routine.name}?` : `Delete ${routine.name}?`}
            body={
              routine.status === 'suggested'
                ? 'The suggestion is removed and never runs.'
                : 'The routine stops and its run history is deleted. Sessions and sandboxes from earlier runs are kept.'
            }
            confirmLabel={routine.status === 'suggested' ? 'Dismiss' : 'Delete routine'}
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
