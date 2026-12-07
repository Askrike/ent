import { FitAddon } from '@xterm/addon-fit'
import { Terminal } from '@xterm/xterm'

export type ConsoleState =
  | { kind: 'connecting' }
  | { kind: 'connected' }
  | { kind: 'closed'; reason: string }
  | { kind: 'exited'; code: number }
  | { kind: 'error'; message: string }

export function websocketUrl(path: string) {
  return `${location.protocol === 'https:' ? 'wss:' : 'ws:'}//${location.host}${path}`
}

export function openTerminal(container: HTMLElement, sandboxId: string, onState: (state: ConsoleState) => void) {
  let terminal = new Terminal({
    cursorBlink: true,
    fontFamily: "'JetBrains Mono', ui-monospace, 'SF Mono', Menlo, monospace",
    fontSize: 13,
    lineHeight: 1.2,
    scrollback: 10_000,
    allowProposedApi: true,
    theme: {
      background: '#05070a',
      foreground: '#d6dee7',
      cursor: '#38bdf8',
      cursorAccent: '#05070a',
      selectionBackground: 'rgba(56, 189, 248, 0.3)',
      black: '#1b212a',
      red: '#f87171',
      green: '#34d399',
      yellow: '#fbbf24',
      blue: '#60a5fa',
      magenta: '#c084fc',
      cyan: '#22d3ee',
      white: '#d6dee7',
      brightBlack: '#56616e',
      brightRed: '#fca5a5',
      brightGreen: '#6ee7b7',
      brightYellow: '#fcd34d',
      brightBlue: '#93c5fd',
      brightMagenta: '#d8b4fe',
      brightCyan: '#67e8f9',
      brightWhite: '#f8fafc',
    },
  })
  let fit = new FitAddon()
  terminal.loadAddon(fit)
  terminal.open(container)
  let encoder = new TextEncoder()
  let socket: WebSocket | null = null
  let disposed = false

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

  terminal.onData((data) => send(encoder.encode(data)))
  terminal.onBinary((data) => send(Uint8Array.from(data, (char) => char.charCodeAt(0))))
  terminal.onResize(({ rows, cols }) => send(JSON.stringify({ type: 'resize', rows, cols })))

  let observer = new ResizeObserver(() => safeFit())
  observer.observe(container)

  function connect() {
    socket?.close()
    safeFit()
    onState({ kind: 'connecting' })
    let finished = false
    let opened = false
    let ws = new WebSocket(websocketUrl(`/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/terminal?rows=${terminal.rows}&cols=${terminal.cols}`))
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
    focus() {
      terminal.focus()
    },
    dispose() {
      disposed = true
      observer.disconnect()
      socket?.close()
      terminal.dispose()
    },
  }
}
