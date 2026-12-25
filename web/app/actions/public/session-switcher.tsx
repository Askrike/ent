import { clientEntry, navigate, on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { recentSessions, refreshSessions } from './recent-sessions.ts'
import { sessionHref, sessionTitle, shortenPath, workingThroughQueue } from './session-format.ts'
import { insideKeyboardCapture } from './keyboard-capture.ts'
import { createClaudeSearch, learnAISearchSetting, type ClaudeSearch } from './session-search.ts'
import { altLabel, commandModifierLabel, composingText, matchesCommandShortcut, optionTypesCharacter, quickSearchShortcut, quickSwitchShortcut, quickSwitchUpShortcut, sessionSwitcherShortcut } from './shortcuts.ts'
import type { ClaudeSession, PageRef } from './types.ts'
import { Icon } from './icons.tsx'
import { matchSettings, normalizeQuery, settingsIndex, type SettingEntry } from './settings-index.ts'
import { openSetting, tabNames } from './settings-search.tsx'
import { switcherOptions } from './switcher-options.ts'

const numberedRows = 9

function sessionState(session: ClaudeSession) {
  if (session.running && (session.signIn || session.secret)) return 'waiting'
  if (session.waiting && !session.working) return 'waiting'
  if (workingThroughQueue(session)) return 'working'
  if (session.unread) return 'unread'
  return 'idle'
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

const searchPosition = -1

function typedLetter(event: KeyboardEvent) {
  let match = /^Key([A-Z])$/.exec(event.code)
  if (!match || event.code === quickSwitchShortcut.code || event.code === quickSwitchUpShortcut.code) return ''
  return event.shiftKey ? match[1] : match[1].toLowerCase()
}

function ClaudeSearchNote(handle: Handle<{ search: ClaudeSearch; query: string }>) {
  return () => {
    let { search, query } = handle.props
    if (!query.trim()) return null
    if (search.status === 'asking') return <p class="switcher-note" role="status">Asking Claude…</p>
    if (search.status === 'failed') return <p class="switcher-note" role="status">{search.error}</p>
    return null
  }
}

function suggestedLabel() {
  return (
    <li key="suggested" class="switcher-section" role="presentation">
      Found by Claude
    </li>
  )
}

function SessionRow(handle: Handle<{ session: ClaudeSession; index: number; shortcut: number; selected: boolean; onPick: () => void; onHover: () => void }>) {
  return () => {
    let { session, index, shortcut, selected, onPick, onHover } = handle.props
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
        {shortcut < numberedRows && <kbd class="switcher-key">{`${altLabel()}${shortcut + 1}`}</kbd>}
      </li>
    )
  }
}

function SettingRow(handle: Handle<{ entry: SettingEntry; index: number; selected: boolean; onPick: () => void; onHover: () => void }>) {
  return () => {
    let { entry, index, selected, onPick, onHover } = handle.props
    return (
      <li
        class="switcher-row switcher-setting"
        role="option"
        id={`switcher-row-${index}`}
        aria-selected={selected ? 'true' : 'false'}
        mix={[
          on('mousedown', (event) => event.preventDefault()),
          on('click', onPick),
          on('mousemove', () => {
            if (!selected) onHover()
          }),
        ]}
      >
        <span class="switcher-status">
          <Icon name={entry.icon} size={14} />
        </span>
        <span class="switcher-body">
          <span class="switcher-title">{entry.label}</span>
          <span class="switcher-meta">{entry.tab === 'general' || entry.tab === 'page' ? 'Settings' : `Settings · ${tabNames[entry.tab]}`}</span>
        </span>
      </li>
    )
  }
}

function settingsLabel() {
  return (
    <li key="settings" class="switcher-section" role="presentation">
      Settings
    </li>
  )
}

const shownSettings = 5

const firstPaintRows = 14

export const SessionSwitcher = clientEntry(import.meta.url, function SessionSwitcher(handle: Handle<{ pages?: PageRef[] }>) {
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
  let cycleQuery: string | null = null
  let cycleBox: HTMLElement | null = null
  let focusBeforeCycle: HTMLElement | null = null

  let claude = createClaudeSearch(() => {
    if (paletteOpen || cycling) handle.update()
  })

  function go(session: ClaudeSession | undefined) {
    if (!session) return
    navigate(sessionHref(session))
  }

  function paletteResults() {
    return claude.results(paletteSessions, query)
  }

  function filtered() {
    return paletteResults().rows
  }

  function settingMatches() {
    return matchSettings(settingsIndex(handle.props.pages), query).slice(0, shownSettings)
  }

  function paletteOptions() {
    let palette = paletteResults()
    return switcherOptions(palette.rows, palette.suggestedFrom, settingMatches()).options
  }

  function settingNamedExactly() {
    let wanted = normalizeQuery(query)
    return Math.max(0, paletteOptions().findIndex((option) => option.kind === 'setting' && normalizeQuery(option.setting.label) === wanted))
  }

  function optionCount() {
    return paletteOptions().length
  }

  function searchClaude() {
    if (settingMatches().length > 0 && filtered().length === 0) claude.reset()
    else claude.search(query)
  }

  function pickSetting(entry: SettingEntry | undefined) {
    if (!entry) return
    leavePalette()
    openSetting(entry)
  }

  function pickSelected() {
    let option = paletteOptions()[selected]
    if (option?.kind === 'session') pick(option.session)
    else if (option?.kind === 'setting') pickSetting(option.setting)
  }

  function cycleResults() {
    return cycleQuery === null ? { rows: cycleSessions, suggestedFrom: -1 } : claude.results(cycleSessions, cycleQuery)
  }

  function revealSelected() {
    handle.queueTask(() => list?.querySelector(`#switcher-row-${selected}`)?.scrollIntoView({ block: 'nearest' }))
  }

  function openPalette() {
    paletteSessions = recentSessions()
    query = ''
    claude.reset()
    learnAISearchSetting()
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
        let current = paletteOptions()[selected]
        paletteSessions = fresh
        let kept = paletteOptions().findIndex((option) =>
          option.kind === 'session' && current?.kind === 'session'
            ? option.session.id === current.session.id && option.session.sandboxId === current.session.sandboxId
            : option.kind === 'setting' && current?.kind === 'setting' && option.setting.href === current.setting.href,
        )
        selected = Math.max(0, kept)
        handle.update()
      })
      .catch(() => {})
  }

  function closePalette() {
    if (!paletteOpen) return
    paletteOpen = false
    claude.reset()
    if (dialog?.open) dialog.close()
    handle.update()
  }

  function leavePalette() {
    closePalette()
    if (document.activeElement instanceof HTMLElement) document.activeElement.blur()
  }

  function moveSelection(step: number) {
    rowLimit = Infinity
    let count = optionCount()
    if (count === 0) return
    selected = (selected + step + count) % count
    handle.update()
    revealSelected()
  }

  function pick(session: ClaudeSession | undefined) {
    if (!session) return
    leavePalette()
    go(session)
  }

  function startCycle(step: number) {
    cycleSessions = recentSessions()
    if (cycleSessions.length === 0) return
    focusBeforeCycle = document.activeElement instanceof HTMLElement ? document.activeElement : null
    cycling = true
    cycleQuery = null
    claude.reset()
    learnAISearchSetting()
    cycleIndex = step > 0 ? 0 : cycleSessions.length - 1
    handle.update()
    revealCycleSelection()
  }

  function stepCycle(step: number) {
    let count = cycleResults().rows.length
    if (cycleQuery === null) {
      let positions = count + 1
      cycleIndex = ((cycleIndex - searchPosition + step + positions) % positions) + searchPosition
    } else if (count > 0) {
      cycleIndex = (cycleIndex + step + count) % count
    }
    handle.update()
    revealCycleSelection()
  }

  function openSearch() {
    if (!cycling) startCycle(1)
    if (cycling) searchCycle(cycleQuery ?? '')
  }

  function searchCycle(next: string) {
    cycleQuery = next
    cycleIndex = 0
    claude.search(next)
    handle.update()
    handle.queueTask(() => {
      let input = cycleBox?.querySelector<HTMLInputElement>('.switcher-search')
      if (!input) return
      if (document.activeElement !== input) input.focus()
      if (input.value !== next) input.value = next
      input.setSelectionRange(next.length, next.length)
    })
  }

  function revealCycleSelection() {
    handle.queueTask(() => {
      if (cycleIndex === searchPosition) cycleList?.scrollTo({ top: 0 })
      else cycleList?.querySelector(`#switcher-row-${cycleIndex}`)?.scrollIntoView({ block: 'nearest' })
    })
  }

  function endCycle(commit: boolean) {
    if (!cycling) return
    let target = cycleResults().rows[cycleIndex]
    let returnTo = cycleBox?.contains(document.activeElement) ? focusBeforeCycle : null
    focusBeforeCycle = null
    cycling = false
    cycleSessions = []
    cycleQuery = null
    claude.reset()
    handle.update()
    if (commit) go(target)
    else if (returnTo) handle.queueTask(() => returnTo.isConnected && returnTo.focus({ preventScroll: true }))
  }

  function labelSessionsLink() {
    let link = document.querySelector<HTMLAnchorElement>('.nav-link[href="/sessions"]')
    if (!link) return
    link.title = `Sessions · switch with ${commandModifierLabel()}${sessionSwitcherShortcut.key}, ${altLabel()}${quickSwitchShortcut.key}/${quickSwitchUpShortcut.key} or ${altLabel()}1–9, search with ${altLabel()}${quickSearchShortcut.key}`
    link.setAttribute('aria-keyshortcuts', `${commandModifierLabel() === '⌘' ? 'Meta' : 'Control'}+K Alt+J Alt+K Alt+/`)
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
          if (onlyAltWith(event, false) && event.code === quickSearchShortcut.code) {
            event.preventDefault()
            event.stopPropagation()
            openSearch()
            return
          }
          let letter = onlyAltWith(event, true) ? typedLetter(event) : ''
          if (letter) {
            event.preventDefault()
            event.stopPropagation()
            searchCycle((cycleQuery ?? '') + letter)
            return
          }
          let digit = onlyAltWith(event, false) ? digitIndex(event) : -1
          if (digit >= 0 && cycleResults().rows[digit]) {
            event.preventDefault()
            event.stopPropagation()
            cycleIndex = digit
            endCycle(true)
          }
          return
        }
        if (insideKeyboardCapture(event.target) || (optionTypesCharacter(event) && !dialog?.contains(event.target as Node))) return
        if (matchesCommandShortcut(event, sessionSwitcherShortcut)) {
          event.preventDefault()
          if (!paletteOpen && otherDialogOpen(dialog)) return
          event.stopPropagation()
          if (paletteOpen) moveSelection(1)
          else openPalette()
          return
        }
        if (otherDialogOpen(paletteOpen ? dialog : null)) return
        if (onlyAltWith(event, false) && !event.repeat && event.code === quickSearchShortcut.code) {
          event.preventDefault()
          event.stopPropagation()
          closePalette()
          openSearch()
          return
        }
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
        if (cycling && cycleQuery === null && event.key === 'Alt') {
          event.preventDefault()
          if (cycleIndex === searchPosition) searchCycle('')
          else endCycle(true)
        }
      },
      { capture: true, signal: handle.signal },
    )
    window.addEventListener(
      'mousedown',
      (event) => {
        if (cycling && cycleQuery !== null && !cycleBox?.contains(event.target as Node)) endCycle(false)
      },
      { capture: true, signal: handle.signal },
    )
    window.addEventListener('blur', () => endCycle(false), { signal: handle.signal })
  })

  return () => {
    let palette = paletteOpen ? paletteResults() : { rows: [], suggestedFrom: -1 }
    let rows = palette.rows.slice(0, rowLimit)
    let listed = switcherOptions(rows, palette.suggestedFrom < rows.length ? palette.suggestedFrom : -1, paletteOpen ? settingMatches() : [])
    let options = listed.options.length
    if (selected >= options) selected = Math.max(0, options - 1)
    let cycle = cycling ? cycleResults() : { rows: [], suggestedFrom: -1 }
    if (cycleIndex >= cycle.rows.length) cycleIndex = Math.max(0, cycle.rows.length - 1)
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
                placeholder="Jump to a session or setting…"
                aria-label="Search sessions and settings"
                role="combobox"
                aria-expanded="true"
                aria-controls="switcher-list"
                aria-activedescendant={options > 0 ? `switcher-row-${selected}` : undefined}
                autocomplete="off"
                spellcheck={false}
                value={query}
                mix={[
                  on('input', (event) => {
                    query = event.currentTarget.value
                    selected = settingNamedExactly()
                    searchClaude()
                    handle.update()
                  }),
                  on('keydown', (event) => {
                    if (composingText(event)) return
                    if (event.key === 'ArrowDown' || (event.ctrlKey && event.key === 'n')) {
                      event.preventDefault()
                      moveSelection(1)
                    } else if (event.key === 'ArrowUp' || (event.ctrlKey && event.key === 'p')) {
                      event.preventDefault()
                      moveSelection(-1)
                    } else if (event.key === 'Enter') {
                      event.preventDefault()
                      pickSelected()
                    } else if (event.key === 'Tab') {
                      event.preventDefault()
                    }
                  }),
                ]}
              />
              {options === 0 ? (
                claude.status !== 'asking' || !query.trim() ? (
                  <p class="switcher-empty">{query.trim() ? 'No sessions or settings match.' : 'No other sessions yet.'}</p>
                ) : null
              ) : (
                <ul
                  class="switcher-list"
                  id="switcher-list"
                  role="listbox"
                  tabIndex={-1}
                  aria-label={listed.settingsFrom >= 0 ? 'Sessions and settings' : 'Recently opened sessions'}
                  mix={ref((node) => {
                    list = node
                  })}
                >
                  {listed.options.map((option, index) => [
                    index === listed.settingsFrom && settingsLabel(),
                    index === listed.suggestedFrom && suggestedLabel(),
                    option.kind === 'session' ? (
                      <SessionRow
                        key={`${option.session.sandboxId}/${option.session.id}`}
                        session={option.session}
                        index={index}
                        shortcut={option.sessionIndex}
                        selected={index === selected}
                        onPick={() => pick(option.session)}
                        onHover={() => {
                          if (selected === index) return
                          selected = index
                          handle.update()
                        }}
                      />
                    ) : (
                      <SettingRow
                        key={`setting-${option.setting.href}`}
                        entry={option.setting}
                        index={index}
                        selected={index === selected}
                        onPick={() => pickSetting(option.setting)}
                        onHover={() => {
                          if (selected === index) return
                          selected = index
                          handle.update()
                        }}
                      />
                    ),
                  ])}
                </ul>
              )}
              <ClaudeSearchNote search={claude} query={query} />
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
          <div
            class="quick-switch"
            role="dialog"
            aria-label="Quick switch session"
            mix={ref((node) => {
              cycleBox = node
            })}
          >
            <div class="quick-switch-search" data-selected={cycleIndex === searchPosition && cycleQuery === null ? '' : undefined}>
              <input
                class="switcher-search"
                type="text"
                placeholder="Search sessions…"
                aria-label="Search sessions"
                role="combobox"
                aria-expanded="true"
                aria-controls="quick-switch-list"
                aria-activedescendant={cycle.rows.length > 0 && cycleIndex >= 0 ? `switcher-row-${cycleIndex}` : undefined}
                autocomplete="off"
                spellcheck={false}
                readOnly={cycleQuery === null}
                tabIndex={cycleQuery === null ? -1 : 0}
                value={cycleQuery ?? ''}
                mix={[
                  on('mousedown', () => {
                    if (cycleQuery === null) searchCycle('')
                  }),
                  on('input', (event) => searchCycle(event.currentTarget.value)),
                  on('keydown', (event) => {
                    if (composingText(event)) return
                    if (event.key === 'ArrowDown' || (event.ctrlKey && event.key === 'n')) {
                      event.preventDefault()
                      stepCycle(1)
                    } else if (event.key === 'ArrowUp' || (event.ctrlKey && event.key === 'p')) {
                      event.preventDefault()
                      stepCycle(-1)
                    } else if (event.key === 'Enter') {
                      event.preventDefault()
                      endCycle(true)
                    } else if (event.key === 'Tab') {
                      event.preventDefault()
                    }
                  }),
                ]}
              />
              {cycleQuery === null && <kbd class="switcher-key">{`${altLabel()}${quickSearchShortcut.key}`}</kbd>}
            </div>
            {cycleQuery !== null && cycle.rows.length === 0 && (claude.status !== 'asking' || !cycleQuery.trim()) && (
              <p class="switcher-empty">No sessions match.</p>
            )}
            <ul
              id="quick-switch-list"
              class="switcher-list"
              role="listbox"
              tabIndex={-1}
              aria-label="Recently opened sessions"
              mix={ref((node) => {
                cycleList = node
              })}
            >
              {cycle.rows.map((session, index) => [
                index === cycle.suggestedFrom && suggestedLabel(),
                <SessionRow
                  key={`${session.sandboxId}/${session.id}`}
                  session={session}
                  index={index}
                  shortcut={index}
                  selected={index === cycleIndex}
                  onPick={() => {
                    cycleIndex = index
                    endCycle(true)
                  }}
                  onHover={() => {
                    if (cycleQuery === null || cycleIndex === index) return
                    cycleIndex = index
                    handle.update()
                  }}
                />,
              ])}
            </ul>
            {cycleQuery !== null && <ClaudeSearchNote search={claude} query={cycleQuery} />}
            <p class="quick-switch-hint">
              {cycleQuery === null ? (
                <>
                  Release <kbd>{altLabel().replace('+', '')}</kbd> to open · <kbd>J</kbd> down · <kbd>K</kbd> up · <kbd>/</kbd> search
                </>
              ) : (
                <>
                  <kbd>↵</kbd> open · <kbd>↑</kbd>
                  <kbd>↓</kbd> move · <kbd>esc</kbd> close
                </>
              )}
            </p>
          </div>
        )}
      </>
    )
  }
})
