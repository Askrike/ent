import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { lastKnownRoutine, seedRoutineList } from './known-routines.ts'
import type { Routine } from './types.ts'

describe('lastKnownRoutine', () => {
  it('answers a reminder card from the routines the page arrived with, so a cancelled reminder does not show as live until a fetch lands', () => {
    let scope = globalThis as { window?: unknown }
    let hadWindow = 'window' in scope
    scope.window ??= globalThis
    try {
      assert.equal(lastKnownRoutine('r1', undefined), null)
      let reminder = { id: 'r1', name: 'tea', status: 'active' } as Routine
      seedRoutineList([reminder])
      assert.deepEqual(lastKnownRoutine('r1', undefined), { routine: reminder, state: 'ready' })
      let longAgo = new Date(Date.now() - 60_000).toISOString()
      assert.deepEqual(lastKnownRoutine('r2', longAgo), { routine: null, state: 'gone' })
      assert.equal(lastKnownRoutine('r3', new Date().toISOString()), null)
      assert.equal(lastKnownRoutine('r4', undefined), null)
    } finally {
      if (!hadWindow) delete scope.window
    }
  })
})
