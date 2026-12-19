import { navigate, on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { Icon } from './icons.tsx'
import { matchSettings, normalizeQuery, settingsIndex, textMatches, type SettingEntry } from './settings-index.ts'
import type { PageRef } from './types.ts'

export const tabNames: Record<SettingEntry['tab'], string> = {
  general: 'General',
  passwords: 'Password manager',
  apps: 'Apps',
  page: 'Settings',
}

function filterGeneralSections(query: string, matches: SettingEntry[]) {
  let layout = document.querySelector<HTMLElement>('.settings-layout')
  if (!layout) return 0
  let wanted = normalizeQuery(query)
  let named = new Set(matches.filter((entry) => entry.tab === 'general').map((entry) => entry.id))
  let shown = 0
  for (let section of layout.querySelectorAll<HTMLElement>('.settings-section[id]')) {
    let visible = !wanted || named.has(section.id) || textMatches(section.textContent ?? '', wanted)
    section.hidden = !visible
    layout.querySelector<HTMLElement>(`.settings-nav a[href="#${CSS.escape(section.id)}"]`)?.toggleAttribute('hidden', !visible)
    if (visible) shown++
  }
  return shown
}

const clearSearchEvent = 'settings-search-clear'

function firstShownSection() {
  return document.querySelector<HTMLElement>('.settings-layout .settings-section[id]:not([hidden])')
}

export function openSetting(entry: SettingEntry) {
  let [path, hash] = entry.href.split('#')
  if (hash && location.pathname === path) {
    let target = document.getElementById(hash)
    let reveal = () => target?.scrollIntoView({ behavior: 'smooth', block: 'start' })
    if (target?.hidden) {
      window.dispatchEvent(new Event(clearSearchEvent))
      requestAnimationFrame(() => requestAnimationFrame(reveal))
    } else reveal()
    history.replaceState(history.state, '', `${path}#${hash}`)
    return
  }
  if (hash) location.assign(entry.href)
  else navigate(entry.href)
}

export function SettingsSearch(handle: Handle<{ current: string; pages?: PageRef[] }>) {
  let query = ''
  let shownCards = -1
  let input: HTMLInputElement | null = null

  function onGeneral() {
    return handle.props.current === 'general'
  }

  function matches() {
    return matchSettings(settingsIndex(handle.props.pages), query)
  }

  function refilter() {
    if (!onGeneral()) return
    let shown = filterGeneralSections(query, matches())
    if (shown === shownCards) return
    shownCards = shown
    handle.update()
  }

  function setQuery(next: string) {
    query = next
    handle.update()
  }

  function jumpToFirst() {
    if (onGeneral()) {
      let first = firstShownSection()
      if (first && normalizeQuery(query)) {
        first.scrollIntoView({ behavior: 'smooth', block: 'start' })
        return
      }
    }
    let first = matches()[0]
    if (first) openSetting(first)
  }

  handle.queueTask(() => {
    window.addEventListener(clearSearchEvent, () => setQuery(''), { signal: handle.signal })
    document.addEventListener(
      'keydown',
      (event) => {
        let target = event.target as HTMLElement | null
        let typing = target?.matches('input, textarea, select, [contenteditable]')
        if (event.key === '/' && !typing && !event.metaKey && !event.ctrlKey && !event.altKey) {
          event.preventDefault()
          input?.focus()
        }
      },
      { signal: handle.signal },
    )
  })

  return () => {
    handle.queueTask(refilter)
    let wanted = normalizeQuery(query)
    let found = matches()
    let elsewhere = onGeneral() ? found.filter((entry) => entry.tab !== 'general') : found
    let nothing = wanted && elsewhere.length === 0 && (!onGeneral() || shownCards === 0)
    return (
      <div class="settings-search" role="search">
        <label class="filter-search">
          <Icon name="search" size={14} />
          <input
            class="input"
            type="search"
            aria-label="Search settings"
            placeholder="Search settings"
            autocomplete="off"
            autocapitalize="off"
            spellcheck={false}
            value={query}
            mix={[
              ref((node) => (input = node as HTMLInputElement)),
              on('input', (event) => setQuery(event.currentTarget.value)),
              on('keydown', (event) => {
                if (event.key === 'Enter') {
                  event.preventDefault()
                  jumpToFirst()
                } else if (event.key === 'Escape' && query) {
                  event.preventDefault()
                  setQuery('')
                }
              }),
            ]}
          />
        </label>
        {wanted && elsewhere.length > 0 && (
          <nav class="settings-search-results" aria-label={onGeneral() ? 'Also in other settings' : 'Matching settings'}>
            <span class="settings-search-label">{onGeneral() ? 'Also in' : 'Found in'}</span>
            {elsewhere.slice(0, 6).map((entry) => (
              <a
                key={entry.href}
                class="settings-search-result"
                href={entry.href}
                mix={on('click', (event) => {
                  event.preventDefault()
                  openSetting(entry)
                })}
              >
                <Icon name={entry.icon} size={13} />
                {entry.tab === 'general' || entry.tab === 'page' || entry.label === tabNames[entry.tab] ? entry.label : `${tabNames[entry.tab]}: ${entry.label}`}
              </a>
            ))}
          </nav>
        )}
        {nothing && <p class="settings-search-empty">No settings match "{query.trim()}"</p>}
      </div>
    )
  }
}
