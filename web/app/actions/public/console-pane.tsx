import { on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import type { DesktopKey } from './desktop-keys.ts'
import { Icon, type IconName } from './icons.tsx'
import { fontSizes, type ExtraKey } from './terminal-protocol.ts'
import type { ConsoleState } from './terminal-session.ts'
import { quietBack } from './quiet-back.ts'
import { toast } from './toast.ts'
import type { Sandbox } from './types.ts'
import { ConfirmDialog, Dialog, ErrorText, Spinner, StatusPill, focusOutOf, prefersAutofocus } from './ui.tsx'

type Session = {
  reconnect(): void
  restart?(): void
  focus(): void
  dispose(): void
  fit?(): void
  pressKey?(key: ExtraKey): void
  toggleCtrl?(): void
  paste?(text: string): void
  fontSize?(): number
  setFontSize?(size: number): void
  hideKeyboard?(): void
  keyboardShown?(): boolean
  jumpToLatest?(): void
  typeText?(text: string): void
  sendDesktopKey?(key: DesktopKey): void
  setActualSize?(on: boolean): void
}

type ConsoleKey = ExtraKey | 'ctrl' | 'paste' | 'keyboard'

const extraKeys: { key: ConsoleKey; label: string; title: string; repeat?: boolean; icon?: IconName }[] = [
  { key: 'keyboard', label: 'Keyboard', title: 'Show or hide the keyboard', icon: 'keyboard' },
  { key: 'escape', label: 'Esc', title: 'Escape' },
  { key: 'tab', label: 'Tab', title: 'Tab' },
  { key: 'ctrl', label: 'Ctrl', title: 'Hold Ctrl for the next key' },
  { key: 'interrupt', label: '^C', title: 'Ctrl-C, stop the running command' },
  { key: 'left', label: '←', title: 'Left', repeat: true },
  { key: 'up', label: '↑', title: 'Up', repeat: true },
  { key: 'down', label: '↓', title: 'Down', repeat: true },
  { key: 'right', label: '→', title: 'Right', repeat: true },
  { key: 'paste', label: 'Paste', title: 'Paste from the clipboard' },
  { key: 'pipe', label: '|', title: 'Pipe' },
  { key: 'tilde', label: '~', title: 'Tilde' },
  { key: 'slash', label: '/', title: 'Slash' },
  { key: 'dash', label: '-', title: 'Dash' },
  { key: 'backtick', label: '`', title: 'Backtick' },
  { key: 'backslash', label: '\\', title: 'Backslash' },
]

const keyRepeatDelay = 400
const keyRepeatInterval = 70


const desktopHint = '1920×1080 XFCE with Chrome. Claude Code can drive this browser through its browser MCP.'
const terminalHint = 'Shell in /home/user. It keeps running while you are away.'
function terminalFontLoaded() {
  let loading = document.fonts?.load("16px 'Geist Mono'").catch(() => [])
  if (!loading) return Promise.resolve()
  return Promise.race([loading, new Promise((resolve) => setTimeout(resolve, 1500))])
}

export function prefetchConsole(kind: 'terminal' | 'desktop') {
  let loading = kind === 'terminal' ? Promise.all([import('./terminal-session.ts'), terminalFontLoaded()]) : import('./desktop-session.ts')
  loading.catch(() => {})
}

export function isPhone() {
  return window.matchMedia('(pointer: coarse) and (max-width: 900px)').matches
}

function canUseFullscreen(element: HTMLElement | null) {
  return Boolean(element && document.fullscreenEnabled && typeof element.requestFullscreen === 'function')
}

export function ConsolePane(
  handle: Handle<{ kind: 'terminal' | 'desktop'; active: boolean; sandbox: Sandbox; onStart: () => void; docked?: boolean; onClose?: () => void; viewOnly?: boolean }>,
) {
  let state: ConsoleState = { kind: 'connecting' }
  let session: Session | null = null
  let container: HTMLElement | null = null
  let frame: HTMLElement | null = null
  let fullscreen = false
  let maximized = false
  let ctrl = false
  let wasRunning = false
  let waitedToRun = false
  let wasOffline = false
  let wasActive = false
  let openedOnce = false
  let opening = false
  let confirmingNewShell = false
  let pastingByHand = false
  let readingText = false
  let scrolledBack = false
  let browserOffline = false
  let phone = typeof window !== 'undefined' && isPhone()
  let mounted = false
  let repeatTimer = 0
  let hintId = `console-hint-${handle.id}`
  let desktopInput: HTMLTextAreaElement | null = null
  let historyKey = `console-${handle.id}`
  let pushedHistoryEntry = false

  function ownsHistoryEntry() {
    return history.state?.consolePane === historyKey
  }

  function leaveHistoryEntry() {
    if (!pushedHistoryEntry) return
    pushedHistoryEntry = false
    if (ownsHistoryEntry()) quietBack()
  }
  let desktopTyping = false
  let desktopActualSize = false

  function setDesktopActualSize(on: boolean) {
    desktopActualSize = on
    session?.setActualSize?.(on)
    handle.update()
  }
  const inputSentinel = '\u00a0'

  function resetDesktopInput() {
    if (!desktopInput) return
    desktopInput.value = inputSentinel
    desktopInput.setSelectionRange(inputSentinel.length, inputSentinel.length)
  }

  function toggleDesktopKeyboard() {
    if (!desktopInput) return
    if (document.activeElement === desktopInput) {
      desktopInput.blur()
      return
    }
    resetDesktopInput()
    desktopInput.focus()
  }

  function typeIntoDesktop() {
    if (!desktopInput) return
    let value = desktopInput.value
    if (value.length < inputSentinel.length) session?.sendDesktopKey?.('backspace')
    else if (value.startsWith(inputSentinel)) {
      let typed = value.slice(inputSentinel.length)
      if (typed) session?.typeText?.(typed)
    } else session?.typeText?.(value)
    resetDesktopInput()
  }

  function desktopKeyDown(event: KeyboardEvent) {
    let special: Record<string, DesktopKey> = { Backspace: 'backspace', Enter: 'enter', Tab: 'tab', Escape: 'escape' }
    let key = special[event.key]
    if (!key || event.isComposing) return
    event.preventDefault()
    session?.sendDesktopKey?.(key)
    resetDesktopInput()
  }

  function leaveOnShiftEscape(event: KeyboardEvent) {
    if (event.key !== 'Escape' || !event.shiftKey || event.ctrlKey || event.altKey || event.metaKey) return
    event.preventDefault()
    event.stopPropagation()
    if (fullscreen || maximized) {
      collapse()
      handle.queueTask(() => frame && focusOutOf(frame))
      return
    }
    if (frame) focusOutOf(frame)
  }

  async function open() {
    if (!container || session || opening) return
    opening = true
    let target = container
    let onState = (next: ConsoleState) => {
      state = next
      handle.update()
    }
    let stillWanted = () => !handle.signal.aborted && !session && handle.props.sandbox.state === 'running'
    try {
      if (handle.props.kind === 'terminal') {
        let [{ openTerminal }] = await Promise.all([import('./terminal-session.ts'), terminalFontLoaded()])
        if (stillWanted())
          session = openTerminal(target, handle.props.sandbox.id, {
            onState,
            onCtrl: (armed) => {
              ctrl = armed
              handle.update()
            },
            onScrolledBack: (back) => {
              scrolledBack = back
              handle.update()
            },
            onLongPress: () => {
              readingText = true
              handle.update()
            },
            describedBy: hintId,
            touch: phone,
          })
      } else {
        let { openDesktop } = await import('./desktop-session.ts')
        if (stillWanted()) session = openDesktop(target, handle.props.sandbox.id, onState, hintId, handle.props.viewOnly)
      }
    } catch (error) {
      state = { kind: 'error', message: `Could not load the ${handle.props.kind} client: ${errorMessage(error)}` }
      handle.update()
    } finally {
      opening = false
    }
  }

  function close() {
    session?.dispose()
    session = null
  }

  handle.signal.addEventListener('abort', close)

  function fitToViewport() {
    if (!frame || handle.props.docked) return
    let box = frame.getBoundingClientRect()
    if (box.height === 0) return
    frame.style.setProperty('--console-top', `${Math.round(box.top + window.scrollY)}px`)
  }

  function trackKeyboard() {
    let viewport = window.visualViewport
    if (!frame) return
    let covered = viewport ? Math.max(0, window.innerHeight - viewport.height - viewport.offsetTop) : 0
    frame.style.setProperty('--keyboard-inset', `${Math.round(covered)}px`)
    frame.style.setProperty('--viewport-top', `${Math.round(viewport?.offsetTop ?? 0)}px`)
    frame.style.setProperty('--viewport-height', `${Math.round(viewport?.height ?? window.innerHeight)}px`)
    frame.toggleAttribute('data-keyboard', covered > 80 || (viewport !== undefined && viewport !== null && viewport.height < window.screen.height * 0.6))
  }

  async function expand() {
    if (!phone && canUseFullscreen(frame)) {
      try {
        await frame!.requestFullscreen()
        session?.focus()
        return
      } catch {}
    }
    maximized = true
    document.documentElement.dataset.consoleMaximized = ''
    if (phone && !pushedHistoryEntry) {
      history.pushState({ ...history.state, consolePane: historyKey }, '')
      pushedHistoryEntry = true
    }
    handle.update()
    handle.queueTask(() => {
      trackKeyboard()
      session?.fit?.()
      session?.focus()
    })
  }

  function collapse() {
    if (document.fullscreenElement) document.exitFullscreen()
    if (!maximized) return
    if (phone) session?.hideKeyboard?.()
    maximized = false
    if (desktopActualSize) setDesktopActualSize(false)
    delete document.documentElement.dataset.consoleMaximized
    leaveHistoryEntry()
    handle.update()
    if (phone && handle.props.docked) handle.props.onClose?.()
  }

  async function pasteFromClipboard() {
    let text: string
    try {
      text = await navigator.clipboard.readText()
    } catch {
      pastingByHand = true
      handle.update()
      return
    }
    if (text) session?.paste?.(text)
    else toast.error('The clipboard is empty', 'Copy some text first, then tap Paste.')
  }

  function pressExtraKey(key: ConsoleKey) {
    navigator.vibrate?.(8)
    if (key === 'paste') pasteFromClipboard()
    else if (key === 'keyboard') {
      if (session?.keyboardShown?.()) session.hideKeyboard?.()
      else session?.focus()
    } else if (key === 'ctrl') session?.toggleCtrl?.()
    else session?.pressKey?.(key)
  }

  function stopRepeat() {
    clearTimeout(repeatTimer)
    repeatTimer = 0
  }

  function startRepeat(key: ConsoleKey) {
    stopRepeat()
    pressExtraKey(key)
    let tick = () => {
      session?.pressKey?.(key as ExtraKey)
      repeatTimer = window.setTimeout(tick, keyRepeatInterval)
    }
    repeatTimer = window.setTimeout(tick, keyRepeatDelay)
  }

  function changeFontSize(step: number) {
    let current = session?.fontSize?.()
    if (current) session?.setFontSize?.(current + step)
    handle.update()
  }

  handle.signal.addEventListener('abort', () => {
    stopRepeat()
    delete document.documentElement.dataset.consoleMaximized
    leaveHistoryEntry()
  })

  handle.queueTask(() => {
    phone = isPhone()
    mounted = true
    browserOffline = !navigator.onLine
    handle.update()
    let followBrowserOnline = () => {
      if (browserOffline === !navigator.onLine) return
      browserOffline = !navigator.onLine
      handle.update()
    }
    window.addEventListener('offline', followBrowserOnline, { signal: handle.signal })
    window.addEventListener('online', followBrowserOnline, { signal: handle.signal })
    document.addEventListener(
      'fullscreenchange',
      () => {
        fullscreen = document.fullscreenElement === frame
        handle.update()
        handle.queueTask(trackKeyboard)
      },
      { signal: handle.signal },
    )
    window.addEventListener(
      'popstate',
      () => {
        if (!pushedHistoryEntry || ownsHistoryEntry()) return
        pushedHistoryEntry = false
        collapse()
      },
      { signal: handle.signal },
    )
    window.addEventListener('resize', fitToViewport, { signal: handle.signal })
    window.visualViewport?.addEventListener('resize', trackKeyboard, { signal: handle.signal })
    window.visualViewport?.addEventListener('scroll', trackKeyboard, { signal: handle.signal })
  })

  return () => {
    let { kind, sandbox, docked, onClose } = handle.props
    let running = sandbox.state === 'running'
    if (running && !wasRunning) handle.queueTask(open)
    if (running && !wasRunning && waitedToRun && handle.props.active && phone && kind === 'terminal' && !maximized) handle.queueTask(expand)
    waitedToRun = !running && (waitedToRun || handle.props.active)
    if (!running && wasRunning) {
      close()
      state = { kind: 'connecting' }
    }
    wasRunning = running
    let offline = Boolean(sandbox.workerOffline)
    if (running && wasOffline && !offline && (state.kind === 'closed' || state.kind === 'error')) handle.queueTask(() => (session ? session.reconnect() : open()))
    wasOffline = offline
    if (handle.props.active && !wasActive)
      handle.queueTask(() => {
        fitToViewport()
        openedOnce = true
        if (phone && kind === 'terminal' && (handle.props.docked || handle.props.sandbox.state === 'running')) expand()
        else session?.focus()
      })
    wasActive = handle.props.active
    let label = kind === 'terminal' ? 'Terminal' : 'Desktop'
    let opensFull = kind === 'terminal' && !docked && handle.props.active && running && !maximized && !openedOnce
    let live = state.kind === 'connected' && !browserOffline
    let statusText =
      state.kind === 'connected'
        ? browserOffline
          ? 'Offline'
          : 'Connected'
        : state.kind === 'connecting'
          ? 'Connecting…'
          : state.kind === 'exited'
            ? `Exited (${state.code})`
            : 'Disconnected'

    return (
      <div class={docked ? 'console-docked' : 'stack-sm'}>
        <div class="console-toolbar">
          <span class="console-status">
            {running ? (
              <StatusPill
                state={live ? 'running' : state.kind === 'connected' ? 'offline' : state.kind === 'connecting' ? 'starting' : 'stopped'}
                label={statusText}
              />
            ) : (
              <StatusPill state={sandbox.state} />
            )}
          </span>
          {kind === 'desktop' && (
            <span class="hint hide-sm" title={desktopHint}>
              {desktopHint}
            </span>
          )}
          {docked && (
            <span class="console-dock-title truncate mono" title={sandbox.name}>
              {sandbox.name}
            </span>
          )}
          {kind === 'terminal' && !docked && <span class="hint hide-sm" title={terminalHint}>{terminalHint}</span>}
          <span class="spacer" />
          <button
            type="button"
            class="btn btn-sm console-action"
            disabled={!running}
            aria-label="Reconnect"
            title="Reconnect"
            mix={on('click', () => session?.reconnect() ?? open())}
          >
            <Icon name="restart" size={13} />
            <span class="console-action-label">Reconnect</span>
          </button>
          {kind === 'terminal' && (
            <button
              type="button"
              class="btn btn-sm console-action"
              disabled={!running}
              aria-label="Select text"
              title="Show the shell’s output as plain text to select and copy"
              mix={on('click', () => {
                readingText = true
                handle.update()
              })}
            >
              <Icon name="copy" size={13} />
              <span class="console-action-label">Select text</span>
            </button>
          )}
          {kind === 'terminal' && (
            <button
              type="button"
              class="btn btn-sm console-action"
              disabled={!running}
              aria-label="New shell"
              title="End this shell and everything running in it, and start a new one"
              mix={on('click', () => {
                collapse()
                confirmingNewShell = true
                handle.update()
              })}
            >
              <Icon name="plus" size={13} />
              <span class="console-action-label">New shell</span>
            </button>
          )}
          <button
            type="button"
            class="btn btn-sm console-action"
            disabled={!running}
            aria-label="Fullscreen"
            title="Fullscreen"
            mix={on('click', () => (fullscreen || maximized ? collapse() : expand()))}
          >
            <Icon name="maximize" size={13} />
            <span class="console-action-label">Fullscreen</span>
          </button>
          {docked && onClose && (
            <button type="button" class="btn btn-sm btn-ghost console-action" aria-label="Close terminal" title="Close terminal" mix={on('click', onClose)}>
              <Icon name="x" size={14} />
            </button>
          )}
        </div>
        <div
          class={['console', kind === 'desktop' && 'console-vnc', fullscreen && 'fullscreen', maximized && 'maximized', opensFull && 'opens-full'].filter(Boolean).join(' ')}
          mix={ref((node) => {
            frame = node
            fitToViewport()
          })}
        >
          {(maximized || opensFull) && (
            <div class="console-bar">
              <button
                type="button"
                class="console-bar-btn"
                aria-label={docked && phone ? 'Close terminal' : 'Close full screen'}
                title={docked && phone ? 'Close terminal' : 'Close full screen'}
                mix={on('click', collapse)}
              >
                <Icon name={docked && phone ? 'x' : 'minimize'} size={16} />
              </button>
              <span class={live ? 'console-bar-dot live' : 'console-bar-dot'} aria-hidden="true" />
              <span class="console-bar-title" title={`${sandbox.name} · ${statusText}`}>
                {sandbox.name}
              </span>
              <span class="spacer" />
              {kind === 'desktop' && phone && (
                <button
                  type="button"
                  class="console-bar-btn zoom"
                  aria-label="Actual size"
                  aria-pressed={desktopActualSize ? 'true' : 'false'}
                  title={desktopActualSize ? 'Fit the desktop to the screen' : 'Actual size: drag to move around'}
                  mix={on('click', () => setDesktopActualSize(!desktopActualSize))}
                >
                  1:1
                </button>
              )}
              {kind === 'desktop' && phone && !handle.props.viewOnly && (
                <button
                  type="button"
                  class="console-bar-btn"
                  aria-label="Keyboard"
                  aria-pressed={desktopTyping ? 'true' : 'false'}
                  title="Type into the desktop"
                  mix={[on('pointerdown', (event) => event.preventDefault()), on('click', toggleDesktopKeyboard)]}
                >
                  <Icon name="keyboard" size={16} />
                </button>
              )}
              {kind === 'terminal' && (
                <>
                  <button
                    type="button"
                    class="console-bar-btn text-size smaller"
                    aria-label="Smaller text"
                    title="Smaller text"
                    disabled={(session?.fontSize?.() ?? fontSizes.phone) <= fontSizes.min}
                    mix={[on('pointerdown', (event) => event.preventDefault()), on('click', () => changeFontSize(-1))]}
                  >
                    A
                  </button>
                  <button
                    type="button"
                    class="console-bar-btn text-size"
                    aria-label="Larger text"
                    title="Larger text"
                    disabled={(session?.fontSize?.() ?? fontSizes.phone) >= fontSizes.max}
                    mix={[on('pointerdown', (event) => event.preventDefault()), on('click', () => changeFontSize(1))]}
                  >
                    A
                  </button>
                  <button
                    type="button"
                    class="console-bar-btn"
                    aria-label="Select text"
                    title="Select text"
                    mix={on('click', () => {
                      readingText = true
                      handle.update()
                    })}
                  >
                    <Icon name="copy" size={16} />
                  </button>
                </>
              )}
              <button
                type="button"
                class="console-bar-btn"
                aria-label="Reconnect"
                title="Reconnect"
                mix={on('click', () => session?.reconnect() ?? open())}
              >
                <Icon name="restart" size={16} />
              </button>
              {kind === 'terminal' && (
                <button
                  type="button"
                  class="console-bar-btn"
                  aria-label="New shell"
                  title="New shell"
                  mix={on('click', () => {
                    confirmingNewShell = true
                    handle.update()
                  })}
                >
                  <Icon name="plus" size={16} />
                </button>
              )}
            </div>
          )}
          <div class="console-body">
            <div
              class={kind === 'desktop' ? 'console-screen vnc' : 'console-screen'}
              data-keyboard-capture=""
              mix={[
                ref((node) => {
                  container = node
                  if (handle.props.sandbox.state === 'running') open()
                }),
                on('keydown', (event) => leaveOnShiftEscape(event), true),
              ]}
            />
            {kind === 'terminal' && running && state.kind === 'connected' && scrolledBack && (
              <button
                type="button"
                class="console-latest"
                mix={[on('pointerdown', (event) => event.preventDefault()), on('click', () => session?.jumpToLatest?.())]}
              >
                ↓ Latest
              </button>
            )}
            {!running ? (
              <div class="console-overlay">
                <Icon name={kind === 'terminal' ? 'terminal' : 'monitor'} size={28} />
                <h3>{sandbox.state === 'stopped' || sandbox.state === 'error' ? `${sandbox.name} is ${sandbox.state}` : `${sandbox.name} is ${sandbox.state}…`}</h3>
                <p>
                  {(sandbox.state === 'stopped' || sandbox.state === 'error') && offline
                    ? `${sandbox.nodeName || 'Its worker'} is offline. You can start ${sandbox.name} once it is back.`
                    : (sandbox.state === 'stopped' || sandbox.state === 'error') && handle.props.viewOnly
                    ? `The ${label.toLowerCase()} shows here once someone who can use ${sandbox.name} starts it.`
                    : sandbox.state === 'stopped' || sandbox.state === 'error'
                    ? `Start the sandbox to open the ${label.toLowerCase()}.`
                    : `The ${label.toLowerCase()} connects automatically once the sandbox is running.`}
                </p>
                {(sandbox.state === 'stopped' || sandbox.state === 'error') && !handle.props.viewOnly && (
                  <button type="button" class="btn btn-primary" disabled={offline} mix={on('click', () => handle.props.onStart())}>
                    <Icon name="play" size={14} />
                    Start sandbox
                  </button>
                )}
              </div>
            ) : state.kind === 'connecting' ? (
              <div class="console-overlay">
                <Spinner size={22} />
                <h3>Connecting to {label.toLowerCase()}…</h3>
              </div>
            ) : state.kind !== 'connected' ? (
              <div class="console-overlay">
                <Icon name={state.kind === 'exited' ? 'terminal' : 'plug'} size={28} />
                <h3>
                  {state.kind === 'exited'
                    ? state.code === 0
                      ? 'The shell exited'
                      : `The shell exited with code ${state.code}`
                    : state.kind === 'error'
                      ? `${label} unavailable`
                      : `${label} disconnected`}
                </h3>
                <p>{state.kind === 'closed' ? state.reason : state.kind === 'error' ? state.message : 'Start a new shell to keep working.'}</p>
                <button type="button" class="btn btn-primary" mix={on('click', () => session?.reconnect() ?? open())}>
                  <Icon name={state.kind === 'exited' ? 'plus' : 'restart'} size={14} />
                  {state.kind === 'exited' ? 'New shell' : 'Reconnect'}
                </button>
              </div>
            ) : null}
            {phone && running && state.kind === 'connected' && !maximized && (
              <button type="button" class="console-open" mix={on('click', () => expand())}>
                <span class="console-open-pill">
                  <Icon name="maximize" size={13} />
                  Tap to open the {label.toLowerCase()}
                </span>
              </button>
            )}
          </div>
          {kind === 'terminal' && running && mounted && (!phone || maximized) && (
            <div class="console-keys" role="toolbar" aria-label="Extra keys" aria-disabled={state.kind === 'connected' ? undefined : 'true'}>
              {extraKeys.map((item) => (
                <button
                  key={item.key}
                  type="button"
                  class={item.icon ? 'console-key icon-key' : 'console-key'}
                  title={item.title}
                  aria-label={item.icon ? item.label : undefined}
                  aria-pressed={item.key === 'ctrl' ? (ctrl ? 'true' : 'false') : undefined}
                  disabled={state.kind !== 'connected'}
                  mix={[
                    on('pointerdown', (event) => {
                      event.preventDefault()
                      if (item.repeat) startRepeat(item.key)
                    }),
                    on('pointerup', stopRepeat),
                    on('pointercancel', stopRepeat),
                    on('pointerleave', stopRepeat),
                    on('click', (event) => {
                      if (!item.repeat || event.detail === 0) pressExtraKey(item.key)
                    }),
                  ]}
                >
                  {item.icon ? <Icon name={item.icon} size={16} /> : item.label}
                </button>
              ))}
            </div>
          )}
          {kind === 'desktop' && phone && maximized && running && state.kind === 'connected' && !desktopActualSize && (
            <p class="console-rotate-hint">Turn your phone sideways or tap 1:1 for a bigger desktop</p>
          )}
          {kind === 'desktop' && phone && maximized && (
            <textarea
              class="desktop-input"
              aria-label="Type into the desktop"
              autocapitalize="off"
              autocomplete="off"
              autocorrect="off"
              spellcheck={false}
              mix={[
                ref((node) => (desktopInput = node as HTMLTextAreaElement)),
                on('input', () => typeIntoDesktop()),
                on('keydown', (event) => desktopKeyDown(event)),
                on('focus', () => {
                  desktopTyping = true
                  handle.update()
                }),
                on('blur', () => {
                  desktopTyping = false
                  handle.update()
                }),
              ]}
            />
          )}
          {fullscreen && (
            <button
              type="button"
              class="console-exit"
              aria-label="Exit fullscreen"
              title="Exit fullscreen"
              mix={[on('pointerdown', (event) => event.preventDefault()), on('click', collapse)]}
            >
              <Icon name="minimize" size={14} />
              <span>Exit</span>
            </button>
          )}
        </div>
        {running && !docked && (
          <p class="hint console-hint" id={hintId}>
            <kbd>Shift</kbd>+<kbd>Esc</kbd> to leave the {label.toLowerCase()}
          </p>
        )}
        {kind === 'terminal' && (
          <TerminalTextDialog
            open={readingText}
            sandboxId={sandbox.id}
            onClose={() => {
              readingText = false
              handle.update()
            }}
          />
        )}
        {kind === 'terminal' && (
          <PasteDialog
            open={pastingByHand}
            onClose={() => {
              pastingByHand = false
              handle.update()
              session?.focus()
            }}
            onPaste={(text) => {
              pastingByHand = false
              handle.update()
              session?.paste?.(text)
            }}
          />
        )}
        {kind === 'terminal' && (
          <ConfirmDialog
            open={confirmingNewShell}
            title="Start a new shell?"
            body="This ends the current shell and everything still running in it, such as dev servers or long commands, then opens a fresh one."
            confirmLabel="End shell"
            confirmIcon="restart"
            onClose={() => {
              confirmingNewShell = false
              handle.update()
            }}
            onConfirm={() => {
              confirmingNewShell = false
              handle.update()
              if (session?.restart) session.restart()
              else open()
            }}
          />
        )}
      </div>
    )
  }
}

function TerminalTextDialog(handle: Handle<{ open: boolean; sandboxId: string; onClose: () => void }>) {
  let text: string | null = null
  let error: string | null = null
  let wasOpen = false
  let pre: HTMLElement | null = null

  async function load() {
    text = null
    error = null
    handle.update()
    try {
      let result = await api<{ text: string }>(`/api/v1/sandboxes/${encodeURIComponent(handle.props.sandboxId)}/terminal/text`, { signal: handle.signal })
      text = result?.text ?? ''
    } catch (caught) {
      error = errorMessage(caught)
    }
    handle.update()
    handle.queueTask(() => pre?.scrollTo({ top: pre.scrollHeight }))
  }

  async function copyAll() {
    if (!text) return
    try {
      await navigator.clipboard.writeText(text)
      toast.success('Copied the terminal text')
    } catch {
      toast.error('Could not copy', 'Select the text and copy it from the menu instead.')
    }
  }

  return () => {
    let { open, onClose } = handle.props
    if (open && !wasOpen) handle.queueTask(load)
    wasOpen = open
    return (
      <Dialog
        open={open}
        onClose={onClose}
        wide
        icon="copy"
        title="Terminal text"
        description="The shell’s recent output as plain text. Select any part of it, or copy it all."
        footer={
          <>
            <button type="button" class="btn btn-ghost" mix={on('click', onClose)}>
              Close
            </button>
            <button type="button" class="btn btn-primary" disabled={!text} mix={on('click', copyAll)}>
              <Icon name="copy" size={14} />
              Copy all
            </button>
          </>
        }
      >
        {error ? (
          <ErrorText message={error} />
        ) : text === null ? (
          <div class="terminal-text loading">
            <Spinner />
          </div>
        ) : (
          <pre class="terminal-text" tabIndex={0} mix={ref((node) => (pre = node))}>
            {text || 'The terminal is empty.'}
          </pre>
        )}
      </Dialog>
    )
  }
}

function PasteDialog(handle: Handle<{ open: boolean; onClose: () => void; onPaste: (text: string) => void }>) {
  let text = ''
  let wasOpen = false
  let formId = `paste-${handle.id}`

  return () => {
    let { open, onClose, onPaste } = handle.props
    if (open && !wasOpen) text = ''
    wasOpen = open
    return (
      <Dialog
        open={open}
        onClose={onClose}
        icon="clipboard"
        title="Paste into the terminal"
        description="This browser does not let the page read your clipboard. Long-press the box, choose Paste, then send it."
        footer={
          <>
            <button type="button" class="btn btn-ghost" mix={on('click', onClose)}>
              Cancel
            </button>
            <button type="submit" form={formId} class="btn btn-primary" disabled={!text}>
              Send to terminal
            </button>
          </>
        }
      >
        <form
          id={formId}
          mix={on('submit', (event) => {
            event.preventDefault()
            if (text) onPaste(text)
          })}
        >
          <textarea
            class="input textarea mono"
            aria-label="Text to paste"
            rows={5}
            autofocus={prefersAutofocus()}
            autocomplete="off"
            autocapitalize="off"
            spellcheck={false}
            value={text}
            mix={on('input', (event) => {
              text = event.currentTarget.value
              handle.update()
            })}
          />
        </form>
      </Dialog>
    )
  }
}

