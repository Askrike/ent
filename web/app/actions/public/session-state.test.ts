import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { editable, interrupting, sendingNow, interruptLabel, interruptible, mergeMessage, messageState, pausedDetail, trayCount, newTranscriptState, reduceTranscript, sessionPage, terminalQueue, textSeen, withEditedText, type Live, type LocalSend } from './session-state.ts'
import type { Message, SessionEvent } from './types.ts'

let counter = 0

function event(kind: SessionEvent['kind'], extra: Partial<SessionEvent> = {}): SessionEvent {
  counter++
  return { id: `e${counter}`, time: '2026-12-17T01:00:00Z', kind, ...extra }
}

function message(extra: Partial<Message> = {}): Message {
  return {
    id: 'm1',
    sessionKey: 's',
    sandboxId: 'sb',
    claudeId: 'c',
    seq: 1,
    source: 'dashboard',
    kind: 'person',
    author: 'ana',
    text: 'hello',
    mode: 'queue',
    status: 'pending',
    createdAt: '2026-12-17T01:00:00Z',
    ...extra,
  }
}

const live: Live = { sandboxRunning: true, sandboxName: 'web', claudeRunning: true, question: false, permission: false, transcriptLoaded: true }

function replay(...events: SessionEvent[]) {
  let state = newTranscriptState()
  for (let item of events) reduceTranscript(state, item)
  return state
}

describe('transcript state', () => {
  it('opens a turn on a prompt and closes it when Claude finishes or is interrupted', () => {
    let state = replay(event('user', { text: 'go' }), event('assistant', { text: 'ok' }))
    assert.equal(state.turnOpen, true)
    reduceTranscript(state, event('turn_end'))
    assert.equal(state.turnOpen, false)
    reduceTranscript(state, event('tool_use'))
    reduceTranscript(state, event('notice', { text: 'Interrupted' }))
    assert.equal(state.turnOpen, false)
  })

  it('closes a turn that a late-stamped dequeue opened once Claude answers and finishes', () => {
    let state = replay(
      event('user', { text: 'go', time: '2026-12-24T01:58:39.000Z' }),
      event('turn_end', { time: '2026-12-24T01:58:46.693Z' }),
      event('dequeued', { time: '2026-12-24T01:58:48.373Z' }),
      event('assistant', { text: 'Both results are in', time: '2026-12-24T01:58:48.044Z' }),
      event('turn_end', { time: '2026-12-24T01:58:48.044Z' }),
      event('notice', { text: 'Background task finished', time: '2026-12-24T01:58:48.437Z' }),
    )
    assert.equal(state.turnOpen, false)
  })

  it('closes a turn that only a dequeue stamped after the turn end opened', () => {
    let state = replay(
      event('user', { text: 'go', time: '2026-12-24T02:55:43.559Z' }),
      event('assistant', { text: 'epsilon', time: '2026-12-24T02:55:44.705Z' }),
      event('turn_end', { time: '2026-12-24T02:55:44.767Z' }),
      event('assistant', { text: 'finished', time: '2026-12-24T02:55:45.969Z' }),
      event('turn_end', { time: '2026-12-24T02:55:45.969Z' }),
      event('dequeued', { time: '2026-12-24T02:55:46.040Z' }),
      event('turn_end', { time: '2026-12-24T02:55:46.023Z' }),
      event('turn_end', { time: '2026-12-24T02:55:46.026Z' }),
      event('notice', { text: 'Background task finished', time: '2026-12-24T02:55:46.062Z' }),
    )
    assert.equal(state.turnOpen, false)
  })

  it('opens the turn again when the dequeued prompt arrives after a turn end', () => {
    let state = replay(
      event('assistant', { text: 'first', time: '2026-12-24T03:00:00.000Z' }),
      event('dequeued', { time: '2026-12-24T03:00:00.200Z' }),
      event('turn_end', { time: '2026-12-24T03:00:00.100Z' }),
      event('user', { text: 'queued', time: '2026-12-24T03:00:00.300Z' }),
    )
    assert.equal(state.turnOpen, true)
  })

  it('keeps a new turn open against a turn end stamped before its prompt', () => {
    let state = replay(event('user', { text: 'go', time: '2026-12-24T02:00:00.000Z' }), event('assistant', { text: 'ok', time: '2026-12-24T01:59:59.000Z' }), event('turn_end', { time: '2026-12-24T01:59:59.000Z' }))
    assert.equal(state.turnOpen, true)
  })

  it('does not open a turn for a local slash command', () => {
    assert.equal(replay(event('user', { text: '/model', command: true })).turnOpen, false)
  })

  it('keeps Claude Code’s queue across an interrupt and matches removals by text and sender', () => {
    let peer = { kind: 'session', sender: 'A1' }
    let state = replay(
      event('user', { text: 'go' }),
      event('queued', { from: peer }),
      event('queued', { text: '' }),
      event('queued', { text: 'mine' }),
      event('notice', { text: 'Interrupted' }),
    )
    assert.deepEqual(
      terminalQueue(state).map((item) => item.text),
      ['mine'],
    )
    reduceTranscript(state, event('unqueued', { text: '', reason: 'absorbed_mid_turn' }))
    assert.equal(state.queue.length, 2)
    assert.equal(state.queue[0].from?.sender, 'A1')
    reduceTranscript(state, event('unqueued', { from: peer, reason: 'absorbed_mid_turn' }))
    assert.deepEqual(
      state.queue.map((item) => item.text),
      ['mine'],
    )
    assert.equal(state.absorbed, 2)
    assert.equal(state.unmatched, 0)
  })

  it('counts a removal it cannot match instead of dropping something else', () => {
    let state = replay(event('queued', { text: 'a' }), event('unqueued', { text: 'b' }))
    assert.equal(state.queue.length, 1)
    assert.equal(state.unmatched, 1)
  })

  it('a dequeue starts the next turn', () => {
    let state = replay(event('queued', { text: 'a' }), event('turn_end'), event('dequeued'))
    assert.equal(state.turnOpen, true)
    assert.equal(state.queue.length, 0)
  })
})

