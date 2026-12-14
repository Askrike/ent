import type { Sandbox, SavedLogin, SavedLoginCreate, SavedLoginUpdate } from './types.ts'

export function sortLogins(logins: SavedLogin[]) {
  return [...logins].sort((a, b) => a.site.localeCompare(b.site) || a.username.localeCompare(b.username))
}

export function ownSandboxes(sandboxes: Sandbox[], userId: string) {
  return sandboxes.filter((sandbox) => sandbox.state !== 'deleting' && (sandbox.userId ?? '') === userId).sort((a, b) => a.name.localeCompare(b.name))
}

export function grantableSandboxes(login: SavedLogin, own: Sandbox[]) {
  return own.filter((sandbox) => !login.sandboxes.includes(sandbox.id))
}

function field(data: FormData, name: string) {
  return String(data.get(name) ?? '')
}

export function newLoginBody(data: FormData): SavedLoginCreate {
  let site = field(data, 'site').trim()
  let username = field(data, 'username').trim()
  let password = field(data, 'password')
  if (!site) throw new Error('Enter the site, for example github.com.')
  if (!username || !password) throw new Error('Enter the username and the password.')
  let totp = field(data, 'totp').trim()
  return { site, username, password, ...(totp ? { totp } : {}), sandboxes: data.getAll('sandboxes').map(String) }
}

export function loginChanges(login: SavedLogin, data: FormData): SavedLoginUpdate {
  let changes: SavedLoginUpdate = {}
  let username = field(data, 'username').trim()
  if (!username) throw new Error('The username cannot be empty.')
  if (username !== login.username) changes.username = username
  let password = field(data, 'password')
  if (password) changes.password = password
  let totp = field(data, 'totp').trim()
  if (data.get('removeTotp')) changes.totp = ''
  else if (totp) changes.totp = totp
  return changes
}
