import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage, failureMessage, mySandboxesPath } from './api.ts'
import { Icon } from './icons.tsx'
import {
  advancedSummary,
  createInput,
  cronProblem,
  intervalProblem,
  customTime,
  draftProblem,
  pastOnceProblem,
  draftTriggers,
  eachRun,
  eachRunLabels,
  emptyDraft,
  githubEventLabels,
  githubEventOrder,
  githubProblem,
  githubRepoName,
  newDraftTrigger,
  pickableRepeats,
  repeatLabels,
  setEachRun,
  withCustomTime,
  cronFor,
  type DraftTrigger,
  type EachRun,
  type Repeat,
  type RoutineDraft,
} from './routine-draft.ts'
import {
  capMatters,
  catchupLabels,
  describeCron,
  describeEvery,
  describeGitHub,
  describeTrigger,
  formatInstant,
  formatWhen,
  ordinal,
  overlapLabels,
  parseDuration,
  retryCount,
  durationWords,
  longDurationWords,
  runStatusLabels,
  titleFromPrompt,
  userZone,
  zoneLabel,
  zonedWallTimeToISO,
} from './routine-format.ts'
import { sessionChoiceLabels } from './session-format.ts'
import { modelAliasValue, modelLabel, modelOptions } from './session-models.ts'

const settingsChoice = 'As in Settings → Session model'
import { usableTemplates, versionLabel } from './templates.ts'
import type { ClaudeSession, Routine, RunStatus, Sandbox, Template, TriggerKind, GitHubEvent } from './types.ts'
import { Dialog, ErrorText, Spinner, Switch, prefersAutofocus, slowAfterMs } from './ui.tsx'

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

const triggerKindLabels: Record<TriggerKind, string> = {
  once: 'Once',
  cron: 'Custom schedule',
  interval: 'Every…',
  webhook: 'When a link is called',
  github: 'On GitHub events',
}

type GitHubWatch = { repo: string; events: GitHubEvent[]; branch: string }

function GitHubFields(handle: Handle<{ watch: GitHubWatch; onChange: (patch: Partial<GitHubWatch>) => void }>) {
  return () => {
    let { watch, onChange } = handle.props
    let onlyTags = watch.events.length === 1 && watch.events[0] === 'tag'
    return (
      <div class="routine-github">
        <div class="routine-github-row">
          <label class="field routine-github-repo">
            <span class="label">Repository</span>
            <input
              class="input mono"
              value={watch.repo}
              placeholder="owner/name"
              autocomplete="off"
              spellcheck={false}
              mix={on('input', (event) => {
                onChange({ repo: event.currentTarget.value })
              })}
            />
          </label>
          {!onlyTags && (
            <label class="field routine-github-branch">
              <span class="label">Branch</span>
              <input
                class="input mono"
                value={watch.branch}
                placeholder="any"
                autocomplete="off"
                spellcheck={false}
                mix={on('input', (event) => {
                  onChange({ branch: event.currentTarget.value })
                })}
              />
            </label>
          )}
        </div>
        <div class="routine-github-events" role="group" aria-label="GitHub events">
          {githubEventOrder.map((kind) => (
            <label key={kind} class="check">
              <input
                type="checkbox"
                checked={watch.events.includes(kind)}
                mix={on('change', (event) => {
                  onChange({ events: event.currentTarget.checked ? [...watch.events, kind] : watch.events.filter((candidate) => candidate !== kind) })
                })}
              />
              {githubEventLabels[kind]}
            </label>
          ))}
        </div>
      </div>
    )
  }
}

const revealedPrefix = 'ent-webhook-url:'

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
  sandboxCache ??= api<Sandbox[]>(mySandboxesPath)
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

function defaultRoutineSandbox(sandboxes: Sandbox[]) {
  let running = sandboxes.filter((sandbox) => sandbox.state === 'running' && !sandbox.workerOffline)
  let pool = running.length > 0 ? running : sandboxes
  return pool.find((sandbox) => sandbox.admin) ?? pool.reduce((latest, sandbox) => ((sandbox.startedAt ?? '') > (latest.startedAt ?? '') ? sandbox : latest))
}

const weekdayChoices = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']

const timeoutChoices = ['15m', '30m', '1h', '2h', '3h', '6h', '12h', '24h']

