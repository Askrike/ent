import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import type { ClaudeSession } from './types.ts'
import { unreadFamilies } from './unread-rows.ts'

function session(id: string, extra: Partial<ClaudeSession> = {}): ClaudeSession {
  return { id, sandboxId: 'sb1', sandboxName: 'sb1', title: id, startedAt: '', updatedAt: '', running: true, working: false, size: 0, ...extra }
}

describe('unreadFamilies', () => {
  it('counts a row per family, so unread children roll into their parent', () => {
    let sessions = [
      session('lead'),
      session('helper-a', { parentId: 'lead', unread: true }),
      session('helper-b', { parentId: 'lead', unread: true }),
      session('helper-c', { parentId: 'lead', working: true }),
      session('solo', { unread: true }),
      session('quiet'),
    ]
    assert.deepEqual(
      unreadFamilies(sessions).map((family) => [family.root.id, family.members.map((member) => member.id)]),
      [
        ['lead', ['helper-a', 'helper-b', 'helper-c']],
        ['solo', []],
      ],
    )
  })

  it('leaves out rows that sit under Needs input and archived sessions', () => {
    let sessions = [
      session('asking', { waiting: true }),
      session('asking-helper', { parentId: 'asking', unread: true }),
      session('old', { unread: true, archived: true }),
      session('busy', { unread: true, working: true }),
    ]
    assert.deepEqual(unreadFamilies(sessions), [])
  })
})
