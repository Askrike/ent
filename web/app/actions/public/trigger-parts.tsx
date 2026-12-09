import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { formatDuration, formatMemory } from './format.ts'
import { Icon, type IconName } from './icons.tsx'
import { curlSnippet, placeholderExamples, secretCommand, triggerSecretName, workflowPath } from './trigger-snippets.ts'
import { usableTemplates, versionLabel } from './templates.ts'
import type { Sandbox, Template, Trigger, TriggerCleanup, TriggerConcurrency, TriggerOutcome, TriggerRun, TriggerRunStatus, TriggerTarget } from './types.ts'
import { CodeBlock, CopyButton, Dialog, ErrorText, Spinner, moveRovingFocus, namePattern, prefersAutofocus } from './ui.tsx'

const desktopMemoryMB = 2048
const validName = new RegExp(`^(?:${namePattern})$`)

const runStatusLabels: Record<TriggerRunStatus, string> = {
  queued: 'Queued',
  starting: 'Starting',
  running: 'Running',
  finished: 'Finished',
  failed: 'Failed',
  skipped: 'Skipped',
}

const outcomeLabels: Record<TriggerOutcome, string> = {
  pass: 'Pass',
  fail: 'Fail',
  unknown: 'No verdict',
}

export const cleanupLabels: Record<TriggerCleanup, string> = {
  stop: 'Stop the sandbox',
  delete: 'Delete the sandbox',
  keep: 'Keep the sandbox running',
}

export const maxRunsPerDayLimit = 100

export function dailyLimitLabel(maxRunsPerDay: number) {
  if (!maxRunsPerDay) return 'No limit'
  return maxRunsPerDay === 1 ? '1 run in any 24 hours' : `${maxRunsPerDay} runs in any 24 hours`
}

export function parseRunsPerDay(value: string) {
  let trimmed = value.trim()
  return trimmed === '' ? 0 : Number(trimmed)
}

export const concurrencyLabels: Record<TriggerConcurrency, string> = {
  skip: 'Skip events while a run is active',
  parallel: 'Run every event in parallel',
}

export function activeRun(run: TriggerRun | undefined) {
  return Boolean(run && (run.status === 'queued' || run.status === 'starting' || run.status === 'running'))
}

export function runDuration(run: TriggerRun, now: number) {
  if (run.status === 'skipped') return '—'
  let end = run.finishedAt ? Date.parse(run.finishedAt) : now
  return formatDuration((end - Date.parse(run.createdAt)) / 1000)
}

export function sessionLink(run: TriggerRun) {
  if (!run.sandboxName || !run.sessionId) return null
  return `/sandboxes/${encodeURIComponent(run.sandboxName)}/sessions/${encodeURIComponent(run.sessionId)}`
}

export function triggerHref(trigger: Trigger) {
  return `/triggers/${encodeURIComponent(trigger.name)}`
}

export function targetLabel(trigger: Trigger) {
  if (trigger.target === 'template') return `from template ${trigger.templateName || trigger.templateId || ''}`.trim()
  let name = trigger.sandboxName || trigger.sandboxId
  return trigger.target === 'fork' ? `fork of ${name}` : `in ${name}`
}

export function createsSandbox(target: TriggerTarget) {
  return target === 'fork' || target === 'template'
}

const targetChoices: { target: TriggerTarget; label: string; hint: string }[] = [
  {
    target: 'fork',
    label: 'A fresh fork of a sandbox',
    hint: 'Each run forks your sandbox, with your repo cloned and logins ready, so runs never disturb each other.',
  },
  {
    target: 'template',
    label: 'Start from a template',
    hint: 'Each run creates a sandbox from the template’s current version and runs its setup command first.',
  },
  {
    target: 'sandbox',
    label: 'An existing sandbox',
    hint: 'Runs go to this sandbox directly. It is started if it is stopped and never stopped or deleted afterwards.',
  },
]

export function RunStatus(handle: Handle<{ status: TriggerRunStatus }>) {
  return () => {
    let { status } = handle.props
    return (
      <span class={`pill tone-run-${status}`} data-transitional={status === 'queued' || status === 'starting' || status === 'running' ? '' : undefined}>
        <span class="dot" />
        {runStatusLabels[status] ?? status}
      </span>
    )
  }
}

