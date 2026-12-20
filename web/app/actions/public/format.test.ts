import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { asSentence, asTypedName, timeUntil } from './format.ts'

describe('timeUntil', () => {
  let now = Date.parse('2026-12-13T02:43:00Z')

  it('says now once the time has come, not in a minute', () => {
    assert.equal(timeUntil('2026-12-13T02:42:00Z', now), 'now')
    assert.equal(timeUntil('2026-12-13T02:43:30Z', now), 'in a minute')
  })
})

describe('asSentence', () => {
  it('starts a server message with a capital letter', () => {
    assert.equal(asSentence('the name web is already taken on this server: pick another'), 'The name web is already taken on this server: pick another')
    assert.equal(asSentence('invalid port'), 'Invalid port')
  })

  it('leaves a message that starts with a name or a capital as it is', () => {
    assert.equal(asSentence('web is stopped; start it first'), 'web is stopped; start it first')
    assert.equal(asSentence('ent is updating'), 'ent is updating')
    assert.equal(asSentence('us-a1 is moving to another worker'), 'us-a1 is moving to another worker')
    assert.equal(asSentence('Could not reach the ent server.'), 'Could not reach the ent server.')
    assert.equal(asSentence('no'), 'no')
  })
})

describe('asTypedName', () => {
  it('turns what people type as a name into the lowercase, dashed form names need', () => {
    assert.equal(asTypedName('US Sandboxes B'), 'us-sandboxes-b')
    assert.equal(asTypedName('my_app'), 'my-app')
    assert.equal(asTypedName('mossy-oak-2'), 'mossy-oak-2')
  })
})
