import RFB from '@novnc/novnc'

import { desktopKeysyms, keysymFor, type DesktopKey } from './desktop-keys.ts'
import { silentReconnectDelay } from './terminal-protocol.ts'
import { websocketUrl, type ConsoleState } from './terminal-session.ts'

export function openDesktop(container: HTMLElement, sandboxId: string, onState: (state: ConsoleState) => void, describedBy?: string) {
  let rfb: RFB | null = null
  let disposed = false
  let silentAttempts = 0
  let retryTimer: ReturnType<typeof setTimeout> | undefined

  function reconnectSilently() {
    let delay = silentReconnectDelay(silentAttempts)
    if (delay === null) return false
    silentAttempts++
    retryTimer = setTimeout(() => {
      retryTimer = undefined
      if (!disposed) connect(true)
    }, delay)
    return true
  }

  function connect(silent = false) {
    clearTimeout(retryTimer)
    retryTimer = undefined
    rfb?.disconnect()
    container.replaceChildren()
    if (!silent) {
      silentAttempts = 0
      onState({ kind: 'connecting' })
    }
    let connected = false
    let client = new RFB(container, websocketUrl(`/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/vnc`), { wsProtocols: ['binary'] })
    client.scaleViewport = true
    client.resizeSession = false
    client.background = '#0a0a0a'
    if (describedBy) container.querySelector('canvas')?.setAttribute('aria-describedby', describedBy)
    client.addEventListener('connect', () => {
      connected = true
      silentAttempts = 0
      onState({ kind: 'connected' })
      if (!silent) client.focus()
    })
    client.addEventListener('disconnect', (event) => {
      if (disposed || rfb !== client) return
      let clean = (event as CustomEvent<{ clean: boolean }>).detail?.clean
      if ((connected || silent) && !clean && reconnectSilently()) return
      onState({
        kind: 'closed',
        reason: connected
          ? clean
            ? 'The desktop session ended.'
            : 'The connection to the desktop was lost.'
          : 'Could not reach the desktop. It starts a few seconds after the sandbox boots.',
      })
    })
    client.addEventListener('securityfailure', (event) => {
      let reason = (event as CustomEvent<{ reason?: string }>).detail?.reason
      onState({ kind: 'error', message: reason || 'The desktop rejected the connection.' })
    })
    rfb = client
  }

  connect()

  let wentOffline = false
  let noteOffline = () => {
    wentOffline = true
  }
  let backOnline = () => {
    if (wentOffline && !disposed) connect(true)
    wentOffline = false
  }
  window.addEventListener('offline', noteOffline)
  window.addEventListener('online', backOnline)

  return {
    reconnect: () => connect(),
    typeText(text: string) {
      for (let char of text) rfb?.sendKey(keysymFor(char), null)
    },
    sendDesktopKey(key: DesktopKey) {
      rfb?.sendKey(desktopKeysyms[key], null)
    },
    focus() {
      rfb?.focus()
    },
    dispose() {
      disposed = true
      window.removeEventListener('offline', noteOffline)
      window.removeEventListener('online', backOnline)
      clearTimeout(retryTimer)
      rfb?.disconnect()
      rfb = null
    },
  }
}
