import type { App, AppAuthKind, AppConnection, AppRequest, SessionEvent } from './types.ts'

export const connectAppTool = 'mcp__apps__connect_app'

const appToolPattern = /^mcp__apps__([a-z0-9]+)_(.+)$/

export function isConnectAppTool(tool: string | undefined) {
  return tool === connectAppTool
}

export function appTool(tool: string | undefined): { prefix: string; name: string } | null {
  if (!tool || isConnectAppTool(tool)) return null
  let match = appToolPattern.exec(tool)
  return match ? { prefix: match[1], name: match[2] } : null
}

export function toolPrefix(appId: string) {
  return appId.replace(/-/g, '')
}

export function titleCase(word: string) {
  return word ? word[0].toUpperCase() + word.slice(1) : word
}

type NamedApp = Pick<App, 'id' | 'name'> & Partial<Pick<App, 'connection' | 'connections'>>

let knownApps: NamedApp[] = []
let knownAppsLoading: Promise<void> | null = null

export function rememberApps(apps: NamedApp[]) {
  knownApps = apps
}

export function loadAppNames(fetchApps: () => Promise<NamedApp[]>): Promise<void> {
  knownAppsLoading ??= fetchApps().then(rememberApps, () => {
    knownAppsLoading = null
  })
  return knownAppsLoading
}

export function reloadAppNames(fetchApps: () => Promise<NamedApp[]>): Promise<void> {
  knownAppsLoading = null
  return loadAppNames(fetchApps)
}

export function appNameForPrefix(prefix: string, apps: NamedApp[] = knownApps) {
  return apps.find((app) => toolPrefix(app.id) === prefix)?.name ?? titleCase(prefix)
}

export function appToolLabel(tool: string | undefined, apps: NamedApp[] = knownApps) {
  let parts = appTool(tool)
  if (!parts) return null
  let app = apps.find((candidate) => toolPrefix(candidate.id) === parts.prefix)
  if (!app) return `${titleCase(parts.prefix)} · ${parts.name}`
  let account = appConnections(app)
    .map((connection) => connection.account)
    .find((name) => name && parts.name.startsWith(`${name}_`))
  return account ? `${accountLabel(app.name, account)} · ${parts.name.slice(account.length + 1)}` : `${app.name} · ${parts.name}`
}

export function connectInput(input: string | undefined): { app: string; reason: string } {
  try {
    let parsed = JSON.parse(input ?? '') as Record<string, unknown>
    return {
      app: typeof parsed?.app === 'string' ? parsed.app.trim() : '',
      reason: typeof parsed?.reason === 'string' ? parsed.reason.trim() : '',
    }
  } catch {
    return { app: '', reason: '' }
  }
}

export function findAppRequest(requests: AppRequest[], toolUseId: string | undefined) {
  if (!toolUseId) return undefined
  return requests.find((request) => request.toolUseId === toolUseId)
}

export const strayCardDelayMs = 4000

export function strayConnectEvents(requests: Iterable<AppRequest>, sessionId: string, events: SessionEvent[]): SessionEvent[] {
  let shown = new Set(events.filter((event) => event.kind === 'tool_use' && event.toolUseId).map((event) => event.toolUseId))
  let stray: SessionEvent[] = []
  for (let request of requests) {
    if (request.kind === 'pay' || !request.toolUseId || request.claudeId !== sessionId || shown.has(request.toolUseId)) continue
    stray.push({
      id: `app-request-${request.id}`,
      time: request.createdAt,
      kind: 'tool_use',
      tool: connectAppTool,
      toolUseId: request.toolUseId,
      input: JSON.stringify({ app: request.appName, account: request.account, reason: request.reason }),
    })
  }
  return stray.sort((a, b) => a.time.localeCompare(b.time))
}

export type AppTone = 'success' | 'warn' | 'muted' | 'accent'

