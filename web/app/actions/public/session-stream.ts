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
  handlers: { onEvent: (event: SessionEvent) => void; onState: (state: StreamState) => void; onReady: () => void },
  signal: AbortSignal,
) {
  let source: EventSource | null = null
  let retry: ReturnType<typeof setTimeout> | undefined
  let attempts = 0

  function open() {
    if (signal.aborted) return
    source = new EventSource(url, { withCredentials: true })
    source.addEventListener('open', () => {
      attempts = 0
      handlers.onState('live')
    })
    source.addEventListener('message', (message) => {
      try {
        handlers.onEvent(JSON.parse(message.data) as SessionEvent)
      } catch {}
    })
    source.addEventListener('ready', () => handlers.onReady())
    source.addEventListener('error', () => {
      handlers.onState('reconnecting')
      if (source?.readyState !== EventSource.CLOSED) return
      source = null
      attempts++
      retry = setTimeout(open, Math.min(15_000, 1000 * 2 ** Math.min(attempts, 4)))
    })
  }

  signal.addEventListener('abort', () => {
    clearTimeout(retry)
    source?.close()
    source = null
  })
  handlers.onState('connecting')
  open()
}
