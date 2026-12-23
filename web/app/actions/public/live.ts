import { api, isLeavingSignedOut } from './api.ts'
import type { LiveEvent } from './types.ts'

export type LiveState = 'connecting' | 'live' | 'offline'

const eventListeners = new Set<(event: LiveEvent) => void>()
const stateListeners = new Set<(state: LiveState) => void>()
const versionListeners = new Set<(version: string) => void>()
let serverVersion = ''

const silenceLimitMs = 50_000
const watchdogIntervalMs = 10_000

let source: EventSource | null = null
let state: LiveState = 'connecting'
let hadError = false
let watchingNetwork = false
let lastHeard = 0
let failedOpens = 0
let retryTimer: ReturnType<typeof setTimeout> | undefined
const firstRetryMs = 1000
const maxRetryMs = 5_000

function inUse() {
  return eventListeners.size > 0 || stateListeners.size > 0 || versionListeners.size > 0
}

function reconnectIfSilent() {
  if (!source || source.readyState !== EventSource.OPEN) return
  if (Date.now() - lastHeard < silenceLimitMs) return
  hadError = true
  source.close()
  source = null
  setState('connecting')
  open()
}

function watchNetwork() {
  if (watchingNetwork) return
  watchingNetwork = true
  window.addEventListener('offline', () => {
    hadError = true
    source?.close()
    source = null
    setState('offline')
  })
  window.addEventListener('online', () => {
    if (!inUse()) return
    setState('connecting')
    open()
  })
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState !== 'visible') return
    if (!source && hadError && inUse()) open()
    else reconnectIfSilent()
  })
  window.addEventListener('pagehide', (event) => {
    if (!event.persisted || !source) return
    hadError = true
    source.close()
    source = null
  })
  window.addEventListener('pageshow', (event) => {
    if (event.persisted && inUse()) open()
  })
  setInterval(reconnectIfSilent, watchdogIntervalMs)
}

function setState(next: LiveState) {
  if (state === next) return
  state = next
  for (let listener of stateListeners) listener(state)
}

function emit(event: LiveEvent) {
  for (let listener of eventListeners) listener(event)
}

function open() {
  watchNetwork()
  if (source || isLeavingSignedOut()) return
  clearTimeout(retryTimer)
  if (!navigator.onLine) {
    hadError = true
    setState('offline')
    return
  }
  source = new EventSource('/api/v1/events', { withCredentials: true })
  lastHeard = Date.now()
  let heard = () => {
    lastHeard = Date.now()
  }
  source.addEventListener('ping', heard)
  source.addEventListener('message', heard)
  source.addEventListener('open', () => {
    heard()
    failedOpens = 0
    setState('live')
    if (hadError) emit({ type: 'resync' })
    hadError = false
  })
  source.addEventListener('error', () => {
    hadError = true
    setState(navigator.onLine ? 'connecting' : 'offline')
    if (source?.readyState === EventSource.CLOSED) {
      source = null
      if (navigator.onLine) api('/api/v1/me').catch(() => {})
      let delay = Math.min(maxRetryMs, firstRetryMs * 2 ** failedOpens)
      failedOpens++
      clearTimeout(retryTimer)
      retryTimer = setTimeout(() => {
        if (inUse()) open()
      }, delay)
    }
  })
  source.addEventListener('hello', (message) => {
    heard()
    try {
      let { version } = JSON.parse((message as MessageEvent<string>).data) as { version?: string }
      if (!version || version === serverVersion) return
      serverVersion = version
      for (let listener of versionListeners) listener(version)
    } catch {}
  })
  for (let type of ['sandbox', 'node', 'sandbox.deleted', 'sandbox.revoked', 'node.deleted', 'template', 'template.deleted', 'routine', 'routine.deleted', 'run', 'message', 'login_request', 'app_request', 'secret_request', 'apps', 'settings', 'sessions', 'session.deleted', 'admin.flag'] as const) {
    source.addEventListener(type, (message) => {
      heard()
      try {
        emit(JSON.parse((message as MessageEvent<string>).data) as LiveEvent)
      } catch {}
    })
  }
}

export function closeLiveEvents() {
  source?.close()
  source = null
}

function closeIfUnused() {
  if (inUse() || !source) return
  source.close()
  source = null
  state = 'connecting'
}

export function subscribe(listener: (event: LiveEvent) => void, signal: AbortSignal) {
  eventListeners.add(listener)
  open()
  signal.addEventListener('abort', () => {
    eventListeners.delete(listener)
    setTimeout(closeIfUnused, 1000)
  })
}

export function watchLiveState(listener: (state: LiveState) => void, signal: AbortSignal) {
  stateListeners.add(listener)
  open()
  listener(state)
  signal.addEventListener('abort', () => {
    stateListeners.delete(listener)
    setTimeout(closeIfUnused, 1000)
  })
}

export function watchServerVersion(listener: (version: string) => void, signal: AbortSignal) {
  versionListeners.add(listener)
  open()
  if (serverVersion) listener(serverVersion)
  signal.addEventListener('abort', () => {
    versionListeners.delete(listener)
    setTimeout(closeIfUnused, 1000)
  })
}

export function upsert<T extends { id: string }>(list: T[], item: T, compare?: (a: T, b: T) => number) {
  let index = list.findIndex((existing) => existing.id === item.id)
  let next = index === -1 ? [...list, item] : list.map((existing, i) => (i === index ? item : existing))
  return compare ? next.sort(compare) : next
}
