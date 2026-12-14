import type { UserStatus } from './types.ts'

export const userPageSize = 50

export type UserSort = 'created' | 'login' | 'seen' | 'hours' | 'sandboxes' | 'running'

export const userSorts: { key: UserSort; label: string }[] = [
  { key: 'created', label: 'Signed up' },
  { key: 'seen', label: 'Last seen' },
  { key: 'hours', label: 'Running hours' },
  { key: 'running', label: 'Running now' },
  { key: 'sandboxes', label: 'Sandboxes' },
  { key: 'login', label: 'Login' },
]

export const signedUpRanges = [
  { key: '', label: 'Any time' },
  { key: '1d', label: 'Last 24 hours' },
  { key: '7d', label: 'Last 7 days' },
  { key: '30d', label: 'Last 30 days' },
]

export const seenRanges = [
  { key: '', label: 'Any time' },
  { key: '1d', label: 'Last 24 hours' },
  { key: '7d', label: 'Last 7 days' },
  { key: '30d', label: 'Last 30 days' },
  { key: 'idle30d', label: 'Not in 30 days' },
]

export type UserFilters = {
  q: string
  status: '' | UserStatus
  signedUp: string
  seen: string
  sort: UserSort
  order: 'asc' | 'desc'
  page: number
}

const statuses: UserStatus[] = ['active', 'invited', 'suspended']

function pick<T extends string>(value: string | null, allowed: readonly T[], fallback: T): T {
  return value !== null && (allowed as readonly string[]).includes(value) ? (value as T) : fallback
}

export function parseUserFilters(params: URLSearchParams): UserFilters {
  let sort = pick(params.get('sort'), userSorts.map((s) => s.key), 'created')
  let page = Number.parseInt(params.get('page') ?? '1', 10)
  return {
    q: (params.get('q') ?? '').trim().slice(0, 100),
    status: pick(params.get('status'), ['', ...statuses] as const, ''),
    signedUp: pick(params.get('signedUp'), signedUpRanges.map((r) => r.key), ''),
    seen: pick(params.get('seen'), seenRanges.map((r) => r.key), ''),
    sort,
    order: pick(params.get('order'), ['asc', 'desc'] as const, sort === 'login' ? 'asc' : 'desc'),
    page: Number.isFinite(page) && page > 0 ? page : 1,
  }
}

export function filtersSearch(filters: UserFilters) {
  let params = new URLSearchParams()
  if (filters.q) params.set('q', filters.q)
  if (filters.status) params.set('status', filters.status)
  if (filters.signedUp) params.set('signedUp', filters.signedUp)
  if (filters.seen) params.set('seen', filters.seen)
  if (filters.sort !== 'created') params.set('sort', filters.sort)
  if (filters.order !== (filters.sort === 'login' ? 'asc' : 'desc')) params.set('order', filters.order)
  if (filters.page > 1) params.set('page', String(filters.page))
  let text = params.toString()
  return text ? `?${text}` : ''
}

export function usersApiPath(filters: UserFilters) {
  let params = new URLSearchParams({ sort: filters.sort, order: filters.order, limit: String(userPageSize), offset: String((filters.page - 1) * userPageSize) })
  if (filters.q) params.set('q', filters.q)
  if (filters.status) params.set('status', filters.status)
  if (filters.signedUp) params.set('created_after', filters.signedUp)
  if (filters.seen === 'idle30d') params.set('seen_before', '30d')
  else if (filters.seen) params.set('seen_after', filters.seen)
  return `/api/v1/admin/users?${params}`
}

export function formatBytes(bytes: number) {
  if (bytes < 1024) return `${bytes} B`
  let units = ['KB', 'MB', 'GB', 'TB']
  let value = bytes / 1024
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit++
  }
  return `${value >= 10 ? Math.round(value) : value.toFixed(1)} ${units[unit]}`
}

export function formatHours(hours: number) {
  if (hours === 0) return '0 h'
  if (hours < 0.1) return '<0.1 h'
  return `${hours < 10 ? hours.toFixed(1) : Math.round(hours)} h`
}

export const statusTones: Record<UserStatus, string> = { active: 'success', invited: 'warn', suspended: 'danger' }

export const statusLabels: Record<UserStatus, string> = { active: 'Active', invited: 'Invited', suspended: 'Suspended' }

export const flagLabels: Record<string, string> = {
  egress: 'High egress',
  new_account_egress: 'New account, high egress',
  sustained_cpu: 'Sustained CPU',
  creation_burst: 'Many new sandboxes',
}

export function flagLabel(kind: string) {
  return flagLabels[kind] ?? kind
}

export function githubAge(iso: string | undefined, now: number) {
  if (!iso) return null
  let days = Math.floor((now - Date.parse(iso)) / 86_400_000)
  if (!Number.isFinite(days) || days < 0) return null
  let text = days < 1 ? 'less than a day' : days < 60 ? `${days} ${days === 1 ? 'day' : 'days'}` : days < 730 ? `${Math.floor(days / 30)} months` : `${Math.floor(days / 365)} years`
  return { text: `On GitHub for ${text}`, young: days < 30 }
}

export function userAgentLabel(agent: string) {
  if (!agent) return 'Unknown device'
  if (/^Go-http-client|^ent\//i.test(agent)) return 'ent CLI'
  let browser = /Edg\//.test(agent) ? 'Edge' : /Firefox\//.test(agent) ? 'Firefox' : /Chrome\//.test(agent) ? 'Chrome' : /Safari\//.test(agent) ? 'Safari' : ''
  let system = /iPhone|iPad/.test(agent) ? 'iOS' : /Android/.test(agent) ? 'Android' : /Mac OS X|Macintosh/.test(agent) ? 'macOS' : /Windows/.test(agent) ? 'Windows' : /Linux/.test(agent) ? 'Linux' : ''
  if (browser && system) return `${browser} on ${system}`
  return browser || system || agent.slice(0, 40)
}

export function auditDetails(details: Record<string, unknown> | undefined) {
  if (!details) return ''
  return Object.entries(details)
    .map(([key, value]) => `${key}: ${typeof value === 'object' && value !== null ? compactJSON(value) : String(value)}`)
    .join(' · ')
}

function compactJSON(value: object) {
  let entries = Object.entries(value).filter(([, v]) => v !== null && v !== undefined)
  return entries.map(([k, v]) => `${k} ${typeof v === 'object' ? JSON.stringify(v) : String(v)}`).join(', ')
}

export function chartMax(values: number[]) {
  let peak = Math.max(0, ...values)
  if (peak <= 4) return Math.max(1, Math.ceil(peak))
  let magnitude = 10 ** Math.floor(Math.log10(peak))
  for (let step of [1, 2, 2.5, 5, 10]) {
    if (peak <= step * magnitude) return step * magnitude
  }
  return peak
}
