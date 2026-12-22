export function formatMemory(megabytes: number) {
  if (megabytes === 0 || megabytes >= 1024) {
    let gigabytes = megabytes / 1024
    return `${Number.isInteger(gigabytes) ? gigabytes : gigabytes.toFixed(1)} GB`
  }
  return `${megabytes} MB`
}

export function formatCopied(bytes: number) {
  let megabytes = Math.floor(bytes / 1048576)
  return megabytes < 1024 ? `${megabytes} MB` : `${(megabytes / 1024).toFixed(1)} GB`
}

export function formatDisk(gigabytes: number) {
  if (gigabytes >= 1000) return `${(gigabytes / 1000).toFixed(gigabytes % 1000 === 0 ? 0 : 1)} TB`
  return `${Math.round(gigabytes)} GB`
}

export function formatDuration(seconds: number) {
  if (seconds < 60) return `${Math.max(0, Math.floor(seconds))}s`
  let minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes}m`
  let hours = Math.floor(minutes / 60)
  if (hours < 24) return `${hours}h ${minutes % 60}m`
  let days = Math.floor(hours / 24)
  return `${days}d ${hours % 24}h`
}

export function since(iso: string | undefined, now: number) {
  if (!iso) return null
  let seconds = (now - Date.parse(iso)) / 1000
  return seconds < 60 ? '<1m' : formatDuration(seconds)
}

export function timeUntil(iso: string | undefined, now: number) {
  if (!iso) return null
  let seconds = (Date.parse(iso) - now) / 1000
  if (seconds <= 0) return 'now'
  if (seconds <= 60) return 'in a minute'
  return `in ${formatDuration(Math.ceil(seconds / 60) * 60)}`
}

export function timeAgo(iso: string | undefined, now: number) {
  if (!iso) return 'never'
  let seconds = (now - Date.parse(iso)) / 1000
  if (seconds < 45) return 'just now'
  return `${formatDuration(seconds).split(' ')[0]} ago`
}

const dateFormatters = new Map<string, Intl.DateTimeFormat>()

function dateFormatter(zone: string) {
  let known = dateFormatters.get(zone)
  if (!known) {
    known = new Intl.DateTimeFormat('en-US', {
      month: 'short',
      day: 'numeric',
      year: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
      hourCycle: 'h23',
      timeZone: zone,
      timeZoneName: 'short',
    })
    dateFormatters.set(zone, known)
  }
  return known
}

export function formatDate(iso: string | undefined, zone = 'UTC') {
  let date = new Date(iso ?? '')
  if (!iso || Number.isNaN(date.getTime())) return '—'
  return dateFormatter(zone).format(date)
}

export function percent(value: number, max: number) {
  if (!max) return 0
  return Math.max(0, Math.min(100, (value / max) * 100))
}

export const transitionalStates = new Set(['pending', 'creating', 'starting', 'stopping', 'moving', 'deleting'])

export const stateLabels: Record<string, string> = {
  pending: 'Pending',
  creating: 'Creating',
  starting: 'Starting',
  running: 'Running',
  stopping: 'Stopping',
  moving: 'Moving',
  stopped: 'Stopped',
  deleting: 'Deleting',
  error: 'Error',
  online: 'Online',
  draining: 'Draining',
  offline: 'Offline',
}

export function sizeSummary(sandbox: { cpus: number; memoryMB: number; diskGB: number }) {
  return `${sandbox.cpus} vCPU · ${formatMemory(sandbox.memoryMB)} · ${sandbox.diskGB} GB`
}

export function firstSessionCommands(sandbox: string | undefined) {
  return sandbox ? `ent claude ${cliQuote(sandbox)}` : 'ent new\nent claude'
}

export function cliQuote(value: string) {
  return /^[A-Za-z0-9_\-./=:@]+$/.test(value) ? value : `'${value.replaceAll("'", `'\\''`)}'`
}

const sentenceStarters = new Set(['the', 'this', 'that', 'these', 'those', 'invalid', 'no', 'not', 'could', 'unknown', 'a', 'an', 'you', 'your', 'only', 'names', 'there', 'nobody', 'nothing', 'it', 'its', 'too', 'pick', 'give', 'paste', 'enter', 'choose', 'write', 'unexpected'])

export function asSentence(message: string) {
  let first = /^[a-z]+(?=[\s:,;'])/.exec(message)?.[0]
  return first && sentenceStarters.has(first) ? message.charAt(0).toUpperCase() + message.slice(1) : message
}

export function asTypedName(value: string) {
  return value.toLowerCase().replace(/[\s_]/g, '-')
}

export function invalidNameMessage(value: string) {
  let name = value.trim()
  if (!name) return 'Enter a name.'
  if (/[^a-z0-9-]/.test(name)) return 'Use only lowercase letters, digits and dashes.'
  if (name.startsWith('-') || name.endsWith('-')) return 'A name can’t start or end with a dash.'
  if (!/[a-z]/.test(name)) return 'A name needs at least one letter.'
  return 'Use at most 40 characters.'
}

export function forkNameFor(source: string) {
  return source.slice(0, 40 - '-fork'.length).replace(/-+$/, '') + '-fork'
}
