import type { SessionEvent } from './types.ts'

export type StreamState = 'connecting' | 'live' | 'reconnecting'

export function sessionEventsUrl(sandboxId: string, sessionId: string, tail = 200) {
  return `/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/sessions/${encodeURIComponent(sessionId)}/events?tail=${tail}`
}

export function sharedSessionEventsUrl(token: string, tail = 2000) {
  return `/api/v1/shared/${encodeURIComponent(token)}/events?tail=${tail}`
}

export function streamSessionEvents(
  url: string,
  handlers: { onEvent: (event: SessionEvent) => void; onState: (state: StreamState) => void; onReady: () => void; onEarlier?: () => void; onProblem?: (problem: string) => void },
  signal: AbortSignal,
) {
  let source: EventSource | null = null
  let retry: ReturnType<typeof setTimeout> | undefined
  let attempts = 0
  let problem = ''

  function settle() {
    if (!problem) return
    problem = ''
    handlers.onProblem?.('')
    handlers.onState('live')
  }

  function open() {
    if (signal.aborted) return
    source = new EventSource(url, { withCredentials: true })
    source.addEventListener('open', () => {
      attempts = 0
      if (!problem) handlers.onState('live')
    })
    source.addEventListener('message', (message) => {
      settle()
      try {
        handlers.onEvent(JSON.parse(message.data) as SessionEvent)
      } catch {}
    })
    source.addEventListener('earlier', () => handlers.onEarlier?.())
    source.addEventListener('ready', () => {
      settle()
      handlers.onReady()
    })
    source.addEventListener('error', (event) => {
      let reported = streamProblem(event)
      if (reported && reported !== problem) {
        problem = reported
        handlers.onProblem?.(reported)
      }
      handlers.onState('reconnecting')
      if (source?.readyState !== EventSource.CLOSED) return
      source = null
      attempts++
      retry = setTimeout(open, Math.min(15_000, 1000 * 2 ** Math.min(attempts, 4)))
    })
  }

  function reconnectNow() {
    if (signal.aborted || source?.readyState === EventSource.OPEN) return
    clearTimeout(retry)
    source?.close()
    source = null
    attempts = 0
    open()
  }

  window.addEventListener('online', reconnectNow)
  signal.addEventListener('abort', () => {
    window.removeEventListener('online', reconnectNow)
    clearTimeout(retry)
    source?.close()
    source = null
  })
  handlers.onState('connecting')
  open()
}

function streamProblem(event: Event) {
  if (!(event instanceof MessageEvent) || typeof event.data !== 'string') return ''
  try {
    let parsed = JSON.parse(event.data) as { error?: unknown }
    return typeof parsed.error === 'string' ? parsed.error : ''
  } catch {
    return ''
  }
}
