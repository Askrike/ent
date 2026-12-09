import type { UsageSample } from './types.ts'

export const usageRanges = [
  { key: '1h', label: '1h', seconds: 3600 },
  { key: '6h', label: '6h', seconds: 6 * 3600 },
  { key: '24h', label: '24h', seconds: 24 * 3600 },
] as const

export type UsageRangeKey = (typeof usageRanges)[number]['key']

export const usageSampleSeconds = 10
export const gapSeconds = usageSampleSeconds * 3
export const maxBuckets = 240

export interface UsagePoint {
  t: number
  v: number
}

export function mergeUsage(existing: UsageSample[], incoming: UsageSample[], now: number) {
  let last = existing.length ? existing[existing.length - 1].t : -Infinity
  let merged = existing.concat(incoming.filter((sample) => sample.t > last))
  let cutoff = now - usageRanges[usageRanges.length - 1].seconds
  let start = merged.findIndex((sample) => sample.t >= cutoff)
  return start <= 0 ? (start === -1 ? [] : merged) : merged.slice(start)
}

export function bucketPeaks(points: UsagePoint[], from: number, to: number) {
  let span = to - from
  let bucketSeconds = Math.max(usageSampleSeconds, span / maxBuckets)
  if (bucketSeconds <= usageSampleSeconds) return points.filter((point) => point.t >= from)
  let peaks: UsagePoint[] = []
  for (let point of points) {
    if (point.t < from) continue
    let bucket = Math.floor((point.t - from) / bucketSeconds)
    let current = peaks[peaks.length - 1]
    let currentBucket = current ? Math.floor((current.t - from) / bucketSeconds) : -1
    if (bucket !== currentBucket) peaks.push(point)
    else if (point.v > current.v) peaks[peaks.length - 1] = point
  }
  return peaks
}

export function usageSegments(points: UsagePoint[], gap: number) {
  let segments: UsagePoint[][] = []
  for (let point of points) {
    let current = segments[segments.length - 1]
    if (!current || point.t - current[current.length - 1].t > gap) segments.push([point])
    else current.push(point)
  }
  return segments
}
