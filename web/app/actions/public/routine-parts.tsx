import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { Icon, type IconName } from './icons.tsx'
import { draftProblem, draftToInput, emptyDraft, newDraftTrigger, type DraftTrigger, type RoutineDraft } from './routine-draft.ts'
import { catchupLabels, describeCron, describeEvery, formatInstant, formatWhen, overlapLabels, retrySummary, runStatusLabels, zoneName } from './routine-format.ts'
import { sessionTitle } from './session-format.ts'
import { modelOptions } from './session-models.ts'
import { usableTemplates, versionLabel } from './templates.ts'
import type { ClaudeSession, PlaceKind, Routine, RunStatus, Sandbox, Template, TriggerKind } from './types.ts'
import { Dialog, ErrorText, Spinner, moveRovingFocus, namePattern, prefersAutofocus } from './ui.tsx'

export function RunPill(handle: Handle<{ status: RunStatus; label?: string }>) {
  return () => {
    let { status, label } = handle.props
    let active = status === 'queued' || status === 'starting' || status === 'delivering' || status === 'running'
    return (
      <span class={`pill tone-run-${status}`} data-transitional={active ? '' : undefined}>
        <span class="dot" />
        {label ?? runStatusLabels[status] ?? status}
      </span>
    )
  }
}

export function When(handle: Handle<{ iso?: string; zone: string; now: number; prefix?: string }>) {
  return () => {
    let { iso, zone, now, prefix } = handle.props
    if (!iso) return <span class="faint">—</span>
    return (
      <time dateTime={iso} title={formatInstant(iso, zone)}>
        {prefix}
        {formatWhen(iso, zone, now)}
      </time>
    )
  }
}

export const triggerIcons: Record<TriggerKind, IconName> = {
  once: 'clock',
  cron: 'calendar',
  interval: 'repeat',
  webhook: 'zap',
}

const triggerKindLabels: Record<TriggerKind, string> = {
  once: 'Once',
  cron: 'On a schedule',
  interval: 'Every…',
  webhook: 'Webhook',
}

const cronPresets: { label: string; cron: string }[] = [
  { label: 'Weekdays 09:00', cron: '0 9 * * 1-5' },
  { label: 'Daily 02:00', cron: '0 2 * * *' },
  { label: 'Mondays 08:00', cron: '0 8 * * 1' },
  { label: 'Hourly', cron: '0 * * * *' },
]

const placeChoices: { kind: PlaceKind; label: string; hint: string }[] = [
  { kind: 'sandbox', label: 'In a sandbox', hint: 'A new Claude session in this sandbox. It is started if it is stopped.' },
  { kind: 'fork', label: 'In a fresh fork', hint: 'Each run forks the sandbox, so runs never disturb each other or your work.' },
  { kind: 'template', label: 'From a template', hint: 'Each run creates a sandbox from the template’s newest version.' },
]

const revealedPrefix = 'bat-webhook-url:'

export function rememberWebhookUrls(routine: Routine) {
  for (let trigger of routine.triggers ?? []) {
    if (!trigger.url) continue
    try {
      sessionStorage.setItem(`${revealedPrefix}${trigger.id}`, trigger.url)
    } catch {}
  }
}

export function takeWebhookUrl(id: string) {
  try {
    let url = sessionStorage.getItem(`${revealedPrefix}${id}`)
    sessionStorage.removeItem(`${revealedPrefix}${id}`)
    return url
  } catch {
    return null
  }
}

let sandboxCache: Promise<Sandbox[]> | null = null
let templateCache: Promise<Template[]> | null = null

function loadSandboxes() {
  sandboxCache ??= api<Sandbox[]>('/api/v1/sandboxes')
    .then((list) => list ?? [])
    .catch((error) => {
      sandboxCache = null
      throw error
    })
  return sandboxCache
}

function loadTemplates() {
  templateCache ??= api<Template[]>('/api/v1/templates')
    .then((list) => usableTemplates(list ?? []))
    .catch((error) => {
      templateCache = null
      throw error
    })
  return templateCache
}

