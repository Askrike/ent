import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { announcedTitle } from './route-announcer.ts'

describe('announcedTitle', () => {
  it('drops the unread count in front of the page title', () => {
    assert.equal(announcedTitle('(6) Routines · ent'), 'Routines · ent')
  })

  it('keeps a title without a count as it is', () => {
    assert.equal(announcedTitle('Sandboxes · ent'), 'Sandboxes · ent')
  })
})
