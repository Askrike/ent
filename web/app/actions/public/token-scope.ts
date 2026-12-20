import type { ApiToken } from './types.ts'

export type TokenReach = 'all' | 'own' | 'chosen'
export type TokenAccess = 'full' | 'read' | 'custom'

export interface PermissionRow {
  id: string
  label: string
  short: string
  choices: { value: string; label: string; short: string }[]
}

export const readPermissions = ['sandboxes:read', 'sessions:read', 'templates:read', 'routines:read']

export const permissionRows: PermissionRow[] = [
  {
    id: 'sandboxes',
    label: 'Sandboxes',
    short: 'sandboxes',
    choices: [
      { value: 'sandboxes:read', label: 'See them', short: 'read' },
      { value: 'sandboxes:write', label: 'Create, start, stop and delete', short: 'manage' },
    ],
  },
  { id: 'exec', label: 'Commands, terminals and files', short: 'commands', choices: [{ value: 'sandboxes:exec', label: 'Allowed', short: '' }] },
  {
    id: 'sessions',
    label: 'Claude sessions',
    short: 'sessions',
    choices: [
      { value: 'sessions:read', label: 'Read them', short: 'read' },
      { value: 'sessions:write', label: 'Start and message them', short: 'send' },
    ],
  },
  { id: 'ports', label: 'Ports', short: 'ports', choices: [{ value: 'ports:write', label: 'Share and unshare', short: '' }] },
  {
    id: 'templates',
    label: 'Templates',
    short: 'templates',
    choices: [
      { value: 'templates:read', label: 'See them', short: 'read' },
      { value: 'templates:write', label: 'Save and delete', short: 'manage' },
    ],
  },
  {
    id: 'routines',
    label: 'Routines',
    short: 'routines',
    choices: [
      { value: 'routines:read', label: 'See them and their runs', short: 'read' },
      { value: 'routines:write', label: 'Create, change, run and delete', short: 'manage' },
    ],
  },
]

export function permissionRowsFor(reach: TokenReach): PermissionRow[] {
  if (reach === 'all') return permissionRows
  return permissionRows.map((row) =>
    row.id === 'routines' ? { ...row, choices: [{ value: 'routines:read', label: 'See the runs in its sandboxes', short: 'runs' }] } : row,
  )
}

export function permissionsFor(access: TokenAccess, choices: Record<string, string>, reach: TokenReach = 'all') {
  if (access === 'full') return []
  if (access === 'read') return readPermissions
  return permissionRowsFor(reach)
    .map((row) => row.choices.find((choice) => choice.value === choices[row.id])?.value)
    .filter((value): value is string => Boolean(value))
}

export function canCreateSandboxes(permissions: string[]) {
  return permissions.length === 0 || permissions.includes('sandboxes:write')
}

function sameSet(a: string[], b: string[]) {
  return a.length === b.length && a.every((item) => b.includes(item))
}

export function permissionsLabel(permissions: string[] | undefined) {
  if (!permissions?.length) return 'Full access'
  if (sameSet(permissions, readPermissions)) return 'Read-only'
  let parts: string[] = []
  for (let row of permissionRows) {
    let choice = row.choices.find((option) => permissions.includes(option.value))
    if (choice) parts.push(choice.short ? `${row.short} (${choice.short})` : row.short)
  }
  let text = parts.join(', ')
  return text.charAt(0).toUpperCase() + text.slice(1)
}

export function tokenAccessLabel(token: ApiToken) {
  if (token.connector) return 'Connected app'
  let access = permissionsLabel(token.permissions)
  if (!token.limited) return `${access}; all sandboxes`
  let sandboxes = token.sandboxes ?? []
  let chosen = sandboxes.filter((sandbox) => !sandbox.created).map((sandbox) => sandbox.name)
  let created = sandboxes.length - chosen.length
  let creates = canCreateSandboxes(token.permissions ?? [])
  let reach = !creates ? (chosen.length > 0 ? `only ${chosen.join(', ')}` : 'no sandboxes') : chosen.length > 0 ? `${chosen.join(', ')} and sandboxes it creates` : 'only sandboxes it creates'
  if (created > 0) reach += ` (${created} so far)`
  return `${access}; ${reach}`
}

export function tokenAccessHint(access: TokenAccess, permissions: string[], reach: TokenReach = 'all') {
  if (access === 'full') return 'It can do everything you can.'
  if (access === 'read') return reach === 'all' ? 'It can list and read your sandboxes, sessions, templates and routines, and change nothing.' : 'It can list and read sandboxes, their sessions and routine runs, and your templates, and change nothing.'
  if (permissions.length === 0) return 'Pick at least one permission.'
  return 'It can only do what you allow here. Settings, environment variables, saved logins, apps and tokens stay with full-access tokens.'
}

export function tokenReachHint(reach: TokenReach, permissions: string[]) {
  let creates = canCreateSandboxes(permissions)
  switch (reach) {
    case 'own':
      return creates
        ? 'It starts with no sandboxes and reaches only the ones it creates, never your other sandboxes or settings, and it can’t change routines.'
        : 'Without permission to create sandboxes it would reach none. Pick sandboxes instead, or let it manage sandboxes.'
    case 'chosen':
      return creates
        ? 'It reaches only the sandboxes you pick and the ones it creates, never your other sandboxes or settings, and it can’t change routines.'
        : 'It reaches only the sandboxes you pick, never your other sandboxes or settings, and it can’t change routines.'
  }
  return ''
}

export function tokenScopeBlocked(access: TokenAccess, reach: TokenReach, permissions: string[]) {
  if (access === 'custom' && permissions.length === 0) return true
  return reach === 'own' && !canCreateSandboxes(permissions)
}
