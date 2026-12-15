import type { LoginField, LoginFieldKind, Sandbox, SavedLogin, SavedLoginCreate, SavedLoginUpdate, SiteLoginRequest } from './types.ts'

export const defaultLoginFields: LoginField[] = [
  { name: 'username', label: 'Username or email', kind: 'text' },
  { name: 'password', label: 'Password', kind: 'secret' },
  { name: 'totp', label: '2FA secret', kind: 'totp', optional: true },
]

export const totpHint = 'The setup key behind the QR code. ent makes the six-digit codes, so Claude can sign in again later.'

export function requestFields(request: Pick<SiteLoginRequest, 'fields'>) {
  return request.fields?.length ? request.fields : defaultLoginFields
}

export function savedFields(login: SavedLogin) {
  return login.fields?.length ? login.fields : defaultLoginFields
}

export function filledFields(login: SavedLogin) {
  let fields = savedFields(login)
  if (!login.filled) return fields.filter((field) => field.kind !== 'totp' || login.hasTotp)
  return fields.filter((field) => login.filled?.includes(field.name))
}

export function isFilled(login: SavedLogin, field: LoginField) {
  return filledFields(login).some((entry) => entry.name === field.name)
}

export function displayField(fields: LoginField[]) {
  return fields.find((field) => field.name === 'username') ?? fields.find((field) => field.kind === 'text')
}

export function lowerLabel(label: string) {
  return /^.[A-Z]/.test(label) ? label : label.charAt(0).toLowerCase() + label.slice(1)
}

export function fieldsTitle(fields: LoginField[]) {
  let shown = fields.filter((field) => !field.optional || field.kind !== 'totp')
  let names = shown.map((field) => field.name).join(',')
  if (names === 'username,password') return 'Username and password'
  if (shown.length === 0 || shown.length > 3) return 'Enter your login details'
  let labels = shown.map((field, index) => (index === 0 ? field.label : lowerLabel(field.label)))
  return labels.length === 1 ? labels[0] : `${labels.slice(0, -1).join(', ')} and ${labels[labels.length - 1]}`
}

export function loginAccount(login: SavedLogin) {
  if (login.username) return login.username
  return filledFields(login)
    .filter((field) => field.kind !== 'totp')
    .map((field) => field.label)
    .join(' · ')
}

export function forgetsText(login: SavedLogin) {
  if (login.via) return `ent forgets that this site signs in with ${signInProvider(login.via)?.name ?? login.via}.`
  let labels = filledFields(login).map((field) => field.label.toLowerCase())
  let list = labels.length > 1 ? `${labels.slice(0, -1).join(', ')} and ${labels[labels.length - 1]}` : (labels[0] ?? 'values')
  return `ent forgets the ${list} of this login.`
}

export function fieldName(label: string) {
  return label
    .toLowerCase()
    .trim()
    .split(/[^a-z0-9]+/)
    .filter(Boolean)
    .join('_')
    .slice(0, 40)
}

export function newField(label: string, kind: LoginFieldKind, existing: LoginField[]): LoginField {
  let trimmed = label.trim()
  let name = fieldName(trimmed)
  if (!name) throw new Error('Name the field, for example PIN or Customer number.')
  if (existing.some((field) => field.name === name)) throw new Error(`There is already a ${trimmed} field.`)
  return { name, label: trimmed, kind }
}

export function inputAttributes(field: LoginField) {
  if (field.kind === 'secret') return { type: 'password' as const, autocomplete: field.name === 'password' ? 'current-password' : 'off' }
  if (field.kind === 'totp') return { type: 'text' as const, autocomplete: 'off' }
  let account = field.name === 'username' || field.name === 'email'
  return { type: 'text' as const, autocomplete: account ? 'username' : 'off' }
}

export function fieldHint(field: LoginField) {
  return field.hint || (field.kind === 'totp' ? totpHint : '')
}

export function collapsedByDefault(field: LoginField) {
  return field.optional === true && field.kind === 'totp'
}

function field(data: FormData, name: string) {
  return String(data.get(name) ?? '')
}

function cleanValue(entry: LoginField, raw: string) {
  return entry.kind === 'secret' ? raw : raw.trim()
}

export function fieldValues(fields: LoginField[], data: FormData) {
  let values: Record<string, string> = {}
  for (let entry of fields) {
    let value = cleanValue(entry, field(data, `field:${entry.name}`))
    if (value) values[entry.name] = value
    else if (!entry.optional) throw new Error(`Enter the ${entry.label.toLowerCase()}.`)
  }
  return values
}

export interface SignInProvider {
  host: string
  name: string
  logo: string
  example: string
}

export const signInProviders: SignInProvider[] = [
  { host: 'google.com', name: 'Google', logo: '/app-logos/google.svg', example: 'you@gmail.com' },
  { host: 'github.com', name: 'GitHub', logo: '/app-logos/github.svg', example: 'your GitHub user name' },
  { host: 'microsoft.com', name: 'Microsoft', logo: '/app-logos/microsoft.svg', example: 'you@outlook.com' },
  { host: 'apple.com', name: 'Apple', logo: '/app-logos/apple.svg', example: 'you@icloud.com' },
]

export function signInProvider(host: string | undefined) {
  return host ? signInProviders.find((provider) => provider.host === host) : undefined
}

export const viaAccountField: LoginField = { name: 'username', label: 'Account', kind: 'text' }

