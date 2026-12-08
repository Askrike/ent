import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { curlSnippet, githubActionSnippet } from './trigger-snippets.ts'

describe('curlSnippet', () => {
  it('posts JSON to the hook URL', () => {
    let snippet = curlSnippet('https://bat.example.com/hooks/abc')
    assert.ok(snippet.startsWith('curl -fsS -X POST'))
    assert.ok(snippet.includes("'https://bat.example.com/hooks/abc'"))
    assert.ok(snippet.includes('Content-Type: application/json'))
  })
})

describe('githubActionSnippet', () => {
  let workflow = githubActionSnippet()

  it('reads the hook URL from the repository secret, never inlining it', () => {
    assert.ok(workflow.includes('BAT_TRIGGER_URL: ${{ secrets.BAT_TRIGGER_URL }}'))
    assert.ok(workflow.includes('"$BAT_TRIGGER_URL"'))
    assert.ok(!workflow.includes('/hooks/'))
  })

  it('runs on push, waits for the run and fails the job unless Claude passed', () => {
    assert.ok(workflow.startsWith('name: båt QA\non: push\n'))
    assert.ok(workflow.includes('case "$status" in finished|failed) break ;; esac'))
    assert.ok(workflow.includes('>> "$GITHUB_STEP_SUMMARY"'))
    assert.ok(workflow.trimEnd().endsWith('[ "$outcome" = pass ]'))
  })

  it('sends sha, ref, repository, pusher and compare', () => {
    for (let field of ['sha: $sha', 'ref: $ref', 'repository: $repository', 'pusher: $pusher', 'compare: $event.compare']) {
      assert.ok(workflow.includes(field), field)
    }
  })

  it('indents with spaces only so the YAML stays valid', () => {
    assert.ok(!workflow.includes('\t'))
  })
})