const retryPresets = [
  { key: 'none', tries: 1, retryAfter: '10m', label: 'Don’t try again' },
  { key: 'soon', tries: 3, retryAfter: '10m', label: 'Retry twice, 10 min apart' },
  { key: 'hourly', tries: 3, retryAfter: '1h', label: 'Retry twice, 1 hour apart' },
]

function sameDuration(a: string | undefined, b: string | undefined) {
  let x = parseDuration(a)
  return x !== null && x === parseDuration(b)
}

function retryKey(draft: RoutineDraft, custom: boolean) {
  if (custom) return 'custom'
  let tries = draft.policy.tries ?? 1
  if (tries <= 1) return 'none'
  return retryPresets.find((preset) => preset.tries === tries && sameDuration(preset.retryAfter, draft.policy.retryAfter))?.key ?? 'custom'
}

function TriggerRow(handle: Handle<{ trigger: DraftTrigger; zone: string; now: number; onChange: () => void; onRemove: () => void }>) {
  return () => {
    let { trigger, zone, now, onChange, onRemove } = handle.props
    let summary =
      trigger.kind === 'cron'
        ? describeCron(trigger.cron)
        : trigger.kind === 'interval'
          ? describeEvery(trigger.every)
          : trigger.kind === 'github'
            ? githubProblem(trigger.repo, trigger.events) ?? describeTrigger(trigger, zone, now)
          : trigger.kind === 'webhook'
            ? trigger.id
              ? 'Its link and setup are on this page'
              : 'A link is made when you save'
            : `In ${zoneLabel(zone)}`
    return (
      <div class="routine-trigger" data-kind={trigger.kind}>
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
          {trigger.kind === 'github' && (
            <GitHubFields
              watch={trigger}
              onChange={(patch) => {
                Object.assign(trigger, patch)
                onChange()
              }}
            />
          )}
          <span class="hint">
            {summary}
            {trigger.kind !== 'webhook' && trigger.kind !== 'github' && trigger.nextFireAt && (
              <>
                {' · next '}
                <When iso={trigger.nextFireAt} zone={zone} now={now} />
              </>
            )}
          </span>
        </div>
        <button type="button" class="icon-btn" aria-label={`Remove ${triggerKindLabels[trigger.kind].toLowerCase()} trigger`} title="Remove" mix={on('click', onRemove)}>
          <Icon name="x" size={14} />
        </button>
      </div>
    )
  }
}

function SeveralTriggers(handle: Handle<{ draft: RoutineDraft; zone: string; now: number; onChange: () => void }>) {
  return () => {
    let { draft, zone, now, onChange } = handle.props
    return (
      <div class="field routine-triggers">
        <span class="label">Triggers</span>
        {draft.triggers.map((trigger) => (
          <TriggerRow
            key={trigger.key}
            trigger={trigger}
            zone={zone}
            now={now}
            onChange={onChange}
            onRemove={() => {
              draft.triggers = draft.triggers.filter((candidate) => candidate !== trigger)
              onChange()
            }}
          />
        ))}
        <div class="routine-add-trigger">
          <span class="hint">Add</span>
          {(['once', 'cron', 'interval', 'github', 'webhook'] as TriggerKind[]).map((kind) => (
            <button
              key={kind}
              type="button"
              class="btn btn-sm btn-ghost"
              disabled={(kind === 'webhook' || kind === 'github') && draft.triggers.some((trigger) => trigger.kind === kind)}
              mix={on('click', () => {
                draft.triggers = [...draft.triggers, newDraftTrigger(kind, Date.now(), zone)]
                onChange()
              })}
            >
              {kind === 'once' ? 'a time' : kind === 'cron' ? 'a schedule' : kind === 'interval' ? 'an interval' : kind === 'github' ? 'GitHub events' : 'a link'}
            </button>
          ))}
        </div>
      </div>
    )
  }
}

function TimeInput(handle: Handle<{ value: string; label: string; onChange: (value: string) => void }>) {
  return () => (
    <input
      class="input routine-at"
      type="time"
      aria-label={handle.props.label}
      value={handle.props.value}
      required
      mix={on('input', (event) => handle.props.onChange(event.currentTarget.value))}
    />
  )
}

export type ZoneAction = { zone: string; busy: boolean; onUse: () => void }

