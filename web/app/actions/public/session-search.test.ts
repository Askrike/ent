import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { createClaudeSearch, matchesQuery, setAISearchEnabled } from './session-search.ts'
import type { ClaudeSession } from './types.ts'

function session(id: string, title: string): ClaudeSession {
  return { id, sandboxId: 'sb', sandboxName: 'web', title, startedAt: '', updatedAt: '', running: false, working: false, size: 0 }
}

function waitFor(check: () => boolean) {
  return new Promise<void>((resolve, reject) => {
    let started = Date.now()
    let poll = () => (check() ? resolve() : Date.now() - started > 3000 ? reject(new Error('timed out')) : setTimeout(poll, 20))
    poll()
  })
}

describe('matchesQuery', () => {
  it('needs every word somewhere in the title, sandbox or folder', () => {
    assert.equal(matchesQuery(session('a', 'Fix login redirect'), 'login web'), true)
    assert.equal(matchesQuery(session('a', 'Fix login redirect'), 'login billing'), false)
    assert.equal(matchesQuery(session('a', 'Fix login redirect'), '  '), true)
  })
})

describe('createClaudeSearch', () => {
  it('adds the sessions Claude found after the typed matches, once each', async () => {
    let sessions = [session('a', 'Fix login'), session('b', 'Billing export'), session('c', 'Login copy')]
    let asked: string[] = []
    let realFetch = globalThis.fetch
    globalThis.fetch = (async (_url: string, init: RequestInit) => {
      asked.push(JSON.parse(String(init.body)).query)
      return new Response(JSON.stringify({ enabled: true, matches: [{ sandboxId: 'sb', id: 'b' }, { sandboxId: 'sb', id: 'a' }, { sandboxId: 'sb', id: 'gone' }] }))
    }) as typeof fetch
    try {
      setAISearchEnabled(true)
      let search = createClaudeSearch(() => {})
      search.search('lo')
      assert.equal(search.status, 'idle')
      search.search('login')
      await waitFor(() => search.status === 'done')
      assert.deepEqual(asked, ['login'])
      let { rows, suggestedFrom } = search.results(sessions, 'login')
      assert.deepEqual(
        rows.map((row) => row.id),
        ['a', 'c', 'b'],
      )
      assert.equal(suggestedFrom, 2)
      assert.equal(search.results(sessions, 'logi').suggestedFrom, -1)
    } finally {
      globalThis.fetch = realFetch
    }
  })

  it('stops asking once the server says the setting is off', async () => {
    let calls = 0
    let realFetch = globalThis.fetch
    globalThis.fetch = (async () => {
      calls++
      return new Response(JSON.stringify({ enabled: false, matches: [] }))
    }) as typeof fetch
    try {
      setAISearchEnabled(true)
      let search = createClaudeSearch(() => {})
      search.search('billing')
      await waitFor(() => calls === 1 && search.status === 'idle')
      search.search('billing export')
      await new Promise((resolve) => setTimeout(resolve, 600))
      assert.equal(calls, 1)
    } finally {
      globalThis.fetch = realFetch
    }
  })
})
