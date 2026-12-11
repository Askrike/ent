import type { LiveEvent } from './types.ts'

export type LiveState = 'connecting' | 'live' | 'offline'

const eventListeners = new Set<(event: LiveEvent) => void>()
const stateListeners = new Set<(state: LiveState) => void>()
const versionListeners = new Set<(version: string) => void>()
let serverVersion = ''

let source: EventSource | null = null
let state: LiveState = 'connecting'
let hadError = false
let watchingNetwork = false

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
    if (!eventListeners.size && !stateListeners.size && !versionListeners.size) return
    setState('connecting')
    open()
  })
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
  if (source) return
  if (!navigator.onLine) {
    hadError = true
    setState('offline')
    return
  }
  source = new EventSource('/api/v1/events', { withCredentials: true })
  source.addEventListener('open', () => {
    setState('live')
    if (hadError) emit({ type: 'resync' })
    hadError = false
  })
  source.addEventListener('error', () => {
    hadError = true
    setState(source?.readyState === EventSource.CLOSED ? 'offline' : 'connecting')
    if (source?.readyState === EventSource.CLOSED) {
      source = null
      setTimeout(() => {
        if (eventListeners.size || stateListeners.size) open()
      }, 3000)
    }
  })
  source.addEventListener('hello', (message) => {
    try {
      let { version } = JSON.parse((message as MessageEvent<string>).data) as { version?: string }
      if (!version || version === serverVersion) return
      serverVersion = version
      for (let listener of versionListeners) listener(version)
    } catch {}
  })
  for (let type of ['sandbox', 'node', 'sandbox.deleted', 'node.deleted', 'template', 'template.deleted', 'routine', 'routine.deleted', 'run', 'message', 'login_request'] as const) {
    source.addEventListener(type, (message) => {
      try {
        emit(JSON.parse((message as MessageEvent<string>).data) as LiveEvent)
      } catch {}
    })
  }
}

function closeIfUnused() {
  if (eventListeners.size || stateListeners.size || versionListeners.size || !source) return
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
