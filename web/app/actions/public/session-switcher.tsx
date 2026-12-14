import { clientEntry, navigate, on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { recentSessions, refreshSessions } from './recent-sessions.ts'
import { sessionHref, sessionTitle, shortenPath, workingThroughQueue } from './session-format.ts'
import { insideKeyboardCapture } from './keyboard-capture.ts'
import { altLabel, commandModifierLabel, matchesCommandShortcut, quickSwitchShortcut, quickSwitchUpShortcut, sessionSwitcherShortcut } from './shortcuts.ts'
import type { ClaudeSession } from './types.ts'

const numberedRows = 9

function sessionState(session: ClaudeSession) {
  if (session.running && session.signIn) return 'waiting'
  if (session.waiting && !session.working) return 'waiting'
  if (workingThroughQueue(session)) return 'working'
  if (session.unread) return 'unread'
  return 'idle'
}

function matchesQuery(session: ClaudeSession, query: string) {
  if (!query) return true
  let haystack = [sessionTitle(session), session.sandboxName, session.sandboxId, session.cwd].join(' ').toLowerCase()
  return query.split(/\s+/).every((word) => haystack.includes(word))
}

function otherDialogOpen(own: Element | null) {
  return Array.from(document.querySelectorAll('dialog[open]')).some((dialog) => dialog !== own)
}

function digitIndex(event: KeyboardEvent) {
  let match = /^Digit([1-9])$/.exec(event.code)
  return match ? Number(match[1]) - 1 : -1
}

function quickSwitchStep(event: KeyboardEvent) {
  let direction = event.code === quickSwitchShortcut.code ? 1 : event.code === quickSwitchUpShortcut.code ? -1 : 0
  return event.shiftKey ? -direction : direction
}

function onlyAltWith(event: KeyboardEvent, allowShift: boolean) {
  return event.altKey && !event.ctrlKey && !event.metaKey && (allowShift || !event.shiftKey)
}

function SessionRow(handle: Handle<{ session: ClaudeSession; index: number; selected: boolean; onPick: () => void; onHover: () => void }>) {
  return () => {
    let { session, index, selected, onPick, onHover } = handle.props
    let state = sessionState(session)
    return (
      <li
        class="switcher-row"
        role="option"
        id={`switcher-row-${index}`}
        aria-selected={selected ? 'true' : 'false'}
        data-state={state}
        mix={[
          on('mousedown', (event) => event.preventDefault()),
          on('click', onPick),
          on('mousemove', () => {
            if (!selected) onHover()
          }),
        ]}
      >
        <span class="switcher-status">
          {state === 'unread' ? (
            <span class="session-unread-dot" title="Unread" />
          ) : state === 'idle' ? (
            <span class="switcher-dot" />
          ) : (
            <span class={`pill session-pill tone-${state}`} data-transitional="">
              <span class="dot" />
            </span>
          )}
        </span>
        <span class="switcher-body">
          <span class="switcher-title">{sessionTitle(session)}</span>
          <span class="switcher-meta">
            {session.sandboxName || session.sandboxId}
            {session.cwd ? ` · ${shortenPath(session.cwd)}` : ''}
          </span>
        </span>
        {index < numberedRows && <kbd class="switcher-key">{`${altLabel()}${index + 1}`}</kbd>}
      </li>
    )
  }
}

const firstPaintRows = 14

export const SessionSwitcher = clientEntry(import.meta.url, function SessionSwitcher(handle: Handle) {
  let paletteOpen = false
  let paletteSessions: ClaudeSession[] = []
  let rowLimit = Infinity
  let query = ''
  let selected = 0
  let dialog: HTMLDialogElement | null = null
  let list: HTMLElement | null = null
  let cycleList: HTMLElement | null = null

  let cycling = false
  let cycleSessions: ClaudeSession[] = []
  let cycleIndex = 0

  function go(session: ClaudeSession | undefined) {
    if (!session) return
    navigate(sessionHref(session))
  }

  function filtered() {
    let normalized = query.trim().toLowerCase()
    return paletteSessions.filter((session) => matchesQuery(session, normalized))
  }

  function revealSelected() {
    handle.queueTask(() => list?.querySelector(`#switcher-row-${selected}`)?.scrollIntoView({ block: 'nearest' }))
  }

  function openPalette() {
    paletteSessions = recentSessions()
    query = ''
    selected = 0
    paletteOpen = true
    rowLimit = firstPaintRows
    handle.update()
    handle.queueTask(() => {
      if (dialog && !dialog.open) dialog.showModal()
      dialog?.querySelector<HTMLInputElement>('.switcher-search')?.focus()
      requestAnimationFrame(() =>
        setTimeout(() => {
          if (!paletteOpen || rowLimit === Infinity) return
          rowLimit = Infinity
          handle.update()
        }),
      )
    })
    refreshSessions(handle.signal)
      .then((fresh) => {
        if (!paletteOpen) return
        let current = filtered()[selected]
        paletteSessions = fresh
        let kept = current ? filtered().findIndex((session) => session.id === current.id && session.sandboxId === current.sandboxId) : -1
        selected = Math.max(0, kept)
        handle.update()
      })
      .catch(() => {})
  }

  function closePalette() {
    if (!paletteOpen) return
    paletteOpen = false
    if (dialog?.open) dialog.close()
    handle.update()
  }

  function moveSelection(step: number) {
    rowLimit = Infinity
    let count = filtered().length
    if (count === 0) return
    selected = (selected + step + count) % count
    handle.update()
    revealSelected()
  }

  function pick(session: ClaudeSession | undefined) {
    if (!session) return
    closePalette()
    go(session)
  }

  function startCycle(step: number) {
    cycleSessions = recentSessions()
    if (cycleSessions.length === 0) return
    cycling = true
    cycleIndex = step > 0 ? 0 : cycleSessions.length - 1
    handle.update()
    revealCycleSelection()
  }

  function stepCycle(step: number) {
    cycleIndex = (cycleIndex + step + cycleSessions.length) % cycleSessions.length
    handle.update()
    revealCycleSelection()
  }

  function revealCycleSelection() {
    handle.queueTask(() => cycleList?.querySelector(`#switcher-row-${cycleIndex}`)?.scrollIntoView({ block: 'nearest' }))
  }

  function endCycle(commit: boolean) {
    if (!cycling) return
    let target = cycleSessions[cycleIndex]
    cycling = false
    cycleSessions = []
    handle.update()
    if (commit) go(target)
  }

  function labelSessionsLink() {
    let link = document.querySelector<HTMLAnchorElement>('.nav-link[href="/sessions"]')
    if (!link) return
    link.title = `Sessions · switch with ${commandModifierLabel()}${sessionSwitcherShortcut.key}, ${altLabel()}${quickSwitchShortcut.key}/${quickSwitchUpShortcut.key} or ${altLabel()}1–9`
    link.setAttribute('aria-keyshortcuts', `${commandModifierLabel() === '⌘' ? 'Meta' : 'Control'}+K Alt+J Alt+K`)
  }

  handle.queueTask(() => {
    labelSessionsLink()
    window.addEventListener(
      'keydown',
      (event) => {
        if (cycling) {
          if (event.key === 'Escape') {
            event.preventDefault()
            event.stopPropagation()
            endCycle(false)
            return
          }
          let step = onlyAltWith(event, true) ? quickSwitchStep(event) : 0
          if (step !== 0) {
            event.preventDefault()
            event.stopPropagation()
            stepCycle(step)
            return
          }
          let digit = onlyAltWith(event, false) ? digitIndex(event) : -1
          if (digit >= 0 && cycleSessions[digit]) {
            event.preventDefault()
            event.stopPropagation()
            cycleIndex = digit
            endCycle(true)
          }
          return
        }
        if (insideKeyboardCapture(event.target)) return
        if (matchesCommandShortcut(event, sessionSwitcherShortcut)) {
          if (!paletteOpen && otherDialogOpen(dialog)) return
          event.preventDefault()
          event.stopPropagation()
          if (paletteOpen) moveSelection(1)
          else openPalette()
          return
        }
        if (otherDialogOpen(paletteOpen ? dialog : null)) return
        let step = onlyAltWith(event, true) && !event.repeat ? quickSwitchStep(event) : 0
        if (step !== 0) {
          event.preventDefault()
          event.stopPropagation()
          closePalette()
          startCycle(step)
          return
        }
        let digit = onlyAltWith(event, false) ? digitIndex(event) : -1
        if (digit < 0) return
        let target = paletteOpen ? filtered()[digit] : recentSessions()[digit]
        if (!target) return
        event.preventDefault()
        event.stopPropagation()
        pick(target)
      },
      { capture: true, signal: handle.signal },
    )
    window.addEventListener(
      'keyup',
      (event) => {
        if (cycling && event.key === 'Alt') {
          event.preventDefault()
          endCycle(true)
        }
      },
      { capture: true, signal: handle.signal },
    )
    window.addEventListener('blur', () => endCycle(false), { signal: handle.signal })
  })

  return () => {
    let rows = paletteOpen ? filtered().slice(0, rowLimit) : []
    if (selected >= rows.length) selected = Math.max(0, rows.length - 1)
    return (
      <>
        <dialog
          class="dialog switcher"
          aria-label="Switch session"
          mix={[
            ref((node) => {
              dialog = node
            }),
            on('close', () => {
              if (paletteOpen) {
                paletteOpen = false
                handle.update()
              }
            }),
            on('mousedown', (event) => {
              if (event.target === dialog) closePalette()
            }),
          ]}
        >
          {paletteOpen && (
            <div class="switcher-inner">
              <input
                class="switcher-search"
                type="text"
                placeholder="Jump to a session…"
                aria-label="Search sessions"
                role="combobox"
                aria-expanded="true"
                aria-controls="switcher-list"
                aria-activedescendant={rows.length > 0 ? `switcher-row-${selected}` : undefined}
                autocomplete="off"
                spellcheck={false}
                value={query}
                mix={[
                  on('input', (event) => {
                    query = event.currentTarget.value
                    selected = 0
                    handle.update()
                  }),
                  on('keydown', (event) => {
                    if (event.key === 'ArrowDown' || (event.ctrlKey && event.key === 'n')) {
                      event.preventDefault()
                      moveSelection(1)
                    } else if (event.key === 'ArrowUp' || (event.ctrlKey && event.key === 'p')) {
                      event.preventDefault()
                      moveSelection(-1)
                    } else if (event.key === 'Enter') {
                      event.preventDefault()
                      pick(rows[selected])
                    }
                  }),
                ]}
              />
              {rows.length === 0 ? (
                <p class="switcher-empty">{query.trim() ? 'No sessions match.' : 'No other sessions yet.'}</p>
              ) : (
                <ul
                  class="switcher-list"
                  id="switcher-list"
                  role="listbox"
                  aria-label="Recently opened sessions"
                  mix={ref((node) => {
                    list = node
                  })}
                >
                  {rows.map((session, index) => (
                    <SessionRow
                      key={`${session.sandboxId}/${session.id}`}
                      session={session}
                      index={index}
                      selected={index === selected}
                      onPick={() => pick(session)}
                      onHover={() => {
                        if (selected === index) return
                        selected = index
                        handle.update()
                      }}
                    />
                  ))}
                </ul>
              )}
              <div class="switcher-hints" aria-hidden="true">
                <span>
                  <kbd>↑</kbd>
                  <kbd>↓</kbd> move
                </span>
                <span>
                  <kbd>↵</kbd> open
                </span>
                <span>
                  <kbd>{`${altLabel()}J`}</kbd> quick switch
                </span>
                <span>
                  <kbd>esc</kbd> close
                </span>
              </div>
            </div>
          )}
        </dialog>
        {cycling && (
          <div class="quick-switch" role="dialog" aria-label="Quick switch session">
            <ul
              class="switcher-list"
              role="listbox"
              aria-label="Recently opened sessions"
              mix={ref((node) => {
                cycleList = node
              })}
            >
              {cycleSessions.map((session, index) => (
                <SessionRow
                  key={`${session.sandboxId}/${session.id}`}
                  session={session}
                  index={index}
                  selected={index === cycleIndex}
                  onPick={() => {
                    cycleIndex = index
                    endCycle(true)
                  }}
                  onHover={() => {}}
                />
              ))}
            </ul>
            <p class="quick-switch-hint">
              Release <kbd>{altLabel().replace('+', '')}</kbd> to open · <kbd>J</kbd> down · <kbd>K</kbd> up
            </p>
          </div>
        )}
      </>
    )
  }
})
