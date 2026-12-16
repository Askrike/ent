import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import type { ServerUpdate } from './types.ts'
import { compareUrl, needsUpdate, outdatedWorkers, releaseUrl, shortCommit, updateTitle, workerState } from './update-format.ts'

const base: ServerUpdate = { source: 'main', repo: 'https://github.com/Askrike/ent', channel: 'main', current: 'v1-1-g1111111', currentCommit: '1111111aaaa', available: false, install: 'source' }

describe('update status', () => {
  it('counts only online workers on another build as needing an update', () => {
    let update: ServerUpdate = {
      ...base,
      workers: [
        { id: 'a', name: 'a', online: true, version: 'v1', outdated: true },
        { id: 'b', name: 'b', online: false, version: 'v0', outdated: true },
        { id: 'c', name: 'c', online: true, version: 'v1', outdated: false },
      ],
    }
    assert.equal(outdatedWorkers(update).length, 1)
    assert.equal(needsUpdate(update), true)
    assert.equal(updateTitle(update), '1 worker runs an older build')
    assert.equal(needsUpdate({ ...base, workers: [] }), false)
  })

  it('names the control plane and the workers together', () => {
    let update: ServerUpdate = { ...base, available: true, workers: [{ id: 'a', name: 'a', online: true, version: 'v0', outdated: true }, { id: 'b', name: 'b', online: true, version: 'v0', outdated: true }] }
    assert.equal(updateTitle(update), 'The control plane is behind main · 2 workers run an older build')
    assert.equal(updateTitle({ ...base, source: 'release', available: true, latest: 'v2' }), 'ent v2 is available')
  })

  it('links to the repository', () => {
    assert.equal(shortCommit('4732f64d0e1f'), '4732f64')
    assert.equal(compareUrl(base.repo, '1111111', '2222222'), 'https://github.com/Askrike/ent/compare/1111111...2222222')
    assert.equal(releaseUrl(base), 'https://github.com/Askrike/ent/commits/main')
    assert.equal(releaseUrl({ ...base, source: 'release', channel: 'stable' }), 'https://github.com/Askrike/ent/releases/latest')
    assert.equal(releaseUrl({ ...base, source: 'release', channel: 'edge' }), 'https://github.com/Askrike/ent/releases/tag/edge')
  })

  it('labels each worker', () => {
    assert.equal(workerState({ id: 'a', name: 'a', online: false, version: 'v0', outdated: true }).label, 'Offline')
    assert.equal(workerState({ id: 'a', name: 'a', online: true, version: 'v0', outdated: true, updating: true }).label, 'Updating')
    assert.equal(workerState({ id: 'a', name: 'a', online: true, version: 'v0', outdated: true }).tone, 'warn')
    assert.equal(workerState({ id: 'a', name: 'a', online: true, version: 'v1', outdated: false }).label, 'Up to date')
  })
})
