import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import {
  accountLabel,
  accountName,
  accountToolPrefix,
  adminAppGroups,
  appActions,
  appInitial,
  appLogo,
  appSettingsBody,
  appStatus,
  appToolLabel,
  authorizeHref,
  connectHint,
  connectInput,
  connectionActions,
  customAppBody,
  findAppRequest,
  strayConnectEvents,
  groupApps,
  isConnected,
  listsAccounts,
  settingsReturn,
  validAccountName,
} from './app-catalog.ts'
import { groupTranscript, toolKind, toolLabel, toolPhrase } from './session-format.ts'
import type { App, AppRequest, SessionEvent } from './types.ts'

function app(overrides: Partial<App> = {}): App {
  return {
    id: 'linear',
    name: 'Linear',
    category: 'Engineering',
    mcpUrl: 'https://mcp.linear.app/mcp',
    source: 'builtin',
    auth: { kind: 'oauth' },
    enabled: true,
    ready: true,
    ...overrides,
  }
}

function form(entries: Record<string, string>) {
  let data = new FormData()
  for (let [name, value] of Object.entries(entries)) data.set(name, value)
  return data
}

describe('apps tools in the transcript', () => {
  it('gives connect_app its own card that is never folded into a tool group', () => {
    assert.equal(toolKind('mcp__apps__connect_app'), 'connect')
    let items = groupTranscript([
      { id: 'a', time: '2026-12-14T00:00:00Z', kind: 'tool_use', tool: 'Bash', input: '{}' },
      { id: 'b', time: '2026-12-14T00:00:01Z', kind: 'tool_use', tool: 'mcp__apps__connect_app', input: '{"app":"Linear"}' },
    ])
    assert.equal(items.length, 2)
    assert.equal(items[1].kind, 'event')
  })

  it('describes connect_app while it waits and after', () => {
    let event = { id: 'b', time: '2026-12-14T00:00:01Z', kind: 'tool_use' as const, tool: 'mcp__apps__connect_app', input: '{"app":"Linear","reason":"file the bugs"}' }
    assert.equal(toolPhrase(event, 'running'), 'Waiting for you to connect Linear')
    assert.equal(toolPhrase(event, 'done'), 'Asked you to connect Linear')
  })

  it('names app tools by app and tool', () => {
    assert.equal(toolLabel('mcp__apps__linear_create_issue'), 'Linear · create_issue')
    assert.equal(appToolLabel('mcp__apps__googledrive_search', [{ id: 'google-drive', name: 'Google Drive' }]), 'Google Drive · search')
    assert.equal(appToolLabel('mcp__apps__connect_app'), null)
    let tracker = { id: 'us-apps-tracker', name: 'Tracker', connections: [{ status: 'connected' as const, connectedAt: '', tools: 2 }, { status: 'connected' as const, connectedAt: '', tools: 2, account: 'work' }] }
    assert.equal(appToolLabel('mcp__apps__usappstracker_whoami', [tracker]), 'Tracker · whoami')
    assert.equal(appToolLabel('mcp__apps__usappstracker_work_whoami', [tracker]), 'Tracker (work) · whoami')
    assert.equal(appToolLabel('mcp__apps__usappstracker_list_tickets', [tracker]), 'Tracker · list_tickets')
    assert.equal(appToolLabel('mcp__ent__exec'), null)
  })

  it('reads the app and reason and tolerates junk', () => {
    assert.deepEqual(connectInput('{"app":" Linear ","reason":"to file bugs"}'), { app: 'Linear', reason: 'to file bugs' })
    assert.deepEqual(connectInput('nope'), { app: '', reason: '' })
  })

  it('finds the request by tool use id', () => {
    let requests = [{ id: 'ar_1', toolUseId: 'toolu_1' }, { id: 'ar_2', toolUseId: 'toolu_2' }] as AppRequest[]
    assert.equal(findAppRequest(requests, 'toolu_2')?.id, 'ar_2')
    assert.equal(findAppRequest(requests, undefined), undefined)
  })
})

