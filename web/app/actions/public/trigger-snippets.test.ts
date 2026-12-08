import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { curlSnippet } from './trigger-snippets.ts'

describe('curlSnippet', () => {
  it('posts JSON to the hook URL', () => {
    let snippet = curlSnippet('https://bat.example.com/hooks/abc')
    assert.ok(snippet.startsWith('curl -fsS -X POST'))
    assert.ok(snippet.includes("'https://bat.example.com/hooks/abc'"))
    assert.ok(snippet.includes('Content-Type: application/json'))
  })
})
