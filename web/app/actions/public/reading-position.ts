const storageKey = 'ent-reading-positions'
const positionLimit = 50

export type ReadingPositions = Record<string, number>

export function withReadingPosition(positions: ReadingPositions, entry: string, y: number | null, limit = positionLimit): ReadingPositions {
  let next = { ...positions }
  delete next[entry]
  if (y === null) return next
  next[entry] = Math.max(0, Math.round(y))
  let entries = Object.entries(next)
  return Object.fromEntries(entries.slice(Math.max(0, entries.length - limit)))
}

function readPositions(): ReadingPositions {
  try {
    let stored = JSON.parse(sessionStorage.getItem(storageKey) ?? '{}')
    return stored && typeof stored === 'object' ? stored : {}
  } catch {
    return {}
  }
}

export function historyEntryKey() {
  let key = typeof navigation !== 'undefined' ? navigation.currentEntry?.key : undefined
  return key ? `entry:${key}` : `url:${location.pathname}${location.search}`
}

export function rememberReadingPosition(entry: string, y: number | null) {
  try {
    sessionStorage.setItem(storageKey, JSON.stringify(withReadingPosition(readPositions(), entry, y)))
  } catch {}
}

export function readingPosition(entry: string): number | undefined {
  let y = readPositions()[entry]
  return typeof y === 'number' && Number.isFinite(y) ? y : undefined
}

let lastNavigationType: string | undefined

if (typeof navigation !== 'undefined') {
  navigation.addEventListener('navigate', (event) => {
    lastNavigationType = event.navigationType
  })
}

export function arrivedByHistory() {
  return lastNavigationType === undefined ? loadedByBackOrForward() : lastNavigationType === 'traverse'
}

export function traversedWithinPage() {
  return lastNavigationType === 'traverse'
}

export function loadedByBackOrForward() {
  let [entry] = performance.getEntriesByType('navigation') as PerformanceNavigationTiming[]
  return entry?.type === 'back_forward'
}

export function loadedByReloadOrHistory() {
  let [entry] = performance.getEntriesByType('navigation') as PerformanceNavigationTiming[]
  return entry?.type === 'reload' || entry?.type === 'back_forward'
}
