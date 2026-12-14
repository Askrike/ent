import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { bucketPeaks, mergeUsage, usageSegments } from './usage-data.ts'

describe('mergeUsage', () => {
  it('appends only newer samples and drops those older than a day', () => {
    let now = 200_000
    let existing = [
      { t: now - 90_000, cpu: 1, memUsedMB: 1 },
      { t: now - 20, cpu: 2, memUsedMB: 2 },
    ]
    let merged = mergeUsage(existing, [{ t: now - 20, cpu: 9, memUsedMB: 9 }, { t: now - 10, cpu: 3, memUsedMB: 3 }], now)
    assert.deepEqual(
      merged.map((sample) => sample.cpu),
      [2, 3],
    )
  })

  it('returns nothing when every sample is too old', () => {
    assert.deepEqual(mergeUsage([], [{ t: 1, cpu: 1, memUsedMB: 1 }], 200_000), [])
  })
})

describe('bucketPeaks', () => {
  it('keeps every sample when the range is short', () => {
    let points = [
      { t: 100, v: 1 },
      { t: 110, v: 2 },
    ]
    assert.deepEqual(bucketPeaks(points, 0, 3600), points)
  })

  it('keeps the peak of each bucket over long ranges so spikes stay visible', () => {
    let points = Array.from({ length: 8640 }, (_, i) => ({ t: i * 10, v: i === 4321 ? 100 : 5 }))
    let peaks = bucketPeaks(points, 0, 86_400)
    assert.ok(peaks.length <= 241)
    assert.ok(peaks.some((point) => point.v === 100))
  })
})

describe('usageSegments', () => {
  it('breaks the line where samples are missing', () => {
    let segments = usageSegments(
      [
        { t: 0, v: 1 },
        { t: 10, v: 1 },
        { t: 200, v: 1 },
      ],
      30,
    )
    assert.equal(segments.length, 2)
    assert.equal(segments[1][0].t, 200)
  })
})
