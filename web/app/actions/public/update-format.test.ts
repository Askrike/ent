import assert from 'node:assert/strict'
import { describe, it } from 'node:test'

import type { ServerUpdate } from './types.ts'
import { updateCommand } from './update-format.ts'

const base: ServerUpdate = { channel: 'stable', current: 'v1.0.0', latest: 'v1.1.0', available: true, install: 'manual' }

describe('updateCommand', () => {
  it('names the channel only when it is not stable', () => {
    assert.equal(updateCommand(base), 'sudo ent server update')
    assert.equal(updateCommand({ ...base, channel: 'edge' }), 'sudo ent server update --channel edge')
  })
  it('pulls the image on Docker', () => {
    assert.equal(updateCommand({ ...base, install: 'docker' }), 'docker compose pull && docker compose up -d')
  })
})
