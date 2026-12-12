import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { grantableSandboxes, loginChanges, newLoginBody, ownSandboxes, sortLogins } from './saved-logins.ts'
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

  it('builds the body for a new login', () => {
    let body = newLoginBody(
      form([
        ['site', ' example.test '],
        ['username', ' flow@example.test '],
        ['password', ' made up '],
        ['totp', ''],
        ['sandboxes', 'sb_a'],
        ['sandboxes', 'sb_b'],
      ]),
    )
    assert.deepEqual(body, { site: 'example.test', username: 'flow@example.test', password: ' made up ', sandboxes: ['sb_a', 'sb_b'] })
    assert.equal(newLoginBody(form([['site', 'a.test'], ['username', 'u'], ['password', 'p'], ['totp', ' JBSW Y3DP ']])).totp, 'JBSW Y3DP')
    assert.throws(() => newLoginBody(form([['site', 'a.test'], ['username', 'u']])))
  })

  it('sends only what changed when editing', () => {
    assert.deepEqual(loginChanges(login, form([['username', 'flow@example.test'], ['password', ''], ['totp', '']])), {})
    assert.deepEqual(loginChanges(login, form([['username', 'other@example.test'], ['password', 'new one'], ['totp', 'JBSWY3DP']])), {
      username: 'other@example.test',
      password: 'new one',
      totp: 'JBSWY3DP',
    })
    assert.deepEqual(loginChanges(login, form([['username', 'flow@example.test'], ['password', ''], ['totp', 'JBSWY3DP'], ['removeTotp', 'on']])), { totp: '' })
    assert.throws(() => loginChanges(login, form([['username', ' ']])))
  })
})
