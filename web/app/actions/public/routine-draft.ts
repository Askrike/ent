import { capMatters, defaultPolicy, durationWords, parseDuration, retrySummary, routineLabel, titleFromPrompt, wallTimeInZone, zonedWallTimeToISO } from './routine-format.ts'
import { modelLabel } from './session-models.ts'
import type { GitHubEvent, PlaceKind, Policy, Routine, RoutineAction, RoutineInput, RoutineStatus, RoutineTriggerInput, TriggerKind } from './types.ts'

export interface DraftTrigger {
  key: string
  id?: string
  kind: TriggerKind
  at: string
  cron: string
  every: string
  repo: string
  events: GitHubEvent[]
  branch: string
  describe?: string
  nextFireAt?: string
}

export type Repeat = 'once' | 'hourly' | 'daily' | 'weekdays' | 'weekly' | 'monthly' | 'interval' | 'webhook' | 'github' | 'custom' | 'manual' | 'several'

export type EachRun = 'session' | 'message' | 'fork' | 'template'

export interface RoutineDraft {
  title: string
  titleTouched: boolean
  prompt: string
  repeat: Repeat
  time: string
  minute: number
  weekday: number
  monthday: number
  onceAt: string
  every: string
  cron: string
  webhookId?: string
  githubRepo: string
  githubEvents: GitHubEvent[]
  githubBranch: string
  triggers: DraftTrigger[]
  action: RoutineAction
  sessionSandbox: string
  sessionId: string
  sessionTitle: string
  placeKind: PlaceKind
  placeSandbox: string
  placeTemplate: string
  cwd: string
  model: string
  policy: Policy
  overlapBeforeMessage?: Policy['overlap']
  active: boolean
}

export const repeatLabels: Record<Repeat, string> = {
  once: 'Once',
  hourly: 'Every hour',
  daily: 'Every day',
  weekdays: 'Every weekday',
  weekly: 'Every week',
  monthly: 'Every month',
  interval: 'Every…',
  webhook: 'When a link is called',
  github: 'On GitHub pushes or pull requests',
  custom: 'Custom…',
  manual: 'Only when run by hand',
  several: 'Several triggers',
}

export const pickableRepeats: Repeat[] = ['once', 'hourly', 'daily', 'weekdays', 'weekly', 'monthly', 'interval', 'github', 'webhook', 'custom', 'manual']

let draftKeys = 0

function soonWallTime(now: number, zone: string) {
  return wallTimeInZone(new Date(Math.ceil((now + 3_600_000) / 900_000) * 900_000).toISOString(), zone)
}

export function newDraftTrigger(kind: TriggerKind, now: number, zone: string): DraftTrigger {
  return { key: `new-${++draftKeys}`, kind, at: soonWallTime(now, zone), cron: '0 9 * * 1-5', every: '2h', repo: '', events: ['push'], branch: '' }
}

export function emptyDraft(now: number, zone: string): RoutineDraft {
  return {
    title: '',
    titleTouched: false,
    prompt: '',
    repeat: 'weekdays',
    time: '09:00',
    minute: 0,
    weekday: 1,
    monthday: 1,
    onceAt: soonWallTime(now, zone),
    every: '2h',
    cron: '0 9 * * 1-5',
    githubRepo: '',
    githubEvents: ['push'],
    githubBranch: '',
    triggers: [],
    action: 'start',
    sessionSandbox: '',
    sessionId: '',
    sessionTitle: '',
    placeKind: 'sandbox',
    placeSandbox: '',
    placeTemplate: '',
    cwd: '',
    model: '',
    policy: { ...defaultPolicy },
    active: true,
  }
}

function pad(value: number) {
  return String(value).padStart(2, '0')
}

function clockOf(minute: string, hour: string) {
  return `${pad(Number(hour))}:${pad(Number(minute))}`
}

