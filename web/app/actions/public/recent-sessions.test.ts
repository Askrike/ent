import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { capSidebarInbox, sidebarRecent } from './recent-sessions.ts'
import type { ClaudeSession } from './types.ts'

function session(id: string, fields: Partial<ClaudeSession> = {}): ClaudeSession {
  return { id, sandboxId: 'box', sandboxName: 'box', updatedAt: '2026-12-16T10:00:00Z', ...fields } as ClaudeSession
}

describe('sidebarRecent', () => {
  it('orders sessions by when they were last opened, then by activity', () => {
    let list = [
      session('never', { updatedAt: '2026-12-16T12:00:00Z' }),
      session('older', { openedAt: '2026-12-16T09:00:00Z' }),
      session('newer', { openedAt: '2026-12-16T11:00:00Z' }),
    ]
    assert.deepEqual(
      sidebarRecent(list, '/sessions').map((s) => s.id),
      ['newer', 'older', 'never'],
    )
  })

  it('puts the open session first and leaves out archived ones', () => {
    let list = [
      session('newer', { openedAt: '2026-12-16T11:00:00Z' }),
      session('here', { openedAt: '2026-12-16T08:00:00Z', unread: true }),
      session('gone', { openedAt: '2026-12-16T12:00:00Z', archived: true }),
    ]
    let recent = sidebarRecent(list, '/sandboxes/box/sessions/here')
    assert.deepEqual(
      recent.map((s) => s.id),
      ['here', 'newer'],
    )
    assert.equal(recent[0].unread, false)
  })

  it('shows at most eight', () => {
    let list = Array.from({ length: 12 }, (_, index) => session(`s${index}`))
    assert.equal(sidebarRecent(list, '/sessions').length, 8)
  })
})

describe('capSidebarInbox', () => {
  it('shows five entries and counts the rest, keeping any that must stay in view', () => {
    let entries = ['a', 'b', 'c', 'd', 'e', 'f', 'waiting', 'h', 'open']
    let { shown, hidden } = capSidebarInbox(entries, (entry) => entry === 'waiting' || entry === 'open')
    assert.deepEqual(shown, ['a', 'b', 'c', 'd', 'e', 'waiting', 'open'])
    assert.equal(hidden, 2)
  })

  it('hides nothing when everything fits', () => {
    assert.deepEqual(capSidebarInbox(['a', 'b'], () => false), { shown: ['a', 'b'], hidden: 0 })
  })
})
