import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { engineOf, engineOptIn, switchTarget } from './engine-format.ts'

describe('session engine', () => {
  it('keeps the ACP controls hidden until a browser opts in', () => {
    assert.deepEqual(engineOptIn('', null), { enabled: false })
    assert.deepEqual(engineOptIn('?acp=1', null), { enabled: true, store: '1' })
    assert.deepEqual(engineOptIn('', '1'), { enabled: true })
    assert.deepEqual(engineOptIn('?acp=0', '1'), { enabled: false, store: null })
  })

  it('treats every session without an engine as a terminal session', () => {
    assert.equal(engineOf({}), 'terminal')
    assert.equal(engineOf({ engine: 'acp' }), 'acp')
  })

  it('offers the terminal to ACP sessions always and ACP to running terminal sessions only after opting in', () => {
    assert.equal(switchTarget({ engine: 'acp', running: true }, false), 'terminal')
    assert.equal(switchTarget({ running: true }, false), null)
    assert.equal(switchTarget({ running: true }, true), 'acp')
    assert.equal(switchTarget({ running: false }, true), null)
  })
})
