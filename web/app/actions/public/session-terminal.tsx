import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { ConsolePane, isPhone } from './console-pane.tsx'
import { subscribe } from './live.ts'
import { powerSandbox } from './sandbox-actions.ts'
import type { Sandbox } from './types.ts'
import { ErrorText, Spinner } from './ui.tsx'

const dockHeightKey = 'ent:terminal-dock-height'
const minDockHeight = 160
const defaultDockShare = 0.4
const maxDockShare = 0.8

function clampDockHeight(height: number) {
  return Math.round(Math.min(Math.max(height, minDockHeight), window.innerHeight * maxDockShare))
}

function savedDockHeight() {
  try {
    let saved = Number(localStorage.getItem(dockHeightKey))
    if (saved) return clampDockHeight(saved)
  } catch {}
  return clampDockHeight(window.innerHeight * defaultDockShare)
}

function saveDockHeight(height: number) {
  try {
    localStorage.setItem(dockHeightKey, String(height))
  } catch {}
}

export function SessionTerminal(handle: Handle<{ sandboxId: string; onClose: () => void }>) {
  let sandbox: Sandbox | null = null
  let error: string | null = null
  let phone = isPhone()
  let height = savedDockHeight()
  let root = document.documentElement

  function applyHeight() {
    if (phone) return
    root.dataset.terminalDocked = ''
    root.style.setProperty('--terminal-dock-height', `${height}px`)
  }

  function clearLayout() {
    delete root.dataset.terminalDocked
    root.style.removeProperty('--terminal-dock-height')
  }

  async function load() {
    try {
      sandbox = await api<Sandbox>(`/api/v1/sandboxes/${encodeURIComponent(handle.props.sandboxId)}`, { signal: handle.signal })
    } catch (caught) {
      if (handle.signal.aborted) return
      error = errorMessage(caught)
    }
    handle.update()
  }

  function startResize(event: PointerEvent) {
    event.preventDefault()
    let handleElement = event.currentTarget as HTMLElement
    handleElement.setPointerCapture(event.pointerId)
    let startY = event.clientY
    let startHeight = height
    let move = (moveEvent: PointerEvent) => {
      height = clampDockHeight(startHeight + startY - moveEvent.clientY)
      applyHeight()
    }
    let end = () => {
      handleElement.removeEventListener('pointermove', move)
      saveDockHeight(height)
    }
    handleElement.addEventListener('pointermove', move)
    handleElement.addEventListener('pointerup', end, { once: true })
    handleElement.addEventListener('pointercancel', end, { once: true })
  }

  function resizeByKey(event: KeyboardEvent) {
    let step = event.key === 'ArrowUp' ? 24 : event.key === 'ArrowDown' ? -24 : 0
    if (!step) return
    event.preventDefault()
    height = clampDockHeight(height + step)
    applyHeight()
    saveDockHeight(height)
  }

  applyHeight()
  handle.signal.addEventListener('abort', clearLayout)
  handle.queueTask(() => {
    load()
    window.addEventListener(
      'resize',
      () => {
        height = clampDockHeight(height)
        applyHeight()
      },
      { signal: handle.signal },
    )
    subscribe((event) => {
      if (event.type === 'sandbox' && event.sandbox.id === sandbox?.id) {
        sandbox = event.sandbox
        handle.update()
      }
    }, handle.signal)
  })

  async function start() {
    if (!sandbox) return
    let updated = await powerSandbox(sandbox, 'start')
    if (updated) sandbox = updated
    handle.update()
  }

  return () => {
    let { onClose } = handle.props
    return (
      <section class="terminal-dock" aria-label="Terminal">
        {!phone && (
          <div
            class="terminal-dock-resize"
            role="separator"
            aria-orientation="horizontal"
            aria-label="Resize terminal"
            aria-valuenow={height}
            tabIndex={0}
            mix={[on('pointerdown', (event) => startResize(event)), on('keydown', (event) => resizeByKey(event))]}
          />
        )}
        {sandbox ? (
          <ConsolePane kind="terminal" active sandbox={sandbox} docked onStart={start} onClose={onClose} />
        ) : (
          <div class="terminal-dock-loading">
            {error ? (
              <>
                <ErrorText message={`Could not open the terminal: ${error}`} />
                <button type="button" class="btn btn-sm" mix={on('click', onClose)}>
                  Close
                </button>
              </>
            ) : (
              <Spinner />
            )}
          </div>
        )}
      </section>
    )
  }
}
