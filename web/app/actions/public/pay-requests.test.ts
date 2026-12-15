import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { payHost, payRequestsFor, payTitle, settledPayShownFor } from './pay-requests.ts'
import type { AppRequest } from './types.ts'

function request(over: Partial<AppRequest>): AppRequest {
  return {
    id: 'ar_1',
    kind: 'pay',
    sandboxId: 'sb1',
    sandboxName: 'box',
    claudeId: 's1',
    appId: 'reports',
    appName: 'Reports',
    authKind: 'none',
    state: 'asking',
    connectUrl: 'https://checkout.solvapay.com/c/1',
    createdAt: '2026-12-15T01:00:00Z',
    updatedAt: '2026-12-15T01:00:00Z',
    ...over,
  }
}

describe('pay requests', () => {
  it('shows a session its own pay requests, and settled ones only briefly', () => {
    let now = Date.parse('2026-12-15T01:00:30Z')
    let shown = payRequestsFor(
      [
        request({ id: 'mine' }),
        request({ id: 'other session', claudeId: 's2' }),
        request({ id: 'other sandbox', sandboxId: 'sb2' }),
        request({ id: 'connect', kind: undefined }),
        request({ id: 'no session', claudeId: undefined }),
        request({ id: 'old paid', state: 'paid', updatedAt: new Date(now - settledPayShownFor - 1).toISOString() }),
        request({ id: 'fresh paid', state: 'paid', updatedAt: new Date(now - 1000).toISOString() }),
      ],
      'sb1',
      's1',
      now,
    )
    assert.deepEqual(
      shown.map((entry) => entry.id).sort(),
      ['fresh paid', 'mine', 'no session'],
    )
  })

  it('names where the user pays and what happened', () => {
    assert.equal(payHost(request({ connectUrl: 'https://www.pay.example.com/x' })), 'pay.example.com')
    assert.equal(payHost(request({ connectUrl: 'not a url' })), 'Reports')
    assert.equal(payTitle(request({ state: 'paid' })), 'You paid Reports; Claude runs the step again')
    assert.equal(payTitle(request({ state: 'declined' })), 'You declined to pay Reports')
  })
})