function TriggerRow(handle: Handle<{ trigger: DraftTrigger; zone: string; now: number; onChange: () => void; onRemove: () => void; removable: boolean }>) {
  return () => {
    let { trigger, zone, now, onChange, onRemove, removable } = handle.props
    let summary =
      trigger.kind === 'cron'
        ? describeCron(trigger.cron)
        : trigger.kind === 'interval'
          ? describeEvery(trigger.every)
          : trigger.kind === 'webhook'
            ? trigger.id
              ? 'Called by URL; see the webhook card'
              : 'A URL is made when you save'
            : ''
    return (
      <div class="routine-trigger" data-kind={trigger.kind}>
        <span class="routine-trigger-icon">
          <Icon name={triggerIcons[trigger.kind]} size={14} />
        </span>
        <div class="routine-trigger-body">
          <span class="routine-trigger-kind">{triggerKindLabels[trigger.kind]}</span>
          {trigger.kind === 'once' && (
            <input
              class="input"
              type="datetime-local"
              aria-label="Date and time"
              value={trigger.at}
              mix={on('input', (event) => {
                trigger.at = event.currentTarget.value
                onChange()
              })}
            />
          )}
          {trigger.kind === 'cron' && (
            <input
              class="input mono"
              aria-label="Cron schedule"
              value={trigger.cron}
              placeholder="0 9 * * 1-5"
              autocomplete="off"
              spellcheck={false}
              mix={on('input', (event) => {
                trigger.cron = event.currentTarget.value
                onChange()
              })}
            />
          )}
          {trigger.kind === 'interval' && (
            <input
              class="input mono"
              aria-label="Interval"
              value={trigger.every}
              placeholder="2h"
              autocomplete="off"
              spellcheck={false}
              mix={on('input', (event) => {
                trigger.every = event.currentTarget.value
                onChange()
              })}
            />
          )}
          <span class="hint">
            {summary}
            {trigger.kind === 'once' && `In ${zone} (${zoneName(zone)})`}
            {trigger.kind !== 'webhook' && trigger.nextFireAt && (
              <>
                {' · next '}
                <When iso={trigger.nextFireAt} zone={zone} now={now} />
              </>
            )}
          </span>
          {trigger.kind === 'cron' && (
            <div class="routine-presets">
              {cronPresets.map((preset) => (
                <button
                  key={preset.cron}
                  type="button"
                  class="chip-btn"
                  aria-pressed={trigger.cron.trim() === preset.cron ? 'true' : 'false'}
                  mix={on('click', () => {
                    trigger.cron = preset.cron
                    onChange()
                  })}
                >
                  {preset.label}
                </button>
              ))}
            </div>
          )}
        </div>
        {removable && (
          <button type="button" class="icon-btn" aria-label={`Remove ${triggerKindLabels[trigger.kind].toLowerCase()} trigger`} title="Remove" mix={on('click', onRemove)}>
            <Icon name="x" size={14} />
          </button>
        )}
      </div>
    )
  }
}

