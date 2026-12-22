import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { asSentence, asTypedName, firstSessionCommands, forkNameFor, formatDate, invalidNameMessage, since, timeUntil } from './format.ts'

describe('timeUntil', () => {
  let now = Date.parse('2026-12-13T02:43:00Z')

  it('says now once the time has come, not in a minute', () => {
    assert.equal(timeUntil('2026-12-13T02:42:00Z', now), 'now')
    assert.equal(timeUntil('2026-12-13T02:43:30Z', now), 'in a minute')
  })

  it('counts a part minute as a whole one, so a reminder set for 10 minutes reads in 10m', () => {
    assert.equal(timeUntil('2026-12-13T02:52:30Z', now), 'in 10m')
    assert.equal(timeUntil('2026-12-13T02:53:00Z', now), 'in 10m')
    assert.equal(timeUntil('2026-12-13T02:44:30Z', now), 'in 2m')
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

describe('invalidNameMessage', () => {
  it('says what is wrong with a name the pattern refuses, in the words people need to fix it', () => {
    assert.equal(invalidNameMessage('  '), 'Enter a name.')
    assert.equal(invalidNameMessage('-bad-'), 'A name can’t start or end with a dash.')
    assert.equal(invalidNameMessage('bad-'), 'A name can’t start or end with a dash.')
    assert.equal(invalidNameMessage('1234'), 'A name needs at least one letter.')
    assert.equal(invalidNameMessage('my.app'), 'Use only lowercase letters, digits and dashes.')
    assert.equal(invalidNameMessage('a'.repeat(41)), 'Use at most 40 characters.')
  })
})

describe('since', () => {
  let now = Date.parse('2026-12-20T01:10:00Z')

  it('says under a minute instead of a seconds count that only refreshes every 15 seconds', () => {
    assert.equal(since('2026-12-20T01:09:51Z', now), '<1m')
    assert.equal(since('2026-12-20T01:08:30Z', now), '1m')
    assert.equal(since('2026-12-19T23:05:00Z', now), '2h 5m')
  })
})

describe('forkNameFor', () => {
  it('suggests the name the server gives a fork, cut to 40 characters', () => {
    assert.equal(forkNameFor('mossy-oak'), 'mossy-oak-fork')
    assert.equal(forkNameFor('us-sandboxes-c-with-a-very-long-name-xy'), 'us-sandboxes-c-with-a-very-long-nam-fork')
    assert.equal(forkNameFor('abcdefghij-abcdefghij-abcdefghij-a-bcd'), 'abcdefghij-abcdefghij-abcdefghij-a-fork')
  })
})

describe('firstSessionCommands', () => {
  it('names a sandbox the user has, or creates one first', () => {
    assert.equal(firstSessionCommands('mossy-oak'), 'ent claude mossy-oak')
    assert.equal(firstSessionCommands(undefined), 'ent new\nent claude')
  })
})

describe('formatDate', () => {
  it('formats in the zone it is given, and a dash for no date or a broken one', () => {
    assert.equal(formatDate('2026-12-22T01:05:00Z', 'Europe/Stockholm'), 'Dec 22, 2026, 02:05 GMT+1')
    assert.equal(formatDate('2026-12-22T01:05:00Z'), 'Dec 22, 2026, 01:05 UTC')
    assert.equal(formatDate(undefined), '—')
    assert.equal(formatDate('not a date'), '—')
  })
})