describe('message state', () => {
  it('is Sending, never Up next, when Claude is idle with nothing ahead', () => {
    let state = replay(event('user', { text: 'go' }), event('turn_end'))
    assert.deepEqual(messageState({ state, live, message: message(), ahead: false, now: 0 }), { kind: 'sending' })
  })

  it('is Up next while a turn is open, saying when it goes', () => {
    let state = replay(event('user', { text: 'go' }))
    assert.deepEqual(messageState({ state, live, message: message(), ahead: false, now: 0 }), { kind: 'up_next', reason: 'Sends when Claude finishes' })
    assert.deepEqual(messageState({ state, live, message: message({ mode: 'interrupt' }), ahead: false, now: 0 }), { kind: 'up_next', reason: 'Interrupting Claude' })
  })

  it('names the real reason it waits', () => {
    let state = replay()
    assert.equal((messageState({ state, live: { ...live, sandboxRunning: false }, message: message(), ahead: false, now: 0 }) as { reason: string }).reason, 'Starting web')
    assert.equal((messageState({ state, live: { ...live, claudeRunning: false }, message: message(), ahead: false, now: 0 }) as { reason: string }).reason, 'Starting Claude')
    assert.equal((messageState({ state, live: { ...live, question: true }, message: message(), ahead: false, now: 0 }) as { reason: string }).reason, "Waiting for your answer to Claude’s question")
    assert.equal((messageState({ state, live: { ...live, permission: true }, message: message(), ahead: false, now: 0 }) as { reason: string }).reason, 'Claude is waiting for permission')
    assert.equal((messageState({ state, live, message: message(), ahead: true, now: 0 }) as { reason: string }).reason, 'After the message being sent')
  })

  it('becomes Sent when the transcript has its promptId, not when it has its text', () => {
    let delivered = message({ status: 'delivered', promptId: 'p1', deliveredAt: '2026-12-17T01:00:00Z' })
    let now = Date.parse('2026-12-17T01:00:05Z')
    let other = replay(event('user', { text: 'hello', promptId: 'p0' }))
    assert.deepEqual(messageState({ state: other, live, message: delivered, ahead: false, now }), { kind: 'sending' })
    let mine = replay(event('user', { text: 'hello\n\nand more', promptId: 'p1' }))
    assert.deepEqual(messageState({ state: mine, live, message: delivered, ahead: false, now }), { kind: 'sent' })
  })

  it('leaves the launch prompt to the starting view while Claude asks a question before it starts', () => {
    let now = Date.parse('2026-12-17T01:00:05Z')
    let launched = message({ status: 'delivered', route: 'argument', deliveredAt: '2026-12-17T01:00:00Z' })
    let state = newTranscriptState()
    assert.deepEqual(messageState({ state, live, message: launched, ahead: false, now }), { kind: 'sending' })
    assert.deepEqual(messageState({ state, live: { ...live, askingBeforeStart: true }, message: launched, ahead: false, now }), { kind: 'sent' })
    assert.deepEqual(messageState({ state, live: { ...live, launching: true }, message: launched, ahead: false, now }), { kind: 'sent' })
    let asking = { ...live, permission: true, askingBeforeStart: true }
    assert.deepEqual(messageState({ state, live: asking, message: message({ stateDetail: 'starting Claude' }), ahead: false, now }), { kind: 'up_next', reason: "Waiting for your answer to Claude’s question" })
    let page = sessionPage({ state, live: asking, messages: [message({ id: 'm1' })], locals: [], dismissed: new Set(), sendingBefore: new Set(), pressed: new Map(), now })
    assert.equal(interruptible(page, state, asking), false)
  })

  it('keeps a queued message Sending once Claude Code takes it from its queue, before the prompt shows', () => {
    let now = Date.parse('2026-12-17T01:00:05Z')
    let pending = message({ id: 'msgq1' })
    let state = replay(event('user', { text: 'go' }), event('assistant', { text: 'ok' }), event('turn_end'), event('queued', { from: { kind: 'person', sender: 'ann', messageId: 'msgq1' } }), event('dequeued'))
    assert.equal(state.turnOpen, true)
    assert.deepEqual(messageState({ state, live, message: pending, ahead: false, now }), { kind: 'sending' })
    assert.deepEqual(messageState({ state, live, message: message({ id: 'other' }), ahead: false, now }), { kind: 'up_next', reason: 'Sends when Claude finishes' })
  })

  it('falls back to a new copy of its exact text when the server knows no promptId', () => {
    let state = replay(event('user', { text: 'hello' }))
    let local: LocalSend = { key: 'k', text: 'hello', seenBefore: textSeen(state, 'hello') }
    let delivered = message({ status: 'delivered', idempotencyKey: 'k', deliveredAt: '2026-12-17T01:00:00Z' })
    let now = Date.parse('2026-12-17T01:00:05Z')
    assert.deepEqual(messageState({ state, live, message: delivered, local, ahead: false, now }), { kind: 'sending' })
    reduceTranscript(state, event('user', { text: 'hello' }))
    assert.deepEqual(messageState({ state, live, message: delivered, local, ahead: false, now }), { kind: 'sent' })
  })

  it('shows a failed send as Not sent with the reason', () => {
    let state = replay()
    assert.deepEqual(messageState({ state, live, local: { key: 'k', text: 'x', failed: 'Offline', seenBefore: 0 }, ahead: false, now: 0 }), { kind: 'not_sent', reason: 'Offline' })
    assert.deepEqual(messageState({ state, live, message: message({ status: 'expired' }), ahead: false, now: 0 }), { kind: 'not_sent', reason: 'Not delivered within 24 hours' })
  })
})

