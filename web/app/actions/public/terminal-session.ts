import { FitAddon } from '@xterm/addon-fit'
import { Terminal, type ILink } from '@xterm/xterm'

import {
  clampFontSize,
  claimWindowSize,
  clipboardText,
  controlCharacter,
  extraKeyData,
  fontSizes,
  isTerminalReport,
  linkAt,
  openableUrl,
  plainPunctuation,
  showsScrollPosition,
  silentReconnectDelay,
  terminalPath,
  textLinks,
  type ExtraKey,
} from './terminal-protocol.ts'
import { attachTouch } from './terminal-touch.ts'
import { localPortLink } from './local-links.ts'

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
const fontSizeKey = 'ent:terminal-font-size'

interface CellText {
  text: string
  cells: { x: number; y: number }[]
}

function linkOpener(sandboxId: string) {
  return (url: string) => window.open(localPortLink(url, sandboxId) ?? url, '_blank', 'noopener,noreferrer')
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

function linkProvider(terminal: Terminal, openLink: (url: string) => void) {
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

export interface TerminalOptions {
  onState(state: ConsoleState): void
  onCtrl(armed: boolean): void
  onScrolledBack(scrolledBack: boolean): void
  onLongPress(): void
  describedBy?: string
  touch: boolean
}

function savedFontSize(touch: boolean) {
  let saved = Number(localStorage.getItem(fontSizeKey))
  return saved ? clampFontSize(saved) : touch ? fontSizes.phone : fontSizes.desktop
}

function scrolledBackIn(terminal: Terminal) {
  let buffer = terminal.buffer.active
  let line = buffer.getLine(buffer.viewportY)
  if (!line) return false
  let text = line.translateToString(true)
  let last = line.getCell(Math.max(0, text.length - 1))
  return showsScrollPosition(text, Boolean(last?.isBgPalette() && last.getBgColor() === 3))
}

export function openTerminal(container: HTMLElement, sandboxId: string, options: TerminalOptions) {
  let openLink = linkOpener(sandboxId)
  let { onState, onCtrl, onScrolledBack, describedBy } = options
  let terminal = new Terminal({
    cursorBlink: true,
    fontFamily: "'Geist Mono', ui-monospace, 'SF Mono', Menlo, monospace",
    fontSize: savedFontSize(options.touch),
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
  terminal.registerLinkProvider(linkProvider(terminal, openLink))
  let stopTouch = attachTouch(terminal, container, {
    linkAt: (x, y) => linkAtPoint(terminal, x, y),
    openLink,
    fontSize: () => terminal.options.fontSize ?? fontSizes.desktop,
    setFontSize,
    longPress: options.onLongPress,
  })
  let preventMenu = (event: Event) => event.preventDefault()
  if (options.touch) container.addEventListener('contextmenu', preventMenu)
  if (describedBy) terminal.textarea?.setAttribute('aria-describedby', describedBy)
  let encoder = new TextEncoder()
  let socket: WebSocket | null = null
  let disposed = false
  let ctrlArmed = false
  let scrolledBack = false
  let lastBackspace = 0

  function setFontSize(size: number) {
    let next = clampFontSize(size)
    if (next === terminal.options.fontSize) return
    terminal.options.fontSize = next
    localStorage.setItem(fontSizeKey, String(next))
    safeFit()
  }

  function setScrolledBack(next: boolean) {
    if (scrolledBack === next) return
    scrolledBack = next
    onScrolledBack(next)
  }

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
    if (isTerminalReport(data)) {
      send(encoder.encode(data))
      return
    }
    data = plainPunctuation(data)
    if (ctrlArmed) {
      data = controlCharacter(data)
      setCtrl(false)
    }
    if (scrolledBack) {
      send(encoder.encode('q'))
      setScrolledBack(false)
    }
    send(encoder.encode(data))
  })
  terminal.onRender(() => setScrolledBack(scrolledBackIn(terminal)))
  let mac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent)
  terminal.attachCustomKeyEventHandler((event) => {
    if (event.type === 'keydown' && event.key === 'Backspace') lastBackspace = performance.now()
    if (!mac && event.ctrlKey && !event.shiftKey && !event.altKey && !event.metaKey && event.key.toLowerCase() === 'c' && terminal.hasSelection()) {
      if (event.type === 'keydown') setTimeout(() => terminal.clearSelection())
      return false
    }
    return true
  })
  terminal.textarea?.addEventListener('beforeinput', (event) => {
    if (event.inputType !== 'deleteContentBackward' || event.isComposing || performance.now() - lastBackspace < 150) return
    event.preventDefault()
    terminal.input('\x7f', true)
  })
  terminal.onBinary((data) => send(Uint8Array.from(data, (char) => char.charCodeAt(0))))
  terminal.onResize(({ rows, cols }) => send(JSON.stringify({ type: 'resize', rows, cols })))

  function claimSize() {
    if (container.clientWidth > 0 && container.clientHeight > 0) send(encoder.encode(claimWindowSize))
  }

  function claimSizeWhenShown() {
    if (document.visibilityState === 'visible') claimSize()
  }

  terminal.textarea?.addEventListener('focus', claimSize)
  document.addEventListener('visibilitychange', claimSizeWhenShown)

  let observer = new ResizeObserver(() => safeFit())
  observer.observe(container)
  let fitAfterFontsLoad = () => requestAnimationFrame(() => {
    if (!disposed) safeFit()
  })
  document.fonts?.addEventListener('loadingdone', fitAfterFontsLoad)
  document.fonts?.ready.then(fitAfterFontsLoad)

  let silentAttempts = 0
  let retryTimer: ReturnType<typeof setTimeout> | undefined

  function reconnectSilently() {
    let delay = silentReconnectDelay(silentAttempts)
    if (delay === null) return false
    silentAttempts++
    retryTimer = setTimeout(() => {
      retryTimer = undefined
      if (!disposed) connect(false, true)
    }, delay)
    return true
  }

  let lost = false

  function resumeLost() {
    if (!lost || disposed || document.visibilityState !== 'visible' || !navigator.onLine) return
    lost = false
    connect(false, true)
  }

  let wentOffline = false

  function noteOffline() {
    wentOffline = true
  }

  function backOnline() {
    let stale = wentOffline && !lost && socket?.readyState === WebSocket.OPEN
    wentOffline = false
    if (stale && !disposed) connect(false, true)
    else resumeLost()
  }

  window.addEventListener('offline', noteOffline)
  window.addEventListener('online', backOnline)
  document.addEventListener('visibilitychange', resumeLost)

  function connect(fresh = false, silent = false) {
    lost = false
    clearTimeout(retryTimer)
    retryTimer = undefined
    socket?.close()
    safeFit()
    if (!silent) {
      silentAttempts = 0
      onState({ kind: 'connecting' })
    }
    let finished = false
    let opened = false
    let ws = new WebSocket(websocketUrl(terminalPath(sandboxId, terminal.rows, terminal.cols, fresh)))
    ws.binaryType = 'arraybuffer'
    socket = ws
    ws.addEventListener('open', () => {
      opened = true
      silentAttempts = 0
      onState({ kind: 'connected' })
      if (!silent) terminal.focus()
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
      if ((opened || silent) && reconnectSilently()) return
      lost = opened || silent
      onState({
        kind: 'closed',
        reason:
          opened || silent
            ? 'The connection to the sandbox was lost.'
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
    fontSize() {
      return terminal.options.fontSize ?? fontSizes.desktop
    },
    setFontSize,
    hideKeyboard() {
      terminal.blur()
      terminal.textarea?.blur()
    },
    keyboardShown() {
      return document.activeElement === terminal.textarea
    },
    jumpToLatest() {
      if (!scrolledBack) return
      send(encoder.encode('q'))
      setScrolledBack(false)
    },
    paste(text: string) {
      terminal.paste(text)
      terminal.focus()
    },
    dispose() {
      disposed = true
      window.removeEventListener('offline', noteOffline)
      window.removeEventListener('online', backOnline)
      document.removeEventListener('visibilitychange', resumeLost)
      document.removeEventListener('visibilitychange', claimSizeWhenShown)
      clearTimeout(retryTimer)
      stopTouch()
      container.removeEventListener('contextmenu', preventMenu)
      observer.disconnect()
      document.fonts?.removeEventListener('loadingdone', fitAfterFontsLoad)
      socket?.close()
      terminal.dispose()
    },
  }
}