export function appConnections(app: Pick<App, 'connection' | 'connections'>): AppConnection[] {
  return app.connections ?? (app.connection ? [app.connection] : [])
}

export function listsAccounts(app: Pick<App, 'connection' | 'connections'>) {
  let connections = appConnections(app)
  return connections.length > 1 || connections.some((connection) => !!connection.account)
}

export const accountNameLimit = 16

export function accountName(raw: string) {
  return raw.trim().toLowerCase()
}

export function validAccountName(name: string) {
  return name.length <= accountNameLimit && /^[a-z][a-z0-9]*$/.test(name)
}

export function accountLabel(name: string, account?: string) {
  return account ? `${name} (${account})` : name
}

export function accountToolPrefix(appId: string, account?: string) {
  return `${toolPrefix(appId)}_${account ? `${account}_` : ''}`
}

export function connectionKey(appId: string, account?: string) {
  return account ? `${appId}/${account}` : appId
}

export function appStatus(app: App): { label: string; tone: AppTone } | null {
  if (!app.enabled) return { label: 'Turned off by an admin', tone: 'muted' }
  if (app.needsAdmin) return { label: 'Needs an admin', tone: 'warn' }
  let connections = appConnections(app)
  let signedOut = connections.filter((connection) => connection.status === 'needs_reauth').length
  if (signedOut > 0 && connections.length > 1) return { label: signedOut === connections.length ? (signedOut === 2 ? 'Both accounts need sign-in again' : `All ${signedOut} accounts need sign-in again`) : `${signedOut} of ${connections.length} accounts ${signedOut === 1 ? 'needs' : 'need'} sign-in again`, tone: 'warn' }
  if (signedOut > 0) return { label: 'Needs sign-in again', tone: 'warn' }
  if (connections.length > 1) return { label: `Connected · ${connections.length} accounts`, tone: 'success' }
  if (connections[0]?.status === 'connected') {
    let tools = connections[0].tools
    return { label: tools > 0 ? `Connected · ${tools} ${tools === 1 ? 'tool' : 'tools'}` : 'Connected', tone: 'success' }
  }
  return null
}

export function takesPersonalKey(app: Pick<App, 'auth'>) {
  return app.auth.kind === 'key' && !app.auth.shared
}

export function connectsItself(app: Pick<App, 'auth'>) {
  return app.auth.kind === 'none' || (app.auth.kind === 'key' && !!app.auth.shared)
}

export type AppAction = 'connect' | 'reconnect' | 'key' | 'disconnect' | 'add' | 'none'

export function connectionActions(app: App, connection: AppConnection): AppAction[] {
  if (connectsItself(app)) return []
  if (!app.ready) return ['disconnect']
  if (connection.status === 'needs_reauth') return [takesPersonalKey(app) ? 'key' : 'reconnect', 'disconnect']
  return ['disconnect']
}

export function appActions(app: App): AppAction[] {
  if (connectsItself(app)) return []
  let connections = appConnections(app)
  if (!app.ready) return connections.length > 0 && !listsAccounts(app) ? ['disconnect'] : []
  if (connections.length === 0) return [takesPersonalKey(app) ? 'key' : 'connect']
  if (listsAccounts(app)) return ['add']
  let actions = connectionActions(app, connections[0])
  return connections[0].status === 'connected' ? [...actions, 'add'] : actions
}

export function isConnected(app: App) {
  return app.enabled && appConnections(app).length > 0
}

export function matchesQuery(app: App, query: string) {
  let words = query.toLowerCase().split(/\s+/).filter(Boolean)
  if (words.length === 0) return true
  let haystack = [app.name, app.id, app.description, app.category, app.domain].filter(Boolean).join(' ').toLowerCase()
  return words.every((word) => haystack.includes(word))
}

export interface AppGroup {
  key: string
  title: string
  apps: App[]
}

const byName = (a: App, b: App) => a.name.localeCompare(b.name)