describe('the apps catalogue', () => {
  it('labels each state', () => {
    assert.deepEqual(appStatus(app({ connection: { status: 'connected', connectedAt: '', tools: 12 } })), { label: 'Connected · 12 tools', tone: 'success' })
    assert.deepEqual(appStatus(app({ connection: { status: 'connected', connectedAt: '', tools: 1 } })), { label: 'Connected · 1 tool', tone: 'success' })
    assert.equal(appStatus(app({ connection: { status: 'needs_reauth', connectedAt: '', tools: 3 } }))?.label, 'Needs sign-in again')
    assert.equal(appStatus(app({ needsAdmin: 'An admin must…', ready: false }))?.label, 'Needs an admin')
    assert.equal(appStatus(app({ enabled: false, ready: false }))?.label, 'Turned off by an admin')
    assert.equal(appStatus(app()), null)
  })

  it('offers the right actions', () => {
    assert.deepEqual(appActions(app()), ['connect'])
    assert.deepEqual(appActions(app({ enabled: false, ready: false, connection: { status: 'connected', connectedAt: '', tools: 2 } })), ['disconnect'])
    assert.deepEqual(appActions(app({ enabled: false, ready: false })), [])
    assert.deepEqual(appActions(app({ connection: { status: 'connected', connectedAt: '', tools: 2 } })), ['disconnect', 'add'])
    assert.deepEqual(appActions(app({ connection: { status: 'needs_reauth', connectedAt: '', tools: 2 } })), ['reconnect', 'disconnect'])
    assert.deepEqual(appActions(app({ auth: { kind: 'key' } })), ['key'])
    assert.deepEqual(appActions(app({ auth: { kind: 'key', shared: true, hasSharedKey: true }, connection: { status: 'connected', connectedAt: '', tools: 0 } })), [])
    assert.deepEqual(appActions(app({ ready: false, needsAdmin: 'x' })), [])
  })

  it('puts connected apps first, then categories in order, and searches', () => {
    let apps = [
      app({ id: 'notion', name: 'Notion', category: 'Docs' }),
      app({ id: 'sentry', name: 'Sentry', description: 'Errors and traces' }),
      app(),
      app({ id: 'figma', name: 'Figma', category: 'Design', connection: { status: 'connected', connectedAt: '', tools: 5 } }),
    ]
    let groups = groupApps(apps)
    assert.deepEqual(
      groups.map((group) => [group.title, group.apps.map((entry) => entry.id)]),
      [
        ['Connected', ['figma']],
        ['Docs', ['notion']],
        ['Engineering', ['linear', 'sentry']],
      ],
    )
    assert.deepEqual(groupApps(apps, 'traces').map((group) => group.apps.map((entry) => entry.id)), [['sentry']])
    assert.deepEqual(groupApps(apps, 'zzz'), [])
  })

  it('puts apps waiting for an admin at the top, apart from the categories', () => {
    let groups = groupApps([app(), app({ id: 'hubspot', name: 'HubSpot', category: 'Sales', ready: false, needsAdmin: 'x' }), app({ id: 'box', name: 'Box', category: 'Files', enabled: false, ready: false, needsAdmin: 'x' })])
    assert.deepEqual(
      groups.map((group) => [group.title, group.apps.map((entry) => entry.id)]),
      [
        ['Set up for your team', ['hubspot']],
        ['Engineering', ['linear']],
        ['Files', ['box']],
      ],
    )
  })

  it('lists several accounts of one app and acts on each', () => {
    let home = { status: 'connected' as const, connectedAt: '', tools: 8, identity: 'me@home.example' }
    let work = { account: 'work', status: 'needs_reauth' as const, connectedAt: '', tools: 8 }
    let gmail = app({ connection: home, connections: [home, work] })
    assert.equal(listsAccounts(app({ connections: [home] })), false)
    assert.equal(listsAccounts(app({ connections: [work] })), true)
    assert.equal(listsAccounts(gmail), true)
    assert.deepEqual(appActions(gmail), ['add'])
    assert.deepEqual(connectionActions(gmail, work), ['reconnect', 'disconnect'])
    assert.deepEqual(connectionActions(gmail, home), ['disconnect'])
    assert.equal(appStatus(gmail)?.label, '1 of 2 accounts needs sign-in again')
    assert.equal(appStatus(app({ connections: [{ ...home, status: 'needs_reauth' }, work] }))?.label, 'Both accounts need sign-in again')
    assert.equal(appStatus(app({ connections: [home, { ...work, status: 'connected' }] }))?.label, 'Connected · 2 accounts')
    assert.equal(isConnected(app({ connections: [work] })), true)
  })

  it('names accounts the way the server does', () => {
    assert.equal(accountName('  Work '), 'work')
    assert.equal(validAccountName('work2'), true)
    assert.equal(validAccountName('my work'), false)
    assert.equal(validAccountName('2work'), false)
    assert.equal(validAccountName('a'.repeat(17)), false)
    assert.equal(accountToolPrefix('google-drive', 'work'), 'googledrive_work_')
    assert.equal(accountToolPrefix('gmail'), 'gmail_')
    assert.equal(accountLabel('Gmail', 'work'), 'Gmail (work)')
    assert.equal(accountLabel('Gmail'), 'Gmail')
    assert.equal(authorizeHref('gmail', { request: 'ar_1', account: 'work' }), '/api/v1/apps/gmail/authorize?request=ar_1&account=work')
  })

  it('builds authorize links that come back to the app', () => {
    assert.equal(authorizeHref('linear', { returnTo: settingsReturn('linear') }), '/api/v1/apps/linear/authorize?return=%2Fsettings%2Fapps%3Fconnect%3Dlinear')
    assert.equal(authorizeHref('linear', { request: 'ar_1' }), '/api/v1/apps/linear/authorize?request=ar_1')
  })

  it('uses a letter for the mark', () => {
    assert.equal(appInitial('linear'), 'L')
    assert.equal(appInitial('  3D tools'), '3')
  })
})

