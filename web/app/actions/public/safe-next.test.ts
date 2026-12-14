import assert from 'node:assert/strict'
import { describe, it } from 'node:test'

import { safeNext } from './safe-next.ts'

describe('safeNext', () => {
  it('keeps paths on this site', () => {
    assert.equal(safeNext('/settings?tab=tokens#x'), '/settings?tab=tokens#x')
    assert.equal(safeNext('/device?code=ABCD-EFGH'), '/device?code=ABCD-EFGH')
  })
  it('sends everything else to the sandboxes', () => {
    for (let next of [undefined, null, '', 'https://evil.com', '//evil.com', '/\\evil.com', '/\t/evil.com', '\\/evil.com', '/./\\evil.com', '/.//evil.com', '/a/..//evil.com', 'javascript:alert(1)']) {
      assert.equal(safeNext(next), '/sandboxes', String(next))
    }
  })
})
