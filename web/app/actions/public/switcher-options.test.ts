import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { switcherOptions } from './switcher-options.ts'

describe('switcher options', () => {
  it('lists typed sessions, then settings, then sessions Claude found', () => {
    let list = switcherOptions(['a', 'b', 'claude'], 2, ['notifications'])
    assert.deepEqual(
      list.options.map((option) => option.kind === 'session' ? option.session : option.setting),
      ['a', 'b', 'notifications', 'claude'],
    )
    assert.equal(list.settingsFrom, 2)
    assert.equal(list.suggestedFrom, 3)
  })

  it('keeps a setting in place when Claude adds sessions later', () => {
    let before = switcherOptions(['a'], -1, ['notifications', 'tokens'])
    let after = switcherOptions(['a', 'claude-1', 'claude-2'], 1, ['notifications', 'tokens'])
    assert.deepEqual(before.options[2], after.options[2])
    assert.equal(after.suggestedFrom, 3)
  })

  it('numbers sessions by their place among the sessions', () => {
    let list = switcherOptions(['a', 'claude'], 1, ['notifications'])
    let claude = list.options.find((option) => option.kind === 'session' && option.session === 'claude')
    assert.equal(claude?.kind === 'session' && claude.sessionIndex, 1)
  })

  it('has no labels when nothing comes from settings or Claude', () => {
    let list = switcherOptions(['a'], -1, [])
    assert.equal(list.settingsFrom, -1)
    assert.equal(list.suggestedFrom, -1)
  })
})
