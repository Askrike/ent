export function pollWhileVisible(
  intervalMs: number | (() => number),
  poll: (signal: AbortSignal) => Promise<void>,
  signal: AbortSignal,
  { immediate = true, refreshGapMs = 0 }: { immediate?: boolean; refreshGapMs?: number } = {},
) {
  let timer: ReturnType<typeof setTimeout> | undefined
  let inFlight: AbortController | null = null
  let again = false
  let startedAt = 0

  async function tick() {
    clearTimeout(timer)
    if (signal.aborted) return
    if (inFlight) {
      again = true
      return
    }
    if (document.visibilityState === 'visible') {
      inFlight = new AbortController()
      startedAt = Date.now()
      let abortInFlight = () => inFlight?.abort()
      signal.addEventListener('abort', abortInFlight, { once: true })
      try {
        await poll(inFlight.signal)
      } catch {}
      signal.removeEventListener('abort', abortInFlight)
      inFlight = null
    }
    if (again) {
      again = false
      tick()
      return
    }
    if (!signal.aborted) timer = setTimeout(tick, typeof intervalMs === 'number' ? intervalMs : intervalMs())
  }

  document.addEventListener(
    'visibilitychange',
    () => {
      if (document.visibilityState === 'visible') tick()
    },
    { signal },
  )
  signal.addEventListener('abort', () => clearTimeout(timer))
  if (immediate) tick()
  else timer = setTimeout(tick, typeof intervalMs === 'number' ? intervalMs : intervalMs())
  function refresh() {
    let gap = startedAt + refreshGapMs - Date.now()
    if (inFlight || gap <= 0) {
      tick()
      return
    }
    clearTimeout(timer)
    timer = setTimeout(tick, gap)
  }

  return { refresh }
}

export function every(intervalMs: number, signal: AbortSignal, run: () => void) {
  let timer = setInterval(run, intervalMs)
  signal.addEventListener('abort', () => clearInterval(timer))
}