export function OutcomeBadge(handle: Handle<{ outcome: TriggerOutcome; status?: TriggerRunStatus }>) {
  return () => {
    let { outcome, status } = handle.props
    if (outcome === 'unknown' && status && status !== 'finished') return null
    let tone = outcome === 'pass' ? 'badge success' : outcome === 'fail' ? 'badge danger' : 'badge'
    let icon: IconName = outcome === 'pass' ? 'circleCheck' : outcome === 'fail' ? 'alert' : 'help'
    return (
      <span class={tone}>
        <Icon name={icon} size={12} />
        {outcomeLabels[outcome] ?? outcome}
      </span>
    )
  }
}

export function HookUrlDialog(handle: Handle<{ trigger: Trigger | null; rotated?: boolean; onClose: () => void }>) {
  return () => {
    let { trigger, rotated } = handle.props
    let url = trigger?.url ?? ''
    return (
      <Dialog
        open={Boolean(trigger && url)}
        onClose={handle.props.onClose}
        wide
        icon="zap"
        title={rotated ? `New webhook URL for ${trigger?.name ?? ''}` : `${trigger?.name ?? ''} is ready`}
        description="POST any JSON to this URL to run the trigger. GitHub Actions is the easiest caller: it filters events and turns Claude’s verdict into a check."
        footer={
          <button type="button" class="btn btn-primary" mix={on('click', () => handle.props.onClose())}>
            I saved the URL
          </button>
        }
      >
        <div class="stack hook-url">
          <div class="callout warn">
            <Icon name="key" />
            <span>
              <strong>This URL is shown only once.</strong> Rotate creates a new one and the old URL stops working. Store it as the repository secret <code>{triggerSecretName}</code>.
              {rotated && ' The previous URL no longer works.'}
            </span>
          </div>
          <div class="field">
            <span class="label">Webhook URL</span>
            <div class="input-group">
              <input class="input mono" readOnly value={url} aria-label="Webhook URL" mix={on('focus', (event) => event.currentTarget.select())} />
              <CopyButton value={url} label="Copy" />
            </div>
          </div>
          <div class="field">
            <span class="label">Try it with curl</span>
            <CodeBlock code={curlSnippet(url)} prompt={false} />
          </div>
          <GitHubSetup workflow={trigger?.githubWorkflow ?? ''} />
        </div>
      </Dialog>
    )
  }
}

