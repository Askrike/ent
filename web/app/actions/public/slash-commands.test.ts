import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { matchCommands, sessionMoved, slashQuery } from './slash-commands.ts'
import type { SlashCommand } from './types.ts'

const commands: SlashCommand[] = [
  { name: 'compact', description: 'Free up context by summarizing the conversation so far', source: 'built-in' },
  { name: 'context', description: 'Show what fills the context', source: 'built-in' },
  { name: 'mcp', description: 'Manage MCP servers', source: 'built-in' },
  { name: 'rewind', description: 'Restore earlier code, conversation, or both', source: 'built-in' },
  { name: 'frontend:lint', description: 'Lint the web app', source: 'command' },
  { name: 'review', description: 'Shop specific review', source: 'skill' },
]

describe('slashQuery', () => {
  it('reads the command being typed and stops once arguments begin', () => {
    assert.equal(slashQuery('/'), '')
    assert.equal(slashQuery('/Re'), 're')
    assert.equal(slashQuery('/frontend:li'), 'frontend:li')
    assert.equal(slashQuery('/rewind '), null)
    assert.equal(slashQuery('hello /re'), null)
    assert.equal(slashQuery('/re\nmore'), null)
  })
})

describe('matchCommands', () => {
  it('puts names that start with the query first, then names and descriptions that contain it', () => {
    assert.deepEqual(
      matchCommands(commands, 're').map((command) => command.name),
      ['rewind', 'review'],
    )
    assert.deepEqual(
      matchCommands(commands, 'con').map((command) => command.name),
      ['context', 'compact', 'rewind'],
    )
    assert.deepEqual(
      matchCommands(commands, 'lint').map((command) => command.name),
      ['frontend:lint'],
    )
  })

  it('lists everything for a bare slash', () => {
    assert.equal(matchCommands(commands, '').length, commands.length)
  })
})

describe('sessionMoved', () => {
  let tmux = 'bat-d77141e5:@0.%0'

  it('follows Claude to the session that took over the same terminal, as after /clear', () => {
    let sessions = [
      { id: 'old', tmux, running: false, updatedAt: '2026-12-08T10:00:00Z' },
      { id: 'new', tmux, running: true, updatedAt: '2026-12-08T10:01:00Z' },
      { id: 'other', tmux: 'bat-11111111:@0.%0', running: true, updatedAt: '2026-12-08T10:02:00Z' },
    ]
    assert.equal(sessionMoved({ id: 'old', tmux, running: false }, sessions), 'new')
  })

  it('stays put when the session was archived or the other session is older', () => {
    let older = { id: 'older', tmux, running: true, updatedAt: '2026-12-08T10:05:00Z', startedAt: '2026-12-08T09:00:00Z' }
    assert.equal(sessionMoved({ id: 'old', tmux, running: false, archived: true }, [older]), null)
    assert.equal(sessionMoved({ id: 'old', tmux, running: false, startedAt: '2026-12-08T09:30:00Z' }, [older]), null)
  })

  it('stays put while the session runs or when nothing took its place', () => {
    assert.equal(sessionMoved({ id: 'old', tmux, running: true }, [{ id: 'new', tmux, running: true, updatedAt: '' }]), null)
    assert.equal(sessionMoved({ id: 'old', tmux, running: false }, [{ id: 'old', tmux, running: false, updatedAt: '' }]), null)
  })
})
