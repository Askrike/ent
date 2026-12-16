import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { tokenAccessLabel, tokenReachHint } from './token-scope.ts'

let base = { id: 't', name: 'ci', prefix: 'ent_abc', createdAt: '2026-12-16T00:00:00Z' }

describe('token scope labels', () => {
  it('says what a token reaches', () => {
    assert.equal(tokenAccessLabel(base), 'Full access, all sandboxes')
    assert.equal(tokenAccessLabel({ ...base, readOnly: true }), 'Read-only, all sandboxes')
    assert.equal(tokenAccessLabel({ ...base, limited: true }), 'Full access, only sandboxes it creates')
    assert.equal(
      tokenAccessLabel({ ...base, limited: true, sandboxes: [{ id: 'a', name: 'web' }, { id: 'b', name: 'api' }, { id: 'c', name: 'tmp', created: true }] }),
      'Full access, web, api and sandboxes it creates (1 so far)',
    )
    assert.equal(tokenAccessLabel({ ...base, readOnly: true, limited: true, sandboxes: [{ id: 'a', name: 'web' }] }), 'Read-only, only web')
    assert.equal(tokenAccessLabel({ ...base, connector: true, readOnly: true }), 'Connected app')
  })

  it('explains the choice before it is made', () => {
    assert.match(tokenReachHint('all', false), /everything you can/)
    assert.match(tokenReachHint('all', true), /change nothing/)
    assert.match(tokenReachHint('own', false), /only the ones it creates/)
    assert.match(tokenReachHint('own', true), /would reach none/)
  })
})
