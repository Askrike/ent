import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { ApiError, failureMessage } from './api.ts'

describe('failureMessage', () => {
  it('says what failed before a terse server error', () => {
    assert.equal(failureMessage('Could not start the session', new ApiError(500, 'internal error')), 'Could not start the session: internal error')
    assert.equal(failureMessage('Could not start the session', new ApiError(403, 'forbidden')), 'Could not start the session: forbidden')
  })

  it('keeps messages that are already sentences', () => {
    let refusal = "There isn’t 30 GB of disk free right now (16 GB at most)."
    assert.equal(failureMessage('Could not create the sandbox', new ApiError(409, refusal)), refusal)
    assert.equal(failureMessage('Could not create the sandbox', new ApiError(502, 'The ent server had a problem (502). Try again in a moment.')), 'The ent server had a problem (502). Try again in a moment.')
  })

  it('keeps the offline message as it is', () => {
    let offline = new ApiError(0, 'Could not reach the ent server. Check your connection.')
    assert.equal(failureMessage('Could not start the session', offline), 'Could not reach the ent server. Check your connection.')
  })

  it('still says what failed when there is no message', () => {
    assert.equal(failureMessage('Could not start the session', new ApiError(500, '')), 'Could not start the session.')
  })
})
