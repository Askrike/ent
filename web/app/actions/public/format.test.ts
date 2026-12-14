import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { timeUntil } from './format.ts'

describe('timeUntil', () => {
  let now = Date.parse('2026-12-13T02:43:00Z')

  it('says now once the time has come, not in a minute', () => {
    assert.equal(timeUntil('2026-12-13T02:42:00Z', now), 'now')
    assert.equal(timeUntil('2026-12-13T02:43:30Z', now), 'in a minute')
  })
})