export function RoutineEditor(handle: Handle<{ draft: RoutineDraft; zone: string; now: number; withName?: boolean; onChange: () => void }>) {
  let sandboxes: Sandbox[] | null = null
  let templates: Template[] | null = null
  let sessions = new Map<string, ClaudeSession[] | 'loading' | 'error'>()
  let loadError: string | null = null

  handle.queueTask(async () => {
    try {
      let [sandboxList, templateList] = await Promise.all([loadSandboxes(), loadTemplates()])
      sandboxes = sandboxList
      templates = templateList
    } catch (caught) {
      sandboxes ??= []
      templates ??= []
      loadError = errorMessage(caught)
    }
    handle.update()
  })

  function sessionsOf(sandboxName: string) {
    let cached = sessions.get(sandboxName)
    if (cached) return cached
    let sandbox = sandboxes?.find((candidate) => candidate.name === sandboxName)
    if (!sandbox) return 'loading'
    sessions.set(sandboxName, 'loading')
    api<ClaudeSession[]>(`/api/v1/sandboxes/${encodeURIComponent(sandbox.id)}/sessions`)
      .then((list) => sessions.set(sandboxName, (list ?? []).filter((session) => !session.archived)))
      .catch(() => sessions.set(sandboxName, 'error'))
      .finally(() => handle.update())
    return 'loading'
  }

  function change() {
    handle.props.onChange()
  }

  return () => {
    let { draft, zone, now, withName } = handle.props
    let sandboxChoices = sandboxes ?? []
    let templateChoices = templates ?? []
    let placeHint = placeChoices.find((choice) => choice.kind === draft.placeKind)?.hint
    let sessionChoices = draft.action === 'message' && draft.sessionSandbox ? sessionsOf(draft.sessionSandbox) : null
    return (
      <div class="stack routine-editor">
        {withName && (
          <label class="field">
            <span class="label">Name</span>
            <input
              class="input mono"
              value={draft.name}
              required
              autofocus={prefersAutofocus()}
              placeholder="morning-triage"
              pattern={namePattern}
              autocomplete="off"
              autocapitalize="off"
              spellcheck={false}
              mix={on('input', (event) => {
                draft.name = event.currentTarget.value.toLowerCase()
                change()
              })}
            />
          </label>
        )}

        <fieldset class="routine-block">
          <legend class="routine-block-title">When</legend>
          {draft.triggers.length === 0 && <p class="hint">No trigger. The routine runs only when you press Run now.</p>}
          {draft.triggers.map((trigger) => (
            <TriggerRow
              key={trigger.key}
              trigger={trigger}
              zone={zone}
              now={now}
              removable
              onChange={change}
              onRemove={() => {
                draft.triggers = draft.triggers.filter((candidate) => candidate !== trigger)
                change()
              }}
            />
          ))}
          <div class="routine-add-trigger">
            <span class="hint">Add</span>
            {(['once', 'cron', 'interval', 'webhook'] as TriggerKind[]).map((kind) => (
              <button
                key={kind}
                type="button"
                class="btn btn-sm btn-ghost"
                disabled={kind === 'webhook' && draft.triggers.some((trigger) => trigger.kind === 'webhook')}
                mix={on('click', () => {
                  draft.triggers = [...draft.triggers, newDraftTrigger(kind, Date.now(), zone)]
                  change()
                })}
              >
                <Icon name={triggerIcons[kind]} size={13} />
                {kind === 'once' ? 'once' : kind === 'cron' ? 'schedule' : kind === 'interval' ? 'interval' : 'webhook'}
              </button>
            ))}
          </div>
        </fieldset>

        <fieldset class="routine-block">
          <legend class="routine-block-title">What</legend>
          <label class="field">
            <span class="sr-only">Prompt</span>
            <textarea
              class="textarea routine-prompt-input"
              required
              rows={5}
              value={draft.prompt}
              aria-label="Prompt"
              placeholder="Triage new issues in acme/shop: label them, close duplicates and post a summary."
              mix={on('input', (event) => {
                draft.prompt = event.currentTarget.value
                change()
              })}
            />
            <span class="hint">What Claude is told each time the routine runs. Webhook payloads are appended as untrusted data.</span>
          </label>
        </fieldset>

        <fieldset class="routine-block">
          <legend class="routine-block-title">Where</legend>
          <div
            class="segmented"
            role="radiogroup"
            aria-label="Where"
            mix={on('keydown', (event) => {
              let radio = moveRovingFocus(event, '[role="radio"]')
              if (!radio) return
              draft.action = radio.dataset.action === 'message' ? 'message' : 'start'
              change()
            })}
          >
            {(
              [
                ['start', 'Start a new session'],
                ['message', 'Message a session'],
              ] as const
            ).map(([action, label]) => (
              <button
                key={action}
                type="button"
                role="radio"
                class="segmented-option"
                data-action={action}
                aria-checked={draft.action === action ? 'true' : 'false'}
                tabIndex={draft.action === action ? 0 : -1}
                mix={on('click', () => {
                  draft.action = action
                  if (action === 'message' && draft.policy.overlap === 'skip') draft.policy.overlap = 'queue'
                  change()
                })}
              >
                {label}
              </button>
            ))}
          </div>

          {sandboxes === null ? (
            <div class="row hint">
              <Spinner /> Loading sandboxes…
            </div>
          ) : draft.action === 'message' ? (
            <div class="grid-2">
              <label class="field">
                <span class="label">Sandbox</span>
                <select
                  class="select"
                  value={draft.sessionSandbox}
                  mix={on('change', (event) => {
                    draft.sessionSandbox = event.currentTarget.value
                    draft.sessionId = ''
                    change()
                  })}
                >
                  <option value="" disabled>
                    Choose a sandbox
                  </option>
                  {sandboxChoices.map((sandbox) => (
                    <option key={sandbox.id} value={sandbox.name} selected={sandbox.name === draft.sessionSandbox}>
                      {sandbox.name}
                    </option>
                  ))}
                </select>
              </label>
              <label class="field">
                <span class="label">Session</span>
                {!draft.sessionSandbox ? (
                  <select class="select" disabled>
                    <option>Choose a sandbox first</option>
                  </select>
                ) : sessionChoices === 'loading' ? (
                  <div class="row hint">
                    <Spinner /> Loading sessions…
                  </div>
                ) : sessionChoices === 'error' || !sessionChoices || sessionChoices.length === 0 ? (
                  <span class="hint">{sessionChoices === 'error' ? 'Could not list its sessions.' : 'This sandbox has no sessions yet.'}</span>
                ) : (
                  <select
                    class="select"
                    value={draft.sessionId}
                    mix={on('change', (event) => {
                      draft.sessionId = event.currentTarget.value
                      change()
                    })}
                  >
                    <option value="" disabled>
                      Choose a session
                    </option>
                    {!sessionChoices.some((session) => session.id === draft.sessionId) && draft.sessionId && (
                      <option value={draft.sessionId} selected>
                        {draft.sessionId.slice(0, 8)}
                      </option>
                    )}
                    {sessionChoices.map((session) => (
                      <option key={session.id} value={session.id} selected={session.id === draft.sessionId}>
                        {sessionTitle(session).slice(0, 70)}
                      </option>
                    ))}
                  </select>
                )}
                <span class="hint">The prompt arrives in that session as a message from the routine, queued if Claude is busy.</span>
              </label>
            </div>
          ) : (
            <>
              <div
                class="segmented"
                role="radiogroup"
                aria-label="Place"
                mix={on('keydown', (event) => {
                  let radio = moveRovingFocus(event, '[role="radio"]')
                  if (!radio) return
                  draft.placeKind = (radio.dataset.place as PlaceKind) ?? 'sandbox'
                  change()
                })}
              >
                {placeChoices.map((choice) => (
                  <button
                    key={choice.kind}
                    type="button"
                    role="radio"
                    class="segmented-option"
                    data-place={choice.kind}
                    aria-checked={draft.placeKind === choice.kind ? 'true' : 'false'}
                    tabIndex={draft.placeKind === choice.kind ? 0 : -1}
                    mix={on('click', () => {
                      draft.placeKind = choice.kind
                      change()
                    })}
                  >
                    {choice.label}
                  </button>
                ))}
              </div>
              <span class="hint">{placeHint}</span>
              <div class="grid-2">
                {draft.placeKind === 'template' ? (
                  <label class="field">
                    <span class="label">Template</span>
                    {templateChoices.length === 0 ? (
                      <span class="hint">
                        Save a sandbox as a template first, from its page or with <code>bat template save</code>.
                      </span>
                    ) : (
                      <select
                        class="select"
                        value={draft.placeTemplate}
                        mix={on('change', (event) => {
                          draft.placeTemplate = event.currentTarget.value
                          change()
                        })}
                      >
                        <option value="" disabled>
                          Choose a template
                        </option>
                        {templateChoices.map((template) => (
                          <option key={template.id} value={template.name} selected={template.name === draft.placeTemplate}>
                            {template.name} · {versionLabel(template.version)}
                          </option>
                        ))}
                      </select>
                    )}
                  </label>
                ) : (
                  <label class="field">
                    <span class="label">{draft.placeKind === 'fork' ? 'Sandbox to fork' : 'Sandbox'}</span>
                    {sandboxChoices.length === 0 ? (
                      <span class="hint">Create a sandbox first.</span>
                    ) : (
                      <select
                        class="select"
                        value={draft.placeSandbox}
                        mix={on('change', (event) => {
                          draft.placeSandbox = event.currentTarget.value
                          change()
                        })}
                      >
                        <option value="" disabled>
                          Choose a sandbox
                        </option>
                        {sandboxChoices.map((sandbox) => (
                          <option key={sandbox.id} value={sandbox.name} selected={sandbox.name === draft.placeSandbox}>
                            {sandbox.name}
                          </option>
                        ))}
                      </select>
                    )}
                  </label>
                )}
                <label class="field">
                  <span class="label">
                    Folder <span class="faint">(optional)</span>
                  </span>
                  <input
                    class="input mono"
                    value={draft.cwd}
                    placeholder="~/my-app"
                    autocomplete="off"
                    spellcheck={false}
                    mix={on('input', (event) => {
                      draft.cwd = event.currentTarget.value
                      change()
                    })}
                  />
                </label>
                <label class="field">
                  <span class="label">Model</span>
                  <select
                    class="select"
                    value={draft.model}
                    mix={on('change', (event) => {
                      draft.model = event.currentTarget.value
                      change()
                    })}
                  >
                    <option value="" selected={!draft.model}>
                      Your session model
                    </option>
                    {modelOptions.map((option) => (
                      <option key={option.value} value={option.value} selected={option.value === draft.model}>
                        {option.label}
                      </option>
                    ))}
                  </select>
                </label>
              </div>
            </>
          )}
          <ErrorText message={loadError} />
        </fieldset>
      </div>
    )
  }
}