export function waitsForSetup(app: App) {
  return app.enabled && !!app.needsAdmin && appConnections(app).length === 0
}

export const pinnedGroups = ['setup', 'connected']

export function groupApps(apps: App[], query = ''): AppGroup[] {
  let shown = apps.filter((app) => matchesQuery(app, query))
  let setup = shown.filter(waitsForSetup).sort(byName)
  let connected = shown.filter(isConnected).sort(byName)
  let categories = new Map<string, App[]>()
  for (let app of shown) {
    if (isConnected(app) || waitsForSetup(app)) continue
    let category = app.category || 'Other'
    categories.set(category, [...(categories.get(category) ?? []), app])
  }
  let groups: AppGroup[] = []
  if (setup.length) groups.push({ key: 'setup', title: 'Set up for your team', apps: setup })
  if (connected.length) groups.push({ key: 'connected', title: 'Connected', apps: connected })
  for (let category of [...categories.keys()].sort((a, b) => a.localeCompare(b))) {
    groups.push({ key: `category:${category}`, title: category, apps: categories.get(category)!.sort(byName) })
  }
  return groups
}

export type AdminGroupKey = 'setup' | 'on' | 'off'

export function adminGroupOf(app: App): AdminGroupKey {
  if (!app.enabled) return 'off'
  return app.needsAdmin ? 'setup' : 'on'
}

export function adminAppGroups(apps: App[], pinned: ReadonlyMap<string, AdminGroupKey> = new Map()): AppGroup[] {
  let groupOf = (app: App) => pinned.get(app.id) ?? adminGroupOf(app)
  let setup = apps.filter((app) => groupOf(app) === 'setup').sort(byName)
  let on = apps.filter((app) => groupOf(app) === 'on').sort(byName)
  let off = apps.filter((app) => groupOf(app) === 'off').sort(byName)
  let groups: AppGroup[] = []
  if (setup.length) groups.push({ key: 'setup', title: 'Needs setup', apps: setup })
  if (on.length) groups.push({ key: 'on', title: 'On', apps: on })
  if (off.length) groups.push({ key: 'off', title: 'Off', apps: off })
  return groups
}

export function authorizeHref(appId: string, options: { request?: string; returnTo?: string; account?: string } = {}) {
  let params = new URLSearchParams()
  if (options.request) params.set('request', options.request)
  if (options.account) params.set('account', options.account)
  if (options.returnTo) params.set('return', options.returnTo)
  let query = params.toString()
  return `/api/v1/apps/${encodeURIComponent(appId)}/authorize${query ? `?${query}` : ''}`
}

export function settingsReturn(appId: string) {
  return `/settings/apps?connect=${encodeURIComponent(appId)}`
}

export function appInitial(name: string) {
  let letter = /[\p{L}\p{N}]/u.exec(name)?.[0] ?? '?'
  return letter.toUpperCase()
}

const appLogoFiles: Record<string, string> = {
  asana: 'asana.svg',
  atlassian: 'atlassian.svg',
  box: 'box.svg',
  canva: 'canva.svg',
  clickup: 'clickup.svg',
  close: 'close.png',
  cloudflare: 'cloudflare.svg',
  'ent-garden': 'ent.svg',
  figma: 'figma.svg',
  gmail: 'gmail.svg',
  granola: 'granola.svg',
  hubspot: 'hubspot.svg',
  intercom: 'intercom.svg',
  linear: 'linear.svg',
  neon: 'neon.svg',
  notion: 'notion.svg',
  outlook: 'outlook.svg',
  paypal: 'paypal.svg',
  'paypal-sandbox': 'paypal.svg',
  posthog: 'posthog.svg',
  sentry: 'sentry.svg',
  slack: 'slack.svg',
  stripe: 'stripe.svg',
  supabase: 'supabase.svg',
  vercel: 'vercel.svg',
  webflow: 'webflow.svg',
  zapier: 'zapier.svg',
}

