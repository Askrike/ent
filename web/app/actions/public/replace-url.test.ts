import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { stateForUrl } from './replace-url.ts'

describe('replacing the address bar', () => {
  it('points the router state at the new address so Back reloads the page', () => {
    let previous = { src: 'https://ent.test/users', resetScroll: 'after-transition', $rmx: true }
    assert.deepEqual(stateForUrl(previous, 'https://ent.test/users?sort=hours'), {
      src: 'https://ent.test/users?sort=hours',
      resetScroll: 'after-transition',
      $rmx: true,
    })
  })

  it('leaves state that is not the router\'s alone', () => {
    assert.equal(stateForUrl(null, 'https://ent.test/x'), null)
    assert.deepEqual(stateForUrl({ other: 1 }, 'https://ent.test/x'), { other: 1 })
  })
})
