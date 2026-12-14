import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { desktopKeysyms, keysymFor } from './desktop-keys.ts'

describe('keysymFor', () => {
  it('uses the character code for Latin-1', () => {
    assert.equal(keysymFor('a'), 0x61)
    assert.equal(keysymFor(' '), 0x20)
    assert.equal(keysymFor('ö'), 0xf6)
  })

  it('uses Unicode keysyms beyond Latin-1', () => {
    assert.equal(keysymFor('€'), 0x010020ac)
    assert.equal(keysymFor('😀'), 0x0101f600)
  })

  it('turns a newline into Return', () => {
    assert.equal(keysymFor('\n'), desktopKeysyms.enter)
  })
})