describe('session page', () => {
  it('leaves a message Claude already took out of Sending while the transcript loads, so a reload right after sending does not flash it above an empty page', () => {
    let state = replay()
    let loading = { ...live, transcriptLoaded: false }
    let delivered = message({ id: 'a', text: 'run the tests', status: 'delivered', promptId: 'p1', deliveredAt: '2026-12-17T01:00:09Z' })
    let now = Date.parse('2026-12-17T01:00:12Z')
    assert.deepEqual(sessionPage({ state, live: loading, messages: [delivered], locals: [], dismissed: new Set(), now }).sending, [])
    assert.deepEqual(
      sessionPage({ state, live, messages: [delivered], locals: [], dismissed: new Set(), now }).sending.map((item) => item.text),
      ['run the tests'],
    )
  })

  it('replaces the optimistic copy with the server message by idempotency key', () => {
    let state = replay(event('user', { text: 'go' }))
    let locals: LocalSend[] = [{ key: 'k1', text: 'first', seenBefore: 0 }]
    let before = sessionPage({ state, live, messages: [], locals, dismissed: new Set(), now: 0 })
    assert.equal(before.tray.length, 1)
    assert.equal(before.tray[0].saving, true)
    assert.equal(interruptible(before, state, live), true)
    assert.equal(editable(before.tray[0]), true)
    let after = sessionPage({ state, live, messages: [message({ id: 'm9', text: 'first', idempotencyKey: 'k1' })], locals, dismissed: new Set(), now: 0 })
    assert.equal(after.tray.length, 1)
    assert.equal(after.tray[0].messageId, 'm9')
    assert.equal(after.tray[0].saving, false)
    assert.equal(after.heading, 'Sends when Claude finishes')
    assert.equal(interruptible(after, state, live), true)
  })

  it('stops saying Interrupting Claude once the server holds an interrupting message until the turn ends', () => {
    let state = replay(event('user', { text: 'go' }))
    let fresh = message({ id: 'i', mode: 'interrupt', text: 'stop' })
    assert.equal(sessionPage({ state, live, messages: [fresh], locals: [], dismissed: new Set(), now: 0 }).heading, 'Interrupting Claude')
    let held = { ...fresh, stateDetail: 'Claude is working' }
    assert.equal(sessionPage({ state, live, messages: [held], locals: [], dismissed: new Set(), now: 0 }).heading, 'Sends when Claude finishes')
  })

  it('leaves a message another tab sent out of Up next once its prompt is in the transcript, before the server marks it delivered', () => {
    let state = replay(event('user', { text: 'go' }), event('turn_end'), event('user', { text: 'run the tests', time: '2026-12-17T01:00:01Z' }))
    let elsewhere = sessionPage({ state, live, messages: [message({ id: 'a', text: 'run the tests' })], locals: [], dismissed: new Set(), now: 0 })
    assert.equal(elsewhere.tray.length, 0)
    let twice = sessionPage({ state, live, messages: [message({ id: 'a', text: 'run the tests' }), message({ id: 'b', seq: 2, text: 'run the tests' })], locals: [], dismissed: new Set(), now: 0 })
    assert.equal(twice.tray.length, 2)
    let behind = sessionPage({ state, live, messages: [message({ id: 'a', text: 'run the tests' }), message({ id: 'b', seq: 2, text: 'then lint', createdAt: '2026-12-17T01:00:02Z' })], locals: [], dismissed: new Set(), now: 0 })
    assert.deepEqual(behind.tray.map((item) => item.text), ['then lint'])
    let delivered = message({ id: 'a', text: 'run the tests', status: 'delivered', promptId: 'p1', deliveredAt: '2026-12-17T01:00:03Z' })
    let taken = replay(event('user', { text: 'go' }), event('turn_end'), event('user', { text: 'run the tests', promptId: 'p1', time: '2026-12-17T01:00:03Z' }))
    let queuedBefore = message({ id: 'b', seq: 2, text: 'then lint', createdAt: '2026-12-17T01:00:02Z' })
    assert.deepEqual(sessionPage({ state: taken, live, messages: [delivered, queuedBefore], locals: [], dismissed: new Set(), now: Date.parse('2026-12-17T01:00:04Z') }).tray.map((item) => item.text), ['then lint'])
    let together = replay(event('user', { text: 'go' }), event('turn_end'), event('user', { text: 'run the tests\n\nthen lint', promptId: 'p1', time: '2026-12-17T01:00:03Z' }))
    let page = sessionPage({ state: together, live, messages: [delivered, queuedBefore], locals: [], dismissed: new Set(), now: Date.parse('2026-12-17T01:00:04Z') })
    assert.equal(page.tray.length + page.sending.length, 0)
  })

  it('puts a message sent to idle Claude straight into the transcript', () => {
    let state = replay(event('user', { text: 'go' }), event('turn_end'))
    let page = sessionPage({ state, live, messages: [], locals: [{ key: 'k', text: 'now', seenBefore: 0 }], dismissed: new Set(), now: 0 })
    assert.equal(page.tray.length, 0)
    assert.deepEqual(
      page.sending.map((item) => item.text),
      ['now'],
    )
    assert.equal(interruptible(page, state, live), false)
  })

  it('drops a message from Up next once Claude has taken it, even before the server marks it delivered', () => {
    let state = replay(event('user', { text: 'go' }), event('turn_end'), event('user', { text: 'run the tests' }))
    let sent = sessionPage({ state, live, messages: [message({ id: 'a', text: 'run the tests', idempotencyKey: 'k1' })], locals: [{ key: 'k1', text: 'run the tests', seenBefore: 0 }], dismissed: new Set(), now: 0 })
    assert.equal(sent.tray.length, 0)
    let again = sessionPage({ state, live, messages: [message({ id: 'b', text: 'run the tests', idempotencyKey: 'k2' })], locals: [{ key: 'k2', text: 'run the tests', seenBefore: 1 }], dismissed: new Set(), now: 0 })
    assert.deepEqual(
      again.tray.map((item) => item.text),
      ['run the tests'],
    )
    let batch = replay(event('user', { text: 'go' }), event('turn_end'), event('user', { text: 'first\n\nsecond', time: '2026-12-17T01:00:10Z' }))
    let joined = sessionPage({ state: batch, live, messages: [message({ id: 'a', text: 'first', seq: 1 }), message({ id: 'b', text: 'second', seq: 2 }), message({ id: 'c', text: 'third', seq: 3 })], locals: [], dismissed: new Set(), now: 0 })
    assert.deepEqual(
      joined.tray.map((item) => item.text),
      ['third'],
    )
  })

  it('sends everything held behind a finished turn as one Sending batch, as the server delivers it', () => {
    let state = replay(event('user', { text: 'go' }), event('turn_end'))
    let locals: LocalSend[] = [
      { key: 'k1', text: 'first', seenBefore: 0 },
      { key: 'k2', text: 'second', seenBefore: 0 },
    ]
    let held = { createdAt: '2026-12-17T00:59:58Z' }
    let messages = [message({ id: 'a', text: 'first', idempotencyKey: 'k1', seq: 1, ...held }), message({ id: 'b', text: 'second', idempotencyKey: 'k2', seq: 2, ...held })]
    let page = sessionPage({ state, live, messages, locals, dismissed: new Set(), now: 0 })
    assert.equal(page.tray.length, 0)
    assert.deepEqual(
      page.sending.map((item) => [item.text, item.members]),
      [['first\n\nsecond', 2]],
    )
    let afterIdle = { createdAt: '2026-12-17T01:00:01Z' }
    let quick = sessionPage({ state, live, messages: [message({ id: 'a', text: 'first', idempotencyKey: 'k1', seq: 1, ...afterIdle }), message({ id: 'b', text: 'second', idempotencyKey: 'k2', seq: 2, ...afterIdle })], locals, dismissed: new Set(), now: 0 })
    assert.deepEqual(
      quick.tray.map((item) => [item.text, item.reason]),
      [['second', 'After the message being sent']],
    )
  })

  it('moves the rest of a batch to Sending in the frame its first member is delivered', () => {
    let state = replay(event('user', { text: 'go' }))
    let held = { createdAt: '2026-12-17T01:00:05Z' }
    let first = message({ id: 'a', text: 'first', seq: 1, status: 'delivered', promptId: 'p1', deliveredAt: '2026-12-17T01:00:09Z', createdAt: '2026-12-17T01:00:05Z' })
    let second = message({ id: 'b', text: 'second', seq: 2, ...held })
    let later = message({ id: 'c', text: 'third', seq: 3, createdAt: '2026-12-17T01:00:09Z' })
    let page = sessionPage({ state, live, messages: [first, second, later], locals: [], dismissed: new Set(), now: 0 })
    assert.deepEqual(
      page.sending.map((item) => [item.text, item.members]),
      [['first\n\nsecond', 2]],
    )
    assert.deepEqual(
      page.tray.map((item) => item.text),
      ['third'],
    )
    let idle = replay(event('user', { text: 'go' }), event('turn_end', { time: '2026-12-17T01:00:08Z' }))
    let guessed = sessionPage({ state: idle, live, messages: [first, second, later], locals: [{ key: 'k2', text: 'second', seenBefore: 0 }], dismissed: new Set(), now: 0 })
    assert.deepEqual(
      guessed.sending.map((item) => [item.text, item.members]),
      [['first\n\nsecond', 2]],
    )
    let arrived = replay(event('user', { text: 'go' }), event('turn_end'), event('user', { text: 'first\n\nsecond', promptId: 'p1' }))
    let after = sessionPage({ state: arrived, live, messages: [first, second, later], locals: [], dismissed: new Set(), now: 0 })
    assert.equal(after.sending.length, 0)
    assert.deepEqual(
      after.tray.map((item) => item.text),
      ['third'],
    )
  })

  it('keeps a slash command behind a guessed batch in Up next', () => {
    let state = replay(event('user', { text: 'go' }), event('turn_end'))
    let locals: LocalSend[] = [
      { key: 'k1', text: 'first', seenBefore: 0 },
      { key: 'k2', text: '/compact', seenBefore: 0 },
    ]
    let held = { createdAt: '2026-12-17T00:59:58Z' }
    let messages = [message({ id: 'a', text: 'first', idempotencyKey: 'k1', seq: 1, ...held }), message({ id: 'b', text: '/compact', idempotencyKey: 'k2', seq: 2, ...held })]
    let page = sessionPage({ state, live, messages, locals, dismissed: new Set(), now: 0 })
    assert.deepEqual(
      page.sending.map((item) => item.text),
      ['first'],
    )
    assert.deepEqual(
      page.tray.map((item) => item.reason),
      ['After the message being sent'],
    )
  })

  it('tags what did not come from you and shows terminal text read-only and first, as Claude Code takes it before ent’s batch, but never another session’s message', () => {
    let state = replay(event('user', { text: 'go' }), event('queued', { text: 'typed in tmux' }), event('queued', { from: { kind: 'session', sender: 'A1' } }))
    let page = sessionPage({ state, live, messages: [message({ id: 'r', kind: 'routine', source: 'routine' }), message({ id: 'c', source: 'cli', seq: 2 })], locals: [], dismissed: new Set(), now: 0 })
    assert.deepEqual(
      page.tray.map((item) => [item.text, item.tag]),
      [
        ['typed in tmux', 'terminal'],
        ['hello', 'CLI'],
        ['hello', 'routine'],
      ],
    )
  })

  it('keeps a failed message visible where it was put until dismissed', () => {
    let state = replay(event('user', { text: 'go' }), event('turn_end'))
    let failed = message({ status: 'failed', error: 'the sandbox was deleted' })
    let page = sessionPage({ state, live, messages: [failed], locals: [], dismissed: new Set(), now: 0 })
    assert.equal(page.tray[0].failed, 'The sandbox was deleted')
    assert.equal(sessionPage({ state, live, messages: [failed], locals: [], dismissed: new Set(['m1']), now: 0 }).tray.length, 0)
  })
})

