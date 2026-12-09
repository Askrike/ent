import assert from 'node:assert/strict'
import { describe, it } from 'node:test'

import { matchesThread, threadLink } from './thread-links.ts'

const origin = 'https://bat.example.com'

describe('threadLink', () => {
  it('recognises session pages on the dashboard', () => {
    assert.deepEqual(threadLink('https://bat.example.com/sandboxes/web-app/sessions/3f9a1c22-aaaa', origin), {
      sandbox: 'web-app',
      sessionId: '3f9a1c22-aaaa',
      href: '/sandboxes/web-app/sessions/3f9a1c22-aaaa',
    })
    assert.deepEqual(threadLink('/sandboxes/sb%201/sessions/abc/?x=1#end', origin), {
      sandbox: 'sb 1',
      sessionId: 'abc',
      href: '/sandboxes/sb%201/sessions/abc/?x=1#end',
    })
  })
  it('leaves other links alone', () => {
    assert.equal(threadLink('https://elsewhere.com/sandboxes/a/sessions/b', origin), null)
    assert.equal(threadLink('https://bat.example.com/sandboxes/a', origin), null)
    assert.equal(threadLink('https://bat.example.com/sandboxes/a/sessions/b/images/c', origin), null)
    assert.equal(threadLink('https://bat.example.com/sandboxes/%E0%A4%A/sessions/b', origin), null)
  })
})

describe('matchesThread', () => {
  it('accepts the full id or a prefix of at least eight characters', () => {
    assert.equal(matchesThread({ id: '3f9a1c22-aaaa' }, '3f9a1c22-aaaa'), true)
    assert.equal(matchesThread({ id: '3f9a1c22-aaaa' }, '3f9a1c22'), true)
    assert.equal(matchesThread({ id: '3f9a1c22-aaaa' }, '3f9a'), false)
  })
})
