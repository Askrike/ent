import type { Sandbox } from './types.ts'

export const autoStopPresets = ['never', '30m', '1h', '2h', '4h', '8h', '1d', '3d', '7d', '30d']

const unitSeconds: Record<string, number> = { d: 86400, h: 3600, m: 60, s: 1 }

export function autoStopSeconds(value: string) {
  if (!value || value === 'never') return 0
  let total = 0
  for (let [, amount, unit] of value.matchAll(/(\d+)([dhms])/g)) total += Number(amount) * unitSeconds[unit]
  return total
}

export function humanAutoStop(seconds: number) {
  if (seconds <= 0) return 'never'
  let minutes = Math.round(seconds / 60)
  let days = Math.floor(minutes / 1440)
  let hours = Math.floor((minutes % 1440) / 60)
  let rest = minutes % 60
  let parts: string[] = []
  if (days) parts.push(days === 1 ? '1 day' : `${days} days`)
  if (hours) parts.push(`${hours} h`)
  if (rest && !days) parts.push(`${rest} min`)
  return parts.join(' ') || 'less than a minute'
}

export function autoStopLabel(value: string) {
  return value === 'never' ? 'Never' : `After ${humanAutoStop(autoStopSeconds(value))} idle`
}

export function autoStopOptions(current: string) {
  let values = [...autoStopPresets]
  if (current && !values.includes(current)) {
    values.push(current)
    values.sort((a, b) => (a === 'never' ? -1 : b === 'never' ? 1 : autoStopSeconds(a) - autoStopSeconds(b)))
  }
  return values.map((value) => ({ value, label: autoStopLabel(value) }))
}

const sourceLabels: Record<string, string> = { user: 'your default', server: 'server default' }

export function autoStopSummary(sandbox: Pick<Sandbox, 'autoStopSeconds' | 'autoStopFrom'>) {
  let seconds = sandbox.autoStopSeconds ?? 0
  let base = seconds > 0 ? `Stops after ${humanAutoStop(seconds)} idle` : 'Never stops by itself'
  let source = sourceLabels[sandbox.autoStopFrom ?? '']
  return source ? `${base} (${source})` : base
}

export function idleNote(sandbox: Pick<Sandbox, 'state' | 'idleSince' | 'autoStopSeconds'>, now: number) {
  if (sandbox.state !== 'running' || !sandbox.idleSince || !sandbox.autoStopSeconds) return null
  let idleSeconds = Math.max(0, (now - Date.parse(sandbox.idleSince)) / 1000)
  if (idleSeconds < 60) return null
  return `Idle for ${humanAutoStop(idleSeconds)}`
}

export function deletionNotice(sandbox: Pick<Sandbox, 'state' | 'deleteAt' | 'deleteWarning'>, zone = 'UTC') {
  if (sandbox.state !== 'stopped' || !sandbox.deleteAt || !sandbox.deleteWarning) return null
  let day = new Date(sandbox.deleteAt).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', timeZone: zone })
  return `Deleted on ${day} unless started`
}

export function defaultAutoStopLabel(sandbox: Pick<Sandbox, 'autoStopSeconds' | 'autoStopFrom' | 'autoStopDefaultSeconds'>) {
  if (sandbox.autoStopFrom === 'sandbox' && sandbox.autoStopDefaultSeconds === undefined) return 'Default'
  let seconds = (sandbox.autoStopFrom === 'sandbox' ? sandbox.autoStopDefaultSeconds : sandbox.autoStopSeconds) ?? 0
  return `Default (${seconds > 0 ? `after ${humanAutoStop(seconds)} idle` : 'never'})`
}
