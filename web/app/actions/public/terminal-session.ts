import { FitAddon } from '@xterm/addon-fit'
import { Terminal, type ILink } from '@xterm/xterm'

import { clipboardText, controlCharacter, extraKeyData, linkAt, openableUrl, terminalPath, textLinks, type ExtraKey } from './terminal-protocol.ts'

export type ConsoleState =
  | { kind: 'connecting' }
  | { kind: 'connected' }
  | { kind: 'closed'; reason: string }
  | { kind: 'exited'; code: number }
  | { kind: 'error'; message: string }

export function websocketUrl(path: string) {
  return `${location.protocol === 'https:' ? 'wss:' : 'ws:'}//${location.host}${path}`
}

const maxLinkRows = 16
const tapSlop = 10
const tapDuration = 600

interface CellText {
  text: string
  cells: { x: number; y: number }[]
}

function openLink(url: string) {
  window.open(url, '_blank', 'noopener,noreferrer')
}

function rowContinues(terminal: Terminal, y: number) {
  let buffer = terminal.buffer.active
  let line = buffer.getLine(y)
  let next = buffer.getLine(y + 1)
  if (!line || !next) return false
  if (next.isWrapped) return true
  let last = line.getCell(line.length - 1)
  return Boolean(last?.getChars().trim()) && Boolean(next.getCell(0)?.getChars().trim())
}

function textAround(terminal: Terminal, row: number): CellText {
  let buffer = terminal.buffer.active
  let first = row
  while (first > 0 && row - first < maxLinkRows && rowContinues(terminal, first - 1)) first--
  let result: CellText = { text: '', cells: [] }
  for (let y = first; y - first < maxLinkRows * 2; y++) {
    let line = buffer.getLine(y)
    if (!line) break
    for (let x = 0; x < line.length; x++) {
      let cell = line.getCell(x)
      if (!cell || cell.getWidth() === 0) continue
      let chars = cell.getChars() || ' '
      result.text += chars
      for (let unit = 0; unit < chars.length; unit++) result.cells.push({ x, y })
    }
    if (y >= row && !rowContinues(terminal, y)) break
  }
  return result
}

function linkProvider(terminal: Terminal) {
  return {
    provideLinks(bufferLineNumber: number, callback: (links: ILink[] | undefined) => void) {
      let row = bufferLineNumber - 1
      let around = textAround(terminal, row)
      let links = textLinks(around.text)
        .map((link) => ({ link, start: around.cells[link.start], end: around.cells[link.end - 1] }))
        .filter(({ start, end }) => start && end && start.y <= row && end.y >= row)
        .map(({ link, start, end }) => ({
          range: { start: { x: start.x + 1, y: start.y + 1 }, end: { x: end.x + 1, y: end.y + 1 } },
          text: link.url,
          activate: () => openLink(link.url),
        }))
      callback(links.length ? links : undefined)
    },
  }
}

function linkAtPoint(terminal: Terminal, clientX: number, clientY: number) {
  let screen = terminal.element?.querySelector('.xterm-screen')
  if (!screen) return null
  let rect = screen.getBoundingClientRect()
  if (clientX < rect.left || clientX >= rect.right || clientY < rect.top || clientY >= rect.bottom) return null
  let x = Math.floor((clientX - rect.left) / (rect.width / terminal.cols))
  let y = Math.floor((clientY - rect.top) / (rect.height / terminal.rows)) + terminal.buffer.active.viewportY
  let around = textAround(terminal, y)
  let index = around.cells.findIndex((cell) => cell.x === x && cell.y === y)
  return index < 0 ? null : linkAt(around.text, index)
}

function openLinksOnTap(terminal: Terminal, container: HTMLElement) {
  let start: { x: number; y: number; at: number } | null = null
  let onStart = (event: TouchEvent) => {
    let touch = event.touches[0]
    start = event.touches.length === 1 && touch ? { x: touch.clientX, y: touch.clientY, at: event.timeStamp } : null
  }
  let onEnd = (event: TouchEvent) => {
    let touch = event.changedTouches[0]
    let began = start
    start = null
    if (!began || !touch || event.touches.length > 0) return
    if (Math.hypot(touch.clientX - began.x, touch.clientY - began.y) > tapSlop) return
    if (event.timeStamp - began.at > tapDuration) return
    if (terminal.hasSelection()) return
    let url = linkAtPoint(terminal, touch.clientX, touch.clientY)
    if (!url) return
    event.preventDefault()
    openLink(url)
  }
  container.addEventListener('touchstart', onStart, { passive: true })
  container.addEventListener('touchend', onEnd, { passive: false })
  return () => {
    container.removeEventListener('touchstart', onStart)
    container.removeEventListener('touchend', onEnd)
  }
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
    linkHandler: {
      activate: (_event, uri) => {
        let url = openableUrl(uri)
        if (url) openLink(url)
      },
    },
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
  terminal.registerLinkProvider(linkProvider(terminal))
  let stopTapLinks = openLinksOnTap(terminal, container)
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
    paste(text: string) {
      terminal.paste(text)
      terminal.focus()
    },
    dispose() {
      disposed = true
      stopTapLinks()
      observer.disconnect()
      socket?.close()
      terminal.dispose()
    },
  }
}
