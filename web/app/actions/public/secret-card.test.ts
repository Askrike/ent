import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { findSecretRequest, secretInput, sessionState, toolKind, toolPhrase } from './session-format.ts'
import { secretNameProblem } from './secret-card.tsx'
import type { SecretRequest, SessionEvent } from './types.ts'

describe('request_secret', () => {
  it('is its own tool kind with a phrase naming the variable', () => {
    assert.equal(toolKind('mcp__plugin_ent_ent__request_secret'), 'secret')
    let event = { id: 'e', kind: 'tool_use', tool: 'mcp__plugin_ent_ent__request_secret', input: '{"name":"OPENAI_API_KEY","reason":"x"}' } as SessionEvent
    assert.equal(toolPhrase(event, 'running'), 'Waiting for you to paste OPENAI_API_KEY')
    assert.equal(toolPhrase(event, 'done'), 'Asked you for OPENAI_API_KEY')
  })

  it('reads its input and finds the request by tool use', () => {
    assert.deepEqual(secretInput('{"name":" TOKEN ","reason":"why"}'), { name: 'TOKEN', reason: 'why' })
    assert.deepEqual(secretInput('not json'), { name: '', reason: '' })
    let requests = [{ id: 'sr_1', toolUseId: 'tu_1' }, { id: 'sr_2', toolUseId: 'tu_2' }] as SecretRequest[]
    assert.equal(findSecretRequest(requests, 'tu_2')?.id, 'sr_2')
    assert.equal(findSecretRequest(requests, undefined), undefined)
  })

  it('makes a running session need input while its card waits, even mid tool call', () => {
    assert.equal(sessionState({ running: true, working: true, secret: 'TOKEN' }), 'waiting')
    assert.equal(sessionState({ running: false, working: false, secret: 'TOKEN' }), 'ready')
  })

  it('checks the name the user types', () => {
    assert.equal(secretNameProblem('OPENAI_KEY'), null)
    assert.equal(secretNameProblem(''), 'Give it a name')
    assert.ok(secretNameProblem('1KEY'))
    assert.ok(secretNameProblem('MY KEY'))
  })
})
