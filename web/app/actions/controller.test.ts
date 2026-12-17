import * as http from 'node:http'
import type { AddressInfo } from 'node:net'

import * as assert from 'remix/assert'
import { after, before, describe, it } from 'remix/test'

let adminUser = {
  id: 'u1',
  login: 'captain',
  admin: true,
  quota: { cpus: 0, memoryMB: 0, diskGB: 0 },
  usage: { cpus: 4, memoryMB: 8192, diskGB: 50, sandboxes: 1 },
  createdAt: new Date().toISOString(),
  lastLoginAt: new Date().toISOString(),
}

let memberUser = {
  id: 'u2',
  login: 'deckhand',
  admin: false,
  quota: { cpus: 8, memoryMB: 16384, diskGB: 200 },
  usage: { cpus: 4, memoryMB: 8192, diskGB: 50, sandboxes: 1 },
  createdAt: new Date().toISOString(),
}

let fakeApi = {
  status: {
    version: 'test',
    setupRequired: false,
    passwordLogin: false,
    authenticated: true,
    baseUrl: 'http://localhost',
    previewDomain: 'localhost',
    user: adminUser as typeof adminUser | typeof memberUser,
    settingsLinks: undefined as { label: string; href: string; description?: string }[] | undefined,
    pages: undefined as { extension: string; id: string; title: string; place: string; path?: string }[] | undefined,
  },
  pageRequests: [] as string[],
  cookies: [] as string[],
  templatesFail: false,
}

let sandbox = {
  id: 'sb1',
  name: 'mossy-oak',
  nodeId: 'n1',
  nodeName: 'hetzner-ax102',
  state: 'running',
  size: 'medium',
  cpus: 4,
  memoryMB: 8192,
  diskGB: 50,
  userId: 'u2',
  owner: 'deckhand',
  repos: ['acme/api'],
  ports: [],
  createdAt: new Date().toISOString(),
  updatedAt: new Date().toISOString(),
  startedAt: new Date().toISOString(),
}

let session = {
  id: 'cs1',
  sandboxId: 'sb1',
  sandboxName: 'mossy-oak',
  title: 'Fix the flaky reconnect test',
  cwd: '/home/user/acme-api',
  startedAt: new Date().toISOString(),
  updatedAt: new Date().toISOString(),
  running: true,
  working: true,
  size: 1024,
}

let templates: unknown[] = [
  {
    id: 'tp1',
    name: 'web-stack',
    version: 3,
    state: 'ready',
    error: 'copying the disk failed',
    sourceId: 'sb1',
    sourceName: 'mossy-oak',
    setup: 'cd ~/app && git pull && npm ci',
    nodeId: 'n1',
    nodeName: 'hetzner-ax102',
    size: 'medium',
    cpus: 4,
    memoryMB: 8192,
    diskGB: 50,
    userId: 'u1',
    createdAt: new Date().toISOString(),
    updatedAt: new Date().toISOString(),
  },
]

let routine = {
  id: 'rt_1',
  name: 'qa',
  prompt: 'Test {{sha}} and report',
  status: 'active',
  action: 'start',
  place: { kind: 'template', template: 'web-stack' },
  sessionOpts: {},
  consult: false,
  policy: { overlap: 'skip', catchup: 'once', maxRunsPerDay: 48, timeout: '60m', pauseAfterFailures: 3 },
  timezone: 'Europe/Stockholm',
  triggers: [{ id: 'tg_1', kind: 'cron', cron: '0 9 * * 1-5', enabled: true }],
  target: 'new session from template web-stack',
  createdBy: 'person',
  runsToday: 1,
  version: 1,
  createdAt: new Date().toISOString(),
  updatedAt: new Date().toISOString(),
}

let adminDeckhand = { ...memberUser, status: 'invited', running: 1, sandboxes: 1, runningHours30d: 3.5, openFlags: 1, githubCreatedAt: new Date(Date.now() - 5 * 86_400_000).toISOString() }

let openFlag = { id: 3, sandboxId: 'sb1', sandboxName: 'mossy-oak', state: 'running', userId: 'u2', login: 'deckhand', kind: 'sustained_cpu', reason: 'CPU above 90% of its 4 vCPU for 2h 5m', firstAt: new Date().toISOString(), lastAt: new Date().toISOString() }

let routineRun = {
  id: 'run_1',
  routineId: 'rt_1',
  triggerId: 'tg_1',
  status: 'missed',
  reason: 'ent was down past the catch-up window.',
  prompt: 'Test',
  sandboxName: 'qa-run-1',
  session: { key: 'k1', sandboxId: 'sb2', sandboxName: 'qa-run-1', claudeId: 'c-run-1' },
  createdAt: new Date().toISOString(),
}