function WhenField(handle: Handle<{ draft: RoutineDraft; zone: string; now: number; zoneAction?: ZoneAction; onChange: () => void }>) {
  function choose(draft: RoutineDraft, repeat: Repeat) {
    if (repeat === 'custom' && draft.repeat !== 'custom') {
      let previous = draft.repeat
      if (['hourly', 'daily', 'weekdays', 'weekly', 'monthly'].includes(previous)) draft.cron = cronFor(draft)
    }
    if (repeat === 'several' && draft.triggers.length === 0) return
    draft.repeat = repeat
    handle.props.onChange()
  }

  return () => {
    let { draft, zone, zoneAction, onChange } = handle.props
    let options = [...pickableRepeats]
    if (draft.repeat === 'several') options.push(draft.repeat)
    let timed = ['daily', 'weekdays', 'weekly', 'monthly'].includes(draft.repeat)
    let customClock = draft.repeat === 'custom' ? customTime(draft.cron) : null
    let hint = ''
    if (draft.repeat === 'custom') hint = !draft.cron.trim() ? 'Five cron fields: minute, hour, day of month, month and day of week.' : cronProblem(draft.cron) ?? describeCron(draft.cron)
    else if (draft.repeat === 'interval') hint = !draft.every.trim() ? 'Like 30m, 2h or 1d.' : intervalProblem(draft.every) ?? describeEvery(draft.every)
    else if (draft.repeat === 'webhook')
      hint = draft.webhookId
        ? 'Runs each time its link is called. How to call it is below.'
        : 'Runs each time its link is called, for example from GitHub Actions. The link is on the routine’s page after you save.'
    else if (draft.repeat === 'github')
      hint =
        githubProblem(draft.githubRepo, draft.githubEvents) ??
        `${describeGitHub(githubRepoName(draft.githubRepo), draft.githubEvents, draft.githubEvents.length === 1 && draft.githubEvents[0] === 'tag' ? '' : draft.githubBranch.trim())}. ${draft.githubEvents.includes('pull_request') ? 'Pull requests from forks never run it, and the' : 'The'} repository must be one ent’s GitHub App can reach.`
    else if (draft.repeat === 'manual') hint = 'It has no schedule and runs only when you press Run now.'
    else if (draft.repeat === 'several')
      hint = `${draft.triggers.map((trigger) => describeTrigger({ ...trigger, at: zonedWallTimeToISO(trigger.at, zone) ?? undefined }, zone, Date.now())).join(' · ')}. Change them under Advanced.`
    let severalTimed = draft.repeat === 'several' && draft.triggers.some((trigger) => trigger.kind === 'once' || trigger.kind === 'cron')
    let zoneNote = timed || draft.repeat === 'once' || customClock || draft.repeat === 'custom' || severalTimed ? `Times are in ${zoneLabel(zone)}.` : ''
    return (
      <div class="field">
        <div class="routine-when">
          <label class="field routine-when-repeat">
            <span class="label">When</span>
            <select
              class="select"
              value={draft.repeat}
              mix={on('change', (event) => choose(draft, event.currentTarget.value as Repeat))}
            >
              {options.map((repeat) => (
                <option key={repeat} value={repeat} selected={repeat === draft.repeat}>
                  {repeatLabels[repeat]}
                </option>
              ))}
            </select>
          </label>
          {draft.repeat === 'weekly' && (
            <label class="field">
              <span class="label">on</span>
              <select
                class="select"
                value={String(draft.weekday)}
                mix={on('change', (event) => {
                  draft.weekday = Number(event.currentTarget.value)
                  onChange()
                })}
              >
                {weekdayChoices.map((day, index) => (
                  <option key={day} value={String(index)} selected={index === draft.weekday}>
                    {day}
                  </option>
                ))}
              </select>
            </label>
          )}
          {draft.repeat === 'monthly' && (
            <label class="field">
              <span class="label">on the</span>
              <select
                class="select"
                value={String(draft.monthday)}
                mix={on('change', (event) => {
                  draft.monthday = Number(event.currentTarget.value)
                  onChange()
                })}
              >
                {Array.from({ length: 31 }, (_, index) => index + 1).map((day) => (
                  <option key={day} value={String(day)} selected={day === draft.monthday}>
                    {ordinal(day)}
                  </option>
                ))}
              </select>
            </label>
          )}
          {timed && (
            <label class="field">
              <span class="label">at</span>
              <TimeInput
                value={draft.time}
                label="Time of day"
                onChange={(value) => {
                  draft.time = value
                  onChange()
                }}
              />
            </label>
          )}
          {draft.repeat === 'hourly' && (
            <label class="field">
              <span class="label">at minute</span>
              <select
                class="select routine-at"
                value={String(draft.minute)}
                mix={on('change', (event) => {
                  draft.minute = Number(event.currentTarget.value)
                  onChange()
                })}
              >
                {Array.from({ length: 12 }, (_, index) => index * 5)
                  .concat(draft.minute % 5 === 0 ? [] : [draft.minute])
                  .sort((a, b) => a - b)
                  .map((minute) => (
                    <option key={minute} value={String(minute)} selected={minute === draft.minute}>
                      :{String(minute).padStart(2, '0')}
                    </option>
                  ))}
              </select>
            </label>
          )}
          {draft.repeat === 'once' && (
            <label class="field">
              <span class="label">at</span>
              <input
                class="input"
                type="datetime-local"
                aria-label="Date and time"
                value={draft.onceAt}
                required
                mix={on('input', (event) => {
                  draft.onceAt = event.currentTarget.value
                  onChange()
                })}
              />
            </label>
          )}
          {draft.repeat === 'interval' && (
            <label class="field">
              <span class="label">every</span>
              <input
                class="input mono routine-at"
                value={draft.every}
                placeholder="2h"
                autocomplete="off"
                spellcheck={false}
                mix={on('input', (event) => {
                  draft.every = event.currentTarget.value
                  onChange()
                })}
              />
            </label>
          )}
          {draft.repeat === 'custom' && (
            <label class="field routine-when-cron">
              <span class="label">cron</span>
              <input
                class="input mono"
                value={draft.cron}
                placeholder="0 9 * * 1-5"
                autocomplete="off"
                spellcheck={false}
                mix={on('input', (event) => {
                  draft.cron = event.currentTarget.value
                  onChange()
                })}
              />
            </label>
          )}
          {draft.repeat === 'github' && (
            <GitHubFields
              watch={{ repo: draft.githubRepo, events: draft.githubEvents, branch: draft.githubBranch }}
              onChange={(patch) => {
                if (patch.repo !== undefined) draft.githubRepo = patch.repo
                if (patch.events !== undefined) draft.githubEvents = patch.events
                if (patch.branch !== undefined) draft.githubBranch = patch.branch
                onChange()
              }}
            />
          )}
          {customClock && (
            <label class="field">
              <span class="label">at</span>
              <TimeInput
                value={customClock}
                label="Time of day"
                onChange={(value) => {
                  draft.cron = withCustomTime(draft.cron, value)
                  onChange()
                }}
              />
            </label>
          )}
        </div>
        {(hint || zoneNote || zoneAction) && (
          <span class="hint">
            {[hint, zoneNote].filter(Boolean).map((part) => (/[.!?)]$/.test(part) ? part : `${part}.`)).join(' ')}
            {zoneAction && (
              <>
                {hint || zoneNote ? ' ' : ''}Your own time zone is {zoneLabel(zoneAction.zone)}.{' '}
                <button type="button" class="link routine-zone-use" disabled={zoneAction.busy} mix={on('click', zoneAction.onUse)}>
                  Use it
                </button>
              </>
            )}
          </span>
        )}
      </div>
    )
  }
}

