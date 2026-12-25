import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { modelAliasValue, modelChoice, modelVersion, subagentLabel } from './session-models.ts'
import { parseInline, parseMarkdown, plainText } from './markdown.ts'
import {
  sessionChoiceLabels,
  persistedOutput,
  isSessionPath,
  EventLog,
  continuesFrom,
  toolSearchPhrase,
  diffLines,
  answerComplete,
  answerPlan,
  answerSummary,
  formatElapsed,
  groupSummary,
  groupTranscript,
  parseAnswers,
  parseEdits,
  parseQuestions,
  parseTodos,
  pendingQuestion,
  promptSignature,
  asksQuestion,
  promptSummary,
  sessionState,
  sessionTitle,
  titledByPrompt,
  workingSince,
  splitAttachments,
  toolLabel,
  toolPhrase,
  proposedPlan,
  toolStatus,
  toolSummary,
  timeBucket,
  withEarlierEvents,
  splitPathTail,
} from './session-format.ts'
import type { SessionEvent } from './types.ts'

describe('session formatting', () => {
  it('derives the session state', () => {
    assert.equal(sessionState({ running: true, working: true }), 'working')
    assert.equal(sessionState({ running: true, working: false }), 'ready')
    assert.equal(sessionState({ running: true, working: false, waiting: true }), 'waiting')
    assert.equal(sessionState({ running: false, working: true }), 'ready')
    assert.equal(sessionState({ running: true, working: false, pending: 2 }), 'working')
    assert.equal(sessionState({ running: true, working: false, waiting: true, pending: 2 }), 'waiting')
    assert.equal(sessionState({ running: false, working: false, pending: 2 }), 'ready')
  })

  it('buckets sessions by day like a history list', () => {
    let now = new Date(2026, 11, 7, 15, 0).getTime()
    assert.equal(timeBucket(new Date(2026, 11, 7, 0, 5).toISOString(), now), 'today')
    assert.equal(timeBucket(new Date(2026, 11, 6, 23, 59).toISOString(), now), 'yesterday')
    assert.equal(timeBucket(new Date(2026, 11, 2, 12, 0).toISOString(), now), 'week')
    assert.equal(timeBucket(new Date(2026, 10, 20).toISOString(), now), 'older')
  })

  it('starts the day in the viewer’s time zone, so the server and the browser group the same way', () => {
    let now = Date.parse('2026-12-23T01:30:00Z')
    assert.equal(timeBucket('2026-12-22T23:30:00Z', now, 'Europe/Stockholm'), 'today')
    assert.equal(timeBucket('2026-12-22T22:30:00Z', now, 'Europe/Stockholm'), 'yesterday')
    assert.equal(timeBucket('2026-12-22T23:30:00Z', now, 'UTC'), 'yesterday')
    assert.equal(timeBucket('2026-12-16T23:30:00Z', now, 'Europe/Stockholm'), 'week')
    assert.equal(timeBucket('2026-12-16T22:30:00Z', now, 'Europe/Stockholm'), 'older')
    assert.equal(timeBucket('2026-12-23T03:00:00Z', Date.parse('2026-12-23T06:00:00Z'), 'America/New_York'), 'yesterday')
  })

  it('times the working indicator from your answer to a question, not from the prompt before it', () => {
    let at = (second: number) => `2026-12-25T01:00:${String(second).padStart(2, '0')}Z`
    let asked = [event('u', 'user', { time: at(0) }), event('q', 'tool_use', { time: at(5), tool: 'AskUserQuestion', toolUseId: 't1' })]
    assert.equal(workingSince(asked), Date.parse(at(0)))
    let answered = [...asked, event('a', 'tool_result', { time: at(50), toolUseId: 't1' }), event('b', 'tool_use', { time: at(52), tool: 'Bash', toolUseId: 't2' }), event('c', 'tool_result', { time: at(55), toolUseId: 't2' })]
    assert.equal(workingSince(answered), Date.parse(at(50)))
    let ran = [event('u', 'user', { time: at(0) }), event('b', 'tool_use', { time: at(2), tool: 'Bash', toolUseId: 't2' }), event('c', 'tool_result', { time: at(40), toolUseId: 't2' })]
    assert.equal(workingSince(ran), Date.parse(at(0)))
  })

  it('falls back to the first prompt for the title', () => {
    assert.equal(sessionTitle({ id: 'abc', title: '', firstPrompt: 'Fix it\nplease' }), 'Fix it')
    assert.equal(sessionTitle({ id: 'abcdef123456', title: '' }), 'Session abcdef12')
    assert.equal(titledByPrompt({ title: '', firstPrompt: 'Fix it' }), true)
    assert.equal(titledByPrompt({ title: 'Fix it', firstPrompt: 'Fix it ' }), true)
    assert.equal(titledByPrompt({ title: 'Failing tests fixed', firstPrompt: 'Fix it' }), false)
    assert.equal(sessionTitle({ id: 'abcdef123456', title: '', firstPrompt: '/clear', lastPrompt: 'Add a login page' }), 'Add a login page')
    assert.equal(sessionTitle({ id: 'abcdef123456', title: '', firstPrompt: '/clear', lastPrompt: '/clear' }), 'Session abcdef12')
  })

  it('shortens MCP tool names', () => {
    assert.equal(toolLabel('mcp__browser__browser_navigate'), 'browser navigate')
    assert.equal(toolLabel('mcp__claude-artifacts__guide'), 'claude-artifacts guide')
    assert.equal(toolLabel('mcp__ent__start_session'), 'ent start_session')
    assert.equal(toolLabel('mcp__plugin_ent_ent__schedule'), 'ent schedule')
    assert.equal(toolLabel('mcp__ent__start_session'), 'ent start_session')
    assert.equal(toolLabel('mcp__plugin_ent_ent__schedule'), 'ent schedule')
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
    assert.equal(log.has('2'), true)
    assert.equal(log.has('3'), false)
  })

  it('keeps a remembered transcript only when the new stream overlaps it', () => {
    let at = '2026-01-01T00:00:00Z'
    let log = new EventLog()
    let first = { id: 'a:0', time: at, kind: 'user' as const, text: 'hi' }
    assert.equal(continuesFrom(log, first), true)
    log.add(first)
    assert.equal(continuesFrom(log, first), true)
    assert.equal(continuesFrom(log, { id: 'z:0', time: at, kind: 'assistant' as const, text: 'later' }), false)
  })

  it('drops the messages a rewind abandoned, with their tool calls', () => {
    let log = new EventLog()
    let at = '2026-01-01T00:00:00Z'
    log.add({ id: 'u1:0', time: at, kind: 'user', text: 'ALPHA please' })
    log.add({ id: 'a1:0', time: at, kind: 'assistant', text: 'ALPHA' })
    log.add({ id: 'u2:0', time: at, kind: 'user', text: 'BRAVO please' })
    log.add({ id: 'a2:0', time: at, kind: 'tool_use', tool: 'Bash', toolUseId: 't2' })
    log.add({ id: 'r2:0', time: at, kind: 'tool_result', toolUseId: 't2', text: 'done' })
    log.add({ id: 'rewound:x', time: at, kind: 'rewound', removed: ['u2', 'a2', 'r2'] })
    log.add({ id: 'u3:0', time: at, kind: 'user', text: 'CHARLIE please' })
    assert.deepEqual(
      log.events.map((event) => event.text),
      ['ALPHA please', 'ALPHA', 'CHARLIE please'],
    )
    assert.equal(log.results.size, 0)
    assert.equal(log.toolUseIds.size, 0)
    assert.deepEqual(log.userPrompts(), ['ALPHA please', 'CHARLIE please'])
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

  it('reads a link whose text is its own address as one bare link, not a link inside a link', () => {
    let url = 'https://ent.example/sandboxes/web/sessions/3f9a'
    assert.deepEqual(parseInline(`[${url}](${url}) and [see **${url}**](${url})`), [
      { kind: 'link', href: url, children: [{ kind: 'text', text: url }] },
      { kind: 'text', text: ' and ' },
      { kind: 'link', href: url, children: [{ kind: 'text', text: 'see ' }, { kind: 'strong', children: [{ kind: 'text', text: url }] }] },
    ])
  })

  it('keeps dashboard-relative links to sandboxes', () => {
    let nodes = parseInline('see [the fix](/sandboxes/web/sessions/3f9a) or [root](/etc/passwd)')
    assert.deepEqual(
      nodes.filter((node) => node.kind === 'link').map((node) => node.href),
      ['/sandboxes/web/sessions/3f9a'],
    )
  })

  it('keeps mail links and links to public and settings pages', () => {
    let nodes = parseInline('email [us](mailto:team@example.com), read [terms](/pages/terms), open [billing](/settings/x/billing/billing) or [settings](/settings), not [pagesx](/pagesx) or [this](mailto:nobody) or [api](/api/v1/status)')
    assert.deepEqual(
      nodes.filter((node) => node.kind === 'link').map((node) => node.href),
      ['mailto:team@example.com', '/pages/terms', '/settings/x/billing/billing', '/settings'],
    )
  })
})

function event(id: string, kind: SessionEvent['kind'], extra: Partial<SessionEvent> = {}): SessionEvent {
  return { id, time: '2026-01-01T00:00:00Z', kind, ...extra }
}

describe('message queue', () => {
  it('tracks queued prompts in order and ignores system entries', () => {
    let log = new EventLog()
    log.add(event('q1', 'queued', { text: 'first' }))
    log.add(event('q2', 'queued', { text: '' }))
    log.add(event('q3', 'queued', { text: 'second' }))
    assert.deepEqual(
      log.visibleQueue().map((item) => item.text),
      ['first', 'second'],
    )
    log.add(event('d1', 'dequeued'))
    assert.deepEqual(
      log.visibleQueue().map((item) => item.text),
      ['second'],
    )
    log.add(event('r1', 'unqueued', { text: 'second' }))
    assert.equal(log.visibleQueue().length, 0)
    assert.equal(log.events.length, 0)
  })

  it('clears the queue for the sequence Claude Code really writes', () => {
    let log = new EventLog()
    log.add(event('q1', 'queued', { text: '' }))
    log.add(event('q2', 'queued', { text: 'also say hi afterwards' }))
    assert.equal(log.visibleQueue().length, 1)
    log.add(event('r1', 'unqueued', { text: '' }))
    log.add(event('r2', 'unqueued', { text: 'also say hi afterwards' }))
    log.add(event('u1', 'user', { text: 'also say hi afterwards' }))
    assert.equal(log.queue.length, 0)
    assert.equal(log.events.length, 1)
  })

  it('keeps queued prompts across an interrupt, as Claude Code does', () => {
    let log = new EventLog()
    log.add(event('q1', 'queued', { text: 'later' }))
    log.add(event('n1', 'notice', { text: 'Interrupted' }))
    assert.deepEqual(
      log.visibleQueue().map((item) => item.text),
      ['later'],
    )
  })

  it('never shows what another session sent as queued, but keeps its place in line', () => {
    let log = new EventLog()
    log.add(event('q1', 'queued', { from: { kind: 'session', sender: 'A1' } }))
    log.add(event('q2', 'queued', { text: 'mine' }))
    assert.deepEqual(
      log.visibleQueue().map((item) => item.text),
      ['mine'],
    )
    log.add(event('d1', 'dequeued'))
    assert.deepEqual(
      log.visibleQueue().map((item) => item.text),
      ['mine'],
    )
  })
})

describe('questions', () => {
  const input = JSON.stringify({
    questions: [{ question: 'Which db?', header: 'DB', multiSelect: false, options: [{ label: 'SQLite', description: 'embedded' }, { label: 'Postgres' }] }],
  })

  it('parses questions and answers', () => {
    let questions = parseQuestions(input)
    assert.equal(questions?.[0].options.length, 2)
    assert.equal(questions?.[0].options[1].description, '')
    assert.equal(parseQuestions('{"questions":'), null)
    assert.deepEqual(parseAnswers('User has answered your questions: "Which db?"="SQLite", "Name?"="a \\"b\\"". You can now continue.'), [
      { question: 'Which db?', answer: 'SQLite' },
      { question: 'Name?', answer: 'a \\"b\\"' },
    ])
  })

  it('reports a pending question only while the session works', () => {
    let events = [event('1', 'user', { text: 'hi' }), event('2', 'tool_use', { tool: 'AskUserQuestion', input, toolUseId: 't1' })]
    assert.ok(pendingQuestion(events, new Map(), true))
    assert.equal(pendingQuestion(events, new Map(), false), undefined)
    assert.equal(pendingQuestion(events, new Map([['t1', event('3', 'tool_result', { toolUseId: 't1' })]]), true), undefined)
  })
})

describe('answer plans', () => {
  const single = { question: 'Pet?', header: '', multiSelect: false, options: [{ label: 'Cat', description: '' }, { label: 'Dog', description: '' }] }
  const multi = { question: 'Toppings?', header: '', multiSelect: true, options: [{ label: 'Cheese', description: '' }, { label: 'Ham', description: '' }] }

  it('answers a lone single-select question with one key', () => {
    assert.deepEqual(answerPlan([single], [{ selected: [1], other: '' }]), [{ keys: ['2'] }])
  })

  it('types free text through the other option', () => {
    assert.deepEqual(answerPlan([single], [{ selected: [], other: ' hamster ' }]), [{ keys: ['3'] }, { text: 'hamster' }])
  })

  it('advances multi-select questions and confirms the review screen', () => {
    assert.deepEqual(answerPlan([single, multi], [{ selected: [0], other: '' }, { selected: [1, 0], other: '' }]), [{ keys: ['1', '1', '2', 'Right', '1'] }])
    assert.deepEqual(answerPlan([multi], [{ selected: [1], other: '' }]), [{ keys: ['2', 'Right', '1'] }])
  })

  it('knows when a question is answered', () => {
    assert.equal(answerComplete(single, undefined), false)
    assert.equal(answerComplete(single, { selected: [], other: '  ' }), false)
    assert.equal(answerComplete(single, { selected: [], other: 'x' }), true)
    assert.equal(answerComplete(multi, { selected: [0], other: '' }), true)
  })

  it('summarises the answers that were sent', () => {
    assert.deepEqual(answerSummary([single, multi], [{ selected: [1], other: '' }, { selected: [1, 0], other: '' }]), [
      { question: 'Pet?', answer: 'Dog' },
      { question: 'Toppings?', answer: 'Cheese, Ham' },
    ])
    assert.deepEqual(answerSummary([single], [{ selected: [], other: ' hamster ' }]), [{ question: 'Pet?', answer: 'hamster' }])
  })
})

describe('prompt signatures', () => {
  it('ignores the countdown and tells dialogs apart by their text', () => {
    let notice = { title: 'Notice', question: 'Apply?', closesIn: 16, options: [{ label: 'Apply' }, { label: 'Keep' }] }
    assert.equal(promptSignature(notice), promptSignature({ ...notice, closesIn: 12 }))
    assert.notEqual(promptSignature(notice), promptSignature({ ...notice, question: 'Proceed?' }))
    assert.equal(promptSignature({ options: [] }), '')
    assert.equal(promptSignature(undefined), '')
  })

  it('tells a question Claude asks from a permission dialog read off the screen', () => {
    let options = [{ key: '1', label: 'Venus' }, { key: '2', label: 'Other' }]
    assert.equal(asksQuestion({ title: 'Ask · Planet', question: 'Which planet do you pick?', options }), true)
    assert.equal(asksQuestion({ title: 'Ask · Planet', question: 'Which planet?', options: [] }), false)
    assert.equal(asksQuestion({ title: 'Bash command', question: 'Do you want to proceed?', options }), false)
    assert.equal(asksQuestion(undefined), false)
  })
})

describe('tool rendering helpers', () => {
  it('parses todos and edits', () => {
    let todos = parseTodos(JSON.stringify({ todos: [{ content: 'a', status: 'completed' }, { content: 'b', status: 'weird' }] }))
    assert.deepEqual(
      todos?.map((todo) => todo.status),
      ['completed', 'pending'],
    )
    let edits = parseEdits('Edit', JSON.stringify({ old_string: 'a', new_string: 'b' }))
    assert.equal(edits?.length, 1)
    assert.equal(parseEdits('Edit', 'nope'), null)
  })

  it('diffs only the changed lines with context', () => {
    let lines = diffLines('a\nb\nc\nd\ne', 'a\nb\nX\nd\ne')
    assert.deepEqual(
      lines.map((line) => `${line.kind}:${line.text}`),
      ['same:a', 'same:b', 'del:c', 'add:X', 'same:d', 'same:e'],
    )
  })

  it('groups consecutive tool calls but keeps questions and plans apart', () => {
    let events = [
      event('1', 'assistant', { text: 'working' }),
      event('2', 'tool_use', { tool: 'Bash', toolUseId: 'a' }),
      event('3', 'tool_result', { toolUseId: 'a' }),
      event('4', 'tool_use', { tool: 'Read', toolUseId: 'b' }),
      event('5', 'tool_use', { tool: 'TodoWrite', toolUseId: 'c' }),
      event('6', 'tool_use', { tool: 'Edit', toolUseId: 'd' }),
    ]
    let items = groupTranscript(events)
    assert.deepEqual(
      items.map((item) => item.kind),
      ['event', 'tools', 'event', 'tools'],
    )
    let first = items[1]
    assert.ok(first.kind === 'tools')
    assert.notEqual(first.id, first.events[0].id)
    assert.equal(groupSummary(first.events), '1 command, read 1 file')
    assert.equal(groupSummary([event('s', 'tool_use', { tool: 'mcp__browser__browser_take_screenshot' })]), '1 screenshot')
  })

  it('shows a tool the user stopped or declined as not run rather than failed', () => {
    let use = { id: 'u', kind: 'tool_use', time: '', tool: 'Bash', toolUseId: 'b1', input: JSON.stringify({ command: 'sleep 40' }) } as SessionEvent
    let declined = { id: 'd', kind: 'tool_result', time: '', toolUseId: 'b1', isError: true, text: "The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file)." } as SessionEvent
    let failed = { ...declined, text: 'Exit code 1' }
    assert.equal(toolStatus(use, new Map([['b1', declined]]), false), 'idle')
    assert.equal(toolStatus(use, new Map([['b1', failed]]), false), 'error')
  })

  it('reads Claude Code\'s saved large output as a preview and where the rest is', () => {
    let text = '<persisted-output>\nOutput too large (340.7KB). Full output saved to: /home/user/.claude/projects/x/tool-results/b.txt\n\nPreview (first 2KB):\n1\n2\n...\n</persisted-output>'
    assert.deepEqual(persistedOutput(text), { size: '340.7KB', path: '/home/user/.claude/projects/x/tool-results/b.txt', previewSize: '2KB', preview: '1\n2' })
    assert.equal(persistedOutput('1\n2\n3'), undefined)
  })

  it('says in words which login Claude created, saved or typed', () => {
    let created = event('c', 'tool_use', { tool: 'mcp__plugin_ent_ent__create_login', input: JSON.stringify({ site: 'example.com', username: 'me' }) })
    assert.equal(toolPhrase(created, 'done'), 'Created a login for example.com')
    assert.equal(toolPhrase(created, 'running'), 'Creating a login for example.com')
    let saved = event('s', 'tool_use', { tool: 'mcp__ent__save_login', input: JSON.stringify({ site: 'example.org' }) })
    assert.equal(toolPhrase(saved, 'done'), 'Saved a login for example.org')
    assert.equal(toolPhrase(event('f', 'tool_use', { tool: 'mcp__plugin_ent_ent__fill_secret', input: '{}' }), 'done'), 'Typed a saved login')
  })

  it('names the verdict Claude reported for a routine run', () => {
    let report = event('r', 'tool_use', { tool: 'mcp__plugin_ent_ent__report_run', input: JSON.stringify({ outcome: 'fail', summary: 'The page is down.' }) })
    assert.equal(groupSummary([event('s', 'tool_use', { tool: 'ToolSearch' }), report]), '1 search, reported the run as failed')
    assert.equal(groupSummary([event('p', 'tool_use', { tool: 'mcp__plugin_ent_ent__report_run', input: JSON.stringify({ outcome: 'pass', summary: 'ok' }) })]), 'Reported the run as passed')
    assert.equal(toolPhrase(report, 'done'), 'Reported the run as failed')
    let peer = { id: 'p', kind: 'tool_use', time: '', tool: 'SendMessage', input: JSON.stringify({ to: 'A2 ready', message: 'ping' }) } as SessionEvent
    assert.equal(toolPhrase(peer, 'done'), 'Sent a message to A2 ready')
    assert.equal(groupSummary([peer, peer]), '2 messages')
    let byRef = { ...peer, input: JSON.stringify({ to: 'Beta ready [331964]', message: 'ping' }) }
    assert.equal(toolPhrase(byRef, 'done'), 'Sent a message to Beta ready')
    let reply = { ...peer, input: JSON.stringify({ to: 'uds:/run/user/1001/cc-socks/15916.sock', message: 'pong' }) }
    assert.equal(toolPhrase(reply, 'done'), 'Sent a message to another session')
    let refused = { id: 'r', kind: 'tool_result', time: '', toolUseId: 'peer', text: '{"success":false,"message":"No agent named \'A4 ready\' is reachable."}' } as SessionEvent
    let sent = { ...peer, toolUseId: 'peer' }
    assert.equal(toolStatus(sent, new Map([['peer', refused]]), false), 'error')
    assert.equal(toolPhrase(sent, 'error'), 'Could not send a message to A2 ready')
    let list = event('l', 'tool_use', { tool: 'mcp__plugin_ent_ent__list_routines' })
    let cancel = event('c', 'tool_use', { tool: 'mcp__plugin_ent_ent__cancel_routine' })
    assert.equal(groupSummary([list, cancel, event('b', 'tool_use', { tool: 'Bash' })]), 'Looked up routines, cancelled a routine, 1 command')
    let entList = event('l', 'tool_use', { tool: 'mcp__plugin_ent_ent__list_routines' })
    let entCancel = event('c', 'tool_use', { tool: 'mcp__plugin_ent_ent__cancel_routine' })
    let entReport = event('r', 'tool_use', { tool: 'mcp__plugin_ent_ent__report_run', input: JSON.stringify({ outcome: 'pass', summary: 'ok' }) })
    assert.equal(groupSummary([entList, entCancel, entReport]), 'Looked up routines, cancelled a routine, reported the run as passed')
  })

  it('formats elapsed time', () => {
    assert.equal(formatElapsed(4200), '4s')
    assert.equal(formatElapsed(600), '0s')
    assert.equal(formatElapsed(134_000), '2m 14s')
    assert.equal(formatElapsed(3_900_000), '1h 05m')
  })
})

describe('markdown tables', () => {
  it('parses a table with alignment', async () => {
    let { parseMarkdown } = await import('./markdown.ts')
    let blocks = parseMarkdown('| a | b |\n|:--|--:|\n| 1 | 2 |\n| 3 |')
    let table = blocks[0]
    assert.ok(table.kind === 'table')
    assert.deepEqual(table.align, ['left', 'right'])
    assert.deepEqual(table.rows, [['1', '2'], ['3', '']])
    assert.equal(parseMarkdown('| not a table')[0].kind, 'pre')
  })
})

describe('plainText', () => {
  it('drops markdown syntax for one-line previews', () => {
    assert.equal(plainText('**What you asked** is done.\n\n- Fixed `parser`\n- See [docs](https://example.com)'), 'What you asked is done. Fixed parser See docs')
    assert.equal(plainText('## Summary\n> quoted\n1. first\n```ts\nlet x = 1\n```'), 'Summary quoted first let x = 1')
  })

  it('cleans up markers cut off by truncation and tables', () => {
    assert.equal(plainText('**What yo'), 'What yo')
    assert.equal(plainText('| a | b |\n|---|---|\n| 1 | 2 |'), '1 · 2')
    assert.equal(plainText('All done.\n\n| # | Step |\n|---|---|\n| 1 | Todo |'), 'All done. 1 · Todo')
    assert.equal(plainText(''), '')
  })
})

describe('modelVersion', () => {
  it('names the model family and version', () => {
    assert.equal(modelVersion('claude-opus-4-5-20251101'), 'Opus 4.5')
    assert.equal(modelVersion('claude-sonnet-4-20250514'), 'Sonnet 4')
    assert.equal(modelVersion('custom-model'), 'custom-model')
    assert.equal(modelVersion(undefined), '')
  })
})

describe('attachments in prompts', () => {
  it('takes trailing upload paths off a prompt', () => {
  let prompt = 'Look at these\n\n/home/user/.ent/uploads/20261209-135113-62bc28/team-photo.jpg\n/home/user/.ent/uploads/20261209-135113-1407db/results.csv'
  assert.deepEqual(splitAttachments(prompt), {
    text: 'Look at these',
    files: [
      { dir: '20261209-135113-62bc28', name: 'team-photo.jpg' },
      { dir: '20261209-135113-1407db', name: 'results.csv' },
    ],
  })
  assert.deepEqual(splitAttachments('cat /home/user/.ent/uploads/x/y.png please'), { text: 'cat /home/user/.ent/uploads/x/y.png please', files: [] })
  assert.equal(promptSummary('/home/user/.ent/uploads/20261209-135113-62bc28/a.png'), '📎 a.png')
  assert.equal(sessionTitle({ id: 'abc', title: '', firstPrompt: '/home/user/.ent/uploads/20261209-135113-62bc28/a.png' }), '📎 a.png')
})
})

describe('toolSearchPhrase', () => {
  it('names the tools Claude loads instead of repeating the raw query', () => {
    assert.equal(toolSearchPhrase('{"query":"select:mcp__plugin_ent_ent__create_routine"}', false), 'Loaded tool create_routine')
    assert.equal(toolSearchPhrase('{"query":"select:Read,mcp__browser__browser_click"}', true), 'Loading tools Read, browser_click')
    assert.equal(toolSearchPhrase('{"query":"slack send"}', false), 'Looked for tools: slack send')
  })
})

describe('isSessionPath', () => {
  it('knows the open session by its id, so a sandbox rename does not lose it', () => {
    let session = { id: 'abc-1' }
    assert.equal(isSessionPath(session, '/sandboxes/old-name/sessions/abc-1'), true)
    assert.equal(isSessionPath(session, '/sandboxes/new-name/sessions/abc-1'), true)
    assert.equal(isSessionPath(session, '/sandboxes/new-name/sessions/abc-12'), false)
    assert.equal(isSessionPath(session, '/sessions'), false)
  })
})

describe('earlier messages', () => {
  it('puts the earlier part of a transcript before what is already shown', () => {
    let log = new EventLog()
    for (let shown of [event('c', 'tool_result', { toolUseId: 't1', text: 'ok' }), event('d', 'assistant', { text: 'done' })]) log.add(shown)
    log.add(event('q', 'queued', { text: 'next' }))
    let backlog = [event('a', 'user', { text: 'first' }), event('x', 'queued', { text: 'old' }), event('b', 'tool_use', { tool: 'Bash', toolUseId: 't1' }), event('c', 'tool_result', { toolUseId: 't1', text: 'ok' }), event('d', 'assistant', { text: 'done' })]
    let merged = withEarlierEvents(log, backlog)
    assert.deepEqual(
      merged?.events.map((shown) => shown.id),
      ['a', 'b', 'c', 'd'],
    )
    assert.equal(merged?.isPairedResult(backlog[3]), true)
    assert.deepEqual(
      merged?.queue.map((item) => item.text),
      ['next'],
    )
  })

  it('leaves the transcript alone when the backlog does not reach it', () => {
    let log = new EventLog()
    log.add(event('d', 'assistant', { text: 'done' }))
    assert.equal(withEarlierEvents(log, [event('a', 'user', { text: 'first' })]), null)
    assert.equal(withEarlierEvents(log, [event('d', 'assistant', { text: 'done' })]), null)
  })
})

describe('model choices', () => {
  it('maps aliases and full ids onto the picker options', () => {
    assert.equal(modelChoice('opus'), 'claude-opus-5-5')
    assert.equal(modelChoice('fable'), 'claude-fable-5-2')
    assert.equal(modelChoice('claude-fable-5-2'), 'claude-fable-5-2')
    assert.equal(modelChoice('custom-model'), 'custom-model')
    assert.equal(modelChoice(''), '')
  })

  it('maps only bare aliases onto a routine model option, keeping pinned versions', () => {
    assert.equal(modelAliasValue('haiku'), 'claude-haiku-5-5')
    assert.equal(modelAliasValue('Sonnet'), 'claude-sonnet-5-5')
    assert.equal(modelAliasValue('claude-haiku-4-5'), 'claude-haiku-4-5')
    assert.equal(modelAliasValue(undefined), '')
  })

  it('names subagent models', () => {
    assert.equal(subagentLabel('claude-opus-5-5'), 'Opus 5.5 subagents')
    assert.equal(subagentLabel('opus'), 'Opus 5.5 subagents')
    assert.equal(modelVersion('claude-fable-5-2'), 'Fable 5.2')
  })
})

describe('routine tool phrases', () => {
  it('says what a reminder or routine tool does instead of naming the tool', () => {
    let routine = { kind: 'tool_use', tool: 'mcp__plugin_ent_ent__create_routine', input: '{}' } as SessionEvent
    let reminder = { kind: 'tool_use', tool: 'mcp__plugin_ent_ent__schedule', input: '{}' } as SessionEvent
    assert.equal(toolPhrase(routine, 'running'), 'Making a routine')
    assert.equal(toolPhrase(reminder, 'done'), 'Set a reminder')
  })
})

describe('proposedPlan', () => {
  it('reads the plan Claude asks the user to approve', () => {
    let plan = { kind: 'tool_use', tool: 'ExitPlanMode', input: JSON.stringify({ plan: '# Plan\n\n1. Edit weather.py\n' }) } as SessionEvent
    assert.equal(proposedPlan(plan), '# Plan\n\n1. Edit weather.py')
    assert.equal(toolPhrase(plan, 'running'), 'Waiting for you to approve the plan')
    assert.equal(toolPhrase(plan, 'done'), 'Proposed a plan')
  })

  it('reads the plan file Claude wrote and then edited when the tool input has no plan', () => {
    let approval = { kind: 'tool_use', tool: 'ExitPlanMode', input: '{}' } as SessionEvent
    let events = [
      { kind: 'tool_use', tool: 'Write', input: JSON.stringify({ file_path: '/home/user/notes.md', content: 'not a plan' }) },
      { kind: 'tool_use', tool: 'Write', input: JSON.stringify({ file_path: '/home/user/.claude/plans/quiet-fox.md', content: '# Plan\n\n1. Log as CSV\n' }) },
      { kind: 'tool_use', tool: 'Edit', input: JSON.stringify({ file_path: '/home/user/.claude/plans/quiet-fox.md', old_string: 'CSV', new_string: 'JSON Lines' }) },
      approval,
    ] as SessionEvent[]
    assert.equal(proposedPlan(approval, events), '# Plan\n\n1. Log as JSON Lines')
    assert.equal(proposedPlan(approval, events.slice(2)), '')
  })

  it('is empty for other tools and unreadable input', () => {
    assert.equal(proposedPlan({ kind: 'tool_use', tool: 'Bash', input: '{"command":"ls"}' } as SessionEvent), '')
    assert.equal(proposedPlan({ kind: 'tool_use', tool: 'ExitPlanMode', input: 'not json' } as SessionEvent), '')
    assert.equal(proposedPlan(undefined), '')
  })
})

describe('splitPathTail', () => {
  it('keeps the last folder whole and leaves short paths in one piece', () => {
    assert.deepEqual(splitPathTail('~/us-stress/deep/project'), { head: '~/us-stress/deep/', tail: 'project' })
    assert.deepEqual(splitPathTail('~/a/x'), { head: '~/a/', tail: 'x' })
    assert.deepEqual(splitPathTail('~/project/'), { head: '', tail: '~/project/' })
    assert.deepEqual(splitPathTail('~/ent'), { head: '', tail: '~/ent' })
    assert.deepEqual(splitPathTail('/tmp'), { head: '', tail: '/tmp' })
    assert.deepEqual(splitPathTail('~'), { head: '', tail: '~' })
    assert.deepEqual(splitPathTail('/srv/app/web'), { head: '/srv/app/', tail: 'web' })
  })
})

describe('sessionChoiceLabels', () => {
  it('tells run sessions of one routine apart by when they started', () => {
    let now = Date.parse('2026-12-24T03:00:00Z')
    let labels = sessionChoiceLabels(
      [
        { id: 'aaaaaaaa1', title: 'us routines edited by cli', startedAt: '2026-12-24T02:10:00Z' },
        { id: 'bbbbbbbb2', title: 'us routines edited by cli', startedAt: '2026-12-23T22:05:00Z' },
        { id: 'cccccccc3', title: 'Fix the build', startedAt: '2026-12-24T01:00:00Z' },
      ],
      'UTC',
      now,
    )
    assert.equal(labels.get('aaaaaaaa1'), 'us routines edited by cli · today 02:10')
    assert.equal(labels.get('bbbbbbbb2'), 'us routines edited by cli · yesterday 22:05')
    assert.equal(labels.get('cccccccc3'), 'Fix the build')
  })

  it('falls back to the session id when two started in the same minute', () => {
    let now = Date.parse('2026-12-24T03:00:00Z')
    let labels = sessionChoiceLabels(
      [
        { id: 'aaaaaaaa1', title: 'Nightly', startedAt: '2026-12-24T02:10:05Z' },
        { id: 'bbbbbbbb2', title: 'Nightly', startedAt: '2026-12-24T02:10:40Z' },
      ],
      'UTC',
      now,
    )
    assert.equal(labels.get('aaaaaaaa1'), 'Nightly · today 02:10 · aaaaaaaa')
    assert.equal(labels.get('bbbbbbbb2'), 'Nightly · today 02:10 · bbbbbbbb')
  })
})