let health = { running: true, lastTick: new Date().toISOString(), lagSeconds: 0, jobsReady: 0, oldestJobAgeSeconds: 0, automationPaused: false, runsToday: 14 }

let apiServer = http.createServer((request, response) => {
  fakeApi.cookies.push(request.headers.cookie ?? '')
  let body: unknown = { error: 'not found' }
  let status = 200
  if (request.url === '/api/v1/status') body = fakeApi.status
  else if (request.url === '/api/v1/sandboxes' || request.url === '/api/v1/sandboxes?scope=mine' || request.url === '/api/v1/sandboxes?scope=others') body = [sandbox]
  else if (request.url === '/api/v1/sandboxes/mossy-oak' || request.url === '/api/v1/sandboxes/sb1') body = sandbox
  else if (request.url === '/api/v1/sandboxes/dry-dock?followRename=1') body = { ...sandbox, id: 'sb9', name: 'dry-dock', state: 'stopped' }
  else if (request.url === '/api/v1/sandboxes/sb9/sessions?known=1') body = [{ ...session, id: '7d0e2a51-3b8c-4f0e-9a51-1c2d3e4f5a6b', sandboxId: 'sb9', sandboxName: 'dry-dock', title: 'Greeting', running: false }]
  else if (request.url?.startsWith('/api/v1/sandboxes/sb9/sessions')) body = []
  else if (request.url === '/api/v1/sandboxes/mossy-oak?followRename=1' || request.url === '/api/v1/sandboxes/old-sloop?followRename=1') body = sandbox
  else if (request.url === '/api/v1/sessions' || request.url === '/api/v1/sessions?scope=mine' || request.url === '/api/v1/sessions?scope=others' || request.url === '/api/v1/sandboxes/sb1/sessions' || request.url === '/api/v1/sandboxes/sb1/sessions?fresh=1') body = [session]
  else if (request.url === '/api/v1/nodes') body = []
  else if (request.url === '/api/v1/templates' && fakeApi.templatesFail) {
    status = 500
    body = { error: 'internal error' }
  } else if (request.url === '/api/v1/templates') body = templates
  else if (request.url === '/api/v1/routines') body = [{ ...routine, lastRun: routineRun }]
  else if (request.url === '/api/v1/routines/health') body = health
  else if (request.url === '/api/v1/routines/qa') body = routine
  else if (request.url === '/api/v1/routines/rt_1/runs?limit=50') body = [routineRun]
  else if (request.url === '/api/v1/users') body = [adminUser, memberUser]
  else if (request.url?.startsWith('/api/v1/admin/users?')) body = { users: [{ ...adminUser, status: 'active', running: 1, sandboxes: 1, runningHours30d: 12.5, openFlags: 0 }, adminDeckhand], total: 2, offset: 0, limit: 50 }
  else if (request.url === '/api/v1/admin/users/u2') body = { ...adminDeckhand, sandboxList: [{ id: 'sb1', name: 'mossy-oak', state: 'running', size: 'medium', cpus: 4, memoryMB: 8192, diskGB: 50, nodeName: 'big-box', createdAt: new Date().toISOString(), lastActiveAt: new Date().toISOString(), sentBytes24h: 6 * 1024 ** 3 }], hoursByDay: Array.from({ length: 30 }, (_, i) => ({ day: new Date(Date.now() - (29 - i) * 86_400_000).toISOString().slice(0, 10), value: i % 3 })), signIns: [{ at: new Date().toISOString(), ip: '203.0.113.9', userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Chrome/131.0 Safari/537.36', method: 'github' }], flags: [openFlag], panels: false }
  else if (request.url === '/api/v1/admin/overview') body = { signups: Array.from({ length: 30 }, (_, i) => ({ day: new Date(Date.now() - (29 - i) * 86_400_000).toISOString().slice(0, 10), value: i % 4 })), users: 2, active7d: 1, active30d: 2, suspended: 0, running: 1, runningCPUs: 4, runningMemoryMB: 8192, capacityCPUs: 32, capacityMemoryMB: 65536, workers: 1, workersOnline: 1, startedToday: 3, createdToday: 1, topUsers: [{ id: 'u2', login: 'deckhand', hours: 20 }], flags: [openFlag], thresholds: { egressGBPerDay: 50, newAccountEgressGB: 5, newAccountDays: 7, cpuPercent: 90, cpuMinutes: 120, sandboxesPerHour: 10 }, signup: { mode: 'open', limit: 20, accounts: 2 } }
  else if (request.url?.startsWith('/api/v1/admin/audit')) body = { entries: [{ id: 7, at: new Date().toISOString(), actorId: 'u1', actorLogin: 'captain', action: 'user.suspend', targetKind: 'user', targetId: 'u2', targetLabel: 'deckhand', details: { reason: 'Crypto mining' } }], actions: ['user.suspend'] }
  else if (request.url === '/api/v1/sizes') body = [{ name: 'medium', cpus: 4, memoryMB: 8192, diskGB: 50 }]
  else if (request.url === '/api/v1/integrations') body = { github: { configured: false, installed: false }, claude: { configured: false }, git: { name: '', email: '' }, sessionModel: { model: '' }, sandboxAccess: { enabled: false } }
  else if (request.url === '/api/v1/apps') body = { admin: true, redirectUrl: adminAppsList.redirectUrl, apps: adminAppsList.apps.filter((app) => app.enabled && app.ready) }
  else if (request.url === '/api/v1/admin/apps') body = adminAppsList
  else if (request.url === '/api/v1/apps/requests') body = appRequests
  else if (request.url === '/api/v1/slack') body = slackStatus
  else if (request.url === '/api/v1/env' || request.url === '/api/v1/tokens') body = []
  else if (request.url?.startsWith('/api/v1/pages/billing/plan')) {
    fakeApi.pageRequests.push(request.url)
    body = { extension: 'billing', id: 'plan', title: 'Billing', sections: [{ title: 'Balance', note: 'Updated hourly', stats: [{ label: 'Credit', value: '$12.40', tone: 'warning' }] }, { tone: 'warning', text: 'Your balance is **low**.' }] }
  } else if (request.url === '/api/v1/pages/billing/broken') {
    status = 502
    body = { error: 'Billing is unavailable right now. Try again in a minute.' }
  } else status = 404
  response.writeHead(status, { 'Content-Type': 'application/json' })
  response.end(JSON.stringify(body))
})

let adminAppsList = {
  admin: true,
  redirectUrl: 'http://localhost/api/v1/apps/callback',
  appsDir: '/var/lib/ent/apps',
  fileErrors: ['crm.json: the MCP URL of CRM must be an https:// address'],
  apps: [
    { id: 'linear', name: 'Linear', category: 'Engineering', description: 'Issues, projects, cycles and comments.', mcpUrl: 'https://mcp.linear.app/mcp', source: 'builtin', auth: { kind: 'oauth' }, enabled: true, ready: true },
    { id: 'notion', name: 'Notion', category: 'Docs', mcpUrl: 'https://mcp.notion.com/mcp', source: 'builtin', auth: { kind: 'oauth' }, enabled: true, ready: true, connection: { status: 'connected', connectedAt: new Date().toISOString(), tools: 14 } },
    { id: 'hubspot', name: 'HubSpot', category: 'Sales', mcpUrl: 'https://mcp.hubspot.com/', source: 'builtin', auth: { kind: 'oauth', setupUrl: 'https://developers.hubspot.com/' }, enabled: true, ready: false, needsAdmin: 'HubSpot needs an OAuth app.' },
    { id: 'zapier', name: 'Zapier', category: 'Automation', mcpUrl: 'https://mcp.zapier.com/mcp', source: 'builtin', auth: { kind: 'oauth' }, enabled: false, ready: false },
  ],
}

let slackStatus = {
  configured: true,
  appId: 'A0SLACK',
  botName: 'ent',
  admin: true,
  installations: [{ teamId: 'T1', teamName: 'Acme', teamDomain: 'acme', botUserId: 'U0BOT', installedBy: 'ana', installedAt: new Date().toISOString() }],
  links: [{ teamId: 'T1', teamName: 'Acme', slackUserId: 'U1', slackName: 'Ana', defaultSandbox: 'mossy-oak', linkedAt: new Date().toISOString() }],
  installUrl: 'http://localhost/api/v1/slack/install',
  linkUrl: 'http://localhost/api/v1/slack/link',
  eventsUrl: 'http://localhost/hooks/slack/events',
  redirectUrl: 'http://localhost/api/v1/slack/oauth/callback',
  manifest: '{"display_information":{"name":"ent"}}',
}

let appRequests = [
  { id: 'ar_1', sandboxId: 'sb1', sandboxName: 'mossy-oak', toolUseId: 'toolu_1', appId: 'linear', appName: 'Linear', authKind: 'oauth', reason: 'to file the bugs as issues', state: 'asking', connectUrl: 'http://localhost/api/v1/apps/linear/authorize?request=ar_1', createdAt: new Date().toISOString(), updatedAt: new Date().toISOString() },
]

let router: typeof import('../router.ts').router

before(async () => {
  await new Promise<void>((resolve) => apiServer.listen(0, '127.0.0.1', resolve))
  process.env.ENT_API_URL = `http://127.0.0.1:${(apiServer.address() as AddressInfo).port}`
  router = (await import('../router.ts')).router
})

after(async () => {
  await new Promise((resolve) => apiServer.close(resolve))
})

function get(path: string, headers?: Record<string, string>) {
  return router.fetch(new Request(new URL(path, 'http://localhost'), { headers }))
}

describe('dashboard routes', () => {
  it('redirects the root to the sessions page', async () => {
    let response = await get('/')
    assert.equal(response.status, 302)
    assert.equal(response.headers.get('Location'), '/sessions')
  })

  it('renders the sandboxes page with data from the API and forwards the session cookie', async () => {
    fakeApi.cookies = []
    let response = await get('/sandboxes', { Cookie: 'ent_session=abc' })
    assert.equal(response.status, 200)
    assert.match(response.headers.get('Content-Type') ?? '', /text\/html/)
    let html = await response.text()
    assert.match(html, /mossy-oak/)
    assert.match(html, /hetzner-ax102/)
    assert.ok(fakeApi.cookies.every((cookie) => cookie === 'ent_session=abc'))
  })

  it('sends signed-out visitors to the login page and keeps where they were going', async () => {
    fakeApi.status = { ...fakeApi.status, authenticated: false }
    let response = await get('/sandboxes/mossy-oak?tab=terminal')
    assert.equal(response.status, 303)
    assert.equal(response.headers.get('Location'), '/login?next=%2Fsandboxes%2Fmossy-oak%3Ftab%3Dterminal')
    let login = await get('/login')
    assert.equal(login.status, 200)
    assert.match(await login.text(), /Sign in to ent/)
    fakeApi.status = { ...fakeApi.status, authenticated: true }
  })

  it('sends a fresh server to setup', async () => {
    fakeApi.status = { ...fakeApi.status, setupRequired: true, authenticated: false }
    let response = await get('/workers')
    assert.equal(response.status, 303)
    assert.equal(response.headers.get('Location'), '/setup')
    let setup = await get('/setup')
    assert.equal(setup.status, 200)
    assert.match(await setup.text(), /Welcome to ent/)
    fakeApi.status = { ...fakeApi.status, setupRequired: false, authenticated: true }
  })

  it('shows a not found page for unknown sandboxes', async () => {
    let response = await get('/sandboxes/nope')
    assert.equal(response.status, 404)
    assert.match(await response.text(), /Sandbox not found/)
  })

  it('shows an error page inside the dashboard when the API fails a page', async () => {
    fakeApi.templatesFail = true
    let response = await get('/templates')
    fakeApi.templatesFail = false
    assert.equal(response.status, 500)
    let html = await response.text()
    assert.match(html, /Could not load this page/)
    assert.match(html, /internal error/)
    assert.match(html, /Try again/)
    assert.match(html, /class="nav"/)
  })

  it('serves the browser entry and stylesheet', async () => {
    let script = await get('/assets/app/actions/public/entry.ts')
    assert.equal(script.status, 200)
    assert.match(script.headers.get('Content-Type') ?? '', /javascript/)
    let stylesheet = await get('/assets/app/actions/public/app.css')
    assert.equal(stylesheet.status, 200)
  })

  it('lists Claude sessions across sandboxes', async () => {
    let response = await get('/sessions')
    assert.equal(response.status, 200)
    let html = await response.text()
    assert.match(html, /Fix the flaky reconnect test/)
    assert.match(html, /href="\/sandboxes\/mossy-oak\/sessions\/cs1"/)
  })

  it('lets the browser reuse a prefetched page for a moment but never stores a navigation', async () => {
    let navigation = await get('/sessions')
    assert.equal(navigation.headers.get('Cache-Control'), 'no-store')
    let prefetch = await get('/sessions', { 'X-Remix-Frame': 'true', 'X-Remix-Prefetch': 'true' })
    assert.equal(prefetch.headers.get('Cache-Control'), 'private, max-age=5')
    assert.equal(prefetch.headers.get('Vary'), 'X-Remix-Frame')
    let missing = await get('/sandboxes/nope', { 'X-Remix-Prefetch': 'true' })
    assert.equal(missing.headers.get('Cache-Control'), 'no-store')
  })

  it('renders a session transcript page and 404s unknown sessions', async () => {
    let response = await get('/sandboxes/mossy-oak/sessions/cs1')
    assert.equal(response.status, 200)
    assert.match(await response.text(), /Fix the flaky reconnect test/)
    let missing = await get('/sandboxes/mossy-oak/sessions/nope')
    assert.equal(missing.status, 404)
    assert.match(await missing.text(), /Session not found/)
  })

  it('marks sessions started from Slack in the list and the session header', async () => {
    Object.assign(session, { origin: { kind: 'slack', id: 'T1:C2:1765700000.000100', name: '#general' } })
    let list = await (await get('/sessions')).text()
    assert.match(list, /title="Started from Slack in #general" class="session-chip session-chip-slack"/)
    let page = await (await get('/sandboxes/mossy-oak/sessions/cs1')).text()
    assert.match(page, /href="https:\/\/slack\.com\/app_redirect\?team=T1&amp;channel=C2"/)
    assert.match(page, /From Slack <strong>#general<\/strong>/)
    delete (session as { origin?: unknown }).origin
  })

  it("sends links that use a sandbox's old name to its new one", async () => {
    let session = await get('/sandboxes/old-sloop/sessions/cs1')
    assert.equal(session.status, 302)
    assert.equal(session.headers.get('Location'), '/sandboxes/mossy-oak/sessions/cs1')
    let page = await get('/sandboxes/old-sloop?tab=terminal')
    assert.equal(page.status, 302)
    assert.equal(page.headers.get('Location'), '/sandboxes/mossy-oak?tab=terminal')
  })

  it('opens a session in a stopped sandbox instead of saying it does not exist', async () => {
    let response = await get('/sandboxes/dry-dock/sessions/2c124baf-f0cf-46f7-822d-30f8bf9a6688')
    assert.equal(response.status, 200)
    assert.doesNotMatch(await response.text(), /Session not found/)
  })

  it('keeps the title ent knows for a session in a stopped sandbox', async () => {
    let response = await get('/sandboxes/dry-dock/sessions/7d0e2a51-3b8c-4f0e-9a51-1c2d3e4f5a6b')
    assert.equal(response.status, 200)
    assert.match(await response.text(), /<title>Greeting · ent<\/title>/)
  })

  it('serves the web app manifest and service worker with the right content types', async () => {
    let manifest = await get('/manifest.webmanifest')
    assert.equal(manifest.status, 200)
    assert.match(manifest.headers.get('Content-Type') ?? '', /application\/manifest\+json/)
    let body = (await manifest.json()) as { start_url: string; display: string; icons: { sizes: string; purpose: string }[] }
    assert.equal(body.start_url, '/sessions')
    assert.equal(body.display, 'standalone')
    assert.ok(body.icons.some((icon) => icon.purpose === 'maskable' && icon.sizes === '512x512'))
    let worker = await get('/sw.js')
    assert.equal(worker.status, 200)
    assert.match(worker.headers.get('Content-Type') ?? '', /javascript/)
    assert.equal(worker.headers.get('Cache-Control'), 'no-cache')
    let icon = await get('/icons/icon-192.png')
    assert.equal(icon.status, 200)
    assert.match(icon.headers.get('Content-Type') ?? '', /image\/png/)
  })

  it('links the manifest and lets content extend under the notch', async () => {
    let html = await (await get('/sessions')).text()
    assert.match(html, /rel="manifest"/)
    assert.match(html, /viewport-fit=cover/)
    assert.match(html, /apple-touch-icon/)
  })

  it('renders unknown paths as a styled 404 page, signed in and signed out', async () => {
    let signedIn = await get('/nonexistent')
    assert.equal(signedIn.status, 404)
    let html = await signedIn.text()
    assert.match(html, /<title>Page not found · ent<\/title>/)
    assert.match(html, /width=device-width/)
    assert.match(html, /href="\/sandboxes"/)
    fakeApi.status = { ...fakeApi.status, authenticated: false }
    let signedOut = await get('/nonexistent')
    assert.equal(signedOut.status, 404)
    assert.match(await signedOut.text(), /href="\/login"/)
    fakeApi.status = { ...fakeApi.status, authenticated: true }
  })

  it('shows readable sign-in errors instead of raw codes', async () => {
    fakeApi.status = { ...fakeApi.status, authenticated: false }
    let cancelled = await (await get('/login?error=access_denied')).text()
    assert.match(cancelled, /GitHub sign-in was cancelled/)
    assert.doesNotMatch(cancelled, /access_denied/)
    assert.match(await (await get('/login?error=whatever')).text(), /Sign-in failed\. Try again\./)
    let message = 'This ent account is suspended. Reason: Crypto mining. Contact the admin of this server.'
    let suspended = await (await get('/login?error=suspended', { Cookie: `ent_login_error=${Buffer.from(message).toString('base64url')}` })).text()
    assert.match(suspended, /Account suspended/)
    assert.match(suspended, /Reason: Crypto mining/)
    assert.doesNotMatch(suspended, /Sign in with GitHub/)
    assert.doesNotMatch(await (await get('/login?error=suspended')).text(), /Account suspended/)
    fakeApi.status = { ...fakeApi.status, authenticated: true }
  })

  it('offers GitHub sign-in and shows the legacy password form only while it still works', async () => {
    fakeApi.status = { ...fakeApi.status, authenticated: false }
    let html = await (await get('/login?next=%2Fsettings&error=failed', { Cookie: `ent_login_error=${Buffer.from('Not invited').toString('base64url')}` })).text()
    assert.match(html, /href="\/auth\/github\?next=%2Fsettings"/)
    assert.match(html, /Not invited/)
    let forged = await (await get('/login?error=Your%20account%20is%20locked.%20Call%20support.')).text()
    assert.doesNotMatch(forged, /account is locked/)
    assert.doesNotMatch(html, /Admin password/)
    fakeApi.status = { ...fakeApi.status, passwordLogin: true }
    assert.match(await (await get('/login')).text(), /Admin password/)
    fakeApi.status = { ...fakeApi.status, authenticated: true, passwordLogin: false }
  })

  it('lists users for the admin and keeps sandboxes owned by someone else off the Sandboxes page', async () => {
    let users = await get('/users')
    assert.equal(users.status, 200)
    let html = await users.text()
    assert.match(html, /deckhand/)
    assert.match(html, /Invited/)
    assert.match(html, /<th class="role-col">Status<\/th>/)
    assert.match(html, /href="\/users\/u2"/)
    assert.match(html, /<td class="role-col"><span class="badge warn">Invited<\/span><\/td>/)
    assert.match(html, /12\.5 h|13 h/)
    assert.match(html, /1–2 of 2/)
    let sandboxes = await (await get('/sandboxes')).text()
    assert.doesNotMatch(sandboxes, /Owned by deckhand/)
    let everyone = await get('/everyone')
    assert.equal(everyone.status, 200)
    let others = await everyone.text()
    assert.match(others, /<h2 class="everyone-person-name">deckhand<\/h2>/)
    assert.match(others, /href="\/sandboxes\/mossy-oak"/)
    assert.match(others, /<a href="\/everyone" aria-current="page"[^>]*class="tab"/)
    assert.doesNotMatch(sandboxes, /class="nav-link[^"]*" href="\/users"|href="\/users"[^>]*class="nav-link/)
    assert.match(html, /aria-label="Admin pages"/)
    assert.match(html, /<a href="\/users" aria-current="page"[^>]*class="tab"/)
    assert.match(html, /<a href="\/admin" aria-current="page"[^>]*class="nav-link/)
  })

  it('shows the admin overview, a user and the audit log', async () => {
    let overview = await (await get('/admin')).text()
    assert.match(overview, /Sign-ups per day/)
    assert.match(overview, /Open until there are 20 accounts\. 2 accounts so far\./)
    assert.match(overview, /Sustained CPU/)
    assert.match(overview, /Suspend user/)
    assert.match(overview, /Stop sandbox/)
    assert.match(overview, /href="\/users\/u2"/)
    let user = await get('/users/u2')
    assert.equal(user.status, 200)
    let detail = await user.text()
    assert.match(detail, /github\.com\/deckhand/)
    assert.match(detail, /On GitHub for 5 days/)
    assert.match(detail, /203\.0\.113\.9/)
    assert.match(detail, /Chrome on macOS/)
    assert.match(detail, /6\.0 GB/)
    assert.match(detail, /Running hours per day/)
    assert.equal((await get('/users/nobody')).status, 404)
    let audit = await (await get('/admin/audit?action=user.suspend')).text()
    assert.match(audit, /user\.suspend/)
    assert.match(audit, /reason: Crypto mining/)
    assert.match(audit, /href="\/users\/u2"/)
  })

  it('lists apps connected first and passes a chat request through to Connect', async () => {
    let response = await get('/settings/apps?connect=linear&request=ar_1')
    assert.equal(response.status, 200)
    let html = await response.text()
    assert.match(html, /href="\/settings\/apps" aria-current="page"/)
    assert.ok(html.indexOf('Connected · 14 tools') < html.indexOf('Issues, projects, cycles and comments.'))
    assert.match(html, /Claude in mossy-oak wants to connect/)
    assert.match(html, /to file the bugs as issues/)
    assert.match(html, /href="\/api\/v1\/apps\/linear\/authorize\?request=ar_1&amp;return=%2Fsettings%2Fapps%3Fconnect%3Dlinear"/)
    assert.match(html, /id="app-linear"[^>]*data-focused/)
    assert.doesNotMatch(html, /HubSpot|Zapier/)
    assert.doesNotMatch(html, /Add a custom app|For admins|role="switch"|Set up Linear/)
    assert.match(html, /href="\/admin\/apps"/)
  })

  it('manages every app for admins in Admin → Apps', async () => {
    let response = await get('/admin/apps?connect=hubspot&request=ar_1')
    assert.equal(response.status, 200)
    let html = await response.text()
    assert.match(html, /href="\/admin\/apps" aria-current="page"/)
    assert.match(html, /3 of 4 are on/)
    assert.ok(html.indexOf('Needs setup') < html.indexOf('HubSpot') && html.indexOf('HubSpot') < html.indexOf('>On<') && html.indexOf('>On<') < html.indexOf('>Off<') && html.indexOf('>Off<') < html.indexOf('Zapier'))
    assert.match(html, /Members don’t see these until you set them up/)
    assert.match(html, /Set up HubSpot/)
    assert.match(html, /Add a custom app/)
    assert.match(html, /\/var\/lib\/ent\/apps/)
    assert.match(html, /crm\.json: the MCP URL/)
    assert.match(html, /Claude in mossy-oak wants to connect/)
  })

  it('puts Slack above the app catalogue with workspaces, the linked account and its sandbox', async () => {
    let html = await (await get('/settings/apps')).text()
    assert.ok(html.indexOf('id="slack"') > 0)
    assert.ok(html.indexOf('id="slack"') < html.indexOf('id="app-linear"'))
    assert.match(html, /acme\.slack\.com · added by ana/)
    assert.match(html, /Ana <span class="faint">in Acme<\/span>/)
    assert.match(html, /<option value="mossy-oak" selected/)
    assert.match(html, /href="http:\/\/localhost\/api\/v1\/slack\/install\?return=%2Fsettings%2Fapps%3Fslack%3Dinstalled"/)
    assert.match(html, /http:\/\/localhost\/hooks\/slack\/events/)
    assert.match(html, /Remove Slack app/)
  })

  it('hides Slack from members until an admin has set it up', async () => {
    let saved = slackStatus
    slackStatus = { ...saved, configured: false, admin: false, installations: [], links: [], installUrl: undefined, linkUrl: undefined, manifest: undefined } as unknown as typeof saved
    let html = await (await get('/settings/apps')).text()
    assert.doesNotMatch(html, /id="slack"/)
    assert.doesNotMatch(html, /An admin must set up Slack first/)
    assert.doesNotMatch(html, /Create the Slack app/)
    assert.doesNotMatch(html, /Admin details/)
    slackStatus = saved
  })

  it('lists templates with their version, source, setup and a failed re-save', async () => {
    let response = await get('/templates')
    assert.equal(response.status, 200)
    let html = await response.text()
    assert.match(html, /web-stack/)
    assert.match(html, />v3</)
    assert.match(html, /href="\/sandboxes\/mossy-oak"/)
    assert.match(html, /cd ~\/app &amp;&amp; git pull &amp;&amp; npm ci/)
    assert.match(html, /Last save failed, v3 kept/)
    assert.match(html, /href="\/templates"[^>]*aria-current="page"/)
  })

  it('explains templates when there are none yet', async () => {
    let saved = templates
    templates = []
    let html = await (await get('/templates')).text()
    assert.match(html, /No templates yet/)
    assert.match(html, /ent template save mossy-oak web-stack/)
    templates = saved
  })

  it('shows the template a sandbox came from and its failed setup output', async () => {
    Object.assign(sandbox, {
      template: 'web-stack',
      templateId: 'tp1',
      templateVersion: 3,
      setup: { command: 'npm ci', state: 'failed', log: 'npm ERR! missing package.json' },
    })
    let html = await (await get('/sandboxes/mossy-oak')).text()
    assert.match(html, /From template/)
    assert.match(html, /web-stack/)
    assert.match(html, />v3</)
    assert.match(html, /npm ERR! missing package.json/)
    assert.match(html, /Save as template/)
    for (let key of ['template', 'templateId', 'templateVersion', 'setup']) delete (sandbox as Record<string, unknown>)[key]
  })

  it('says why a sandbox stopped, when it will be deleted, and how long it may idle', async () => {
    Object.assign(sandbox, {
      state: 'stopped',
      autoStopSeconds: 3600,
      autoStopFrom: 'server',
      stopReason: 'Stopped after 1 h idle',
      deleteAt: '2026-12-28T09:00:00Z',
      deleteWarning: true,
    })
    let page = await (await get('/sandboxes/mossy-oak')).text()
    assert.match(page, /Stopped after 1 h idle\. Start it to pick up where it left off\./)
    assert.match(page, /Deleted on 28 Dec unless started/)
    assert.match(page, /Stops after 1 h idle \(server default\)/)
    assert.match(page, /Default \(after 1 h idle\)/)
    let list = await (await get('/sandboxes')).text()
    assert.match(list, /Deleted on 28 Dec unless started/)
    Object.assign(sandbox, { state: 'running' })
    for (let key of ['autoStopSeconds', 'autoStopFrom', 'stopReason', 'deleteAt', 'deleteWarning']) delete (sandbox as Record<string, unknown>)[key]
  })

  it('lists routines with when and where in words and keeps a healthy scheduler quiet', async () => {
    let list = await (await get('/routines')).text()
    assert.match(list, /Every weekday at 09:00/)
    assert.match(list, /in a new sandbox from web-stack/)
    assert.match(list, />Qa</)
    assert.doesNotMatch(list, /Scheduler running/)
    assert.doesNotMatch(list, /Needs attention/)
    assert.match(list, /href="\/routines"/)
    assert.doesNotMatch(list, /href="\/triggers"/)
    let detail = await (await get('/routines/qa')).text()
    assert.match(detail, /ent was down past the catch-up window/)
    assert.match(detail, /href="\/sandboxes\/qa-run-1\/sessions\/c-run-1"/)
    assert.equal((await get('/triggers')).status, 404)
  })

  it('keeps members out of admin pages', async () => {
    fakeApi.status = { ...fakeApi.status, user: memberUser }
    for (let path of ['/users', '/users/u2', '/admin', '/admin/apps', '/admin/audit', '/workers', '/workers/n1']) {
      let response = await get(path)
      assert.equal(response.status, 303)
      assert.equal(response.headers.get('Location'), '/sessions')
    }
    let html = await (await get('/sandboxes')).text()
    assert.doesNotMatch(html, /href="\/users"/)
    assert.doesNotMatch(html, /href="\/workers"/)
    assert.doesNotMatch(html, /href="\/admin"/)
    assert.doesNotMatch(html, /Owned by/)
    fakeApi.status = { ...fakeApi.status, user: adminUser }
  })

  it('names the worker in a sandbox header only for admins', async () => {
    let header = /class="sub sub-line">(?:(?!<\/div>).)*hetzner-ax102/
    assert.match(await (await get('/sandboxes/mossy-oak')).text(), header)
    assert.match(await (await get('/sandboxes')).text(), /class="worker-cell/)
    fakeApi.status = { ...fakeApi.status, user: memberUser }
    assert.doesNotMatch(await (await get('/sandboxes/mossy-oak')).text(), header)
    assert.doesNotMatch(await (await get('/sandboxes')).text(), /class="worker-cell/)
    fakeApi.status = { ...fakeApi.status, user: adminUser }
  })

  it('shows the server extension links in Settings only when there are some', async () => {
    let without = await (await get('/settings')).text()
    assert.doesNotMatch(without, /id="link-billing"/)
    fakeApi.status = { ...fakeApi.status, settingsLinks: [{ label: 'Billing', href: 'https://ent.example.com/x/billing/portal', description: 'Plan and invoices.' }] }
    let response = await get('/settings')
    assert.equal(response.status, 200)
    let html = await response.text()
    assert.match(html, /href="#link-billing"/)
    assert.match(html, /<a href="https:\/\/ent.example.com\/x\/billing\/portal" data-rmx-document=""/)
    assert.match(html, /Plan and invoices\./)
    fakeApi.status = { ...fakeApi.status, settingsLinks: undefined }
  })

  it('draws extension pages as Settings tabs and forwards the query to the extension', async () => {
    fakeApi.status = {
      ...fakeApi.status,
      pages: [
        { extension: 'billing', id: 'plan', title: 'Billing', place: 'settings', path: '/settings/x/billing/plan' },
        { extension: 'billing', id: 'broken', title: 'Broken', place: 'settings', path: '/settings/x/billing/broken' },
        { extension: 'billing', id: 'customers', title: 'Customers', place: 'admin', path: '/admin/x/billing/customers' },
      ],
    }
    let general = await (await get('/settings')).text()
    assert.match(general, /href="\/settings\/x\/billing\/plan"/)
    assert.doesNotMatch(general, /href="\/admin\/x\/billing\/customers"/)
    let response = await get('/settings/x/billing/plan?ok=topup')
    assert.equal(response.status, 200)
    let html = await response.text()
    assert.deepEqual(fakeApi.pageRequests, ['/api/v1/pages/billing/plan?ok=topup'])
    assert.match(html, /<a href="\/settings\/x\/billing\/plan" aria-current="page"/)
    assert.match(html, /\$12\.40/)
    assert.match(html, /Updated hourly/)
    assert.match(html, /callout ext-notice warn/)
    let broken = await get('/settings/x/billing/broken')
    assert.equal(broken.status, 200)
    assert.match(await broken.text(), /Billing is unavailable right now/)
    assert.equal((await get('/settings/x/billing/missing')).status, 404)
    assert.equal((await get('/settings/x/billing/customers')).status, 404)
    let users = await (await get('/admin')).text()
    assert.match(users, /href="\/admin\/x\/billing\/customers"/)
    fakeApi.status = { ...fakeApi.status, pages: undefined }
    fakeApi.pageRequests = []
  })
})