const eachRunHints: Record<EachRun, string> = {
  session: 'A new Claude session in this sandbox each time. It is started if it is off.',
  message: 'Each run arrives in that session as a new message, queued if Claude is busy.',
  fork: 'Each run gets a fresh copy of this sandbox, so runs never disturb your work.',
  template: 'Each run gets a new sandbox from the template’s newest version.',
}

function WhereField(
  handle: Handle<{ draft: RoutineDraft; sandboxes: Sandbox[] | null; templates: Template[]; sessions: ClaudeSession[] | 'loading' | 'error' | null; sessionsSlow: boolean; onChange: () => void }>,
) {
  return () => {
    let { draft, sandboxes, templates, sessions, onChange } = handle.props
    let choice = eachRun(draft)
    if (sandboxes === null) {
      let placeholder = (choice === 'template' ? draft.placeTemplate : choice === 'message' ? draft.sessionSandbox : draft.placeSandbox) || 'Loading sandboxes…'
      let loadingSelect = (
        <select class="select" disabled aria-label="Sandbox">
          <option>{placeholder}</option>
        </select>
      )
      return (
        <div class="field" aria-busy="true">
          <span class="label">Where</span>
          {choice === 'message' ? (
            <div class="grid-2">
              {loadingSelect}
              <select class="select" disabled aria-label="Session">
                <option>{(draft.sessionId && draft.sessionTitle) || 'Loading sessions…'}</option>
              </select>
            </div>
          ) : (
            loadingSelect
          )}
          <span class="hint">{eachRunHints[choice]}</span>
        </div>
      )
    }
    if (choice === 'template') {
      return (
        <label class="field">
          <span class="label">Where</span>
          {templates.length === 0 ? (
            <span class="hint">
              Save a sandbox as a template first, from its page or with <code>ent template save</code>.
            </span>
          ) : (
            <select
              class="select"
              value={draft.placeTemplate}
              mix={on('change', (event) => {
                draft.placeTemplate = event.currentTarget.value
                onChange()
              })}
            >
              <option value="" disabled selected={!draft.placeTemplate}>
                Choose a template
              </option>
              {templates.map((template) => (
                <option key={template.id} value={template.name} selected={template.name === draft.placeTemplate}>
                  {template.name} · {versionLabel(template.version)}
                </option>
              ))}
            </select>
          )}
          <span class="hint">{eachRunHints[choice]}</span>
        </label>
      )
    }
    let sandboxValue = choice === 'message' ? draft.sessionSandbox : draft.placeSandbox
    let sandboxSelect =
      sandboxes.length === 0 ? (
        <span class="hint">
          You have no sandboxes yet. <a class="link" href="/sandboxes">Create one</a> first; each run happens inside it.
        </span>
      ) : (
        <select
          class="select"
          aria-label="Sandbox"
          value={sandboxValue}
          mix={on('change', (event) => {
            if (choice === 'message') {
              draft.sessionSandbox = event.currentTarget.value
              draft.sessionId = ''
              draft.sessionTitle = ''
            } else draft.placeSandbox = event.currentTarget.value
            onChange()
          })}
        >
          <option value="" disabled selected={!sandboxValue}>
            Choose a sandbox
          </option>
          {!sandboxes.some((sandbox) => sandbox.name === sandboxValue) && sandboxValue && (
            <option value={sandboxValue} selected>
              {sandboxValue}
            </option>
          )}
          {sandboxes.map((sandbox) => (
            <option key={sandbox.id} value={sandbox.name} selected={sandbox.name === sandboxValue}>
              {sandbox.name}
            </option>
          ))}
        </select>
      )
    if (choice !== 'message') {
      return (
        <label class="field">
          <span class="label">Where</span>
          {sandboxSelect}
          {sandboxes.length > 0 && <span class="hint">{eachRunHints[choice]}</span>}
        </label>
      )
    }
    let listed = Array.isArray(sessions) ? sessions : []
    let choiceLabels = sessionChoiceLabels(listed, userZone(), Date.now())
    let stopped = !!sandboxes?.some((sandbox) => sandbox.name === draft.sessionSandbox && sandbox.state !== 'running')
    let stoppedHint = `${draft.sessionSandbox} is stopped, so its sessions can’t be listed. Start it to pick ${draft.sessionId ? 'another' : 'one'}.`
    return (
      <div class="field">
        <span class="label">Where</span>
        <div class="grid-2">
          {sandboxSelect}
          {!draft.sessionSandbox ? (
            <select class="select" disabled aria-label="Session">
              <option>Choose a sandbox first</option>
            </select>
          ) : sessions === 'loading' || sessions === null ? (
            <select class="select" disabled={handle.props.sessionsSlow} aria-label="Session" aria-busy="true">
              <option>{(draft.sessionId && draft.sessionTitle) || (handle.props.sessionsSlow ? 'Loading sessions…' : 'Choose a session')}</option>
            </select>
          ) : (sessions === 'error' || sessions.length === 0) && !draft.sessionId ? (
            <span class="hint">{sessions === 'error' ? 'Could not list its sessions.' : stopped ? stoppedHint : 'This sandbox has no sessions yet.'}</span>
          ) : (
            <select
              class="select"
              aria-label="Session"
              value={draft.sessionId}
              mix={on('change', (event) => {
                draft.sessionId = event.currentTarget.value
                draft.sessionTitle = event.currentTarget.selectedOptions[0]?.textContent ?? ''
                onChange()
              })}
            >
              <option value="" disabled selected={!draft.sessionId}>
                Choose a session
              </option>
              {!listed.some((session) => session.id === draft.sessionId) && draft.sessionId && (
                <option value={draft.sessionId} selected>
                  {draft.sessionId.slice(0, 8)}
                </option>
              )}
              {listed.map((session) => (
                <option key={session.id} value={session.id} selected={session.id === draft.sessionId}>
                  {choiceLabels.get(session.id)}
                </option>
              ))}
            </select>
          )}
        </div>
        <span class="hint">
          {stopped && draft.sessionId ? `${stoppedHint} ` : ''}
          {eachRunHints[choice]}
        </span>
      </div>
    )
  }
}

