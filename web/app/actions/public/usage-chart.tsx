import { on, ref } from 'remix/component'
import type { Handle, RemixNode } from 'remix/component'

import { Icon, type IconName } from './icons.tsx'
import { bucketPeaks, gapSeconds, maxBuckets, usageRanges, usageSegments, type UsagePoint } from './usage-data.ts'

const width = 1000
const height = 100

function formatClock(t: number, zone: string) {
  return new Date(t * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hourCycle: 'h23', timeZone: zone })
}

function usagePaths(points: UsagePoint[], from: number, to: number, max: number) {
  let span = Math.max(1, to - from)
  let ceiling = Math.max(max, ...points.map((point) => point.v), 1)
  let peaks = bucketPeaks(points, from, to)
  let x = (t: number) => ((t - from) / span) * width
  let y = (v: number) => height - (Math.max(0, v) / ceiling) * height
  let segments = usageSegments(peaks, Math.max(gapSeconds, (span / maxBuckets) * 3))
  let lines = segments.map((segment) => segment.map((point, i) => `${i ? 'L' : 'M'}${x(point.t).toFixed(1)},${y(point.v).toFixed(1)}`).join(''))
  let areas = segments.map(
    (segment, i) => `${lines[i]}L${x(segment[segment.length - 1].t).toFixed(1)},${height}L${x(segment[0].t).toFixed(1)},${height}Z`,
  )
  return { peaks, lines, areas, x, y }
}

function UsagePaths(handle: Handle<{ lines: string[]; areas: string[] }>) {
  return () => (
    <svg viewBox={`0 0 ${width} ${height}`} preserveAspectRatio="none" aria-hidden="true">
      {handle.props.areas.map((d) => (
        <path class="usage-area" d={d} />
      ))}
      {handle.props.lines.map((d) => (
        <path class="usage-line" d={d} />
      ))}
    </svg>
  )
}

export function Sparkline(handle: Handle<{ points: UsagePoint[]; from: number; to: number; max: number; label: string }>) {
  return () => {
    let { points, from, to, max, label } = handle.props
    let { lines, areas } = usagePaths(points, from, to, max)
    return (
      <span class="sparkline" role="img" aria-label={label}>
        <UsagePaths lines={lines} areas={areas} />
      </span>
    )
  }
}

export function UsageChart(
  handle: Handle<{
    label: string
    icon: IconName
    points: UsagePoint[]
    from: number
    to: number
    max: number
    display: RemixNode
    format: (value: number) => string
    zone: string
  }>,
) {
  let plot: Element | null = null
  let hoverT: number | null = null

  function track(event: PointerEvent) {
    if (!plot) return
    let rect = plot.getBoundingClientRect()
    if (!rect.width) return
    let ratio = Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width))
    let { from, to } = handle.props
    hoverT = from + ratio * (to - from)
    handle.update()
  }

  function leave() {
    if (hoverT === null) return
    hoverT = null
    handle.update()
  }

  return () => {
    let { label, icon, points, from, to, max, display, format, zone } = handle.props
    let span = Math.max(1, to - from)
    let { peaks, lines, areas, x, y } = usagePaths(points, from, to, max)
    let hovered: UsagePoint | null = null
    if (hoverT !== null && peaks.length) {
      let target = hoverT
      hovered = peaks.reduce((best, point) => (Math.abs(point.t - target) < Math.abs(best.t - target) ? point : best))
      if (Math.abs(hovered.t - target) > Math.max(gapSeconds, span / maxBuckets) * 2) hovered = null
    }
    let hoverX = hovered ? (x(hovered.t) / width) * 100 : 0
    let summary = peaks.length
      ? `${label} over the last ${usageRanges.find((range) => range.seconds === span)?.label ?? 'period'}: peak ${format(Math.max(...peaks.map((point) => point.v)))}`
      : `${label}: no history yet`

    return (
      <div class="usage-chart">
        <div class="meter-head">
          <span class="meter-label">
            <Icon name={icon} size={13} />
            {label}
          </span>
          <span class="meter-value">
            {hovered ? (
              <>
                {format(hovered.v)} <span>at {formatClock(hovered.t, zone)}</span>
              </>
            ) : (
              display
            )}
          </span>
        </div>
        <div
          class="usage-plot"
          role="img"
          aria-label={summary}
          mix={[
            ref((node) => {
              plot = node
            }),
            on<HTMLDivElement, 'pointermove'>('pointermove', track),
            on<HTMLDivElement, 'pointerdown'>('pointerdown', track),
            on<HTMLDivElement, 'pointerleave'>('pointerleave', leave),
          ]}
        >
          <UsagePaths lines={lines} areas={areas} />
          {hovered && (
            <>
              <span class="usage-cursor" style={{ left: `${hoverX}%` }} />
              <span class="usage-dot" style={{ left: `${hoverX}%`, top: `${(y(hovered.v) / height) * 100}%` }} />
            </>
          )}
        </div>
      </div>
    )
  }
}
