import { formatDuration } from './format.ts'
import type { Message, Place, Policy, Routine, RoutineTrigger, Run, RunStatus, SessionRef } from './types.ts'

export function browserZone() {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
  } catch {
    return 'UTC'
  }
}

export function userZone(fallback?: string) {
  if (fallback) return fallback
  if (typeof document !== 'undefined') {
    let stored = document.querySelector<HTMLElement>('.app[data-timezone]')?.dataset.timezone
    if (stored && stored !== 'unset') return stored
    return browserZone()
  }
  return 'UTC'
}

export function validZone(zone: string) {
  try {
    new Intl.DateTimeFormat('en-US', { timeZone: zone })
    return true
  } catch {
    return false
  }
}

function zoneParts(date: Date, zone: string) {
  let parts = new Intl.DateTimeFormat('en-US', {
    timeZone: zone,
    hourCycle: 'h23',
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  }).formatToParts(date)
  let get = (type: string) => Number(parts.find((part) => part.type === type)?.value ?? 0)
  return { year: get('year'), month: get('month'), day: get('day'), hour: get('hour') % 24, minute: get('minute'), second: get('second') }
}

function dayNumber(parts: { year: number; month: number; day: number }) {
  return Math.floor(Date.UTC(parts.year, parts.month - 1, parts.day) / 86_400_000)
}

function pad(value: number) {
  return String(value).padStart(2, '0')
}

export function clockTime(iso: string, zone: string) {
  let parts = zoneParts(new Date(iso), zone)
  return `${pad(parts.hour)}:${pad(parts.minute)}`
}

export function zoneName(zone: string, iso?: string) {
  let date = iso ? new Date(iso) : new Date()
  try {
    let name = new Intl.DateTimeFormat('en-US', { timeZone: zone, timeZoneName: 'short' }).formatToParts(date).find((part) => part.type === 'timeZoneName')?.value
    return name || zone
  } catch {
    return zone
  }
}

export function formatWhen(iso: string | undefined, zone: string, now: number) {
  if (!iso) return '—'
  let date = new Date(iso)
  if (Number.isNaN(date.getTime())) return '—'
  let parts = zoneParts(date, zone)
  let today = zoneParts(new Date(now), zone)
  let offset = dayNumber(parts) - dayNumber(today)
  let time = `${pad(parts.hour)}:${pad(parts.minute)}`
  if (offset === 0) return `today ${time}`
  if (offset === 1) return `tomorrow ${time}`
  if (offset === -1) return `yesterday ${time}`
  if (offset > 1 && offset < 7) return `${date.toLocaleDateString('en-US', { weekday: 'short', timeZone: zone })} ${time}`
  let sameYear = parts.year === today.year
  let day = date.toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: sameYear ? undefined : 'numeric', timeZone: zone })
  return `${day}, ${time}`
}

export function formatInstant(iso: string | undefined, zone: string) {
  if (!iso) return undefined
  let date = new Date(iso)
  if (Number.isNaN(date.getTime())) return undefined
  let local = date.toLocaleString('en-US', {
    weekday: 'short',
    month: 'short',
    day: 'numeric',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23',
    timeZone: zone,
    timeZoneName: 'short',
  })
  return `${local} (${zone}) · ${date.toISOString().replace('.000Z', 'Z')}`
}

export function zonedWallTimeToISO(wall: string, zone: string) {
  let match = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(wall)
  if (!match) return null
  let [, year, month, day, hour, minute] = match.map(Number)
  let target = Date.UTC(year, month - 1, day, hour, minute)
  let guess = target
  for (let attempt = 0; attempt < 3; attempt++) {
    let parts = zoneParts(new Date(guess), zone)
    let seen = Date.UTC(parts.year, parts.month - 1, parts.day, parts.hour, parts.minute)
    if (seen === target) break
    guess += target - seen
  }
  return new Date(guess).toISOString()
}

export function wallTimeInZone(iso: string, zone: string) {
  let parts = zoneParts(new Date(iso), zone)
  return `${parts.year}-${pad(parts.month)}-${pad(parts.day)}T${pad(parts.hour)}:${pad(parts.minute)}`
}

const weekdayNames = ['Sundays', 'Mondays', 'Tuesdays', 'Wednesdays', 'Thursdays', 'Fridays', 'Saturdays']
const weekdayShort = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']

function expandField(field: string, max: number) {
  let values = new Set<number>()
  for (let piece of field.split(',')) {
    let range = /^(\d+)(?:-(\d+))?$/.exec(piece)
    if (!range) return null
    let from = Number(range[1])
    let to = range[2] === undefined ? from : Number(range[2])
    if (from > to || to > max) return null
    for (let value = from; value <= to; value++) values.add(value % 7 === 0 && max === 7 ? 0 : value)
  }
  return [...values].sort((a, b) => a - b)
}

