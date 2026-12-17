import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { interruptLabel, interruptible, mergeMessage, messageState, pausedDetail, trayCount, newTranscriptState, reduceTranscript, sessionPage, terminalQueue, textSeen, withEditedText, type Live, type LocalSend } from './session-state.ts'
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

const live: Live = { sandboxRunning: true, sandboxName: 'web', claudeRunning: true, question: false, permission: false }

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
    assert.equal((messageState({ state, live: { ...live, question: true }, message: message(), ahead: false, now: 0 }) as { reason: string }).reason, "Waiting for your answer to Claude's question")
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
  it('replaces the optimistic copy with the server message by idempotency key', () => {
    let state = replay(event('user', { text: 'go' }))
    let locals: LocalSend[] = [{ key: 'k1', text: 'first', seenBefore: 0 }]
    let before = sessionPage({ state, live, messages: [], locals, dismissed: new Set(), now: 0 })
    assert.equal(before.tray.length, 1)
    assert.equal(before.tray[0].saving, true)
    let after = sessionPage({ state, live, messages: [message({ id: 'm9', text: 'first', idempotencyKey: 'k1' })], locals, dismissed: new Set(), now: 0 })
    assert.equal(after.tray.length, 1)
    assert.equal(after.tray[0].messageId, 'm9')
    assert.equal(after.tray[0].saving, false)
    assert.equal(after.heading, 'Sends when Claude finishes')
    assert.equal(interruptible(after, state, live), true)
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

  it('tags what did not come from you and shows terminal text read-only, but never another session’s message', () => {
    let state = replay(event('user', { text: 'go' }), event('queued', { text: 'typed in tmux' }), event('queued', { from: { kind: 'session', sender: 'A1' } }))
    let page = sessionPage({ state, live, messages: [message({ id: 'r', kind: 'routine', source: 'routine' }), message({ id: 'c', source: 'cli', seq: 2 })], locals: [], dismissed: new Set(), now: 0 })
    assert.deepEqual(
      page.tray.map((item) => [item.text, item.tag]),
      [
        ['hello', 'routine'],
        ['hello', 'CLI'],
        ['typed in tmux', 'terminal'],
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

describe('editing', () => {
  it('appends to what is already typed, on a new line', () => {
    assert.equal(withEditedText('', 'queued text'), 'queued text')
    assert.equal(withEditedText('draft  ', 'queued text'), 'draft\nqueued text')
  })
})

describe('monotonic sending', () => {
  it('never moves a message that was Sending back into the tray', () => {
    let idle = replay(event('user', { text: 'go' }), event('turn_end'))
    let locals: LocalSend[] = [{ key: 'k', text: 'now', seenBefore: 0 }]
    let first = sessionPage({ state: idle, live, messages: [], locals, dismissed: new Set(), now: 0 })
    assert.deepEqual([...first.sendingKeys], ['k'])
    reduceTranscript(idle, event('dequeued'))
    let later = sessionPage({ state: idle, live, messages: [message({ idempotencyKey: 'k', text: 'now' })], locals, dismissed: new Set(), sendingBefore: first.sendingKeys, now: 0 })
    assert.equal(later.tray.length, 0)
    assert.equal(later.sending.length, 1)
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
    assert.equal(page.heading, "Waiting for your answer to Claude's question")
    assert.equal(interruptLabel(asking, page), 'Send instead of answering')
  })

  it('counts only your own waiting messages', () => {
    let state = replay(event('user', { text: 'go' }), event('queued', { text: 'tmux' }))
    let page = sessionPage({ state, live, messages: [message()], locals: [], dismissed: new Set(), now: 0 })
    assert.equal(trayCount(page), 1)
  })
})
