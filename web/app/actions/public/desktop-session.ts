import RFB from '@novnc/novnc'

import { desktopKeysyms, isCopyShortcut, isMacCommandShortcut, isPasteShortcut, keysymFor, modifierKeysyms, type DesktopKey } from './desktop-keys.ts'
import { silentReconnectDelay } from './terminal-protocol.ts'
import { websocketUrl, type ConsoleState } from './terminal-session.ts'

export function openDesktop(container: HTMLElement, sandboxId: string, onState: (state: ConsoleState) => void, describedBy?: string, viewOnly = false) {
  let rfb: RFB | null = null
  let disposed = false
  let silentAttempts = 0
  let retryTimer: ReturnType<typeof setTimeout> | undefined
  let lastClipboard = ''
  let browserClipboard: string | undefined
  let awaitedCopy: ((text: string) => void) | undefined
  let unsentCopy: string | undefined
  let mac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent)
  // Safari and Firefox only paste into a text field, so the paste shortcut briefly focuses this one.
  let pasteTarget = document.createElement('textarea')
  pasteTarget.setAttribute('aria-hidden', 'true')
  pasteTarget.tabIndex = -1
  pasteTarget.style.cssText = 'position:absolute;left:0;top:0;width:1px;height:1px;opacity:0;pointer-events:none;resize:none;border:0;padding:0'
  let actualSize = false

  function applySize(client: RFB) {
    client.scaleViewport = !actualSize
    client.clipViewport = actualSize
    client.dragViewport = actualSize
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
    rfb?.disconnect()
    container.replaceChildren()
    if (!silent) {
      silentAttempts = 0
      onState({ kind: 'connecting' })
    }
    let connected = false
    let client = new RFB(container, websocketUrl(`/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/vnc`), { wsProtocols: ['binary'] })
    applySize(client)
    client.viewOnly = viewOnly
    client.resizeSession = false
    client.background = '#0a0a0a'
    if (describedBy) container.querySelector('canvas')?.setAttribute('aria-describedby', describedBy)
    client.addEventListener('connect', () => {
      connected = true
      silentAttempts = 0
      onState({ kind: 'connected' })
      if (!silent) client.focus({ preventScroll: true })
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
    client.addEventListener('clipboard', (event) => {
      let text = (event as CustomEvent<{ text?: string }>).detail?.text ?? ''
      if (!text) return
      let known = text === lastClipboard
      lastClipboard = text
      if (awaitedCopy) return awaitedCopy(text)
      if (!known) copyToBrowser(text)
    })
    client.addEventListener('securityfailure', (event) => {
      let reason = (event as CustomEvent<{ reason?: string }>).detail?.reason
      onState({ kind: 'error', message: reason || 'The desktop rejected the connection.' })
    })
    container.append(pasteTarget)
    rfb = client
  }

  connect()

  let pasteWithShift = false

  // The desktop has its own clipboard. Keep it in step with the browser's both ways:
  // copying in the desktop reaches the user's computer (the 'clipboard' event above), and
  // clicking into the desktop hands it what the user copied outside, so a right-click Paste
  // there works too, not only Ctrl+V. Reading needs a permission only Chromium can grant.
  async function syncClipboardIn() {
    let client = rfb
    if (!client || viewOnly || !navigator.clipboard?.readText) return
    try {
      let status = await navigator.permissions.query({ name: 'clipboard-read' as PermissionName })
      if (status.state === 'denied') return
      let text = await navigator.clipboard.readText()
      // Only what the user copied outside since we last looked, so a copy made inside the
      // desktop that could not reach the browser is not overwritten by older text.
      if (!text || text === browserClipboard || rfb !== client) return
      browserClipboard = text
      if (text === lastClipboard) return
      lastClipboard = text
      client.clipboardPasteFrom(text)
    } catch {
      // Firefox and Safari do not let pages read the clipboard here; Ctrl+V still pastes.
    }
  }

  function copyToBrowser(text: string) {
    unsentCopy = undefined
    navigator.clipboard
      ?.writeText(text)
      .then(() => (browserClipboard = text))
      // Safari writes the clipboard only during a click or key press: keep it for the next one.
      .catch(() => (unsentCopy = text))
  }

  // Safari also wants the write to start inside the key press, before the desktop has said what
  // was copied, so a copy shortcut starts one now and fills it in when the text arrives.
  function awaitCopy() {
    if (typeof ClipboardItem === 'undefined' || !navigator.clipboard?.write) return
    let copied: string | undefined
    let fill!: (text: string) => void
    let fail!: () => void
    let text = new Promise<string>((resolve, reject) => ((fill = resolve), (fail = reject)))
    text.catch(() => {})
    let timer = setTimeout(() => {
      if (awaitedCopy === finish) awaitedCopy = undefined
      fail()
    }, 2000)
    let finish = (value: string) => {
      clearTimeout(timer)
      awaitedCopy = undefined
      copied = value
      fill(value)
    }
    awaitedCopy = finish
    navigator.clipboard
      .write([new ClipboardItem({ 'text/plain': text.then((value) => new Blob([value], { type: 'text/plain' })) })])
      .then(() => (browserClipboard = copied))
      .catch(() => {
        if (copied !== undefined && copied !== browserClipboard) copyToBrowser(copied)
      })
  }

  function sendAsControl(event: KeyboardEvent) {
    let client = rfb
    if (!client) return
    let keysym = keysymFor(event.key.length === 1 ? event.key : event.code.slice(-1).toLowerCase())
    client.sendKey(modifierKeysyms.superLeft, 'MetaLeft', false)
    client.sendKey(modifierKeysyms.control, 'ControlLeft', true)
    client.sendKey(keysym, event.code, true)
    client.sendKey(keysym, event.code, false)
    client.sendKey(modifierKeysyms.control, 'ControlLeft', false)
  }

  function pasteIntoDesktop(text: string) {
    let client = rfb
    if (!client || !text) return
    lastClipboard = browserClipboard = text
    client.clipboardPasteFrom(text)
    client.sendKey(modifierKeysyms.superLeft, 'MetaLeft', false)
    client.sendKey(modifierKeysyms.control, 'ControlLeft', true)
    if (pasteWithShift) client.sendKey(modifierKeysyms.shift, 'ShiftLeft', true)
    client.sendKey(keysymFor('v'), 'KeyV', true)
    client.sendKey(keysymFor('v'), 'KeyV', false)
    if (pasteWithShift) client.sendKey(modifierKeysyms.shift, 'ShiftLeft', false)
    client.sendKey(modifierKeysyms.control, 'ControlLeft', false)
  }

  let refocusTimer: ReturnType<typeof setTimeout> | undefined
  function leavePasteTarget() {
    clearTimeout(refocusTimer)
    if (document.activeElement === pasteTarget) rfb?.focus({ preventScroll: true })
  }

  let onKeyDown = (event: KeyboardEvent) => {
    if (viewOnly) return
    if (isPasteShortcut(event)) {
      // Let the browser paste, into the hidden field, instead of noVNC sending the keys.
      pasteWithShift = event.shiftKey
      event.stopPropagation()
      pasteTarget.value = ''
      pasteTarget.focus({ preventScroll: true })
      clearTimeout(refocusTimer)
      refocusTimer = setTimeout(() => {
        // No paste came (nothing to paste): release the modifiers noVNC saw go down.
        if (document.activeElement === pasteTarget) {
          rfb?.sendKey(modifierKeysyms.control, 'ControlLeft', false)
          rfb?.sendKey(modifierKeysyms.superLeft, 'MetaLeft', false)
        }
        leavePasteTarget()
      }, 300)
      return
    }
    if (isCopyShortcut(event)) awaitCopy()
    if (isMacCommandShortcut(event, mac)) {
      event.stopPropagation()
      event.preventDefault()
      sendAsControl(event)
    }
  }
  let pasteFromEvent = (event: ClipboardEvent) => {
    let text = event.clipboardData?.getData('text/plain') ?? ''
    event.preventDefault()
    leavePasteTarget()
    pasteIntoDesktop(text)
  }
  let flushUnsentCopy = () => {
    if (unsentCopy !== undefined) copyToBrowser(unsentCopy)
  }
  let syncOnPointer = () => void syncClipboardIn()
  let syncOnWindowFocus = () => {
    if (container.contains(document.activeElement)) void syncClipboardIn()
  }
  container.addEventListener('keydown', onKeyDown, { capture: true })
  container.addEventListener('paste', pasteFromEvent, { capture: true })
  container.addEventListener('pointerdown', syncOnPointer, { capture: true })
  window.addEventListener('focus', syncOnWindowFocus)
  window.addEventListener('pointerdown', flushUnsentCopy, { capture: true })
  window.addEventListener('keydown', flushUnsentCopy, { capture: true })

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
      rfb?.focus({ preventScroll: true })
    },
    setActualSize(on: boolean) {
      actualSize = on
      if (rfb) applySize(rfb)
    },
    dispose() {
      disposed = true
      container.removeEventListener('keydown', onKeyDown, { capture: true })
      container.removeEventListener('paste', pasteFromEvent, { capture: true })
      container.removeEventListener('pointerdown', syncOnPointer, { capture: true })
      window.removeEventListener('focus', syncOnWindowFocus)
      window.removeEventListener('pointerdown', flushUnsentCopy, { capture: true })
      window.removeEventListener('keydown', flushUnsentCopy, { capture: true })
      clearTimeout(refocusTimer)
      window.removeEventListener('offline', noteOffline)
      window.removeEventListener('online', backOnline)
      clearTimeout(retryTimer)
      rfb?.disconnect()
      rfb = null
    },
  }
}
