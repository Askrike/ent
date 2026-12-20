import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { permissionRowsFor, permissionsFor, permissionsLabel, readPermissions, tokenAccessLabel, tokenReachHint, tokenScopeBlocked } from './token-scope.ts'

let base = { id: 't', name: 'ci', prefix: 'ent_abc', createdAt: '2026-12-16T00:00:00Z' }

describe('token scope labels', () => {
  it('says what a token may do and where', () => {
    assert.equal(tokenAccessLabel(base), 'Full access; all sandboxes')
    assert.equal(tokenAccessLabel({ ...base, permissions: readPermissions }), 'Read-only; all sandboxes')
    assert.equal(tokenAccessLabel({ ...base, limited: true }), 'Full access; only sandboxes it creates')
    assert.equal(
      tokenAccessLabel({ ...base, limited: true, sandboxes: [{ id: 'a', name: 'web' }, { id: 'b', name: 'api' }, { id: 'c', name: 'tmp', created: true }] }),
      'Full access; web, api and sandboxes it creates (1 so far)',
    )
    assert.equal(tokenAccessLabel({ ...base, permissions: ['sandboxes:exec'], limited: true, sandboxes: [{ id: 'a', name: 'web' }] }), 'Commands; only web')
    assert.equal(tokenAccessLabel({ ...base, connector: true }), 'Connected app')
  })

  it('names custom permissions in order', () => {
    assert.equal(permissionsLabel(['sessions:write', 'sandboxes:write', 'ports:write']), 'Sandboxes (manage), sessions (send), ports')
  })

  it('turns choices into permissions', () => {
    assert.deepEqual(permissionsFor('full', { sandboxes: 'sandboxes:read' }), [])
    assert.deepEqual(permissionsFor('read', {}), readPermissions)
    assert.deepEqual(permissionsFor('custom', { sessions: 'sessions:write', sandboxes: '', exec: 'sandboxes:exec' }), ['sandboxes:exec', 'sessions:write'])
  })

  it('offers tokens limited to some sandboxes only reading routine runs, since they can never change routines', () => {
    assert.deepEqual(
      permissionRowsFor('all').find((row) => row.id === 'routines')?.choices.map((choice) => choice.value),
      ['routines:read', 'routines:write'],
    )
    assert.deepEqual(
      permissionRowsFor('chosen').find((row) => row.id === 'routines')?.choices.map((choice) => choice.value),
      ['routines:read'],
    )
    assert.deepEqual(permissionsFor('read', {}, 'chosen'), readPermissions)
    assert.deepEqual(permissionsFor('custom', { sessions: 'sessions:read', routines: 'routines:write' }, 'chosen'), ['sessions:read'])
    assert.equal(permissionsLabel(['routines:read']), 'Routines (read)')
    assert.match(tokenReachHint('chosen', ['sessions:read']), /can’t change routines/)
  })

  it('stops scopes that could reach nothing', () => {
    assert.equal(tokenScopeBlocked('custom', 'all', []), true)
    assert.equal(tokenScopeBlocked('read', 'own', readPermissions), true)
    assert.equal(tokenScopeBlocked('custom', 'own', ['sandboxes:write']), false)
    assert.match(tokenReachHint('own', ['sessions:read']), /would reach none/)
    assert.match(tokenReachHint('chosen', []), /ones it creates/)
  })
})