describe('a failed message that reached the transcript later', () => {
  it('leaves Up next once Claude Code records it, as /model does only after its Switch model? question', () => {
    let failed = message({ text: '/model sonnet', status: 'failed', error: 'typed into Claude\'s terminal, but its transcript never showed it, so ent did not type it again', createdAt: '2026-12-17T01:00:00Z' })
    let before = replay(event('user', { text: 'go' }), event('turn_end'))
    assert.equal(sessionPage({ state: before, live, messages: [failed], locals: [], dismissed: new Set(), now: 0 }).tray.length, 1)
    let after = replay(event('user', { text: 'go' }), event('turn_end'), event('user', { text: '/model sonnet', command: true, time: '2026-12-17T01:00:40Z' }))
    assert.equal(sessionPage({ state: after, live, messages: [failed], locals: [], dismissed: new Set(), now: 0 }).tray.length, 0)
    let earlier = replay(event('user', { text: '/model sonnet', command: true, time: '2026-12-17T00:30:00Z' }), event('turn_end'))
    assert.equal(sessionPage({ state: earlier, live, messages: [failed], locals: [], dismissed: new Set(), now: 0 }).tray.length, 1)
  })
})

describe('editing', () => {
  it('appends to what is already typed, on a new line', () => {
    assert.equal(withEditedText('', 'queued text'), 'queued text')
    assert.equal(withEditedText('draft  ', 'queued text'), 'draft\n\nqueued text')
  })
})