function NumberField(handle: Handle<{ label: string; value: number; min: number; max: number; hint?: string; onChange: (value: number) => void }>) {
  return () => {
    let { label, value, min, max, hint, onChange } = handle.props
    return (
      <label class="field">
        <span class="label">{label}</span>
        <input
          class="input"
          type="number"
          inputMode="numeric"
          min={min}
          max={max}
          value={String(value)}
          mix={on('input', (event) => onChange(Math.min(Math.max(Number(event.currentTarget.value) || min, min), max)))}
        />
        {hint && <span class="hint">{hint}</span>}
      </label>
    )
  }
}

function AdvancedFields(handle: Handle<{ draft: RoutineDraft; zone: string; now: number; open?: boolean; onChange: () => void }>) {
  let customRetry = false
  let expanded = handle.props.open ?? false

  return () => {
    let { draft, zone, now, onChange } = handle.props
    let policy = draft.policy
    let choice = eachRun(draft)
    let retry = retryKey(draft, customRetry)
    let timeoutKnown = timeoutChoices.some((value) => sameDuration(value, policy.timeout || '60m'))
    let shownModel = modelAliasValue(draft.model)
    let modelKnown = !shownModel || modelOptions.some((option) => option.value === shownModel)
    let triggers = draftTriggers(draft, zone)
    let scheduled = triggers.filter((trigger) => trigger.kind !== 'webhook' && trigger.kind !== 'github')
    let capHint = capMatters(policy, scheduled)
      ? 'Lower than the schedule needs, so some runs are skipped.'
      : capMatters(policy, triggers)
        ? `Runs past ${policy.maxRunsPerDay} a day are skipped.`
        : undefined
    return (
      <details
        class="routine-advanced"
        open={expanded}
        mix={on('toggle', (event) => {
          expanded = event.currentTarget.open
        })}
      >
        <summary>
          <Icon name="chevronRight" size={13} />
          <span class="routine-advanced-title">Advanced</span>
          <span class="hint truncate">{advancedSummary(draft, zone)}</span>
        </summary>
        <div class="grid-2 routine-advanced-grid">
          <label class="field">
            <span class="label">Each run</span>
            <select
              class="select"
              value={choice}
              mix={on('change', (event) => {
                setEachRun(draft, event.currentTarget.value as EachRun)
                onChange()
              })}
            >
              {(Object.keys(eachRunLabels) as EachRun[]).map((key) => (
                <option key={key} value={key} selected={key === choice}>
                  {eachRunLabels[key]}
                </option>
              ))}
            </select>
          </label>
          {draft.action === 'start' && (
            <label class="field">
              <span class="label">Model</span>
              <select
                class="select"
                value={shownModel}
                mix={on('change', (event) => {
                  draft.model = event.currentTarget.value
                  onChange()
                })}
              >
                <option value="" selected={!draft.model}>
                  {settingsChoice}
                </option>
                {!modelKnown && (
                  <option value={draft.model} selected>
                    {modelLabel(draft.model)}
                  </option>
                )}
                {modelOptions.map((option) => (
                  <option key={option.value} value={option.value} selected={option.value === shownModel}>
                    {option.label}
                  </option>
                ))}
              </select>
            </label>
          )}
          <label class="field">
            <span class="label">Stop a run after</span>
            <select
              class="select"
              value={timeoutKnown ? timeoutChoices.find((value) => sameDuration(value, policy.timeout || '60m')) : policy.timeout}
              mix={on('change', (event) => {
                policy.timeout = event.currentTarget.value
                onChange()
              })}
            >
              {!timeoutKnown && (
                <option value={policy.timeout} selected>
                  {longDurationWords(policy.timeout)}
                </option>
              )}
              {timeoutChoices.map((value) => (
                <option key={value} value={value} selected={sameDuration(value, policy.timeout || '60m')}>
                  {longDurationWords(value)}
                </option>
              ))}
            </select>
          </label>
          <label class="field">
            <span class="label">If a run fails</span>
            <select
              class="select"
              value={retry}
              mix={on('change', (event) => {
                let key = event.currentTarget.value
                let preset = retryPresets.find((candidate) => candidate.key === key)
                customRetry = !preset
                if (preset) {
                  policy.tries = preset.tries
                  policy.retryAfter = preset.retryAfter
                } else if ((policy.tries ?? 1) <= 1) policy.tries = 2
                onChange()
              })}
            >
              {retryPresets.map((preset) => (
                <option key={preset.key} value={preset.key} selected={preset.key === retry}>
                  {preset.label}
                </option>
              ))}
              <option value="custom" selected={retry === 'custom'}>
                {retry === 'custom' ? `${retryCount(policy.tries ?? 1).replace(/^r/, 'R')}, ${durationWords(policy.retryAfter || '10m')} apart` : 'Custom…'}
              </option>
            </select>
          </label>
          {retry === 'custom' && (
            <>
              <NumberField
                label="Tries in all"
                value={policy.tries ?? 1}
                min={1}
                max={10}
                hint="Skipped, cancelled and expired runs are never retried."
                onChange={(value) => {
                  policy.tries = value
                  onChange()
                }}
              />
              <label class="field">
                <span class="label">Wait between tries</span>
                <input
                  class="input mono"
                  value={policy.retryAfter ?? ''}
                  placeholder="10m"
                  mix={on('input', (event) => {
                    policy.retryAfter = event.currentTarget.value.trim() || undefined
                    onChange()
                  })}
                />
              </label>
            </>
          )}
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
          {draft.action === 'start' && (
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
                  onChange()
                })}
              />
            </label>
          )}
          <label class="field">
            <span class="label">If ent missed a run</span>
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
          <NumberField
            label="Pause after failures in a row"
            value={policy.pauseAfterFailures}
            min={0}
            max={20}
            onChange={(value) => {
              policy.pauseAfterFailures = value
              onChange()
            }}
          />
          <NumberField
            label="Runs per day at most"
            value={policy.maxRunsPerDay}
            min={0}
            max={200}
            hint={capHint}
            onChange={(value) => {
              policy.maxRunsPerDay = value
              onChange()
            }}
          />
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
          {draft.repeat === 'several' && <SeveralTriggers draft={draft} zone={zone} now={now} onChange={onChange} />}
        </div>
      </details>
    )
  }
}

