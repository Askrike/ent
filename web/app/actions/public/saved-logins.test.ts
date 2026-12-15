import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { claudeCreator, defaultLoginFields, fieldsTitle, grantableSandboxes, loginAccount, loginChanges, newField, matchesLoginSearch, newLoginBody, parseSites, servesRequest, ownSandboxes, siteInitial, signInProvider, sortLogins, viaLoginBody, forgetsText } from './saved-logins.ts'
import type { Sandbox, SavedLogin } from './types.ts'

function sandbox(id: string, name: string, userId: string | undefined, state: Sandbox['state'] = 'running') {
  return { id, name, userId, state } as Sandbox
}

const login: SavedLogin = { id: 'lg_1', site: 'example.test', username: 'flow@example.test', hasTotp: true, sandboxes: ['sb_a'], createdAt: '2026-12-12T00:00:00Z' }

function form(entries: [string, string][]) {
  let data = new FormData()
  for (let [name, value] of entries) data.append(name, value)
  return data
}

describe('saved logins', () => {
  it('sorts by site, then username', () => {
    let sorted = sortLogins([
      { ...login, id: '2', site: 'b.test', username: 'a' },
      { ...login, id: '3', site: 'a.test', username: 'z' },
      { ...login, id: '1', site: 'a.test', username: 'b' },
    ])
    assert.deepEqual(
      sorted.map((entry) => entry.id),
      ['1', '3', '2'],
    )
  })

  it('offers only the current user’s own sandboxes', () => {
    let own = ownSandboxes(
      [sandbox('sb_b', 'beta', 'u1'), sandbox('sb_x', 'theirs', 'u2'), sandbox('sb_a', 'alpha', 'u1'), sandbox('sb_d', 'gone', 'u1', 'deleting')],
      'u1',
    )
    assert.deepEqual(
      own.map((entry) => entry.name),
      ['alpha', 'beta'],
    )
    assert.deepEqual(
      grantableSandboxes(login, own).map((entry) => entry.id),
      ['sb_b'],
    )
  })

  it('builds the body for a new login from its fields', () => {
    let body = newLoginBody(
      defaultLoginFields,
      form([
        ['site', ' example.test '],
        ['field:username', ' flow@example.test '],
        ['field:password', ' made up '],
        ['field:totp', ''],
        ['sandboxes', 'sb_a'],
        ['sandboxes', 'sb_b'],
      ]),
    )
    assert.deepEqual(body, { site: 'example.test', fields: defaultLoginFields, values: { username: 'flow@example.test', password: ' made up ' }, sandboxes: ['sb_a', 'sb_b'] })
    assert.throws(() => newLoginBody(defaultLoginFields, form([['site', 'a.test'], ['field:username', 'u']])))
    let pinOnly = [newField('PIN', 'secret', [])]
    assert.deepEqual(newLoginBody(pinOnly, form([['site', 'bank.test'], ['field:pin', '4711']])).values, { pin: '4711' })
  })

  it('names new fields and refuses duplicates', () => {
    assert.deepEqual(newField(' Customer number ', 'text', []), { name: 'customer_number', label: 'Customer number', kind: 'text' })
    assert.throws(() => newField('Password', 'secret', defaultLoginFields))
    assert.throws(() => newField(' — ', 'text', []))
  })

  it('titles the route after the fields Claude asked for', () => {
    assert.equal(fieldsTitle(defaultLoginFields), 'Username and password')
    assert.equal(fieldsTitle([{ name: 'customer_number', label: 'Customer number', kind: 'text' }, { name: 'pin', label: 'PIN', kind: 'secret' }]), 'Customer number and PIN')
    assert.equal(fieldsTitle([{ name: 'password', label: 'Password', kind: 'secret' }]), 'Password')
  })

  it('shows an account without a username by its fields', () => {
    let pinLogin: SavedLogin = { ...login, username: '', hasTotp: false, fields: [{ name: 'pin', label: 'PIN', kind: 'secret' }], filled: ['pin'] }
    assert.equal(loginAccount(pinLogin), 'PIN')
    assert.equal(loginAccount(login), 'flow@example.test')
  })

  it('sends only what changed when editing', () => {
    assert.deepEqual(loginChanges(login, form([['field:username', 'flow@example.test'], ['field:password', ''], ['field:totp', '']])), {})
    assert.deepEqual(loginChanges(login, form([['field:username', 'other@example.test'], ['field:password', 'new one'], ['field:totp', 'JBSWY3DP']])), {
      values: { username: 'other@example.test', password: 'new one', totp: 'JBSWY3DP' },
    })
    assert.deepEqual(loginChanges(login, form([['field:username', 'flow@example.test'], ['field:totp', 'JBSWY3DP'], ['remove:totp', 'on']])), { values: { totp: '' } })
    assert.throws(() => loginChanges(login, form([['field:username', ' ']])))
  })

  it('marks logins Claude created, naming the sandbox as it is called now', () => {
    let made: SavedLogin = { ...login, createdBy: { sandboxId: 'sb_a', sandboxName: 'old-name', generated: true, at: '2026-12-14T10:00:00Z' } }
    assert.deepEqual(claudeCreator(made, [sandbox('sb_a', 'alpha', 'u1')]), { text: 'Created by Claude in alpha', at: '2026-12-14T10:00:00Z', generated: true })
    assert.equal(claudeCreator(made, [])?.text, 'Created by Claude in old-name')
    assert.equal(claudeCreator(login, [sandbox('sb_a', 'alpha', 'u1')]), null)
  })

  it('saves an account that signs in with Google without any password field', () => {
    assert.deepEqual(viaLoginBody('google.com', form([['site', ' linear.app '], ['field:username', ' karl@gmail.test '], ['sandboxes', 'sb1']])), {
      site: 'linear.app',
      via: 'google.com',
      fields: [],
      values: { username: 'karl@gmail.test' },
      sandboxes: ['sb1'],
    })
    assert.throws(() => viaLoginBody('github.com', form([['site', 'x.test']])), /GitHub account/)
    assert.equal(signInProvider('microsoft.com')?.name, 'Microsoft')
    assert.equal(signInProvider('myspace.com'), undefined)
    assert.match(forgetsText({ ...login, via: 'google.com' }), /signs in with Google/)
  })

  it('finds logins by site, account, provider, label and sandbox', () => {
    let names = (id: string) => (id === 'sb_a' ? 'claude-home' : id)
    let google = { ...login, site: 'linear.app', username: 'me@gmail.com', via: 'google.com', hasTotp: false, label: 'Work' }
    assert.equal(matchesLoginSearch(login, '', names), true)
    assert.equal(matchesLoginSearch(login, 'EXAMPLE', names), true)
    assert.equal(matchesLoginSearch(login, 'flow 2fa', names), true)
    assert.equal(matchesLoginSearch(login, 'claude-home', names), true)
    assert.equal(matchesLoginSearch(login, 'linear', names), false)
    assert.equal(matchesLoginSearch(google, 'google work', names), true)
    assert.equal(matchesLoginSearch(google, 'gmail linear', names), true)
    assert.equal(matchesLoginSearch(google, '2fa', names), false)
    assert.equal(matchesLoginSearch({ ...login, site: 'outlook.com', otherSites: ['outlook.live.com'] }, 'live', names), true)
  })

  it('marks a site with its first letter', () => {
    assert.equal(siteInitial('github.com'), 'G')
    assert.equal(siteInitial('https://www.linear.app'), 'L')
    assert.equal(siteInitial('25-1108.example'), '2')
    assert.equal(siteInitial(''), '?')
  })

  it('reads the other sites of a login from a list typed with commas, spaces or whole links', () => {
    assert.deepEqual(parseSites('https://www.Outlook.live.com/mail/0/, login.live.com  login.live.com\nhotmail.com:443'), ['outlook.live.com', 'login.live.com', 'hotmail.com'])
    assert.deepEqual(parseSites('  '), [])
  })

  it('saves and edits the other sites a login signs in on', () => {
    let body = newLoginBody(defaultLoginFields, form([['site', 'outlook.com'], ['field:username', 'a@outlook.com'], ['field:password', 'x'], ['otherSites', 'outlook.live.com, login.live.com']]))
    assert.deepEqual(body.otherSites, ['outlook.live.com', 'login.live.com'])
    let outlook: SavedLogin = { ...login, site: 'outlook.com', otherSites: ['outlook.live.com'] }
    assert.deepEqual(loginChanges(outlook, form([['field:username', 'flow@example.test'], ['otherSites', 'outlook.live.com']])), {})
    assert.deepEqual(loginChanges(outlook, form([['field:username', 'flow@example.test'], ['otherSites', 'outlook.com, login.live.com']])), { otherSites: ['login.live.com'] })
    assert.deepEqual(loginChanges(outlook, form([['field:username', 'flow@example.test'], ['otherSites', '']])), { otherSites: [] })
  })

  it('offers a saved login on every site it signs in on', () => {
    let outlook: SavedLogin = { ...login, site: 'outlook.com', otherSites: [], domains: ['outlook.com', 'outlook.live.com', 'login.live.com'] }
    assert.ok(servesRequest(outlook, { site: 'outlook.live.com', domains: ['outlook.live.com'] }))
    assert.ok(servesRequest({ ...login, site: 'intranet.test', otherSites: ['sso.test'] }, { site: 'https://login.sso.test/', domains: [] }))
    assert.ok(servesRequest({ ...login, site: 'youtube.com' }, { site: 'youtube.com', domains: ['youtube.com', 'google.com'] }))
    assert.ok(!servesRequest(outlook, { site: 'github.com', domains: ['github.com'] }))
  })
})