describe('monotonic sending', () => {
  it('a guess of Sending gives way when Claude starts another turn first, but a confirmed send never goes back', () => {
    let idle = replay(event('user', { text: 'go' }), event('turn_end'))
    let locals: LocalSend[] = [{ key: 'k', text: 'now', seenBefore: 0 }]
    let first = sessionPage({ state: idle, live, messages: [], locals, dismissed: new Set(), now: 0 })
    assert.equal(first.sending.length, 1)
    assert.equal(first.sendingKeys.size, 0)
    reduceTranscript(idle, event('dequeued'))
    let later = sessionPage({ state: idle, live, messages: [message({ idempotencyKey: 'k', text: 'now' })], locals, dismissed: new Set(), sendingBefore: first.sendingKeys, now: 0 })
    assert.equal(later.tray.length, 1)
    let typed = sessionPage({ state: idle, live, messages: [message({ idempotencyKey: 'k', text: 'now', status: 'delivering' })], locals, dismissed: new Set(), sendingBefore: later.sendingKeys, now: 0 })
    let released = sessionPage({ state: idle, live, messages: [message({ idempotencyKey: 'k', text: 'now', stateDetail: 'not confirmed yet' })], locals, dismissed: new Set(), sendingBefore: typed.sendingKeys, now: 0 })
    assert.equal(released.tray.length, 0)
    assert.equal(released.sending.length, 1)
  })
})

describe('message merging', () => {
  it('never resurrects a cancelled message from an older list', () => {
    let list = mergeMessage([], message({ status: 'cancelled' }))
    list = mergeMessage(list, message({ status: 'pending' }))
    assert.equal(list[0].status, 'cancelled')
    list = mergeMessage(list, message({ id: 'm2', seq: 2 }))
    assert.equal(list.length, 2)
  })
})