export function PoliciesEditor(handle: Handle<{ draft: RoutineDraft; onChange: () => void; open?: boolean }>) {
  return () => {
    let { draft, onChange, open } = handle.props
    let policy = draft.policy
    return (
      <details class="routine-policies" open={open}>
        <summary>
          <Icon name="chevronRight" size={13} />
          Policies
          <span class="hint">
            {policy.timeout || '60m'} per run · {policy.maxRunsPerDay ? `${policy.maxRunsPerDay} runs a day` : 'no daily cap'} · {retrySummary(policy)}
          </span>
        </summary>
        <div class="grid-2">
          <label class="field">
            <span class="label">If the last run is still going</span>
            <select
              class="select"
              value={policy.overlap}
              mix={on('change', (event) => {
                policy.overlap = event.currentTarget.value as typeof policy.overlap
                onChange()
              })}
            >
              {(Object.keys(overlapLabels) as (keyof typeof overlapLabels)[]).map((key) => (
                <option key={key} value={key} selected={key === policy.overlap}>
                  {overlapLabels[key]}
                </option>
              ))}
            </select>
          </label>
          <label class="field">
            <span class="label">If båt missed a run</span>
            <select
              class="select"
              value={policy.catchup}
              mix={on('change', (event) => {
                policy.catchup = event.currentTarget.value as typeof policy.catchup
                onChange()
              })}
            >
              {(Object.keys(catchupLabels) as (keyof typeof catchupLabels)[]).map((key) => (
                <option key={key} value={key} selected={key === policy.catchup}>
                  {catchupLabels[key]}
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
              max={200}
              value={String(policy.maxRunsPerDay)}
              mix={on('input', (event) => {
                policy.maxRunsPerDay = Number(event.currentTarget.value) || 0
                onChange()
              })}
            />
          </label>
          <label class="field">
            <span class="label">Time limit per run</span>
            <input
              class="input mono"
              value={policy.timeout}
              placeholder="60m"
              mix={on('input', (event) => {
                policy.timeout = event.currentTarget.value.trim()
                onChange()
              })}
            />
            <span class="hint">Claude is interrupted after this long, never stopped mid-tool.</span>
          </label>
          <label class="field">
            <span class="label">Pause after failures in a row</span>
            <input
              class="input"
              type="number"
              inputMode="numeric"
              min={0}
              max={20}
              value={String(policy.pauseAfterFailures)}
              mix={on('input', (event) => {
                policy.pauseAfterFailures = Number(event.currentTarget.value) || 0
                onChange()
              })}
            />
          </label>
          <label class="field">
            <span class="label">Tries per run</span>
            <input
              class="input"
              type="number"
              inputMode="numeric"
              min={1}
              max={10}
              value={String(policy.tries ?? 1)}
              mix={on('input', (event) => {
                policy.tries = Math.min(Math.max(Number(event.currentTarget.value) || 1, 1), 10)
                onChange()
              })}
            />
            <span class="hint">A failed run is tried again until one succeeds. 1 means no retries.</span>
          </label>
          <label class="field">
            <span class="label">Wait between tries</span>
            <input
              class="input mono"
              value={policy.retryAfter ?? ''}
              placeholder="10m"
              disabled={(policy.tries ?? 1) <= 1}
              mix={on('input', (event) => {
                policy.retryAfter = event.currentTarget.value.trim() || undefined
                onChange()
              })}
            />
            <span class="hint">Skipped, cancelled and expired runs are never retried.</span>
          </label>
          <label class="field">
            <span class="label">
              Deliver within <span class="faint">(optional)</span>
            </span>
            <input
              class="input mono"
              value={policy.deliverWithin ?? ''}
              placeholder="2h"
              mix={on('input', (event) => {
                policy.deliverWithin = event.currentTarget.value.trim() || undefined
                onChange()
              })}
            />
            <span class="hint">A run that can’t reach Claude by then expires instead of arriving late.</span>
          </label>
        </div>
      </details>
    )
  }
}

export function NewRoutineDialog(handle: Handle<{ open: boolean; zone: string; onClose: () => void; onCreated: (routine: Routine) => void }>) {
  let draft = emptyDraft(Date.now(), handle.props.zone)
  let pending = false
  let error: string | null = null
  let wasOpen = false
  let formId = `new-routine-${handle.id}`

  function close() {
    if (!pending) handle.props.onClose()
  }

  async function submit() {
    let problem = draftProblem(draft)
    if (problem) {
      error = problem
      handle.update()
      return
    }
    pending = true
    error = null
    handle.update()
    try {
      let created = await api<Routine>('/api/v1/routines', { method: 'POST', body: draftToInput(draft, handle.props.zone) })
      draft = emptyDraft(Date.now(), handle.props.zone)
      handle.props.onCreated(created)
    } catch (caught) {
      error = errorMessage(caught)
    }
    pending = false
    handle.update()
  }

  return () => {
    let { open, zone } = handle.props
    if (open && !wasOpen) error = null
    wasOpen = open
    return (
      <Dialog
        open={open}
        onClose={close}
        wide
        icon="repeat"
        title="New routine"
        description="Claude gets your prompt on a schedule, once at a set time, or when a webhook is called."
        footer={
          <>
            <button type="button" class="btn btn-ghost" disabled={pending} mix={on('click', close)}>
              Cancel
            </button>
            <button type="submit" form={formId} class="btn btn-primary" disabled={pending}>
              {pending ? <Spinner /> : <Icon name="plus" size={15} />}
              Create routine
            </button>
          </>
        }
      >
        <form
          id={formId}
          class="stack"
          mix={on('submit', (event) => {
            event.preventDefault()
            submit()
          })}
        >
          <RoutineEditor draft={draft} zone={zone} now={Date.now()} withName onChange={() => handle.update()} />
          <PoliciesEditor draft={draft} onChange={() => handle.update()} />
          <ErrorText message={error} />
        </form>
      </Dialog>
    )
  }
}
