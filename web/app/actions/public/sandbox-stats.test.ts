import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { liveStatsOf, type LiveStats } from './sandbox-stats.ts'

describe('liveStatsOf', () => {
  let earlierBoot: LiveStats = { latest: { memUsedMB: 747, memTotalMB: 3900 } as LiveStats['latest'], usage: [], startedAt: '2026-12-20T01:01:53Z' }
  let stats = new Map([['sb1', earlierBoot]])

  it('gives the stats of the boot the sandbox is in', () => {
    assert.equal(liveStatsOf(stats, { id: 'sb1', startedAt: '2026-12-20T01:01:53Z' }), earlierBoot)
  })

  it('drops the stats of an earlier boot once the sandbox was stopped and started again', () => {
    assert.equal(liveStatsOf(stats, { id: 'sb1', startedAt: '2026-12-20T01:15:20Z' }), undefined)
    assert.equal(liveStatsOf(stats, { id: 'sb2', startedAt: '2026-12-20T01:01:53Z' }), undefined)
  })
})