describe('after Stop', () => {
  it('holds the tray with a reason and offers Send now', () => {
    let state = replay(event('user', { text: 'go' }), event('notice', { text: 'Interrupted' }))
    let page = sessionPage({ state, live, messages: [message({ stateDetail: pausedDetail })], locals: [], dismissed: new Set(), now: 0 })
    assert.equal(page.heading, 'Paused after you stopped Claude')
    assert.equal(interruptible(page, state, live), true)
    assert.equal(interruptLabel(live, page), 'Send now')
  })

  it('offers to send instead of answering while Claude asks a question', () => {
    let state = replay(event('user', { text: 'go' }), event('tool_use', { tool: 'AskUserQuestion' }))
    let asking = { ...live, question: true }
    let page = sessionPage({ state, live: asking, messages: [message()], locals: [], dismissed: new Set(), now: 0 })
    assert.equal(page.heading, "Waiting for your answer to Claude’s question")
    assert.equal(interruptLabel(asking, page), 'Send instead of answering')
  })

  it('counts only your own waiting messages', () => {
    let state = replay(event('user', { text: 'go' }), event('queued', { text: 'tmux' }))
    let page = sessionPage({ state, live, messages: [message()], locals: [], dismissed: new Set(), now: 0 })
    assert.equal(trayCount(page), 1)
  })
})

describe('a page opened while Claude works', () => {
  let cli = message({ id: 'c1', source: 'api', stateDetail: 'Claude is working' })
  let loading = { ...live, transcriptLoaded: false }

  it('shows server-queued messages in Up next with the server’s reason before the transcript loads', () => {
    let page = sessionPage({ state: newTranscriptState(), live: loading, messages: [cli, message({ id: 'c2', seq: 2, source: 'cli' })], locals: [], dismissed: new Set(), now: 0 })
    assert.deepEqual(
      page.tray.map((item) => [item.reason, item.tag]),
      [
        ['Sends when Claude finishes', 'API'],
        ['Waiting to send', 'CLI'],
      ],
    )
    assert.equal(page.sending.length, 0)
    assert.equal(page.sendingKeys.size, 0)
  })

  it('keeps them in Up next once the transcript shows the open turn, and trusts the server while it says it waits', () => {
    let first = sessionPage({ state: newTranscriptState(), live: loading, messages: [cli], locals: [], dismissed: new Set(), now: 0 })
    let state = replay(event('user', { text: 'run it' }), event('tool_use', { tool: 'Bash' }))
    let loaded = sessionPage({ state, live, messages: [cli], locals: [], dismissed: new Set(), sendingBefore: first.sendingKeys, now: 0 })
    assert.equal(loaded.tray.length, 1)
    let closed = replay(event('user', { text: 'run it' }), event('turn_end'))
    let afterTurn = sessionPage({ state: closed, live, messages: [cli], locals: [], dismissed: new Set(), sendingBefore: loaded.sendingKeys, now: 0 })
    assert.equal(afterTurn.tray[0].reason, 'Sends when Claude finishes')
  })

  it('locks Sending only once the server says it is delivering', () => {
    let state = replay(event('user', { text: 'go' }))
    let delivering = sessionPage({ state, live, messages: [message({ status: 'delivering' })], locals: [], dismissed: new Set(), now: 0 })
    assert.deepEqual([...delivering.sendingKeys], ['m1'])
    let released = sessionPage({ state, live, messages: [message({ stateDetail: 'Claude is working' })], locals: [], dismissed: new Set(), sendingBefore: delivering.sendingKeys, now: 0 })
    assert.equal(released.sending.length, 1)
  })

  it('sends your own message straight away only to a Claude it has seen idle', () => {
    let idle = replay(event('user', { text: 'go' }), event('turn_end'))
    let mine = message({ idempotencyKey: 'k', stateDetail: 'Claude is working' })
    let locals: LocalSend[] = [{ key: 'k', text: 'hello', seenBefore: 0 }]
    assert.equal(sessionPage({ state: idle, live, messages: [mine], locals, dismissed: new Set(), now: 0 }).sending.length, 1)
    assert.equal(sessionPage({ state: newTranscriptState(), live: loading, messages: [], locals, dismissed: new Set(), now: 0 }).tray[0].reason, 'Waiting to send')
  })

  it('puts quick follow-ups behind a message that is still sending', () => {
    let idle = replay(event('user', { text: 'go' }), event('turn_end'))
    let locals: LocalSend[] = [
      { key: 'a', text: 'one', seenBefore: 0 },
      { key: 'b', text: 'two', seenBefore: 0 },
    ]
    let page = sessionPage({ state: idle, live, messages: [], locals, dismissed: new Set(), now: 0 })
    assert.deepEqual(
      page.sending.map((item) => item.text),
      ['one'],
    )
    assert.deepEqual(
      page.tray.map((item) => [item.text, item.reason]),
      [['two', 'After the message being sent']],
    )
  })
})

