import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { groupTranscript, loginInput, loginOutcome, siteName, toolKind } from './session-format.ts'
import { keysymFor, windowScale } from './login-keys.ts'

describe('request_login in the transcript', () => {
  it('is its own kind and is never folded into a tool group', () => {
    assert.equal(toolKind('mcp__login__request_login'), 'login')
    let items = groupTranscript([
      { id: 'a', time: '2026-12-11T00:00:00Z', kind: 'tool_use', tool: 'Bash', input: '{}' },
      { id: 'b', time: '2026-12-11T00:00:01Z', kind: 'tool_use', tool: 'mcp__login__request_login', input: '{"site":"youtube.com"}' },
    ])
    assert.equal(items.length, 2)
    assert.equal(items[1].kind, 'event')
  })

  it('reads the site and reason', () => {
    assert.deepEqual(loginInput('{"site":"youtube.com","reason":"bot wall"}'), { site: 'youtube.com', reason: 'bot wall', url: '' })
    assert.deepEqual(loginInput('not json'), { site: '', reason: '', url: '' })
  })

  it('turns the tool result into an outcome', () => {
    assert.equal(loginOutcome('Signed in to youtube.com ✓ (import)', false), 'signed_in')
    assert.equal(loginOutcome('The user declined to sign in to youtube.com.', false), 'declined')
    assert.equal(loginOutcome('The user gave a saved login (lg_1). Use fill_secret to type it.', false), 'credentials')
    assert.equal(loginOutcome('Could not reach the sandbox', true), 'failed')
  })

  it('shows sites without scheme or www', () => {
    assert.equal(siteName('https://www.youtube.com/watch?v=1'), 'youtube.com')
    assert.equal(siteName('localhost:18765'), 'localhost:18765')
  })
})

describe('the cropped sign-in window', () => {
  it('scales down to fit and never up', () => {
    assert.equal(windowScale({ x: 0, y: 0, width: 500, height: 700 }, 1000), 1)
    assert.equal(windowScale({ x: 0, y: 0, width: 500, height: 700 }, 250), 0.5)
  })

  it('maps characters to X keysyms', () => {
    assert.equal(keysymFor('a'), 0x61)
    assert.equal(keysymFor('é'), 0xe9)
    assert.equal(keysymFor('€'), 0x010020ac)
    assert.equal(keysymFor('\n'), 0xff0d)
  })
})
