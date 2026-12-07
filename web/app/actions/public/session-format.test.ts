import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { parseInline, parseMarkdown } from './markdown.ts'
import { EventLog, sessionState, sessionTitle, toolLabel, toolSummary } from './session-format.ts'

describe('session formatting', () => {
  it('derives the session state', () => {
    assert.equal(sessionState({ running: true, working: true }), 'working')
    assert.equal(sessionState({ running: true, working: false }), 'idle')
    assert.equal(sessionState({ running: false, working: true }), 'ended')
  })

  it('falls back to the first prompt for the title', () => {
    assert.equal(sessionTitle({ id: 'abc', title: '', firstPrompt: 'Fix it\nplease' }), 'Fix it')
    assert.equal(sessionTitle({ id: 'abcdef123456', title: '' }), 'Session abcdef12')
  })

  it('shortens MCP tool names', () => {
    assert.equal(toolLabel('mcp__browser__browser_navigate'), 'browser navigate')
    assert.equal(toolLabel('mcp__claude-artifacts__guide'), 'claude-artifacts guide')
    assert.equal(toolLabel('Bash'), 'Bash')
    assert.equal(toolLabel(undefined), 'Tool')
  })

  it('summarises tool input on one line', () => {
    assert.equal(toolSummary(JSON.stringify({ command: 'go test\n./...' })), 'go test ./...')
    assert.equal(toolSummary(JSON.stringify({ file_path: '/home/user/app/main.go' })), '~/app/main.go')
    assert.equal(toolSummary('plain text'), 'plain text')
    assert.equal(toolSummary(undefined), '')
  })

  it('drops replayed events and pairs tool results', () => {
    let log = new EventLog()
    let use = { id: '1', time: '2026-01-01T00:00:00Z', kind: 'tool_use' as const, tool: 'Bash', toolUseId: 't1' }
    let result = { id: '2', time: '2026-01-01T00:00:01Z', kind: 'tool_result' as const, toolUseId: 't1', text: 'ok' }
    assert.equal(log.add(use), true)
    assert.equal(log.add(result), true)
    assert.equal(log.add(use), false)
    assert.equal(log.events.length, 2)
    assert.equal(log.results.get('t1')?.text, 'ok')
    assert.equal(log.isPairedResult(result), true)
  })
})

describe('markdown', () => {
  it('parses fenced code, lists, headings and paragraphs', () => {
    let blocks = parseMarkdown('# Plan\n\nFirst line\nsecond line\n\n- one\n- two\n  more\n\n1. a\n2. b\n\n```go\nfmt.Println("<b>")\n```')
    assert.deepEqual(
      blocks.map((block) => block.kind),
      ['heading', 'paragraph', 'list', 'list', 'code'],
    )
    let list = blocks[2]
    assert.ok(list.kind === 'list' && !list.ordered && list.items[1].text === 'two\nmore')
    let code = blocks[4]
    assert.ok(code.kind === 'code' && code.lang === 'go' && code.code === 'fmt.Println("<b>")')
  })

  it('keeps an unclosed fence as code', () => {
    let blocks = parseMarkdown('```\nstreaming')
    assert.equal(blocks[0].kind, 'code')
  })

  it('parses inline code, emphasis and only http links', () => {
    let nodes = parseInline('Run `make` **now**, see [docs](https://example.com) and [bad](javascript:alert(1))')
    assert.deepEqual(
      nodes.map((node) => node.kind),
      ['text', 'code', 'text', 'strong', 'text', 'link', 'text'],
    )
    assert.ok(nodes.every((node) => node.kind !== 'link' || node.href.startsWith('https://')))
  })
})