export function repeatFromCron(cron: string): Partial<RoutineDraft> & { repeat: Repeat } {
  let fields = cron.trim().split(/\s+/)
  if (fields.length !== 5) return { repeat: 'custom', cron }
  let [minute, hour, dayOfMonth, month, dayOfWeek] = fields
  let number = /^\d+$/
  if (!number.test(minute) || month !== '*') return { repeat: 'custom', cron }
  if (hour === '*' && dayOfMonth === '*' && dayOfWeek === '*') return { repeat: 'hourly', minute: Number(minute), cron }
  if (!number.test(hour)) return { repeat: 'custom', cron }
  let time = clockOf(minute, hour)
  if (dayOfMonth === '*' && dayOfWeek === '*') return { repeat: 'daily', time, cron }
  if (dayOfMonth === '*' && (dayOfWeek === '1-5' || dayOfWeek.toLowerCase() === 'mon-fri')) return { repeat: 'weekdays', time, cron }
  if (dayOfMonth === '*' && /^[0-7]$/.test(dayOfWeek)) return { repeat: 'weekly', time, weekday: Number(dayOfWeek) % 7, cron }
  if (dayOfWeek === '*' && number.test(dayOfMonth) && Number(dayOfMonth) >= 1 && Number(dayOfMonth) <= 31) return { repeat: 'monthly', time, monthday: Number(dayOfMonth), cron }
  return { repeat: 'custom', cron }
}

export function customTime(cron: string) {
  let fields = cron.trim().split(/\s+/)
  if (fields.length !== 5 || !/^\d+$/.test(fields[0]) || !/^\d+$/.test(fields[1])) return null
  if (Number(fields[0]) > 59 || Number(fields[1]) > 23) return null
  return clockOf(fields[0], fields[1])
}

const cronFields = [
  { name: 'Minute', min: 0, max: 59 },
  { name: 'Hour', min: 0, max: 23 },
  { name: 'Day of month', min: 1, max: 31 },
  { name: 'Month', min: 1, max: 12 },
  { name: 'Day of week', min: 0, max: 7 },
]

export const minimumGapMinutes = 5

export function cronProblem(cron: string) {
  let fields = cron.trim().split(/\s+/)
  if (fields.length !== 5) return 'A custom schedule needs five cron fields, like 0 9 * * 1-5.'
  for (let [index, field] of fields.entries()) {
    let { name, min, max } = cronFields[index]
    for (let number of field.split(/[,\-/]/).filter((part) => /^\d+$/.test(part))) {
      if (Number(number) < min || Number(number) > max) return `${name} must be ${min}–${max} in a cron schedule, not ${number}.`
    }
  }
  let step = /^\*\/(\d+)$/.exec(fields[0])
  if ((fields[0] === '*' || (step && Number(step[1]) < minimumGapMinutes)) && fields[1] === '*') return `Runs must be at least ${minimumGapMinutes} minutes apart.`
  let days = cronValues(fields[2], 1, 31)
  let months = cronValues(fields[3], 1, 12)
  let anyWeekday = fields[4] === '*' || fields[4] === '?'
  if (days && months && anyWeekday && !months.some((month) => days.some((day) => day <= longestMonth[month - 1])))
    return `No month in this schedule has day ${Math.min(...days)}, so it would never run.`
  return null
}

const longestMonth = [31, 29, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31]

function cronValues(field: string, min: number, max: number) {
  if (field === '*' || field === '?') return null
  let values: number[] = []
  for (let item of field.split(',')) {
    let match = /^(\*|\d+)(?:-(\d+))?(?:\/(\d+))?$/.exec(item)
    if (!match) return null
    let from = match[1] === '*' ? min : Number(match[1])
    let to = match[2] !== undefined ? Number(match[2]) : match[1] === '*' || match[3] !== undefined ? max : from
    let every = Number(match[3] ?? 1) || 1
    for (let value = from; value <= to; value += every) values.push(value)
  }
  return values
}

export function intervalProblem(every: string) {
  if (!/^(\d+(d|h|m))+$/.test(every.trim())) return 'Write the interval like 30m, 2h or 1d.'
  let seconds = parseDuration(every) ?? 0
  if (seconds < minimumGapMinutes * 60) return `Runs must be at least ${minimumGapMinutes} minutes apart.`
  return null
}