export function RoutineForm(handle: Handle<{ draft: RoutineDraft; zone: string; now: number; zoneAction?: ZoneAction; autofocus?: boolean; advancedOpen?: boolean; onChange: () => void }>) {
  let sandboxes: Sandbox[] | null = null
  let templates: Template[] = []
  let sessions = new Map<string, ClaudeSession[] | 'loading' | 'error'>()
  let slowSessions = new Set<string>()
  let loadError: string | null = null

  handle.queueTask(async () => {
    try {
      let [sandboxList, templateList] = await Promise.all([loadSandboxes(), loadTemplates()])
      sandboxes = sandboxList
      templates = templateList
      let draft = handle.props.draft
      if (draft.action === 'start' && draft.placeKind !== 'template' && !draft.placeSandbox && sandboxList.length > 0) {
        draft.placeSandbox = defaultRoutineSandbox(sandboxList).name
        handle.props.onChange()
      }
    } catch (caught) {
      sandboxes ??= []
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
    let slowTimer = setTimeout(() => {
      slowSessions.add(sandboxName)
      handle.update()
    }, slowAfterMs)
    api<ClaudeSession[]>(`/api/v1/sandboxes/${encodeURIComponent(sandbox.id)}/sessions`)
      .then((list) => sessions.set(sandboxName, (list ?? []).filter((session) => !session.archived)))
      .catch(() => sessions.set(sandboxName, 'error'))
      .finally(() => {
        clearTimeout(slowTimer)
        slowSessions.delete(sandboxName)
        handle.update()
      })
    return 'loading'
  }

  return () => {
    let { draft, zone, now, autofocus, advancedOpen, onChange } = handle.props
    let sessionChoices = draft.action === 'message' && draft.sessionSandbox && sandboxes ? sessionsOf(draft.sessionSandbox) : null
    return (
      <div class="stack routine-form">
        <label class="field">
          <span class="label">What should Claude do?</span>
          <textarea
            class="textarea routine-prompt-input"
            required
            rows={4}
            value={draft.prompt}
            autofocus={autofocus && prefersAutofocus()}
            placeholder="Check CI on main. If anything is red, find the failing test and tell me what broke and why."
            mix={[
              on('input', (event) => {
                draft.prompt = event.currentTarget.value
                onChange()
              }),
              on('keydown', (event) => {
                if (event.key !== 'Enter' || !(event.metaKey || event.ctrlKey) || event.isComposing) return
                let form = event.currentTarget.form
                let submitter = form && (document.querySelector<HTMLButtonElement>(`button[type=submit][form="${form.id}"]`) ?? form.querySelector<HTMLButtonElement>('button[type=submit]'))
                if (!form || !submitter || submitter.disabled) return
                event.preventDefault()
                form.requestSubmit(submitter)
              }),
            ]}
          />
        </label>
        <WhenField draft={draft} zone={zone} now={now} zoneAction={handle.props.zoneAction} onChange={onChange} />
        <WhereField draft={draft} sandboxes={sandboxes} templates={templates} sessions={sessionChoices} sessionsSlow={!!draft.sessionSandbox && slowSessions.has(draft.sessionSandbox)} onChange={onChange} />
        <label class="field">
          <span class="label">Name</span>
          <input
            class="input"
            value={draft.titleTouched ? draft.title : ''}
            maxLength={80}
            placeholder={titleFromPrompt(draft.prompt) || 'Named after what Claude should do'}
            autocomplete="off"
            mix={on('input', (event) => {
              draft.title = event.currentTarget.value
              draft.titleTouched = true
              onChange()
            })}
          />
        </label>
        <AdvancedFields draft={draft} zone={zone} now={now} open={advancedOpen} onChange={onChange} />
        <ErrorText message={loadError} />
      </div>
    )
  }
}

export function NewRoutineDialog(
  handle: Handle<{ open: boolean; zone: string; initial?: RoutineDraft | null; onClose: () => void; onCreated: (routine: Routine) => void }>,
) {
  let draft = emptyDraft(Date.now(), handle.props.zone)
  let pending = false
  let error: string | null = null
  let errorFromDraft = false
  let wasOpen = false
  let formId = `new-routine-${handle.id}`

  function draftCheck() {
    return draftProblem(draft) ?? pastOnceProblem(draft, handle.props.zone, Date.now())
  }

  function recheckDraft() {
    if (!errorFromDraft) return
    error = draftCheck()
    errorFromDraft = error !== null
  }

  function close() {
    if (!pending) handle.props.onClose()
  }

  async function submit() {
    if (pending) return
    let problem = draftCheck()
    if (problem) {
      error = problem
      errorFromDraft = true
      handle.update()
      return
    }
    pending = true
    error = null
    errorFromDraft = false
    handle.update()
    try {
      let created = await api<Routine>('/api/v1/routines', { method: 'POST', body: createInput(draft, handle.props.zone) })
      draft = emptyDraft(Date.now(), handle.props.zone)
      handle.props.onCreated(created)
      return
    } catch (caught) {
      error = failureMessage('Could not create the routine', caught)
    }
    pending = false
    handle.update()
    handle.queueTask(() => {
      let active = document.activeElement
      if (!active || active === document.body || !active.isConnected) document.querySelector<HTMLButtonElement>(`button[form="${formId}"]`)?.focus()
    })
  }

  return () => {
    let { open, zone, initial } = handle.props
    if (open && !wasOpen) {
      error = null
      errorFromDraft = false
      if (initial) draft = structuredClone(initial)
    }
    wasOpen = open
    return (
      <Dialog
        open={open}
        onClose={close}
        wide
        icon="repeat"
        title={initial ? 'Duplicate routine' : 'New routine'}
        footer={
          <>
            <span class="routine-active-toggle">
              <Switch
                checked={draft.active}
                label="Active"
                onChange={(checked) => {
                  draft.active = checked
                  handle.update()
                }}
              />
              <span>{draft.active ? 'Active' : 'Paused'}</span>
            </span>
            <span class="spacer" />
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
          <RoutineForm
            draft={draft}
            zone={zone}
            now={Date.now()}
            autofocus
            onChange={() => {
              recheckDraft()
              handle.update()
            }}
          />
          <ErrorText message={error} />
        </form>
      </Dialog>
    )
  }
}
