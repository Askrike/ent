import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { withReadingPosition } from './reading-position.ts'

describe('withReadingPosition', () => {
  it('remembers where the reader was in each history entry', () => {
    let positions = withReadingPosition({}, 'entry:a', 1041.6)
    positions = withReadingPosition(positions, 'entry:b', 300)
    assert.deepEqual(positions, { 'entry:a': 1042, 'entry:b': 300 })
  })

  it('forgets an entry left at the latest message, so Back opens it at the bottom again', () => {
    assert.deepEqual(withReadingPosition({ 'entry:a': 500, 'entry:b': 20 }, 'entry:a', null), { 'entry:b': 20 })
  })

  it('keeps only the most recently left entries', () => {
    let positions = withReadingPosition({ old: 1, middle: 2 }, 'old', 3, 2)
    positions = withReadingPosition(positions, 'new', 4, 2)
    assert.deepEqual(positions, { old: 3, new: 4 })
  })
})