function ordinal(day: number) {
  let suffix = day % 10 === 1 && day !== 11 ? 'st' : day % 10 === 2 && day !== 12 ? 'nd' : day % 10 === 3 && day !== 13 ? 'rd' : 'th'
  return `${day}${suffix}`
}

export function describeCron(cron: string) {
  let fields = cron.trim().split(/\s+/)
  if (fields.length !== 5) return `Cron ${cron.trim()}`
  let [minute, hour, dayOfMonth, month, dayOfWeek] = fields
  let step = /^\*\/(\d+)$/
  if (step.test(minute) && hour === '*' && dayOfMonth === '*' && month === '*' && dayOfWeek === '*') return `Every ${step.exec(minute)![1]} min`
  if (/^\d+$/.test(minute) && step.test(hour) && dayOfMonth === '*' && month === '*' && dayOfWeek === '*') return `Every ${step.exec(hour)![1]} h at :${pad(Number(minute))}`
  if (/^\d+$/.test(minute) && hour === '*' && dayOfMonth === '*' && month === '*' && dayOfWeek === '*') return `Hourly at :${pad(Number(minute))}`
  if (!/^\d+$/.test(minute) || !/^\d+(,\d+)*$/.test(hour) || month !== '*') return `Cron ${cron.trim()}`
  let times = hour
    .split(',')
    .map((value) => `${pad(Number(value))}:${pad(Number(minute))}`)
    .join(', ')
  if (dayOfMonth !== '*') {
    if (dayOfWeek !== '*' || !/^\d+$/.test(dayOfMonth)) return `Cron ${cron.trim()}`
    return `Monthly on the ${ordinal(Number(dayOfMonth))} at ${times}`
  }
  if (dayOfWeek === '*') return `Daily ${times}`
  let days = expandField(dayOfWeek, 7)
  if (!days) return `Cron ${cron.trim()}`
  let key = days.join(',')
  if (key === '1,2,3,4,5') return `Weekdays ${times}`
  if (key === '0,6') return `Weekends ${times}`
  if (key === '0,1,2,3,4,5,6') return `Daily ${times}`
  if (days.length === 1) return `${weekdayNames[days[0]]} ${times}`
  return `${days.map((day) => weekdayShort[day]).join(', ')} ${times}`
}

export function parseDuration(value: string | undefined) {
  if (!value) return null
  let text = value.trim()
  if (!/^(\d+(\.\d+)?(d|h|m|s|ms))+$/.test(text)) return null
  let seconds = 0
  for (let [, amount, unit] of text.matchAll(/(\d+(?:\.\d+)?)(ms|d|h|m|s)/g)) {
    let number = Number(amount)
    seconds += unit === 'd' ? number * 86_400 : unit === 'h' ? number * 3600 : unit === 'm' ? number * 60 : unit === 's' ? number : number / 1000
  }
  return seconds
}

export function durationWords(value: string | undefined) {
  let seconds = parseDuration(value)
  if (seconds === null) return value ?? ''
  if (seconds % 86_400 === 0 && seconds >= 86_400) return `${seconds / 86_400} ${seconds === 86_400 ? 'day' : 'days'}`
  if (seconds % 3600 === 0 && seconds >= 3600) return `${seconds / 3600} h`
  if (seconds % 60 === 0 && seconds >= 60 && seconds < 3600) return `${seconds / 60} min`
  return formatDuration(seconds)
}

export function describeEvery(every: string) {
  return `Every ${durationWords(every)}`
}

export function describeTrigger(trigger: Pick<RoutineTrigger, 'kind' | 'at' | 'cron' | 'every' | 'describe'>, zone: string, now: number) {
  if (trigger.describe) return trigger.describe
  if (trigger.kind === 'once') return trigger.at ? `Once · ${formatWhen(trigger.at, zone, now)}` : 'Once'
  if (trigger.kind === 'cron') return trigger.cron ? describeCron(trigger.cron) : 'Schedule'
  if (trigger.kind === 'interval') return trigger.every ? describeEvery(trigger.every) : 'Interval'
  return 'Webhook'
}

export function describeWhen(routine: Pick<Routine, 'describe' | 'triggers'>, zone: string, now: number) {
  if (routine.describe) return routine.describe
  let triggers = routine.triggers ?? []
  if (triggers.length === 0) return 'No trigger'
  return triggers.map((trigger) => describeTrigger(trigger, zone, now)).join(' · ')
}