export function withCustomTime(cron: string, time: string) {
  let fields = cron.trim().split(/\s+/)
  let match = /^(\d{1,2}):(\d{2})$/.exec(time)
  if (fields.length !== 5 || !match) return cron
  fields[0] = String(Number(match[2]))
  fields[1] = String(Number(match[1]))
  return fields.join(' ')
}

export function draftFromRoutine(routine: Routine, zone: string): RoutineDraft {
  let ownZone = routine.timezone || zone
  let triggers = (routine.triggers ?? []).map((trigger) => ({
    key: trigger.id,
    id: trigger.id,
    kind: trigger.kind,
    at: trigger.at ? wallTimeInZone(trigger.at, ownZone) : '',
    cron: trigger.cron ?? '',
    every: trigger.every ?? '',
    repo: trigger.repo ?? '',
    events: trigger.events ?? ['push'],
    branch: trigger.branch ?? '',
    describe: trigger.describe,
    nextFireAt: trigger.nextFireAt,
  }))
  let draft: RoutineDraft = {
    ...emptyDraft(Date.now(), ownZone),
    title: routineLabel(routine),
    titleTouched: true,
    prompt: routine.prompt,
    triggers,
    action: routine.action,
    sessionSandbox: routine.session?.sandboxName ?? '',
    sessionId: routine.session?.claudeId ?? '',
    sessionTitle: routine.session?.title ?? '',
    placeKind: routine.place?.kind ?? 'sandbox',
    placeSandbox: routine.place?.kind !== 'template' ? routine.placeName || routine.place?.sandbox || '' : '',
    placeTemplate: routine.place?.kind === 'template' ? routine.placeName || routine.place?.template || '' : '',
    cwd: routine.sessionOpts?.cwd ?? '',
    model: routine.sessionOpts?.model ?? '',
    policy: { ...defaultPolicy, ...routine.policy },
    active: routine.status !== 'paused',
  }
  if (triggers.length === 0) return { ...draft, repeat: 'manual' }
  if (triggers.length > 1) return { ...draft, repeat: 'several' }
  let only = triggers[0]
  if (only.kind === 'once') return { ...draft, repeat: 'once', onceAt: only.at }
  if (only.kind === 'interval') return { ...draft, repeat: 'interval', every: only.every }
  if (only.kind === 'webhook') return { ...draft, repeat: 'webhook', webhookId: only.id }
  if (only.kind === 'github') return { ...draft, repeat: 'github', githubRepo: only.repo, githubEvents: only.events, githubBranch: only.branch }
  return { ...draft, ...repeatFromCron(only.cron) }
}

export function cronFor(draft: RoutineDraft) {
  let match = /^(\d{1,2}):(\d{2})$/.exec(draft.time)
  let hour = match ? Number(match[1]) : 9
  let minute = match ? Number(match[2]) : 0
  switch (draft.repeat) {
    case 'hourly':
      return `${Math.min(Math.max(draft.minute, 0), 59)} * * * *`
    case 'daily':
      return `${minute} ${hour} * * *`
    case 'weekdays':
      return `${minute} ${hour} * * 1-5`
    case 'weekly':
      return `${minute} ${hour} * * ${draft.weekday}`
    case 'monthly':
      return `${minute} ${hour} ${draft.monthday} * *`
    default:
      return draft.cron.trim()
  }
}

function keepId(draft: RoutineDraft, kind: TriggerKind) {
  let existing = draft.triggers.length === 1 && draft.triggers[0].kind === kind ? draft.triggers[0].id : undefined
  return existing ? { id: existing } : {}
}

export function draftTriggers(draft: RoutineDraft, zone: string): (RoutineTriggerInput & { id?: string })[] {
  switch (draft.repeat) {
    case 'manual':
      return []
    case 'several':
      return draft.triggers.map((trigger) => triggerInput(trigger, zone))
    case 'once':
      return [{ ...keepId(draft, 'once'), kind: 'once', at: zonedWallTimeToISO(draft.onceAt, zone) ?? draft.onceAt }]
    case 'interval':
      return [{ ...keepId(draft, 'interval'), kind: 'interval', every: draft.every.trim() }]
    case 'webhook':
      return [{ ...keepId(draft, 'webhook'), kind: 'webhook' }]
    case 'github':
      return [{ ...keepId(draft, 'github'), ...githubInput(draft.githubRepo, draft.githubEvents, draft.githubBranch) }]
    default:
      return [{ ...keepId(draft, 'cron'), kind: 'cron', cron: cronFor(draft) }]
  }
}

