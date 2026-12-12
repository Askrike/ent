import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { insideKeyboardCapture, trackKeyboardCapture } from './keyboard-capture.ts'

function node(captured: boolean) {
  return { closest: (selector: string) => (captured && selector === '[data-keyboard-capture]' ? {} : null) }
}

function fakeRoot() {
  let target = new EventTarget()
  let root = Object.assign(target, { activeElement: null as unknown })
  let fire = (type: string, on: unknown) => {
    let event = new Event(type)
    Object.defineProperty(event, 'target', { value: on })
    target.dispatchEvent(event)
  }
  return { root, fire }
}

describe('keyboard capture', () => {
  it('knows when a node sits inside a live view', () => {
    assert.equal(insideKeyboardCapture(node(true)), true)
    assert.equal(insideKeyboardCapture(node(false)), false)
    assert.equal(insideKeyboardCapture(null), false)
  })

  it('holds the keyboard from a click in the live view until focus moves elsewhere', () => {
    let { root, fire } = fakeRoot()
    let captured = trackKeyboardCapture(new AbortController().signal, root)
    assert.equal(captured(), false)
    fire('pointerdown', node(true))
    root.activeElement = null
    assert.equal(captured(), true)
    fire('focusin', node(false))
    assert.equal(captured(), false)
    root.activeElement = node(true)
    assert.equal(captured(), true)
  })

  it('stops tracking once the page is gone', () => {
    let { root, fire } = fakeRoot()
    let controller = new AbortController()
    let captured = trackKeyboardCapture(controller.signal, root)
    controller.abort()
    fire('pointerdown', node(true))
    assert.equal(captured(), false)
  })
})