export function appLogo(id: string) {
  let file = Object.hasOwn(appLogoFiles, id) ? appLogoFiles[id] : undefined
  return file ? `/app-logos/${file}` : undefined
}

export interface AppCategory {
  key: string
  title: string
  count: number
}

export function appCategories(groups: AppGroup[]): AppCategory[] {
  return groups.map((group) => ({ key: group.key, title: group.title, count: group.apps.length }))
}

export function appHue(id: string) {
  let hash = 0
  for (let char of id) hash = (hash * 31 + char.charCodeAt(0)) >>> 0
  return hash % 360
}

function text(data: FormData, name: string) {
  return String(data.get(name) ?? '').trim()
}

export interface CustomAppBody {
  name: string
  mcpUrl: string
  description?: string
  authKind: AppAuthKind
  clientId?: string
  clientSecret?: string
  header?: string
  prefix?: string
  keyUrl?: string
  shared?: boolean
  sharedKey?: string
}

export function withScheme(url: string) {
  return !url || /^[a-z][a-z0-9+.-]*:\/\//i.test(url) ? url : `https://${url}`
}

export function customAppBody(data: FormData): CustomAppBody {
  let kind = text(data, 'authKind')
  let authKind: AppAuthKind = kind === 'key' || kind === 'none' ? kind : 'oauth'
  let body: CustomAppBody = { name: text(data, 'name'), mcpUrl: withScheme(text(data, 'mcpUrl')), authKind }
  let description = text(data, 'description')
  if (description) body.description = description
  if (authKind === 'oauth') {
    let clientId = text(data, 'clientId')
    let clientSecret = text(data, 'clientSecret')
    if (clientId) body.clientId = clientId
    if (clientSecret) body.clientSecret = clientSecret
  }
  if (authKind === 'key') {
    let header = text(data, 'header')
    let prefix = String(data.get('prefix') ?? '')
    let keyUrl = text(data, 'keyUrl')
    if (header) body.header = header
    if (prefix.trim()) body.prefix = prefix
    if (keyUrl) body.keyUrl = keyUrl
    if (data.get('shared')) {
      body.shared = true
      let sharedKey = text(data, 'sharedKey')
      if (sharedKey) body.sharedKey = sharedKey
    }
  }
  return body
}

export interface AppSettingsBody {
  clientId?: string
  clientSecret?: string
  sharedKey?: string
}

export function appSettingsBody(app: App, data: FormData): AppSettingsBody {
  let body: AppSettingsBody = {}
  if (data.has('clientId')) {
    let clientId = text(data, 'clientId')
    if (clientId !== (app.auth.clientId ?? '')) body.clientId = clientId
  }
  let clientSecret = text(data, 'clientSecret')
  if (clientSecret) body.clientSecret = clientSecret
  let sharedKey = text(data, 'sharedKey')
  if (sharedKey) body.sharedKey = sharedKey
  return body
}

export function takesClient(app: Pick<App, 'auth'>) {
  return app.auth.kind === 'oauth'
}

export function takesSharedKey(app: Pick<App, 'auth'>) {
  return app.auth.kind === 'key' && !!app.auth.shared
}

export function hostOf(url: string | undefined) {
  if (!url) return ''
  try {
    return new URL(url).host.replace(/^www\./, '')
  } catch {
    return ''
  }
}

export const connectWaitLimitMs = 10 * 60_000

export function connectHint(authKind: AppAuthKind, name: string, claudeWaiting = true) {
  let after = claudeWaiting ? 'Claude carries on by itself once it’s connected.' : 'Claude has stopped waiting, so tell it once it’s connected.'
  if (authKind === 'slack') return `Each step happens here. Slack opens in a new tab when it needs you. ${after}`
  if (authKind === 'key') return `Paste your ${name} key here. ${after}`
  if (authKind === 'custom') return `Add ${name} here, then connect it. ${after}`
  return `${name}’s sign-in opens in a new tab. ${after}`
}