export function triggerInput(trigger: DraftTrigger, zone: string): RoutineTriggerInput & { id?: string } {
  let base = trigger.id ? { id: trigger.id } : {}
  if (trigger.kind === 'once') return { ...base, kind: 'once', at: zonedWallTimeToISO(trigger.at, zone) ?? trigger.at }
  if (trigger.kind === 'cron') return { ...base, kind: 'cron', cron: trigger.cron.trim() }
  if (trigger.kind === 'interval') return { ...base, kind: 'interval', every: trigger.every.trim() }
  if (trigger.kind === 'github') return { ...base, ...githubInput(trigger.repo, trigger.events, trigger.branch) }
  return { ...base, kind: 'webhook' }
}

export const githubEventOrder: GitHubEvent[] = ['push', 'pull_request', 'tag']

export const githubEventLabels: Record<GitHubEvent, string> = {
  push: 'Pushes',
  pull_request: 'Pull requests',
  tag: 'New tags',
}

export function githubRepoName(repo: string) {
  return repo
    .trim()
    .replace(/^https?:\/\/github\.com\//i, '')
    .replace(/\.git$/, '')
    .replace(/\/+$/, '')
}

function githubInput(repo: string, events: GitHubEvent[], branch: string): RoutineTriggerInput {
  let chosen = githubEventOrder.filter((event) => events.includes(event))
  let onlyTags = chosen.length === 1 && chosen[0] === 'tag'
  return { kind: 'github', repo: githubRepoName(repo), events: chosen, ...(branch.trim() && !onlyTags ? { branch: branch.trim() } : {}) }
}

export function githubProblem(repo: string, events: GitHubEvent[]) {
  if (!/^[A-Za-z0-9-]+\/[A-Za-z0-9._-]+$/.test(githubRepoName(repo))) return 'Write the repository as owner/name, like acme/web.'
  if (events.length === 0) return 'Pick at least one GitHub event.'
  return null
}

export function draftTitle(draft: RoutineDraft) {
  return draft.title.trim() || titleFromPrompt(draft.prompt)
}

export function eachRun(draft: RoutineDraft): EachRun {
  if (draft.action === 'message') return 'message'
  if (draft.placeKind === 'fork') return 'fork'
  if (draft.placeKind === 'template') return 'template'
  return 'session'
}

export function setEachRun(draft: RoutineDraft, choice: EachRun) {
  let sandbox = draft.action === 'message' ? draft.sessionSandbox : draft.placeSandbox
  if (choice === 'message') {
    draft.action = 'message'
    draft.sessionSandbox = draft.sessionSandbox || sandbox
    if (draft.policy.overlap === 'skip') {
      draft.overlapBeforeMessage = 'skip'
      draft.policy.overlap = 'queue'
    }
    return
  }
  if (draft.overlapBeforeMessage && draft.policy.overlap === 'queue') draft.policy.overlap = draft.overlapBeforeMessage
  draft.overlapBeforeMessage = undefined
  draft.action = 'start'
  draft.placeSandbox = draft.placeSandbox || sandbox
  draft.placeKind = choice === 'fork' ? 'fork' : choice === 'template' ? 'template' : 'sandbox'
}

export const eachRunLabels: Record<EachRun, string> = {
  session: 'Starts a new session',
  message: 'Messages one session',
  fork: 'Uses a fresh copy of the sandbox',
  template: 'Uses a new sandbox from a template',
}

const eachRunWords: Record<EachRun, string> = {
  session: 'new session each time',
  message: 'messages one session',
  fork: 'fresh copy each time',
  template: 'new sandbox each time',
}

export function advancedSummary(draft: RoutineDraft, zone: string) {
  let parts = [eachRunWords[eachRun(draft)]]
  parts.push(`stops after ${durationWords(draft.policy.timeout || '60m')}`)
  parts.push(retrySummary(draft.policy))
  if (draft.policy.overlap === 'queue' && draft.action !== 'message') parts.push('queues overlapping runs')
  if (draft.policy.overlap === 'parallel') parts.push('runs overlap')
  let triggers = draftTriggers(draft, zone)
  if (capMatters(draft.policy, triggers)) parts.push(`at most ${draft.policy.maxRunsPerDay} a day`)
  if (draft.model && draft.action !== 'message') parts.push(modelLabel(draft.model))
  return parts.join(' · ')
}

export function draftProblem(draft: RoutineDraft) {
  if (!draft.prompt.trim()) return 'Write what Claude should do.'
  if (draft.repeat === 'once' && !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}/.test(draft.onceAt)) return 'Pick a date and time for the one-time run.'
  if (['daily', 'weekdays', 'weekly', 'monthly'].includes(draft.repeat) && !/^\d{1,2}:\d{2}$/.test(draft.time)) return 'Pick a time of day.'
  if (draft.repeat === 'custom' && cronProblem(draft.cron)) return cronProblem(draft.cron)
  if (draft.repeat === 'interval' && intervalProblem(draft.every)) return intervalProblem(draft.every)
  if (draft.repeat === 'github' && githubProblem(draft.githubRepo, draft.githubEvents)) return githubProblem(draft.githubRepo, draft.githubEvents)
  if (draft.repeat === 'several') {
    for (let trigger of draft.triggers) {
      if (trigger.kind === 'once' && !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}/.test(trigger.at)) return 'Pick a date and time for the one-time run.'
      if (trigger.kind === 'cron' && cronProblem(trigger.cron)) return cronProblem(trigger.cron)
      if (trigger.kind === 'interval' && intervalProblem(trigger.every)) return intervalProblem(trigger.every)
      if (trigger.kind === 'github' && githubProblem(trigger.repo, trigger.events)) return githubProblem(trigger.repo, trigger.events)
    }
  }
  if (draft.action === 'message' && (!draft.sessionSandbox || !draft.sessionId)) return 'Pick the session to message.'
  if (draft.action === 'start' && draft.placeKind === 'template' && !draft.placeTemplate) return 'Pick a template.'
  if (draft.action === 'start' && draft.placeKind !== 'template' && !draft.placeSandbox) return 'Pick a sandbox.'
  return null
}