export function sessionRefLabel(session: SessionRef | undefined) {
  if (!session) return 'a session'
  let title = session.title?.trim()
  return title ? `“${title}” in ${session.sandboxName}` : `a session in ${session.sandboxName}`
}

export function placeLabel(place: Place | undefined, placeName?: string) {
  let name = placeName || place?.sandbox || place?.template || ''
  if (!place) return 'a new session'
  if (place.kind === 'fork') return `new session in a fork of ${name}`
  if (place.kind === 'template') return `new session from template ${name}`
  return `new session in ${name}`
}

export function describeWhere(routine: Pick<Routine, 'target' | 'action' | 'session' | 'place' | 'placeName'>) {
  if (routine.target) return routine.target
  if (routine.action === 'message') return sessionRefLabel(routine.session)
  return placeLabel(routine.place, routine.placeName)
}

export function sessionRefHref(session: Pick<SessionRef, 'sandboxName' | 'sandboxId' | 'claudeId'> | undefined) {
  if (!session?.claudeId) return null
  return `/sandboxes/${encodeURIComponent(session.sandboxName || session.sandboxId)}/sessions/${encodeURIComponent(session.claudeId)}`
}

export function routineHref(routine: Pick<Routine, 'name' | 'id'>) {
  return `/routines/${encodeURIComponent(routine.name || routine.id)}`
}

export function runSessionHref(run: Run) {
  if (run.session) return sessionRefHref(run.session)
  return null
}

export const runStatusLabels: Record<RunStatus, string> = {
  queued: 'Queued',
  starting: 'Starting',
  delivering: 'Delivering',
  running: 'Running',
  succeeded: 'Succeeded',
  failed: 'Failed',
  skipped: 'Skipped',
  missed: 'Missed',
  cancelled: 'Cancelled',
  expired: 'Expired',
}

export function activeRun(run: Run | undefined) {
  return Boolean(run && (run.status === 'queued' || run.status === 'starting' || run.status === 'delivering' || run.status === 'running'))
}

export function finishedBadly(run: Run | undefined) {
  return Boolean(run && !run.retryAt && (run.status === 'failed' || run.status === 'missed' || run.status === 'expired'))
}

export function attemptLabel(run: Run) {
  let attempt = run.attempt ?? 1
  let tries = Math.max(run.tries ?? 1, attempt)
  return tries > 1 ? `Attempt ${attempt} of ${tries}` : null
}

export function retrySummary(policy: Policy) {
  let tries = policy.tries ?? 1
  return tries > 1 ? `up to ${tries} tries, ${policy.retryAfter || '10m'} apart` : 'no retries'
}

export function runDuration(run: Run, now: number) {
  if (!run.startedAt) return null
  let end = run.finishedAt ? Date.parse(run.finishedAt) : now
  return formatDuration((end - Date.parse(run.startedAt)) / 1000)
}

export const overlapLabels: Record<Policy['overlap'], string> = {
  skip: 'Skip this run',
  queue: 'Queue it after the current one',
  parallel: 'Run them side by side',
}

export const catchupLabels: Record<Policy['catchup'], string> = {
  skip: 'Skip it',
  once: 'Run once when båt is back',
}

export const defaultPolicy: Policy = {
  overlap: 'skip',
  catchup: 'once',
  catchupWindow: '6h',
  maxRunsPerDay: 48,
  timeout: '60m',
  pauseAfterFailures: 3,
  tries: 1,
  retryAfter: '10m',
}

export type RoutineToolKind = 'schedule' | 'suggest'

export function routineToolKind(tool: string | undefined): RoutineToolKind | null {
  if (!tool || !/bat/i.test(tool)) return null
  if (tool.endsWith('__schedule')) return 'schedule'
  if (tool.endsWith('__create_routine')) return 'suggest'
  return null
}

export function parseRoutineId(text: string | undefined) {
  return /\broutine\s+(rt_[A-Za-z0-9_-]+)/.exec(text ?? '')?.[1] ?? null
}

export interface ScheduleInput {
  prompt?: string
  at?: string
  timezone?: string
  name?: string
}

export interface SuggestInput {
  name?: string
  prompt?: string
  cron?: string
  every?: string
  place?: string
  timezone?: string
}

export function parseToolInput<T>(input: string | undefined): T {
  try {
    let value = JSON.parse(input ?? '')
    return value && typeof value === 'object' ? (value as T) : ({} as T)
  } catch {
    return {} as T
  }
}

