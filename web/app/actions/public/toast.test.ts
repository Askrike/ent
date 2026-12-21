import assert from 'node:assert/strict'
import { describe, it } from 'node:test'

import { dismissToast, showToast, watchToasts, type Toast } from './toast.ts'

function shownToasts() {
  let current: Toast[] = []
  let controller = new AbortController()
  watchToasts((next) => (current = next), controller.signal)
  controller.abort()
  return current
}

function clearAll() {
  for (let shown of shownToasts()) dismissToast(shown.id)
}

describe('toasts', () => {
  it('drops the earlier error toasts when a retry succeeds', () => {
    clearAll()
    showToast('info', 'Starting', undefined, undefined, 1)
    showToast('error', 'Could not disconnect', 'Could not reach the ent server', undefined, 1)
    showToast('success', 'Disconnected', undefined, undefined, 1)
    assert.deepEqual(
      shownToasts().map((shown) => [shown.tone, shown.title]),
      [
        ['info', 'Starting'],
        ['success', 'Disconnected'],
      ],
    )
    clearAll()
  })

  it('keeps earlier toasts when another error or a notice follows', () => {
    clearAll()
    showToast('error', 'Could not stop', undefined, undefined, 1)
    showToast('error', 'Could not start', undefined, undefined, 1)
    showToast('info', 'Copied', undefined, undefined, 1)
    assert.deepEqual(
      shownToasts().map((shown) => shown.title),
      ['Could not stop', 'Could not start', 'Copied'],
    )
    clearAll()
  })
})
