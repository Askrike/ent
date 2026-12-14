import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { desktopKeysyms, isPasteShortcut, keysymFor } from './desktop-keys.ts'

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

describe('isPasteShortcut', () => {
  let key = (key: string, mods: { ctrlKey?: boolean; metaKey?: boolean; altKey?: boolean } = {}) => ({ key, ctrlKey: false, metaKey: false, altKey: false, ...mods })

  it('matches Ctrl+V, Cmd+V and their Shift forms', () => {
    assert.equal(isPasteShortcut(key('v', { ctrlKey: true })), true)
    assert.equal(isPasteShortcut(key('v', { metaKey: true })), true)
    assert.equal(isPasteShortcut(key('V', { ctrlKey: true })), true)
  })

  it('leaves other keys alone', () => {
    assert.equal(isPasteShortcut(key('v')), false)
    assert.equal(isPasteShortcut(key('c', { ctrlKey: true })), false)
    assert.equal(isPasteShortcut(key('v', { ctrlKey: true, altKey: true })), false)
  })
})