describe('frame by frame', () => {
  type Frame = { state: ReturnType<typeof replay>; live?: Live; messages: Message[]; locals?: LocalSend[]; pressed?: Map<string, string>; seenWhenPressed?: Map<string, number> }

  function play(frames: Frame[]) {
    let before = new Set<string>()
    return frames.map((frame) => {
      let page = sessionPage({ state: frame.state, live: frame.live ?? live, messages: frame.messages, locals: frame.locals ?? [], dismissed: new Set(), sendingBefore: before, pressed: frame.pressed, seenWhenPressed: frame.seenWhenPressed, now: 0 })
      before = page.sendingKeys
      return page
    })
  }

  function where(page: ReturnType<typeof sessionPage>, text: string) {
    if (page.tray.some((item) => item.text.includes(text))) return 'tray'
    if (page.sending.some((item) => item.text.includes(text))) return 'sending'
    return 'gone'
  }

  it('Enter while busy puts the text in Up next in the same frame, with no spinner', () => {
    let busy = replay(event('user', { text: 'go' }), event('tool_use', { tool: 'Bash' }))
    let local: LocalSend = { key: 'k', text: 'next', seenBefore: 0 }
    let pages = play([
      { state: busy, messages: [], locals: [local] },
      { state: busy, messages: [message({ idempotencyKey: 'k', text: 'next', stateDetail: 'Claude is working' })], locals: [local] },
    ])
    assert.deepEqual(
      pages.map((page) => [where(page, 'next'), page.tray[0]?.reason]),
      [
        ['tray', 'Sends when Claude finishes'],
        ['tray', 'Sends when Claude finishes'],
      ],
    )
  })

  it('Interrupt and send says Interrupting from the click until the server delivers, never back to Sends when Claude finishes', () => {
    let busy = replay(event('user', { text: 'go' }), event('tool_use', { tool: 'Bash' }))
    let queued = [message({ id: 'a', text: 'one', stateDetail: 'Claude is working' }), message({ id: 'b', seq: 2, text: 'two', stateDetail: 'Claude is working' })]
    let pressed = new Map([
      ['a', interrupting],
      ['b', interrupting],
    ])
    let stopped = replay(event('user', { text: 'go' }), event('tool_use', { tool: 'Bash' }), event('notice', { text: 'Interrupted' }))
    let pages = play([
      { state: busy, messages: queued, pressed },
      { state: busy, messages: queued.map((m) => ({ ...m, mode: 'interrupt' as const })), pressed },
      { state: stopped, messages: queued, pressed },
      { state: stopped, messages: queued.map((m) => ({ ...m, status: 'delivered' as const, stateDetail: '', promptId: 'p-int', deliveredAt: new Date(0).toISOString() })), pressed },
      { state: stopped, messages: queued, pressed },
    ])
    assert.deepEqual(
      pages.map((page) => page.tray.map((item) => item.reason).join('|') || `sending:${page.sending.length}`),
      ['Interrupting Claude|Interrupting Claude', 'Interrupting Claude|Interrupting Claude', 'Interrupting Claude|Interrupting Claude', 'sending:1', 'sending:1'],
    )
  })

  it('an interrupting message leaves Up next in the frame its prompt opens the next turn, before the server reports it delivered', () => {
    let asked = replay(event('user', { text: 'ask me' }), event('notice', { text: 'Interrupted' }))
    let hurried = [message({ id: 'a', text: 'birch', mode: 'interrupt' })]
    let pressed = new Map([['a', interrupting]])
    let seenWhenPressed = new Map([['a', 0]])
    let opened = replay(event('user', { text: 'ask me' }), event('notice', { text: 'Interrupted' }), event('user', { text: 'birch' }))
    let again = replay(event('user', { text: 'birch' }), event('turn_end'))
    let pages = play([
      { state: asked, messages: hurried, pressed, seenWhenPressed },
      { state: opened, messages: hurried, pressed, seenWhenPressed },
      { state: again, messages: hurried, pressed, seenWhenPressed: new Map([['a', 1]]) },
    ])
    assert.deepEqual(
      pages.map((page) => where(page, 'birch')),
      ['tray', 'gone', 'tray'],
    )
  })

  it('a delivering batch is one Sending bubble joined like the transcript, and it leaves in the frame the prompt arrives', () => {
    let idle = replay(event('user', { text: 'go' }), event('turn_end'))
    let batch = ['one', 'two', 'three'].map((text, i) => message({ id: `m${i}`, seq: i + 1, text, status: 'delivering' }))
    let delivered = batch.map((m) => ({ ...m, status: 'delivered' as const, promptId: 'p9', deliveredAt: '2026-12-17T01:00:00Z' }))
    let arrived = replay(event('user', { text: 'go' }), event('turn_end'), event('user', { text: 'one\n\ntwo\n\nthree', promptId: 'p9' }))
    let pages = play([
      { state: idle, messages: batch },
      { state: idle, messages: delivered },
      { state: arrived, messages: delivered },
    ])
    assert.deepEqual(
      pages.map((page) => page.sending.map((item) => item.text)),
      [['one\n\ntwo\n\nthree'], ['one\n\ntwo\n\nthree'], []],
    )
  })

  it('a new message while paused joins the tray last and the whole tray turns Sending together', () => {
    let idle = replay(event('user', { text: 'go' }), event('notice', { text: 'Interrupted' }))
    let paused = { ...live, paused: true }
    let held = [message({ id: 'a', text: 'K1', stateDetail: pausedDetail }), message({ id: 'b', seq: 2, text: 'K2', stateDetail: pausedDetail })]
    let local: LocalSend = { key: 'k3', text: 'K3', seenBefore: 0 }
    let pressed = new Map([
      ['a', sendingNow],
      ['b', sendingNow],
      ['k3', sendingNow],
    ])
    let pages = play([
      { state: idle, live: paused, messages: held },
      { state: idle, messages: held, locals: [local], pressed },
      { state: idle, messages: [...held.map((m) => ({ ...m, status: 'delivering' as const, stateDetail: '' })), message({ id: 'c', seq: 3, text: 'K3', idempotencyKey: 'k3', status: 'delivering' })], locals: [local], pressed },
    ])
    assert.deepEqual(
      pages.map((page) => [page.tray.map((item) => item.text), page.sending.map((item) => item.text)]),
      [
        [['K1', 'K2'], []],
        [[], ['K1\n\nK2\n\nK3']],
        [[], ['K1\n\nK2\n\nK3']],
      ],
    )
  })

  it('a reload with a paused tray shows it paused from the first frame', () => {
    let page = sessionPage({ state: newTranscriptState(), live: { ...live, transcriptLoaded: false, paused: true }, messages: [message({ text: 'K1' })], locals: [], dismissed: new Set(), now: 0 })
    assert.equal(page.tray[0].reason, 'Paused after you stopped Claude')
  })
})

