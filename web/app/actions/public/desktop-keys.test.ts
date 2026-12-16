import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { desktopKeysyms, isCopyShortcut, isMacCommandShortcut, isPasteShortcut, keysymFor } from './desktop-keys.ts'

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

describe('isCopyShortcut', () => {
  let key = (key: string, mods: { ctrlKey?: boolean; metaKey?: boolean; altKey?: boolean } = {}) => ({ key, code: 'Key' + key.toUpperCase(), ctrlKey: false, metaKey: false, altKey: false, ...mods })

  it('matches copy and cut with Ctrl or Cmd, Shift included', () => {
    assert.equal(isCopyShortcut(key('c', { ctrlKey: true })), true)
    assert.equal(isCopyShortcut(key('C', { ctrlKey: true })), true)
    assert.equal(isCopyShortcut(key('x', { metaKey: true })), true)
  })

  it('ignores plain letters and Alt combinations', () => {
    assert.equal(isCopyShortcut(key('c')), false)
    assert.equal(isCopyShortcut(key('c', { ctrlKey: true, altKey: true })), false)
    assert.equal(isCopyShortcut(key('v', { ctrlKey: true })), false)
  })
})

describe('isMacCommandShortcut', () => {
  let event = (code: string, mods: { ctrlKey?: boolean; metaKey?: boolean; altKey?: boolean } = {}) => ({ key: code.slice(-1).toLowerCase(), code, ctrlKey: false, metaKey: false, altKey: false, ...mods })

  it('turns Cmd plus a letter or digit into Ctrl on a Mac', () => {
    assert.equal(isMacCommandShortcut(event('KeyC', { metaKey: true }), true), true)
    assert.equal(isMacCommandShortcut(event('Digit1', { metaKey: true }), true), true)
  })

  it('leaves other platforms, other keys and other modifiers alone', () => {
    assert.equal(isMacCommandShortcut(event('KeyC', { metaKey: true }), false), false)
    assert.equal(isMacCommandShortcut(event('Tab', { metaKey: true }), true), false)
    assert.equal(isMacCommandShortcut(event('KeyC', { metaKey: true, altKey: true }), true), false)
    assert.equal(isMacCommandShortcut(event('KeyC'), true), false)
  })
})