describe('admin forms', () => {
  it('sends only what belongs to the sign-in kind', () => {
    assert.equal(customAppBody(form({ name: 'Acme', mcpUrl: 'mcp.acme.test/mcp' })).mcpUrl, 'https://mcp.acme.test/mcp')
    assert.equal(customAppBody(form({ name: 'Acme', mcpUrl: 'http://mcp.acme.test/mcp' })).mcpUrl, 'http://mcp.acme.test/mcp')
    assert.deepEqual(customAppBody(form({ name: 'Acme', mcpUrl: 'https://mcp.acme.test/mcp', authKind: 'oauth', clientId: 'abc', header: 'X-Key' })), {
      name: 'Acme',
      mcpUrl: 'https://mcp.acme.test/mcp',
      authKind: 'oauth',
      clientId: 'abc',
    })
    assert.deepEqual(customAppBody(form({ name: 'Acme', mcpUrl: 'https://x.test', authKind: 'key', header: 'X-Key', prefix: '', shared: 'on', sharedKey: ' k ' })), {
      name: 'Acme',
      mcpUrl: 'https://x.test',
      authKind: 'key',
      header: 'X-Key',
      shared: true,
      sharedKey: 'k',
    })
    assert.equal(customAppBody(form({ name: 'A', mcpUrl: 'https://x.test', authKind: 'weird' })).authKind, 'oauth')
  })

  it('keeps saved secrets unless a new one is typed', () => {
    let current = app({ auth: { kind: 'oauth', clientId: 'old', hasClientSecret: true } })
    assert.deepEqual(appSettingsBody(current, form({ clientId: 'old', clientSecret: '' })), {})
    assert.deepEqual(appSettingsBody(current, form({ clientId: 'new', clientSecret: 's' })), { clientId: 'new', clientSecret: 's' })
    assert.deepEqual(appSettingsBody(current, form({ clientId: '' })), { clientId: '' })
  })

  it('finds a bundled logo for catalog apps and none for custom ones', async () => {
    let { readdir } = await import('node:fs/promises')
    let files = new Set(await readdir(new URL('../../../public/app-logos/', import.meta.url)))
    for (let id of ['linear', 'gmail', 'outlook', 'close', 'paypal-sandbox', 'slack', 'zapier']) {
      let logo = appLogo(id)
      assert.ok(logo, id)
      assert.ok(files.has(logo!.replace('/app-logos/', '')), logo)
    }
    assert.equal(appLogo('acme-crm'), undefined)
    assert.equal(appLogo('constructor'), undefined)
  })
})

describe('strayConnectEvents', () => {
  let request = (id: string, extra: Record<string, unknown> = {}) =>
    ({ id, sandboxId: 's', sandboxName: 'box', claudeId: 'c1', toolUseId: `tu-${id}`, appId: 'linear', appName: 'Linear', authKind: 'oauth', state: 'asking', connectUrl: '', createdAt: `2026-12-18T01:0${id}:00Z`, updatedAt: '', ...extra }) as AppRequest

  it('shows a request from this session whose tool call is not in the transcript, such as one a subagent made', () => {
    let events = [{ id: 'e1', time: '', kind: 'tool_use', tool: 'mcp__apps__connect_app', toolUseId: 'tu-1' }] as SessionEvent[]
    let stray = strayConnectEvents([request('2', { reason: 'to file bugs', account: 'work' }), request('1')], 'c1', events)
    assert.equal(stray.length, 1)
    assert.equal(stray[0].toolUseId, 'tu-2')
    assert.equal(stray[0].tool, 'mcp__apps__connect_app')
    assert.deepEqual(JSON.parse(stray[0].input ?? ''), { app: 'Linear', account: 'work', reason: 'to file bugs' })
  })

  it('leaves out other sessions, pay requests and requests without a tool call', () => {
    let requests = [request('1', { claudeId: 'c2' }), request('2', { kind: 'pay' }), request('3', { toolUseId: undefined })]
    assert.equal(strayConnectEvents(requests, 'c1', []).length, 0)
  })
})

describe('connectHint', () => {
  it('promises Claude carries on only while it still waits', () => {
    assert.match(connectHint('oauth', 'Linear'), /Claude carries on by itself/)
    assert.match(connectHint('oauth', 'Linear', false), /Claude has stopped waiting, so tell it/)
    assert.match(connectHint('slack', 'Slack', false), /^Each step happens here\. .*stopped waiting/)
  })
})

describe('Admin → Apps groups', () => {
  it('keeps a toggled app in the group it was in while the page is open', () => {
    let linear = app({ enabled: false })
    let notion = app({ id: 'notion', name: 'Notion', enabled: true })
    let keys = (groups: ReturnType<typeof adminAppGroups>) => groups.map((group) => `${group.key}:${group.apps.map((a) => a.id).join(',')}`)
    assert.deepEqual(keys(adminAppGroups([linear, notion])), ['on:notion', 'off:linear'])
    assert.deepEqual(keys(adminAppGroups([{ ...linear, enabled: true }, notion], new Map([['linear', 'off']]))), ['on:notion', 'off:linear'])
  })
})
