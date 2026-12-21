import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { leaveWhileDeleting, powerSandbox, stillListed } from './sandbox-actions.ts'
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

  it('shows one toast with the billing link when a start is refused, not a second one under it', async () => {
    let sandbox = { id: 'sb6', name: 'first' } as Sandbox
    let refusal = { error: 'Your free credit is used up. Choose a plan to keep going.', code: 'start_refused', link: { href: '/settings/x/billing/billing', label: 'Open billing' } }
    globalThis.fetch = (async () => new Response(JSON.stringify(refusal), { status: 403 })) as typeof fetch
    let shown: Toast[] = []
    let controller = new AbortController()
    watchToasts((toasts) => (shown = toasts), controller.signal)
    let before = shown.length
    await powerSandbox(sandbox, 'start')
    controller.abort()
    let added = shown.slice(before)
    assert.deepEqual(
      added.map((toast) => [toast.title, toast.detail, toast.link?.label]),
      [['Could not start first', 'Your free credit is used up. Choose a plan to keep going.', 'Open billing']],
    )
  })
})

describe('stillListed', () => {
  it('drops a sandbox deleted from its own page while it is still deleting, unless its worker is offline', () => {
    let web = { id: 'sb3', name: 'web', state: 'running' } as Sandbox
    let offline = { id: 'sb4', name: 'old', state: 'running', workerOffline: true } as Sandbox
    assert.equal(stillListed({ ...web, state: 'deleting' }), true)
    leaveWhileDeleting(web)
    leaveWhileDeleting(offline)
    assert.equal(stillListed({ ...web, state: 'deleting' }), false)
    assert.equal(stillListed({ ...offline, state: 'deleting' }), true)
    assert.equal(stillListed({ id: 'sb5', name: 'api', state: 'deleting' } as Sandbox), true)
  })
})
