import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { optionKeyWrites } from './shortcuts.ts'

describe('optionKeyWrites', () => {
  it('lets Option type the letters, currency and punctuation a Mac layout puts on it', () => {
    for (let [key, code] of [
      ['ç', 'KeyC'],
      ['£', 'Digit3'],
      ['¡', 'Digit1'],
      ['™', 'Digit2'],
      ['å', 'KeyA'],
      ['ß', 'KeyS'],
      ['@', 'Digit2'],
      ['|', 'Digit7'],
      ['–', 'Slash'],
      ['\\', 'Slash'],
    ]) assert.equal(optionKeyWrites(key, code), true, `${code} ${key}`)
  })

  it('lets Option+Shift+K type the Apple logo', () => {
    assert.equal(optionKeyWrites('\uF8FF', 'KeyK'), true)
  })

  it('lets Option start an accent such as é', () => {
    assert.equal(optionKeyWrites('Dead', 'KeyE'), true)
    assert.equal(optionKeyWrites('Dead', 'KeyU'), true)
  })

  it('keeps quick switch on the symbols nobody writes', () => {
    assert.equal(optionKeyWrites('∆', 'KeyJ'), false)
    assert.equal(optionKeyWrites('˚', 'KeyK'), false)
    assert.equal(optionKeyWrites('÷', 'Slash'), false)
  })

  it('keeps shortcuts when Option produces no character', () => {
    assert.equal(optionKeyWrites('c', 'KeyC'), false)
    assert.equal(optionKeyWrites('3', 'Digit3'), false)
    assert.equal(optionKeyWrites('Alt', 'AltLeft'), false)
    assert.equal(optionKeyWrites('Unidentified', 'KeyC'), false)
  })
})
