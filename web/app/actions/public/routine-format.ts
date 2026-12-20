import { formatDuration } from './format.ts'
import type { Message, Place, Policy, Routine, RoutineTrigger, Run, RunStatus, SessionRef } from './types.ts'

export function browserZone() {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
  } catch {
    return 'UTC'
  }
}

const universalZones = new Set(['UTC', 'Etc/UTC', 'UCT', 'Etc/UCT', 'GMT', 'Etc/GMT', 'GMT0', 'Etc/GMT0', 'GMT+0', 'Etc/GMT+0', 'GMT-0', 'Etc/GMT-0', 'Greenwich', 'Etc/Greenwich', 'Universal', 'Etc/Universal', 'Zulu', 'Etc/Zulu'])

export function universalZone(zone: string) {
  return universalZones.has(zone)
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

const formatters = new Map<string, Intl.DateTimeFormat>()

function formatter(options: Intl.DateTimeFormatOptions) {
  let key = JSON.stringify(options)
  let known = formatters.get(key)
  if (!known) {
    known = new Intl.DateTimeFormat('en-US', options)
    formatters.set(key, known)
  }
  return known
}

function zoneParts(date: Date, zone: string) {
  let parts = formatter({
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
    let name = formatter({ timeZone: zone, timeZoneName: 'short' }).formatToParts(date).find((part) => part.type === 'timeZoneName')?.value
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
  if (offset > 1 && offset < 7) return `${formatter({ weekday: 'short', timeZone: zone }).format(date)} ${time}`
  let sameYear = parts.year === today.year
  let day = formatter(sameYear ? { month: 'short', day: 'numeric', timeZone: zone } : { month: 'short', day: 'numeric', year: 'numeric', timeZone: zone }).format(date)
  return `${day}, ${time}`
}

export function formatInstant(iso: string | undefined, zone: string) {
  if (!iso) return undefined
  let date = new Date(iso)
  if (Number.isNaN(date.getTime())) return undefined
  let local = formatter({
    weekday: 'short',
    month: 'short',
    day: 'numeric',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23',
    timeZone: zone,
    timeZoneName: 'short',
  }).format(date)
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

const weekdayLong = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']
const weekdayShort = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']
const monthShort = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
const monthLong = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December']

function aliasIndex(names: string[], offset: number) {
  return Object.fromEntries(names.map((name, index) => [name.toLowerCase(), index + offset]))
}

const monthAliases = aliasIndex(monthShort, 1)
const weekdayAliases = aliasIndex(weekdayShort, 0)

function fieldNumber(text: string, aliases?: Record<string, number>) {
  if (/^\d+$/.test(text)) return Number(text)
  let alias = aliases?.[text.toLowerCase()]
  return alias === undefined ? null : alias
}

export function cronValues(field: string, min: number, max: number, aliases?: Record<string, number>) {
  let values = new Set<number>()
  for (let piece of field.split(',')) {
    let [fromText, toText, ...rest] = piece.split('-')
    if (rest.length > 0 || fromText === undefined) return null
    let from = fieldNumber(fromText, aliases)
    let to = toText === undefined ? from : fieldNumber(toText, aliases)
    if (from === null || to === null || from > to || from < min || to > max) return null
    for (let value = from; value <= to; value++) values.add(max === 7 && value === 7 ? 0 : value)
  }
  return [...values].sort((a, b) => a - b)
}

export function joinWords(items: string[]) {
  if (items.length <= 1) return items.join('')
  return `${items.slice(0, -1).join(', ')} and ${items[items.length - 1]}`
}

function runs(values: number[]) {
  let groups: [number, number][] = []
  for (let value of values) {
    let last = groups[groups.length - 1]
    if (last && value === last[1] + 1) last[1] = value
    else groups.push([value, value])
  }
  return groups
}

function spans(values: number[], word: (value: number) => string) {
  return joinWords(runs(values).map(([from, to]) => (from === to ? word(from) : to === from + 1 ? `${word(from)} and ${word(to)}` : `${word(from)}–${word(to)}`)))
}

export function ordinal(day: number) {
  let suffix = day % 10 === 1 && day !== 11 ? 'st' : day % 10 === 2 && day !== 12 ? 'nd' : day % 10 === 3 && day !== 13 ? 'rd' : 'th'
  return `${day}${suffix}`
}

function cronFallback(cron: string) {
  return `Custom schedule (cron ${cron.trim()})`
}

export function describeCron(cron: string) {
  let fields = cron.trim().split(/\s+/)
  if (fields.length !== 5) return cronFallback(cron)
  let [minute, hour, dayOfMonth, month, dayOfWeek] = fields
  let step = /^\*\/(\d+)$/
  let everyDay = dayOfMonth === '*' && month === '*' && dayOfWeek === '*'
  if (step.test(minute) && hour === '*' && everyDay) {
    let n = Number(step.exec(minute)![1])
    return n === 1 ? 'Every minute' : `Every ${n} minutes`
  }
  if (minute === '*' && hour === '*' && everyDay) return 'Every minute'
  if (!/^\d+$/.test(minute) || Number(minute) > 59) return cronFallback(cron)
  let mm = pad(Number(minute))
  if (step.test(hour) && everyDay) {
    let n = Number(step.exec(hour)![1])
    return n === 1 ? `Every hour at :${mm}` : `Every ${n} hours at :${mm}`
  }
  if (hour === '*' && everyDay) return `Every hour at :${mm}`
  let hours = cronValues(hour, 0, 23)
  let days = dayOfMonth === '*' ? null : cronValues(dayOfMonth, 1, 31)
  let months = month === '*' ? null : cronValues(month, 1, 12, monthAliases)
  let weekdays = dayOfWeek === '*' ? null : cronValues(dayOfWeek, 0, 7, weekdayAliases)
  if (!hours || (dayOfMonth !== '*' && !days) || (month !== '*' && !months) || (dayOfWeek !== '*' && !weekdays)) return cronFallback(cron)
  if (days && weekdays) return cronFallback(cron)
  let at = `at ${joinWords(hours.map((h) => `${pad(h)}:${mm}`))}`
  let monthWords = (list: number[]) => (list.length === 1 ? monthLong[list[0] - 1] : spans(list, (m) => monthShort[m - 1]))
  if (days && months) {
    if (months.length === 1 && days.length === 1) return `Every year on ${monthShort[months[0] - 1]} ${days[0]} ${at}`
    if (months.length === 1) return `Every day ${at}, ${monthShort[months[0] - 1]} ${spans(days, String)}`
    return `Every month on the ${spans(days, ordinal)} ${at} in ${monthWords(months)}`
  }
  let base: string
  if (days) base = `Every month on the ${spans(days, ordinal)} ${at}`
  else if (!weekdays || weekdays.length === 7) base = `Every day ${at}`
  else {
    let key = weekdays.join(',')
    if (key === '1,2,3,4,5') base = `Every weekday ${at}`
    else if (key === '0,6') base = `Every weekend day ${at}`
    else if (weekdays.length === 1) base = `Every ${weekdayLong[weekdays[0]]} ${at}`
    else base = `Every ${joinWords(weekdays.map((day) => weekdayShort[day]))} ${at}`
  }
  return months ? `${base} in ${monthWords(months)}` : base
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
  if (seconds % 3600 === 0 && seconds >= 3600) return `${seconds / 3600}h`
  if (seconds % 60 === 0 && seconds >= 60 && seconds < 3600) return `${seconds / 60}m`
  return formatDuration(seconds)
}

export function longDurationWords(value: string | undefined) {
  let seconds = parseDuration(value)
  if (seconds === null || seconds <= 0) return value ?? ''
  let units: [number, string][] = [
    [86_400, 'day'],
    [3600, 'hour'],
    [60, 'minute'],
  ]
  for (let [size, unit] of units) {
    if (seconds % size === 0) {
      let count = seconds / size
      return count === 1 ? `1 ${unit}` : `${count} ${unit}s`
    }
  }
  return durationWords(value)
}

export function describeEvery(every: string) {
  let words = longDurationWords(every)
  return words.startsWith('1 ') ? `Every ${words.slice(2)}` : `Every ${words}`
}

export function zoneLabel(zone: string) {
  let short = zoneName(zone)
  return short && short !== zone && !/^GMT[+-]/.test(short) ? `${zone} (${short})` : zone
}

export function describeGitHub(repo: string, events: string[], branch: string) {
  let parts: string[] = []
  for (let event of ['push', 'pull_request', 'tag']) {
    if (!events.includes(event)) continue
    if (event === 'push') parts.push(branch ? `a push to ${branch}` : 'a push')
    if (event === 'pull_request') parts.push(branch ? `a pull request into ${branch}` : 'a pull request')
    if (event === 'tag') parts.push('a new tag')
  }
  if (parts.length === 0) return `On GitHub events in ${repo}`
  let listed = parts.length === 1 ? parts[0] : `${parts.slice(0, -1).join(', ')} or ${parts[parts.length - 1]}`
  return `On ${listed} in ${repo}`
}

export function describeTrigger(trigger: Pick<RoutineTrigger, 'kind' | 'at' | 'cron' | 'every' | 'describe' | 'repo' | 'events' | 'branch'>, zone: string, now: number) {
  if (trigger.kind === 'once') return trigger.at ? `Once, ${formatWhen(trigger.at, zone, now)}` : trigger.describe || 'Once'
  if (trigger.kind === 'cron') {
    if (!trigger.cron) return trigger.describe || 'On a schedule'
    let words = describeCron(trigger.cron)
    return words.startsWith('Custom schedule') && trigger.describe ? trigger.describe : words
  }
  if (trigger.kind === 'interval') return trigger.every ? describeEvery(trigger.every) : trigger.describe || 'Every while'
  if (trigger.kind === 'github') return trigger.repo ? describeGitHub(trigger.repo, trigger.events ?? ['push'], trigger.branch ?? '') : trigger.describe || 'On GitHub events'
  return 'When its link is called'
}

export function describeWhen(routine: Pick<Routine, 'describe' | 'triggers' | 'timezone'>, zone: string, now: number) {
  let triggers = routine.triggers ?? []
  if (triggers.length === 0) return 'Only when run by hand'
  let ownZone = routine.timezone || zone
  let words = triggers.map((trigger) => describeTrigger(trigger, trigger.kind === 'once' ? zone : ownZone, now))
  let text = words.length > 1 ? words.map((word, index) => (index === 0 ? word : word.charAt(0).toLowerCase() + word.slice(1))).join(', and ') : words[0]
  let timed = triggers.some((trigger) => trigger.kind === 'cron' && /\bat\b/.test(describeCron(trigger.cron ?? '')))
  return timed && ownZone !== zone ? `${text} (${zoneName(ownZone)})` : text
}

export function humanName(name: string) {
  let words = name.replace(/[-_]+/g, ' ').trim()
  return words ? words.charAt(0).toUpperCase() + words.slice(1) : name
}

export function clipWords(text: string, limit: number) {
  let line = text.replace(/\s+/g, ' ').trim()
  if (line.length <= limit) return line
  let cut = line.slice(0, limit + 1)
  let space = cut.lastIndexOf(' ')
  return `${(space > limit * 0.6 ? cut.slice(0, space) : line.slice(0, limit)).replace(/[\s,.;:]+$/, '')}…`
}

export function isReminder(routine: Pick<Routine, 'reminder' | 'action' | 'triggers'>) {
  if (routine.reminder !== undefined) return routine.reminder
  return routine.action === 'message' && routine.triggers?.length === 1 && routine.triggers[0].kind === 'once'
}

export function routineLabel(routine: Pick<Routine, 'title' | 'name' | 'prompt' | 'reminder' | 'action' | 'triggers'>) {
  if (routine.title?.trim()) return routine.title.trim()
  if (isReminder(routine)) {
    let words = clipWords(routine.prompt ?? '', 48)
    return /^reminder\b/i.test(words) ? words : `Reminder: ${words}`
  }
  return humanName(routine.name)
}

export function titleFromPrompt(prompt: string) {
  let first = (prompt.trim().split(/(?<=[.!?])\s|\n/)[0] ?? '').replace(/[.!?]+$/, '')
  let clause = first.split(/[,;:]\s|\s[–—-]\s/)[0] ?? ''
  let clipped = clipWords(first.length > 40 && clause.length >= 12 && clause.length <= 40 ? clause : first, 40)
  return clipped ? clipped.charAt(0).toUpperCase() + clipped.slice(1) : ''
}

export function sessionRefLabel(session: SessionRef | undefined) {
  if (!session) return 'a session'
  let title = session.title?.trim()
  return title ? `“${title}” in ${session.sandboxName}` : `a session in ${session.sandboxName}`
}

export function placeLabel(place: Place | undefined, placeName?: string) {
  let name = placeName || place?.sandbox || place?.template || ''
  if (!place) return 'in a new session'
  if (place.kind === 'fork') return `in a fresh copy of ${name}`
  if (place.kind === 'template') return `in a new sandbox from ${name}`
  return `in ${name}`
}

export function describeWhere(routine: Pick<Routine, 'action' | 'session' | 'place' | 'placeName'>) {
  if (routine.action === 'message') return routine.session ? `messages ${sessionRefLabel(routine.session)}` : 'messages a deleted session'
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
  if (tries <= 1) return 'no retries'
  return `${retryCount(tries)}, ${durationWords(policy.retryAfter || '10m')} apart`
}

export function retryCount(tries: number) {
  let again = tries - 1
  return again === 1 ? 'retries once' : again === 2 ? 'retries twice' : `retries up to ${again} times`
}

export function triggerRunsPerDay(trigger: Pick<RoutineTrigger, 'kind' | 'cron' | 'every'>) {
  if (trigger.kind === 'once') return 1
  if (trigger.kind === 'webhook' || trigger.kind === 'github') return Infinity
  if (trigger.kind === 'interval') {
    let seconds = parseDuration(trigger.every)
    return seconds ? Math.ceil(86_400 / seconds) : Infinity
  }
  let fields = (trigger.cron ?? '').trim().split(/\s+/)
  if (fields.length !== 5) return Infinity
  let perHour = fields[0] === '*' ? 60 : /^\*\/(\d+)$/.test(fields[0]) ? Math.ceil(60 / Number(fields[0].slice(2))) : (cronValues(fields[0], 0, 59)?.length ?? 60)
  let hours = fields[1] === '*' ? 24 : /^\*\/(\d+)$/.test(fields[1]) ? Math.ceil(24 / Number(fields[1].slice(2))) : (cronValues(fields[1], 0, 23)?.length ?? 24)
  return perHour * hours
}

export function impliedRunsPerDay(triggers: Pick<RoutineTrigger, 'kind' | 'cron' | 'every'>[]) {
  return triggers.reduce((sum, trigger) => sum + triggerRunsPerDay(trigger), 0)
}

export function capMatters(policy: Policy, triggers: Pick<RoutineTrigger, 'kind' | 'cron' | 'every'>[]) {
  return policy.maxRunsPerDay > 0 && policy.maxRunsPerDay < impliedRunsPerDay(triggers)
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
  once: 'Run it once when back',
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

export const entMCPServers = ['ent', 'plugin_ent_ent']

export function isEntTool(tool: string | undefined, name?: string) {
  let match = /^mcp__(.+?)__(.+)$/.exec(tool ?? '')
  return !!match && entMCPServers.includes(match[1]) && (name === undefined || match[2] === name)
}

export function routineToolKind(tool: string | undefined): RoutineToolKind | null {
  if (!tool || !isEntTool(tool)) return null
  if (tool.endsWith('__schedule')) return 'schedule'
  if (tool.endsWith('__create_routine')) return 'suggest'
  return null
}

export function parseRoutineId(text: string | undefined) {
  return /\broutine\s+(rt_[A-Za-z0-9_-]+)/.exec(text ?? '')?.[1] ?? null
}

export function createdDirectly(text: string | undefined) {
  return /^\s*Created routine\s+rt_/.test(text ?? '')
}

export interface ScheduleInput {
  prompt?: string
  at?: string
  timezone?: string
  name?: string
}

export function scheduledInstant(input: ScheduleInput, fallbackZone: string) {
  let at = input.at?.trim()
  if (!at) return undefined
  if (/(Z|[+-]\d{2}:?\d{2})$/i.test(at)) return Number.isNaN(Date.parse(at)) ? undefined : new Date(at).toISOString()
  return zonedWallTimeToISO(at, input.timezone || fallbackZone) ?? undefined
}

const echoedMonths = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']

export function scheduledInstantFromResult(text: string | undefined, resultTime: string | undefined) {
  let match = /\bfor (?:Mon|Tue|Wed|Thu|Fri|Sat|Sun) (\d{1,2}) ([A-Z][a-z]{2}) (\d{2}):(\d{2})\b.*?\bin (?:UTC|the (?:user's )?time zone ([A-Za-z0-9_+\-/]+))\./.exec(text ?? '')
  if (!match) return undefined
  let [, day, monthName, hour, minute, zone = 'UTC'] = match
  let month = echoedMonths.indexOf(monthName)
  if (month < 0) return undefined
  let reference = Date.parse(resultTime ?? '')
  if (Number.isNaN(reference)) reference = Date.now()
  let pad = (value: number | string) => String(value).padStart(2, '0')
  let year = new Date(reference).getUTCFullYear()
  for (let candidate of [year, year + 1]) {
    let instant = zonedWallTimeToISO(`${candidate}-${pad(month + 1)}-${pad(day)}T${hour}:${minute}`, zone)
    if (instant && Date.parse(instant) >= reference - 86_400_000) return instant
  }
  return undefined
}

export interface SuggestInput {
  name?: string
  confirmed?: boolean
  prompt?: string
  cron?: string
  every?: string
  webhook?: boolean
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
  if (place === 'this_session') return 'in this session'
  if (place === 'fork') return `in a fresh copy of ${sandboxName}`
  if (place === 'new_session') return `in ${sandboxName}`
  return place ?? ''
}

export function suggestionWhen(input: SuggestInput) {
  if (input.webhook) return 'When its link is called'
  let base = input.cron ? describeCron(input.cron) : input.every ? describeEvery(input.every) : ''
  return input.timezone && base ? `${base} (${zoneName(input.timezone)})` : base
}

export function upperFirst(text: string) {
  return text ? text.charAt(0).toUpperCase() + text.slice(1) : text
}

export function lowerFirst(text: string) {
  return text ? text.charAt(0).toLowerCase() + text.slice(1) : text
}

function deliveryRank(message: Message) {
  if (message.status === 'delivering') return 0
  return message.mode === 'interrupt' ? 1 : 2
}

export function waitingMessages(messages: Message[]) {
  return messages
    .filter((message) => message.status === 'pending' || message.status === 'delivering')
    .map((message, index) => ({ message, index }))
    .sort((a, b) => deliveryRank(a.message) - deliveryRank(b.message) || a.index - b.index)
    .map(({ message }) => message)
}

export function sortMessages(messages: Message[]) {
  return [...messages].sort((a, b) => a.seq - b.seq || Date.parse(a.createdAt) - Date.parse(b.createdAt))
}

export function upsertMessage(messages: Message[], message: Message) {
  let index = messages.findIndex((existing) => existing.id === message.id)
  if (index === -1) return sortMessages([...messages, message])
  return sortMessages(messages.map((existing, i) => (i === index ? message : existing)))
}

export const terminalDraftNote = 'Waits until the text typed in the terminal is sent or cleared'

export const terminalDraftDetail = 'waiting for the terminal draft'

export function heldByTerminalDraft(message: Pick<Message, 'status' | 'stateDetail'>) {
  return message.status === 'pending' && message.stateDetail === terminalDraftDetail
}

export function deliveryProblem(message: Pick<Message, 'status' | 'stateDetail'>) {
  let detail = message.stateDetail?.trim() ?? ''
  if (message.status !== 'pending' || !detail) return ''
  return /^(could not |there's no room|[^:]* can't start )/i.test(detail) ? upperFirst(detail) : ''
}

export function fromLabel(from: { kind: string; sender?: string; routine?: string } | undefined) {
  if (!from) return null
  if (from.kind === 'reminder') return 'from reminder'
  if (from.kind === 'routine') {
    let title = from.sender && from.sender !== from.routine ? from.sender : from.routine && humanName(from.routine)
    return title ? `from routine · ${title}` : 'from a routine'
  }
  if (from.kind === 'slack') return from.sender ? `from Slack · ${from.sender}` : 'from Slack'
  if (from.kind === 'session') return from.sender ? `Message from ${from.sender}` : 'Message from another session'
  if (from.sender) return `from ${from.sender}`
  if (from.kind === 'api') return 'from the API'
  return null
}

export const routineSecretName = 'ENT_ROUTINE_URL'
export const tokenSecretName = 'ENT_TOKEN'

export function webhookCurl(url: string) {
  return `curl -fsS -X POST \\\n  -H 'Content-Type: application/json' \\\n  -H "Idempotency-Key: $(uuidgen)" \\\n  --data '{"sha": "abc123", "ref": "refs/heads/main"}' \\\n  '${url}'`
}

export const signingSecretName = 'ENT_ROUTINE_SECRET'

export function githubWorkflow(baseUrl: string, name: string, signed = false) {
  let origin = baseUrl.replace(/\/+$/, '') || 'https://your-ent-server'
  let fire = signed
    ? [
        `          ROUTINE_SECRET: \${{ secrets.${signingSecretName} }}`,
        '        run: |',
        `          body='{"sha": "\${{ github.sha }}", "ref": "\${{ github.ref }}"}'`,
        '          signature=$(printf %s "$body" | openssl dgst -sha256 -hmac "$ROUTINE_SECRET" -r | cut -d" " -f1)',
        '          run=$(curl -fsS -X POST \\',
        "            -H 'Content-Type: application/json' \\",
        '            -H "Idempotency-Key: ${{ github.run_id }}-${{ github.run_attempt }}" \\',
        '            -H "X-Hub-Signature-256: sha256=$signature" \\',
        '            --data "$body" \\',
      ]
    : [
        '        run: |',
        '          run=$(curl -fsS -X POST \\',
        "            -H 'Content-Type: application/json' \\",
        '            -H "Idempotency-Key: ${{ github.run_id }}-${{ github.run_attempt }}" \\',
        `            --data '{"sha": "\${{ github.sha }}", "ref": "\${{ github.ref }}"}' \\`,
      ]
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
    ...fire,
    '            "$ROUTINE_URL" | jq -r \'.runs[0].id\')',
    '          echo "run=$run" >> "$GITHUB_OUTPUT"',
    '      - name: Wait for Claude',
    '        env:',
    `          ENT_TOKEN: \${{ secrets.${tokenSecretName} }}`,
    '        run: |',
    '          for attempt in $(seq 1 120); do',
    `            status=$(curl -fsS -H "Authorization: Bearer $ENT_TOKEN" \\`,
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

export type RunEntry = { run: Run; alsoSkipped: number }

export function foldSkippedRuns(runs: Run[]): RunEntry[] {
  let entries: RunEntry[] = []
  for (let run of runs) {
    let previous = entries.at(-1)
    if (previous && run.status === 'skipped' && previous.run.status === 'skipped' && (run.reason ?? '') === (previous.run.reason ?? '')) previous.alsoSkipped++
    else entries.push({ run, alsoSkipped: 0 })
  }
  return entries
}
