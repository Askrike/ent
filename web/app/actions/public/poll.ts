export function pollWhileVisible(
  intervalMs: number | (() => number),
  poll: (signal: AbortSignal) => Promise<void>,
  signal: AbortSignal,
  { immediate = true }: { immediate?: boolean } = {},
) {
  let timer: ReturnType<typeof setTimeout> | undefined
  let inFlight: AbortController | null = null

  async function tick() {
    clearTimeout(timer)
    if (signal.aborted) return
    if (document.visibilityState === 'visible' && !inFlight) {
      inFlight = new AbortController()
      let abortInFlight = () => inFlight?.abort()
      signal.addEventListener('abort', abortInFlight, { once: true })
      try {
        await poll(inFlight.signal)
      } catch {}
      signal.removeEventListener('abort', abortInFlight)
      inFlight = null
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
}