describe('tray order', () => {
  it('lists Up next in the order the server delivers, with a newer dashboard item after older CLI ones', () => {
    let busy = replay(event('user', { text: 'go' }), event('tool_use', { tool: 'Bash' }))
    let one = message({ id: 'a', seq: 3, source: 'cli', text: 'one', stateDetail: 'Claude is working' })
    let edited = message({ id: 'c', seq: 5, text: 'two edited', idempotencyKey: 'k', stateDetail: 'Claude is working' })
    let routine = message({ id: 'r', seq: 1, kind: 'routine', text: 'routine', stateDetail: 'Claude is working' })
    let urgent = message({ id: 'u', seq: 9, kind: 'routine', priority: 1, text: 'urgent', stateDetail: 'Claude is working' })
    let local: LocalSend = { key: 'k', text: 'two edited', seenBefore: 0 }
    let optimistic = sessionPage({ state: busy, live, messages: [routine, one], locals: [local], dismissed: new Set(), now: 0 })
    assert.deepEqual(
      optimistic.tray.map((item) => item.text),
      ['one', 'two edited', 'routine'],
    )
    let saved = sessionPage({ state: busy, live, messages: [urgent, edited, routine, one], locals: [local], dismissed: new Set(), now: 0 })
    assert.deepEqual(
      saved.tray.map((item) => item.text),
      ['urgent', 'one', 'two edited', 'routine'],
    )
    let idle = replay(event('user', { text: 'go' }), event('turn_end'))
    let batch = [one, edited].map((m) => ({ ...m, status: 'delivering' as const, stateDetail: '' }))
    let sending = sessionPage({ state: idle, live, messages: [routine, ...batch.reverse()], locals: [local], dismissed: new Set(), now: 0 })
    assert.deepEqual(
      sending.sending.map((item) => item.text),
      ['one\n\ntwo edited'],
    )
  })
})

describe('a busy probe', () => {
  it('keeps a message the server is only asking a busy Claude about in Up next, and never locks it as Sending', () => {
    let busy = replay(event('user', { text: 'go' }), event('tool_use', { tool: 'Bash' }))
    let probe = message({ status: 'delivering', stateDetail: 'Claude is working' })
    let first = sessionPage({ state: newTranscriptState(), live: { ...live, transcriptLoaded: false }, messages: [probe], locals: [], dismissed: new Set(), now: 0 })
    assert.equal(first.tray[0]?.reason, 'Sends when Claude finishes')
    assert.equal(first.sendingKeys.size, 0)
    let later = sessionPage({ state: busy, live, messages: [message({ stateDetail: 'Claude is working' })], locals: [], dismissed: new Set(), sendingBefore: first.sendingKeys, now: 0 })
    assert.equal(later.tray.length, 1)
    let typed = sessionPage({ state: busy, live, messages: [message({ status: 'delivering' })], locals: [], dismissed: new Set(), now: 0 })
    assert.equal(typed.sending.length, 1)
  })
})

describe('a slow server', () => {
  it('lets a typed batch leave Sending in the frame its text reaches the transcript, before the server confirms it', () => {
    let batch = ['one', 'two'].map((text, i) => message({ id: `b${i}`, seq: i + 1, text, status: 'delivering', createdAt: '2026-12-17T01:00:00Z' }))
    let before = replay(event('user', { text: 'go' }), event('turn_end'))
    assert.equal(sessionPage({ state: before, live, messages: batch, locals: [], dismissed: new Set(), now: 0 }).sending.length, 1)
    let arrived = replay(event('user', { text: 'go' }), event('turn_end'), event('user', { text: 'one\n\ntwo', time: '2026-12-17T01:00:02Z' }))
    assert.equal(sessionPage({ state: arrived, live, messages: batch, locals: [], dismissed: new Set(), now: 0 }).sending.length, 0)
    let old = replay(event('user', { text: 'one\n\ntwo', time: '2026-12-16T01:00:00Z' }), event('turn_end'))
    assert.equal(sessionPage({ state: old, live, messages: batch, locals: [], dismissed: new Set(), now: 0 }).sending.length, 1)
  })
})

describe('an offline send', () => {
  it('stays where it was put, as Not sent, with its text', () => {
    let busy = replay(event('user', { text: 'go' }), event('tool_use', { tool: 'Bash' }))
    let local: LocalSend = { key: 'k', text: 'offline words', seenBefore: 0 }
    let before = sessionPage({ state: busy, live, messages: [], locals: [local], dismissed: new Set(), now: 0 })
    let after = sessionPage({ state: busy, live, messages: [], locals: [{ ...local, failed: 'Could not reach the ent server' }], dismissed: new Set(), now: 0 })
    assert.equal(before.tray[0].text, 'offline words')
    assert.deepEqual([after.tray[0].text, after.tray[0].failed], ['offline words', 'Could not reach the ent server'])
    let idle = replay(event('user', { text: 'go' }), event('turn_end'))
    assert.equal(sessionPage({ state: idle, live, messages: [], locals: [{ ...local, failed: 'x' }], dismissed: new Set(), now: 0 }).sending[0].failed, 'x')
  })
})
