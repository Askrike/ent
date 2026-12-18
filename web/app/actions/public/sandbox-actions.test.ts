import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { powerSandbox } from './sandbox-actions.ts'
import { watchToasts, type Toast } from './toast.ts'
import type { Sandbox } from './types.ts'

describe('powerSandbox toasts', () => {
  it('replaces the earlier toast for the same sandbox instead of stacking Stopping under Starting', async () => {
    let sandbox = { id: 'sb1', name: 'web' } as Sandbox
    let other = { id: 'sb2', name: 'api' } as Sandbox
    globalThis.fetch = (async () => new Response(JSON.stringify(sandbox), { status: 200 })) as typeof fetch
    let shown: Toast[] = []
    let controller = new AbortController()
    watchToasts((toasts) => (shown = toasts), controller.signal)
    await powerSandbox(sandbox, 'stop')
    await powerSandbox(other, 'start')
    await powerSandbox(sandbox, 'start')
    controller.abort()
    assert.deepEqual(
      shown.map((toast) => toast.title),
      ['Starting api…', 'Starting web…'],
    )
  })
})