export function NewTriggerDialog(handle: Handle<{ open: boolean; onClose: () => void; onCreated: (trigger: Trigger) => void }>) {
  let sandboxes: Sandbox[] | null = null
  let templates: Template[] | null = null
  let template = ''
  let name = ''
  let target: TriggerTarget = 'fork'
  let sandbox = ''
  let prompt = ''
  let cwd = ''
  let cleanup: TriggerCleanup = 'stop'
  let concurrency: TriggerConcurrency = 'skip'
  let runsPerDay = ''
  let pending = false
  let error: string | null = null
  let wasOpen = false

  async function loadSandboxes() {
    try {
      sandboxes = (await api<Sandbox[]>('/api/v1/sandboxes')) ?? []
    } catch (caught) {
      sandboxes = []
      error = errorMessage(caught)
    }
    handle.update()
  }

  async function loadTemplates() {
    try {
      templates = usableTemplates((await api<Template[]>('/api/v1/templates')) ?? [])
    } catch (caught) {
      templates = []
      error = errorMessage(caught)
    }
    handle.update()
  }

  async function submit() {
    pending = true
    error = null
    handle.update()
    try {
      let maxRunsPerDay = parseRunsPerDay(runsPerDay)
      let created = await api<Trigger>('/api/v1/triggers', {
        method: 'POST',
        body:
          target === 'template'
            ? { name, target, template, prompt, cwd: cwd || undefined, cleanup, concurrency, maxRunsPerDay }
            : { name, target, sandbox, prompt, cwd: cwd || undefined, cleanup, concurrency, maxRunsPerDay },
      })
      name = ''
      prompt = ''
      cwd = ''
      runsPerDay = ''
      handle.props.onCreated(created)
    } catch (caught) {
      error = errorMessage(caught)
    }
    pending = false
    handle.update()
  }

  function close() {
    if (!pending) handle.props.onClose()
  }

  return () => {
    let { open } = handle.props
    if (open && !wasOpen) {
      error = null
      handle.queueTask(loadSandboxes)
      handle.queueTask(loadTemplates)
    }
    wasOpen = open
    let choices = sandboxes ?? []
    let templateChoices = templates ?? []
    let chosenTemplate = target === 'template' ? templateChoices.find((candidate) => candidate.name === template) : undefined
    let chosen = target === 'template' ? undefined : choices.find((candidate) => candidate.name === sandbox)
    let lowMemory = chosenTemplate
      ? chosenTemplate.memoryMB !== undefined && chosenTemplate.memoryMB < desktopMemoryMB
        ? { name: chosenTemplate.name, memoryMB: chosenTemplate.memoryMB }
        : null
      : chosen && chosen.memoryMB < desktopMemoryMB
        ? chosen
        : null
    let nothingToPick = target === 'template' ? templateChoices.length === 0 : choices.length === 0
    let targetHint = targetChoices.find((choice) => choice.target === target)?.hint
    return (
      <Dialog
        open={open}
        onClose={close}
        wide
        icon="zap"
        title="New trigger"
        description="When the webhook is called, båt runs Claude with your prompt in a sandbox and records the result."
        footer={
          <>
            <button type="button" class="btn btn-ghost" disabled={pending} mix={on('click', close)}>
              Cancel
            </button>
            <button type="submit" form="new-trigger-form" class="btn btn-primary" disabled={pending || nothingToPick}>
              {pending ? <Spinner /> : <Icon name="plus" size={15} />}
              Create trigger
            </button>
          </>
        }
      >
        <form
          id="new-trigger-form"
          class="stack"
          mix={on('submit', (event) => {
            event.preventDefault()
            submit()
          })}
        >
          <label class="field">
            <span class="label">Name</span>
            <input
              class="input mono"
              name="name"
              value={name}
              required
              autofocus={prefersAutofocus()}
              placeholder="qa-on-push"
              pattern={namePattern}
              autocomplete="off"
              autocapitalize="off"
              spellcheck={false}
              mix={on('input', (event) => {
                name = event.currentTarget.value.toLowerCase()
                event.currentTarget.setCustomValidity(
                  !name || validName.test(name) ? '' : 'Use lowercase letters, digits and dashes, with at least one letter.',
                )
                handle.update()
              })}
            />
          </label>

          <div class="field">
            <span class="label">Where Claude runs</span>
            <div
              class="segmented"
              role="radiogroup"
              aria-label="Target"
              mix={on('keydown', (event) => {
                let radio = moveRovingFocus(event, '[role="radio"]')
                if (!radio) return
                target = targetChoices.find((choice) => choice.target === radio.dataset.target)?.target ?? 'fork'
                handle.update()
              })}
            >
              {targetChoices.map((choice) => (
                <button
                  key={choice.target}
                  type="button"
                  role="radio"
                  class="segmented-option"
                  aria-checked={target === choice.target ? 'true' : 'false'}
                  tabIndex={target === choice.target ? 0 : -1}
                  data-target={choice.target}
                  mix={on('click', () => {
                    target = choice.target
                    handle.update()
                  })}
                >
                  {choice.label}
                </button>
              ))}
            </div>
            <span class="hint">{targetHint}</span>
          </div>

          <div class="grid-2">
            {target === 'template' ? (
              <label class="field">
                <span class="label">Template</span>
                {templates === null ? (
                  <div class="row hint">
                    <Spinner /> Loading templates…
                  </div>
                ) : templateChoices.length === 0 ? (
                  <span class="hint">
                    Save a sandbox as a template first, from its page or with <code>bat template save</code>.
                  </span>
                ) : (
                  <select
                    class="select"
                    value={template}
                    required
                    mix={on('change', (event) => {
                      template = event.currentTarget.value
                      handle.update()
                    })}
                  >
                    <option value="" disabled>
                      Choose a template
                    </option>
                    {templateChoices.map((candidate) => (
                      <option key={candidate.id} value={candidate.name}>
                        {candidate.name} · {versionLabel(candidate.version)}
                        {candidate.memoryMB ? ` · ${formatMemory(candidate.memoryMB)}` : ''}
                      </option>
                    ))}
                  </select>
                )}
                <span class="hint">Runs always use the newest version. Saving the template again changes what the next run starts from.</span>
                {lowMemory && (
                  <span class="hint warn-text">{lowMemory.name} has {formatMemory(lowMemory.memoryMB)}; Claude Code and the browser together need at least 2 GB.</span>
                )}
              </label>
            ) : (
              <label class="field">
                <span class="label">{target === 'fork' ? 'Sandbox to fork' : 'Sandbox'}</span>
                {sandboxes === null ? (
                  <div class="row hint">
                    <Spinner /> Loading sandboxes…
                  </div>
                ) : choices.length === 0 ? (
                  <span class="hint">Create a sandbox first.</span>
                ) : (
                  <select
                    class="select"
                    value={sandbox}
                    required
                    mix={on('change', (event) => {
                      sandbox = event.currentTarget.value
                      handle.update()
                    })}
                  >
                    <option value="" disabled>
                      Choose a sandbox
                    </option>
                    {choices.map((candidate) => (
                      <option key={candidate.id} value={candidate.name}>
                        {candidate.name} · {formatMemory(candidate.memoryMB)}
                      </option>
                    ))}
                  </select>
                )}
                {target === 'fork' && (
                  <span class="hint">Prepare it once: clone the repo, install dependencies and sign in to the app in its browser. Every fork starts from a copy of its disk.</span>
                )}
                {lowMemory && (
                  <span class="hint warn-text">{lowMemory.name} has {formatMemory(lowMemory.memoryMB)}; Claude Code and the browser together need at least 2 GB.</span>
                )}
              </label>
            )}
            <label class="field">
              <span class="label">
                Folder <span class="faint">(optional)</span>
              </span>
              <input
                class="input mono"
                value={cwd}
                placeholder="~/my-app"
                autocomplete="off"
                mix={on('input', (event) => {
                  cwd = event.currentTarget.value
                  handle.update()
                })}
              />
              <span class="hint">Where Claude starts, usually the repository. Defaults to the home folder.</span>
            </label>
          </div>

          <label class="field">
            <span class="label">Prompt</span>
            <textarea
              class="textarea trigger-prompt-input"
              required
              rows={6}
              value={prompt}
              placeholder={'Check out {{sha}} in ~/my-app, start the dev server and test sign-in and checkout with the browser. Report anything broken.'}
              mix={on('input', (event) => {
                prompt = event.currentTarget.value
                handle.update()
              })}
            />
            <span class="hint">
              Placeholders like {placeholderExamples.flatMap((example, index) => [index > 0 ? ', ' : '', <code key={example}>{example}</code>])}{' '}
              are filled from the JSON payload. The payload is always appended as untrusted data, and Claude is told to finish by reporting pass or fail.
            </span>
          </label>

          <div class="grid-2">
            {createsSandbox(target) && (
              <label class="field">
                <span class="label">After the run</span>
                <select
                  class="select"
                  value={cleanup}
                  mix={on('change', (event) => {
                    cleanup = event.currentTarget.value as TriggerCleanup
                    handle.update()
                  })}
                >
                  {(Object.keys(cleanupLabels) as TriggerCleanup[]).map((key) => (
                    <option key={key} value={key}>
                      {cleanupLabels[key]}
                    </option>
                  ))}
                </select>
              </label>
            )}
            <label class="field">
              <span class="label">When events overlap</span>
              <select
                class="select"
                value={concurrency}
                mix={on('change', (event) => {
                  concurrency = event.currentTarget.value as TriggerConcurrency
                  handle.update()
                })}
              >
                {(Object.keys(concurrencyLabels) as TriggerConcurrency[]).map((key) => (
                  <option key={key} value={key}>
                    {concurrencyLabels[key]}
                  </option>
                ))}
              </select>
            </label>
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
                value={runsPerDay}
                mix={on('input', (event) => {
                  runsPerDay = event.currentTarget.value
                  handle.update()
                })}
              />
              <span class="hint">Webhook events over this many in any 24 hours are skipped. Manual runs always start.</span>
            </label>
          </div>
          <ErrorText message={error} />
        </form>
      </Dialog>
    )
  }
}

export function GitHubSetup(handle: Handle<{ workflow: string; lostUrl?: boolean }>) {
  return () => {
    let { workflow, lostUrl } = handle.props
    if (!workflow) return null
    return (
      <div class="stack github-setup">
        <div class="field">
          <span class="label">1. Store the webhook URL as a repository secret</span>
          <CodeBlock code={secretCommand} />
          <span class="hint">
            Run it in your repository and paste the URL when asked, or add <code>{triggerSecretName}</code> under Settings › Secrets and variables › Actions.
            {lostUrl && ' Lost the URL? Rotate URL makes a new one.'}
          </span>
        </div>
        <div class="field">
          <div class="row-wrap">
            <span class="label">2. Commit this workflow</span>
            <span class="spacer" />
            <span class="hint mono">{workflowPath}</span>
          </div>
          <CodeBlock code={workflow} prompt={false} />
          <span class="hint">
            Runs on every branch push, one at a time, waits for Claude and fails the check unless Claude reports pass. Claude’s summary and the session link land in the job log, which is public on a public repository.
          </span>
        </div>
      </div>
    )
  }
}
