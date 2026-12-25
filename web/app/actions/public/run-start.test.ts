import assert from 'node:assert/strict'
import { describe, it } from 'node:test'

import { announceRunStart, noticeRunUpdate } from './run-start.ts'
import { watchToasts, type Toast } from './toast.ts'
import type { Run } from './types.ts'

function run(id: string, status: Run['status'], reason?: string): Run {
  return { id, routineId: 'rt_1', status, reason, createdAt: '2026-12-25T04:00:00Z' } as Run
}

function shown() {
  let latest: Toast[] = []
  let controller = new AbortController()
  watchToasts((toasts) => (latest = toasts), controller.signal)
  return { latest: () => latest, stop: () => controller.abort() }
}

describe('announceRunStart', () => {
  it('turns Started into an error when the run fails while it is still starting', () => {
    let toasts = shown()
    announceRunStart(run('run_a', 'queued'), 'nightly', undefined, undefined, 1000)
    assert.deepEqual(toasts.latest().map((toast) => [toast.tone, toast.title]), [['success', 'Started nightly']])
    noticeRunUpdate(run('run_a', 'failed', 'could not fork web: no worker has room'), 2000)
    assert.deepEqual(toasts.latest().map((toast) => [toast.tone, toast.title, toast.detail]), [['error', 'Could not run nightly', 'Could not fork web: no worker has room']])
    toasts.stop()
  })

  it('leaves Started alone once the run is under way, even if it fails later', () => {
    let toasts = shown()
    announceRunStart(run('run_b', 'starting'), 'weekly', undefined, undefined, 1000)
    noticeRunUpdate(run('run_b', 'running'), 2000)
    noticeRunUpdate(run('run_b', 'failed', 'claude exited'), 3000)
    assert.ok(toasts.latest().every((toast) => toast.title !== 'Could not run weekly'))
    toasts.stop()
  })

  it('says it could not run when the run already failed by the time the request returns', () => {
    let toasts = shown()
    announceRunStart(run('run_c', 'failed', 'plan ended'), 'daily')
    assert.ok(toasts.latest().some((toast) => toast.tone === 'error' && toast.title === 'Could not run daily' && toast.detail === 'Plan ended'))
    toasts.stop()
  })

  it('ignores a failure long after the start', () => {
    let toasts = shown()
    announceRunStart(run('run_d', 'queued'), 'hourly', undefined, undefined, 1000)
    noticeRunUpdate(run('run_d', 'failed', 'late'), 1000 + 60_000)
    assert.ok(toasts.latest().every((toast) => toast.title !== 'Could not run hourly'))
    toasts.stop()
  })
})