export function suggestionPlace(place: string | undefined, sandboxName: string) {
  if (place === 'this_session') return 'this session'
  if (place === 'fork') return `fork of ${sandboxName}`
  if (place === 'new_session') return `fresh session in ${sandboxName}`
  return place ?? ''
}

export function suggestionWhen(input: SuggestInput) {
  let base = input.cron ? describeCron(input.cron) : input.every ? describeEvery(input.every) : ''
  return [base, input.timezone].filter(Boolean).join(' ')
}

export function waitingMessages(messages: Message[]) {
  return messages.filter((message) => message.status === 'pending' || message.status === 'delivering')
}

export function troubledMessages(messages: Message[]) {
  return messages.filter((message) => (message.status === 'expired' || message.status === 'failed') && message.kind === 'person')
}

export function sortMessages(messages: Message[]) {
  return [...messages].sort((a, b) => a.seq - b.seq || Date.parse(a.createdAt) - Date.parse(b.createdAt))
}

export function upsertMessage(messages: Message[], message: Message) {
  let index = messages.findIndex((existing) => existing.id === message.id)
  if (index === -1) return sortMessages([...messages, message])
  return sortMessages(messages.map((existing, i) => (i === index ? message : existing)))
}

export function messageSender(message: Message) {
  if (message.kind === 'routine') return `routine ${message.routineName || message.routineId || ''}`.trim()
  if (message.kind === 'person') return message.author ? `${message.author}` : 'you'
  if (message.kind === 'slack') return `Slack · ${message.author}`
  return message.author || 'API'
}

export function messageStateText(message: Message) {
  if (message.status === 'expired') return 'Expired'
  if (message.status === 'failed') return message.error ? `Failed: ${message.error}` : 'Failed'
  if (message.status === 'delivering') return message.stateDetail || 'Sending…'
  if (message.mode === 'interrupt') return message.stateDetail || 'Interrupting Claude'
  return message.stateDetail || 'Waits for the current turn'
}

export function sentBesideTerminal(message: Pick<Message, 'route' | 'kind'>) {
  return message.route === 'channel' && message.kind === 'person'
}

export function fromLabel(from: { kind: string; sender?: string; routine?: string } | undefined) {
  if (!from) return null
  if (from.kind === 'routine') return from.routine ? `from routine · ${from.routine}` : 'from a routine'
  if (from.kind === 'slack') return from.sender ? `from Slack · ${from.sender}` : 'from Slack'
  if (from.sender) return `from ${from.sender}`
  if (from.kind === 'api') return 'from the API'
  return null
}

export const routineSecretName = 'BAT_ROUTINE_URL'
export const tokenSecretName = 'BAT_TOKEN'

export function webhookCurl(url: string) {
  return `curl -fsS -X POST \\\n  -H 'Content-Type: application/json' \\\n  -H "Idempotency-Key: $(uuidgen)" \\\n  --data '{"sha": "abc123", "ref": "refs/heads/main"}' \\\n  '${url}'`
}

export function githubWorkflow(baseUrl: string, name: string) {
  let origin = baseUrl.replace(/\/+$/, '') || 'https://your-bat-server'
  return [
    `name: ${name}`,
    'on:',
    '  push:',
    'jobs:',
    '  routine:',
    '    runs-on: ubuntu-latest',
    '    steps:',
    '      - name: Fire the routine',
    '        id: fire',
    '        env:',
    `          ROUTINE_URL: \${{ secrets.${routineSecretName} }}`,
    '        run: |',
    '          run=$(curl -fsS -X POST \\',
    "            -H 'Content-Type: application/json' \\",
    '            -H "Idempotency-Key: ${{ github.run_id }}-${{ github.run_attempt }}" \\',
    `            --data '{"sha": "\${{ github.sha }}", "ref": "\${{ github.ref }}"}' \\`,
    '            "$ROUTINE_URL" | jq -r \'.runs[0].id\')',
    '          echo "run=$run" >> "$GITHUB_OUTPUT"',
    '      - name: Wait for Claude',
    '        env:',
    `          BAT_TOKEN: \${{ secrets.${tokenSecretName} }}`,
    '        run: |',
    '          for attempt in $(seq 1 120); do',
    `            status=$(curl -fsS -H "Authorization: Bearer $BAT_TOKEN" \\`,
    `              "${origin}/api/v1/runs/\${{ steps.fire.outputs.run }}" | jq -r .status)`,
    '            echo "Run is $status"',
    '            case "$status" in',
    '              succeeded|skipped) exit 0 ;;',
    '              failed|missed|cancelled|expired) exit 1 ;;',
    '            esac',
    '            sleep 30',
    '          done',
    '          exit 1',
  ].join('\n')
}
