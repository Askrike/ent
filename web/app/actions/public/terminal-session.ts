import { FitAddon } from '@xterm/addon-fit'
import { Terminal } from '@xterm/xterm'

import { clipboardText, controlCharacter, extraKeyData, terminalPath, type ExtraKey } from './terminal-protocol.ts'

export type ConsoleState =
  | { kind: 'connecting' }
  | { kind: 'connected' }
  | { kind: 'closed'; reason: string }
  | { kind: 'exited'; code: number }
  | { kind: 'error'; message: string }

export function websocketUrl(path: string) {
  return `${location.protocol === 'https:' ? 'wss:' : 'ws:'}//${location.host}${path}`
}

export function openTerminal(
  container: HTMLElement,
  sandboxId: string,
  onState: (state: ConsoleState) => void,
  onCtrl: (armed: boolean) => void = () => {},
  describedBy?: string,
) {
  let terminal = new Terminal({
    cursorBlink: true,
    fontFamily: "'Geist Mono', ui-monospace, 'SF Mono', Menlo, monospace",
    fontSize: 13,
    lineHeight: 1.25,
    scrollback: 10_000,
    allowProposedApi: true,
    macOptionClickForcesSelection: true,
    theme: {
      background: '#0a0a0a',
      foreground: '#e4e4e4',
      cursor: '#e4e4e4',
      cursorAccent: '#0a0a0a',
      selectionBackground: 'rgba(255, 255, 255, 0.18)',
      black: '#1f1f1f',
      red: '#ff6b6b',
      green: '#4ccf86',
      yellow: '#f2c14e',
      blue: '#6f9fff',
      magenta: '#c792ea',
      cyan: '#5fd4d4',
      white: '#d4d4d4',
      brightBlack: '#6b6b6b',
      brightRed: '#ff9090',
      brightGreen: '#7ee2a8',
      brightYellow: '#f7d47e',
      brightBlue: '#9bbcff',
      brightMagenta: '#dcb2f2',
      brightCyan: '#8ee6e6',
      brightWhite: '#fafafa',
    },
  })
  let fit = new FitAddon()
  terminal.loadAddon(fit)
  terminal.open(container)
  if (describedBy) terminal.textarea?.setAttribute('aria-describedby', describedBy)
  let encoder = new TextEncoder()
  let socket: WebSocket | null = null
  let disposed = false
  let ctrlArmed = false

  function setCtrl(armed: boolean) {
    if (ctrlArmed === armed) return
    ctrlArmed = armed
    onCtrl(armed)
  }

  function safeFit() {
    if (container.clientWidth > 0 && container.clientHeight > 0) {
      try {
        fit.fit()
      } catch {}
    }
  }

  function send(data: string | Uint8Array<ArrayBuffer>) {
    if (socket?.readyState === WebSocket.OPEN) socket.send(data)
  }

  terminal.parser.registerOscHandler(52, (data) => {
    let text = clipboardText(data)
    if (text !== null) navigator.clipboard?.writeText(text).catch(() => {})
    return true
  })
  terminal.onData((data) => {
    if (ctrlArmed) {
      data = controlCharacter(data)
      setCtrl(false)
    }
    send(encoder.encode(data))
  })
  terminal.onBinary((data) => send(Uint8Array.from(data, (char) => char.charCodeAt(0))))
  terminal.onResize(({ rows, cols }) => send(JSON.stringify({ type: 'resize', rows, cols })))

  let observer = new ResizeObserver(() => safeFit())
  observer.observe(container)

  function connect(fresh = false) {
    socket?.close()
    safeFit()
    onState({ kind: 'connecting' })
    let finished = false
    let opened = false
    let ws = new WebSocket(websocketUrl(terminalPath(sandboxId, terminal.rows, terminal.cols, fresh)))
    ws.binaryType = 'arraybuffer'
    socket = ws
    ws.addEventListener('open', () => {
      opened = true
      onState({ kind: 'connected' })
      terminal.focus()
    })
    ws.addEventListener('message', (event) => {
      if (typeof event.data === 'string') {
        try {
          let message = JSON.parse(event.data) as { type: string; code?: number; error?: string }
          if (message.type === 'exit') {
            finished = true
            onState({ kind: 'exited', code: message.code ?? 0 })
          } else if (message.type === 'error') {
            finished = true
            onState({ kind: 'error', message: message.error ?? 'The terminal failed to start.' })
          }
        } catch {
          terminal.write(event.data)
        }
        return
      }
      terminal.write(new Uint8Array(event.data as ArrayBuffer))
    })
    ws.addEventListener('close', (event) => {
      if (disposed || socket !== ws || finished) return
      onState({
        kind: 'closed',
        reason: opened
          ? event.reason || 'The connection to the sandbox was lost.'
          : 'Could not open a terminal. The sandbox may not be running, or the worker is unreachable.',
      })
    })
  }

  connect()

  return {
    reconnect() {
      terminal.reset()
      connect()
    },
    restart() {
      terminal.reset()
      connect(true)
    },
    focus() {
      terminal.focus()
    },
    fit: safeFit,
    pressKey(key: ExtraKey) {
      terminal.input(extraKeyData(key, terminal.modes.applicationCursorKeysMode), true)
    },
    toggleCtrl() {
      setCtrl(!ctrlArmed)
    },
    dispose() {
      disposed = true
      observer.disconnect()
      socket?.close()
      terminal.dispose()
    },
  }
}
