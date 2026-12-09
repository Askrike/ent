import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { formatDate, timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { subscribe, upsert } from './live.ts'
import { pollWhileVisible } from './poll.ts'
import { toast } from './toast.ts'
import { versionLabel } from './templates.ts'
import { triggerSecretName } from './trigger-snippets.ts'
import {
  GitHubSetup,
  HookUrlDialog,
  OutcomeBadge,
  RunStatus,
  activeRun,
  cleanupLabels,
  createsSandbox,
  concurrencyLabels,
  dailyLimitLabel,
  maxRunsPerDayLimit,
  parseRunsPerDay,
  runDuration,
  sessionLink,
  targetLabel,
} from './trigger-parts.tsx'
import type { Trigger, TriggerRun } from './types.ts'
import { ConfirmDialog, Dialog, ErrorText, Spinner, Switch, prefersAutofocus } from './ui.tsx'

function newestFirst(a: TriggerRun, b: TriggerRun) {
  return Date.parse(b.createdAt) - Date.parse(a.createdAt)
}

function RunRow(handle: Handle<{ run: TriggerRun; now: number }>) {
  return () => {
    let { run, now } = handle.props
    let link = sessionLink(run)
    return (
      <article class="run-row" data-status={run.status}>
        <div class="run-head">
          <RunStatus status={run.status} />
          <OutcomeBadge outcome={run.outcome} status={run.status} />
          {run.templateVersion !== undefined && run.templateVersion > 0 && (
            <span class="badge" title={`Started from template version ${run.templateVersion}`}>
              <Icon name="template" size={12} />
              {versionLabel(run.templateVersion)}
            </span>
          )}
          <span class="run-event truncate" title={run.event}>
            {run.event || 'no payload'}
          </span>
          <span class="spacer" />
          <span class="run-time nowrap" title={formatDate(run.createdAt)}>
            {timeAgo(run.createdAt, now)}
            {run.status !== 'skipped' && <span class="faint"> · {runDuration(run, now)}</span>}
          </span>
        </div>
        {run.summary && <p class="run-summary">{run.summary}</p>}
        {run.error && run.status !== 'skipped' && (
          <div class="error-text">
            <Icon name="alert" size={14} />
            <span>{run.error}</span>
          </div>
        )}
        {run.status === 'skipped' && <p class="run-note">{run.error || 'Skipped because another run was still active.'}</p>}
        {(link || run.sandboxName) && (
          <div class="run-meta">
            {run.sandboxName && (
              <a href={`/sandboxes/${encodeURIComponent(run.sandboxName)}`}>
                <Icon name="sandbox" size={12} />
                {run.sandboxName}
              </a>
            )}
            {link && (
              <a href={link}>
                <Icon name="message" size={12} />
                Open Claude session
              </a>
            )}
            <span class="mono faint">{run.id}</span>
          </div>
        )}
      </article>
    )
  }
}

export const TriggerView = clientEntry(import.meta.url, function TriggerView(handle: Handle<{ trigger: Trigger; runs: TriggerRun[]; now: number }>) {
  let trigger = handle.props.trigger
  let runs = handle.props.runs
  let now = handle.props.now
  let running = false
  let toggling = false
  let confirm: 'rotate' | 'delete' | null = null
  let rotated: Trigger | null = null
  let promptOpen = false
  let limitOpen = false
  let limitDraft = ''
  let savingLimit = false
  let limitError: string | null = null
  let base = `/api/v1/triggers/${encodeURIComponent(trigger.id)}`

  async function loadRuns(signal?: AbortSignal) {
    runs = (await api<TriggerRun[]>(`${base}/runs`, { signal })) ?? []
    now = Date.now()
    handle.update()
  }

  handle.queueTask(() => {
    now = Date.now()
    subscribe((event) => {
      if (event.type === 'trigger.run' && event.triggerRun.triggerId === trigger.id) {
        runs = upsert(runs, event.triggerRun, newestFirst)
        now = Date.now()
        handle.update()
      }
      if (event.type === 'resync') loadRuns().catch(() => {})
    }, handle.signal)
    pollWhileVisible(
      () => (runs.some((run) => activeRun(run)) ? 10_000 : 60_000),
      async (signal) => {
        await loadRuns(signal)
      },
      handle.signal,
    )
  })

  async function runNow() {
    running = true
    handle.update()
    try {
      let run = await api<TriggerRun>(`${base}/run`, { method: 'POST' })
      runs = upsert(runs, run, newestFirst)
      toast.success(run.status === 'skipped' ? 'Skipped: a run is still active' : `Started ${trigger.name}`)
    } catch (caught) {
      toast.error(`Could not run ${trigger.name}`, errorMessage(caught))
    }
    running = false
    handle.update()
  }

  async function setEnabled(enabled: boolean) {
    toggling = true
    handle.update()
    try {
      trigger = { ...trigger, ...(await api<Trigger>(base, { method: 'PATCH', body: { enabled } })) }
    } catch (caught) {
      toast.error(`Could not ${enabled ? 'enable' : 'disable'} ${trigger.name}`, errorMessage(caught))
    }
    toggling = false
    handle.update()
  }

  function openLimit() {
    limitDraft = trigger.maxRunsPerDay ? String(trigger.maxRunsPerDay) : ''
    limitError = null
    limitOpen = true
    handle.update()
  }

  function closeLimit() {
    if (savingLimit) return
    limitOpen = false
    handle.update()
  }

  async function saveLimit() {
    savingLimit = true
    limitError = null
    handle.update()
    try {
      trigger = { ...trigger, ...(await api<Trigger>(base, { method: 'PATCH', body: { maxRunsPerDay: parseRunsPerDay(limitDraft) } })) }
      limitOpen = false
    } catch (caught) {
      limitError = errorMessage(caught)
    }
    savingLimit = false
    handle.update()
  }

  async function rotate() {
    try {
      rotated = await api<Trigger>(`${base}/rotate`, { method: 'POST' })
      confirm = null
    } catch (caught) {
      toast.error('Could not rotate the URL', errorMessage(caught))
    }
    handle.update()
  }

  async function remove() {
    try {
      await api(base, { method: 'DELETE' })
      location.href = '/triggers'
    } catch (caught) {
      toast.error(`Could not delete ${trigger.name}`, errorMessage(caught))
    }
  }

  return () => {
    let active = runs.filter((run) => activeRun(run)).length
    return (
      <div class="page trigger-page">
        <nav class="breadcrumb" aria-label="Breadcrumb">
          <a href="/triggers">Triggers</a>
          <Icon name="chevronRight" size={13} />
          <span class="mono">{trigger.name}</span>
        </nav>
        <div class="detail-header">
          <div class="detail-title">
            <div style={{ minWidth: 0 }}>
              <div class="row">
                <h1 class="truncate mono">{trigger.name}</h1>
                {trigger.enabled ? <span class="badge success">Enabled</span> : <span class="badge">Disabled</span>}
              </div>
              <div class="sub muted">
                Webhook · {targetLabel(trigger)}
                {active > 0 && ` · ${active === 1 ? '1 run active' : `${active} runs active`}`}
              </div>
            </div>
          </div>
          <div class="row">
            <label class="row trigger-enable">
              <Switch checked={trigger.enabled} label={trigger.enabled ? 'Disable trigger' : 'Enable trigger'} disabled={toggling} onChange={setEnabled} />
              <span class="small muted">{trigger.enabled ? 'On' : 'Off'}</span>
            </label>
            <button type="button" class="btn btn-primary" disabled={running || !trigger.enabled} title={trigger.enabled ? undefined : 'Enable the trigger to run it'} mix={on('click', runNow)}>
              {running ? <Spinner /> : <Icon name="play" size={14} />}
              Run now
            </button>
            <button
              type="button"
              class="btn"
              mix={on('click', () => {
                confirm = 'rotate'
                handle.update()
              })}
            >
              <Icon name="key" size={14} />
              Rotate URL
            </button>
            <button
              type="button"
              class="btn btn-danger"
              mix={on('click', () => {
                confirm = 'delete'
                handle.update()
              })}
            >
              <Icon name="trash" size={14} />
              Delete
            </button>
          </div>
        </div>

        <div class="trigger-layout">
          <section class="card">
            <div class="card-header">
              <span class="card-title">
                <Icon name="activity" size={15} />
                Runs
              </span>
              <span class="hint">Newest first, last 50</span>
            </div>
            {runs.length === 0 ? (
              <div class="card-body empty-inline">
                <p class="muted">No runs yet. Call the webhook or press Run now.</p>
              </div>
            ) : (
              <div class="run-list">
                {runs.map((run) => (
                  <RunRow key={run.id} run={run} now={now} />
                ))}
              </div>
            )}
          </section>

          <div class="stack trigger-side">
            <section class="card">
              <div class="card-header">
                <span class="card-title">
                  <Icon name="settings" size={15} />
                  Settings
                </span>
              </div>
              <div class="card-body">
                <dl class="kv">
                  <dt>Source</dt>
                  <dd>Webhook</dd>
                  <dt>Runs</dt>
                  <dd>
                    {trigger.target === 'template' ? (
                      <>
                        {'In a new sandbox from template '}
                        <a class="link mono" href="/templates">
                          {trigger.templateName || trigger.templateId}
                        </a>
                      </>
                    ) : (
                      <>
                        {trigger.target === 'fork' ? 'In a fresh fork of ' : 'In '}
                        <a class="link mono" href={`/sandboxes/${encodeURIComponent(trigger.sandboxName || trigger.sandboxId)}`}>
                          {trigger.sandboxName || trigger.sandboxId}
                        </a>
                      </>
                    )}
                  </dd>
                  {trigger.cwd && (
                    <>
                      <dt>Folder</dt>
                      <dd class="mono">{trigger.cwd}</dd>
                    </>
                  )}
                  {trigger.model && (
                    <>
                      <dt>Model</dt>
                      <dd class="mono">{trigger.model}</dd>
                    </>
                  )}
                  {createsSandbox(trigger.target) && (
                    <>
                      <dt>After a run</dt>
                      <dd>{cleanupLabels[trigger.cleanup]}</dd>
                    </>
                  )}
                  <dt>Overlapping events</dt>
                  <dd>{concurrencyLabels[trigger.concurrency]}</dd>
                  <dt>Daily limit</dt>
                  <dd class="row trigger-limit">
                    <span>{dailyLimitLabel(trigger.maxRunsPerDay)}</span>
                    <button type="button" class="btn btn-ghost btn-sm" aria-label={`Change the daily limit of ${trigger.name}`} mix={on('click', openLimit)}>
                      Change
                    </button>
                  </dd>
                  <dt>Created</dt>
                  <dd>{formatDate(trigger.createdAt)}</dd>
                </dl>
                <div class="field trigger-prompt">
                  <div class="row">
                    <span class="label">Prompt</span>
                    <span class="spacer" />
                    <button
                      type="button"
                      class="btn btn-ghost btn-sm"
                      mix={on('click', () => {
                        promptOpen = true
                        handle.update()
                      })}
                    >
                      Show full
                    </button>
                  </div>
                  <pre class="trigger-prompt-text">{trigger.prompt}</pre>
                </div>
              </div>
            </section>

            <section class="card">
              <div class="card-header">
                <span class="card-title">
                  <Icon name="github" size={15} />
                  Run on every push with GitHub Actions
                </span>
              </div>
              <div class="card-body">
                <GitHubSetup workflow={trigger.githubWorkflow ?? ''} lostUrl />
              </div>
            </section>
          </div>
        </div>

        <Dialog
          open={promptOpen}
          onClose={() => {
            promptOpen = false
            handle.update()
          }}
          wide
          icon="fileText"
          title={`Prompt for ${trigger.name}`}
          description="båt appends Claude’s reporting instructions and the event payload, fenced as untrusted data."
        >
          <pre class="trigger-prompt-text full">{trigger.prompt}</pre>
        </Dialog>
        <Dialog
          open={limitOpen}
          onClose={closeLimit}
          icon="zap"
          title={`Daily limit of ${trigger.name}`}
          description="Webhook events over the limit in any 24 hours are recorded as skipped runs. Manual runs always start and count toward the limit."
          footer={
            <>
              <button type="button" class="btn btn-ghost" disabled={savingLimit} mix={on('click', closeLimit)}>
                Cancel
              </button>
              <button type="submit" form="trigger-limit-form" class="btn btn-primary" disabled={savingLimit}>
                {savingLimit && <Spinner />}
                Save
              </button>
            </>
          }
        >
          <form
            id="trigger-limit-form"
            class="stack"
            mix={on('submit', (event) => {
              event.preventDefault()
              saveLimit()
            })}
          >
            <label class="field">
              <span class="label">Runs per day</span>
              <input
                class="input"
                type="number"
                inputMode="numeric"
                min={0}
                max={maxRunsPerDayLimit}
                step={1}
                placeholder="No limit"
                autofocus={prefersAutofocus()}
                value={limitDraft}
                mix={on('input', (event) => {
                  limitDraft = event.currentTarget.value
                  handle.update()
                })}
              />
              <span class="hint">Leave it empty or 0 for no limit.</span>
            </label>
            <ErrorText message={limitError} />
          </form>
        </Dialog>
        <ConfirmDialog
          open={confirm === 'rotate'}
          title={`Rotate the URL of ${trigger.name}?`}
          body={`A new webhook URL is created and the current one stops working right away. Update the ${triggerSecretName} secret wherever you use it.`}
          confirmLabel="Rotate URL"
          onConfirm={rotate}
          onClose={() => {
            confirm = null
            handle.update()
          }}
        />
        <ConfirmDialog
          open={confirm === 'delete'}
          title={`Delete ${trigger.name}?`}
          body="The webhook stops working and the run history is deleted. Sandboxes and Claude sessions from earlier runs are kept."
          confirmLabel="Delete trigger"
          onConfirm={remove}
          onClose={() => {
            confirm = null
            handle.update()
          }}
        />
        <HookUrlDialog
          trigger={rotated}
          rotated
          onClose={() => {
            rotated = null
            handle.update()
          }}
        />
      </div>
    )
  }
})
