import RFB from '@novnc/novnc'

import { silentReconnectDelay } from './terminal-protocol.ts'
import { websocketUrl, type ConsoleState } from './terminal-session.ts'
import { keysymFor, specialKeys, windowScale } from './login-keys.ts'
import type { ScreenRect } from './types.ts'

interface CroppedDisplay {
  clipViewport: boolean
  scale: number
  width: number
  height: number
  _viewportLoc: { x: number; y: number; w: number; h: number }
  viewportChangeSize(width: number, height: number): void
  viewportChangePos(deltaX: number, deltaY: number): void
}

interface CroppedRFB {
  _display: CroppedDisplay
  _updateClip: () => void
  _updateScale: () => void
}

export function openLoginWindow(container: HTMLElement, sandboxId: string, initial: ScreenRect, onState: (state: ConsoleState) => void) {
  let rfb: RFB | null = null
  let rect = initial
  let disposed = false
  let silentAttempts = 0
  let retryTimer: ReturnType<typeof setTimeout> | undefined

  function fit() {
    let display = (rfb as unknown as CroppedRFB | null)?._display
    if (!display || !display.width) return
    let scale = windowScale(rect, container.parentElement?.clientWidth ?? container.clientWidth)
    container.style.height = `${Math.round(rect.height * scale)}px`
    container.style.width = `${Math.round(rect.width * scale)}px`
    display.clipViewport = true
    display.viewportChangeSize(rect.width, rect.height)
    let location = display._viewportLoc
    display.viewportChangePos(rect.x - location.x, rect.y - location.y)
    display.scale = scale
  }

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
    let hadKeyboard = container.contains(document.activeElement)
    rfb?.disconnect()
    container.replaceChildren()
    if (!silent) {
      silentAttempts = 0
      onState({ kind: 'connecting' })
    }
    let connected = false
    let client = new RFB(container, websocketUrl(`/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/vnc`), { wsProtocols: ['binary'] })
    client.scaleViewport = false
    client.clipViewport = true
    client.resizeSession = false
    client.background = 'transparent'
    if (hadKeyboard) client.focus()
    let cropped = client as unknown as CroppedRFB
    cropped._updateClip = fit
    cropped._updateScale = () => {}
    client.addEventListener('connect', () => {
      connected = true
      silentAttempts = 0
      fit()
      onState({ kind: 'connected' })
    })
    client.addEventListener('disconnect', (event) => {
      if (disposed || rfb !== client) return
      let clean = (event as CustomEvent<{ clean: boolean }>).detail?.clean
      if ((connected || silent) && !clean && reconnectSilently()) return
      onState({
        kind: 'closed',
        reason: connected ? 'The connection to the sandbox’s Chrome was lost.' : 'Could not reach the sandbox’s screen.',
      })
    })
    client.addEventListener('securityfailure', (event) => {
      let reason = (event as CustomEvent<{ reason?: string }>).detail?.reason
      onState({ kind: 'error', message: reason || 'The desktop rejected the connection.' })
    })
    rfb = client
  }

  let takeKeyboard = () => {
    if (document.activeElement instanceof HTMLElement && !container.contains(document.activeElement)) document.activeElement.blur()
    rfb?.focus()
  }
  container.addEventListener('pointerdown', takeKeyboard, true)
  container.addEventListener('mousedown', takeKeyboard, true)

  let observer = new ResizeObserver(() => fit())
  if (container.parentElement) observer.observe(container.parentElement)
  connect()

  return {
    reconnect: () => connect(),
    move(next: ScreenRect) {
      rect = next
      fit()
    },
    focus() {
      rfb?.focus()
    },
    typeText(text: string) {
      for (let character of text) rfb?.sendKey(keysymFor(character), null)
    },
    pressKey(key: string) {
      let keysym = specialKeys[key]
      if (keysym) rfb?.sendKey(keysym, key)
      return Boolean(keysym)
    },
    dispose() {
      disposed = true
      container.removeEventListener('pointerdown', takeKeyboard, true)
      container.removeEventListener('mousedown', takeKeyboard, true)
      observer.disconnect()
      clearTimeout(retryTimer)
      rfb?.disconnect()
      rfb = null
    },
  }
}