export function pastOnceProblem(draft: RoutineDraft, zone: string, now: number) {
  let onceTimes = draft.repeat === 'once' ? [draft.onceAt] : draft.repeat === 'several' ? draft.triggers.filter((trigger) => trigger.kind === 'once').map((trigger) => trigger.at) : []
  for (let wall of onceTimes) {
    let at = zonedWallTimeToISO(wall, zone)
    if (at && Date.parse(at) <= now) return 'That time has already passed. Pick a time in the future.'
  }
  return null
}

export function draftToInput(draft: RoutineDraft, zone: string): RoutineInput {
  let input: RoutineInput = {
    title: draftTitle(draft),
    prompt: draft.prompt,
    action: draft.action,
    triggers: draftTriggers(draft, zone),
    policy: draft.policy,
    timezone: zone,
  }
  if (draft.action === 'message') {
    input.session = { sandboxName: draft.sessionSandbox, claudeId: draft.sessionId }
  } else {
    input.place =
      draft.placeKind === 'template' ? { kind: 'template', template: draft.placeTemplate } : { kind: draft.placeKind, sandbox: draft.placeSandbox }
    input.sessionOpts = { cwd: draft.cwd.trim() || undefined, model: draft.model || undefined }
  }
  return input
}

export function createInput(draft: RoutineDraft, zone: string): RoutineInput {
  let status: RoutineStatus = draft.active ? 'active' : 'paused'
  return { ...draftToInput(draft, zone), ...(status === 'paused' ? { status } : {}) }
}

export function copyDraft(draft: RoutineDraft, title: string): RoutineDraft {
  return {
    ...draft,
    title,
    titleTouched: true,
    active: false,
    webhookId: undefined,
    policy: { ...draft.policy },
    triggers: draft.triggers.map((trigger) => ({ ...trigger, id: undefined, key: `copy-${trigger.key}` })),
  }
}