export function loginHost(site: string) {
  let host = site.trim().toLowerCase().replace(/^[a-z]+:\/\//, '').split(/[/?#]/)[0].split('@').pop() ?? ''
  return host.replace(/^www\./, '').split(':')[0].replace(/\.$/, '')
}

export function parseSites(raw: string) {
  let hosts: string[] = []
  for (let part of raw.split(/[\s,]+/)) {
    let host = loginHost(part)
    if (host && !hosts.includes(host)) hosts.push(host)
  }
  return hosts
}

export function otherSitesText(login: SavedLogin) {
  return (login.otherSites ?? []).join(', ')
}

function hostUnder(host: string, domains: string[]) {
  return domains.some((domain) => host === domain || host.endsWith(`.${domain}`))
}

export function servesRequest(login: SavedLogin, request: Pick<SiteLoginRequest, 'site' | 'domains'>) {
  let host = loginHost(request.site)
  let sites = [login.site, ...(login.otherSites ?? [])].map(loginHost)
  if (hostUnder(host, login.domains?.length ? login.domains : sites)) return true
  return sites.some((site) => hostUnder(site, request.domains?.length ? request.domains : [host]))
}

function withOtherSites<T extends SavedLoginCreate>(body: T, data: FormData): T {
  let others = parseSites(field(data, 'otherSites'))
  return others.length > 0 ? { ...body, otherSites: others } : body
}

export function viaLoginBody(via: string, data: FormData): SavedLoginCreate {
  let site = field(data, 'site').trim()
  if (!site) throw new Error('Enter the site, for example linear.app.')
  let provider = signInProvider(via)
  let account = field(data, `field:${viaAccountField.name}`).trim()
  if (!account) throw new Error(`Enter the ${provider?.name ?? via} account the site signs in with.`)
  return withOtherSites({ site, via, fields: [], values: { username: account }, sandboxes: data.getAll('sandboxes').map(String) }, data)
}

export function newLoginBody(fields: LoginField[], data: FormData): SavedLoginCreate {
  let site = field(data, 'site').trim()
  if (!site) throw new Error('Enter the site, for example github.com.')
  if (!fields.some((entry) => !entry.optional)) throw new Error('Add at least one field.')
  return withOtherSites({ site, fields, values: fieldValues(fields, data), sandboxes: data.getAll('sandboxes').map(String) }, data)
}

export function loginChanges(login: SavedLogin, data: FormData): SavedLoginUpdate {
  let values: Record<string, string> = {}
  let shown = displayField(savedFields(login))
  for (let entry of savedFields(login)) {
    if (data.get(`remove:${entry.name}`)) {
      values[entry.name] = ''
      continue
    }
    let value = cleanValue(entry, field(data, `field:${entry.name}`))
    if (entry.name === shown?.name && login.username) {
      if (!value) throw new Error(`The ${entry.label.toLowerCase()} cannot be empty.`)
      if (value !== login.username) values[entry.name] = value
      continue
    }
    if (value) values[entry.name] = value
  }
  let changes: SavedLoginUpdate = Object.keys(values).length > 0 ? { values } : {}
  if (data.has('otherSites')) {
    let others = parseSites(field(data, 'otherSites')).filter((host) => host !== loginHost(login.site))
    if (others.join(',') !== (login.otherSites ?? []).join(',')) changes.otherSites = others
  }
  return changes
}

export function sortLogins(logins: SavedLogin[]) {
  return [...logins].sort((a, b) => a.site.localeCompare(b.site) || a.username.localeCompare(b.username))
}

export function ownSandboxes(sandboxes: Sandbox[], userId: string) {
  return sandboxes.filter((sandbox) => sandbox.state !== 'deleting' && (sandbox.userId ?? '') === userId).sort((a, b) => a.name.localeCompare(b.name))
}

export function claudeCreator(login: SavedLogin, sandboxes: Pick<Sandbox, 'id' | 'name'>[]) {
  let by = login.createdBy
  if (!by) return null
  let name = sandboxes.find((sandbox) => sandbox.id === by.sandboxId)?.name || by.sandboxName || 'a sandbox'
  return { text: `Created by Claude in ${name}`, at: by.at, generated: by.generated === true }
}

export function revealPath(login: SavedLogin) {
  return `/api/v1/logins/${encodeURIComponent(login.id)}/reveal`
}

export function grantableSandboxes(login: SavedLogin, own: Sandbox[]) {
  return own.filter((sandbox) => !login.sandboxes.includes(sandbox.id))
}

export function matchesLoginSearch(login: SavedLogin, query: string, sandboxNames: (id: string) => string) {
  let words = query.toLowerCase().split(/\s+/).filter(Boolean)
  if (words.length === 0) return true
  let haystack = [
    login.site,
    ...(login.otherSites ?? []),
    login.username,
    login.label ?? '',
    loginAccount(login),
    login.via ?? '',
    signInProvider(login.via)?.name ?? '',
    login.hasTotp ? '2fa' : '',
    login.createdBy ? 'claude' : '',
    ...login.sandboxes.map(sandboxNames),
  ]
    .join('\n')
    .toLowerCase()
  return words.every((word) => haystack.includes(word))
}

export function siteInitial(site: string) {
  let host = site.replace(/^[a-z]+:\/\//i, '').replace(/^www\./i, '')
  return (host.match(/[a-z0-9]/i)?.[0] ?? '?').toUpperCase()
}
