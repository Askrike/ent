import { navigate, on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { composingText } from './shortcuts.ts'
import { Icon } from './icons.tsx'
import { matchSettings, normalizeQuery, settingsIndex, textMatches, type SettingEntry } from './settings-index.ts'
import type { PageRef } from './types.ts'

export const tabNames: Record<SettingEntry['tab'], string> = {
  general: 'General',
  passwords: 'Password manager',
  apps: 'Apps',
  page: 'Settings',
}

function sectionWords(section: HTMLElement) {
  let walker = document.createTreeWalker(section, NodeFilter.SHOW_TEXT)
  let words: string[] = []
  while (walker.nextNode()) words.push(walker.currentNode.nodeValue ?? '')
  return words.join(' ')
}

function filterGeneralSections(query: string, matches: SettingEntry[]) {
  let layout = document.querySelector<HTMLElement>('.settings-layout')
  if (!layout) return 0
  let wanted = normalizeQuery(query)
  let named = new Set(matches.filter((entry) => entry.tab === 'general').map((entry) => entry.id))
  let shown = 0
  for (let section of layout.querySelectorAll<HTMLElement>('.settings-section[id]')) {
    let visible = !wanted || named.has(section.id) || textMatches(sectionWords(section), wanted)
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

function markFound(target: HTMLElement | null) {
  if (!target) return
  target.removeAttribute('data-found')
  target.getBoundingClientRect()
  target.setAttribute('data-found', '')
  if (!target.hasAttribute('tabindex')) target.setAttribute('tabindex', '-1')
  target.focus({ preventScroll: true })
  let done = (event: AnimationEvent) => {
    if (event.target !== target) return
    target.removeAttribute('data-found')
    target.removeEventListener('animationend', done)
  }
  target.addEventListener('animationend', done)
}

export const settingsRevealEvent = 'settings-reveal'

export const settingsFilterEvent = 'settings-filter'

export const settingsTabQueryEvent = 'settings-tab-query'

const tabsFilteredBySearch = ['apps', 'passwords']

function pinSection(target: HTMLElement | null) {
  if (target) window.dispatchEvent(new CustomEvent(settingsRevealEvent, { detail: target.id }))
}

function revealSection(target: HTMLElement | null) {
  pinSection(target)
  target?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  markFound(target)
}

export function openSetting(entry: SettingEntry) {
  let [path, hash] = entry.href.split('#')
  if (hash && location.pathname === path) {
    let target = document.getElementById(hash)
    let reveal = () => revealSection(target)
    if (target?.hidden) {
      window.dispatchEvent(new Event(clearSearchEvent))
      requestAnimationFrame(() => requestAnimationFrame(reveal))
    } else reveal()
    history.replaceState(history.state, '', `${path}#${hash}`)
    return
  }
  navigate(entry.href)
    .then(() => {
      if (location.pathname !== path) return
      if (hash) {
        let target = document.getElementById(hash)
        pinSection(target)
        markFound(target)
        return
      }
      document.querySelector<HTMLElement>('nav[aria-label="Settings pages"] a[aria-current="page"]')?.focus({ preventScroll: true })
    })
    .catch(() => {})
}

export function SettingsSearch(handle: Handle<{ current: string; pages?: PageRef[] }>) {
  let query = ''
  let shownCards = -1
  let filteredQuery = ''
  let input: HTMLInputElement | null = null

  function onGeneral() {
    return handle.props.current === 'general'
  }

  function matches() {
    return matchSettings(settingsIndex(handle.props.pages), query)
  }

  function otherMatches() {
    let current = handle.props.current
    return matches().filter((entry) => entry.tab !== current && entry.href !== current)
  }

  function refilter() {
    if (tabsFilteredBySearch.includes(handle.props.current) && query !== filteredQuery) {
      filteredQuery = query
      window.dispatchEvent(new CustomEvent(settingsTabQueryEvent, { detail: query }))
    }
    if (!onGeneral()) return
    let shown = filterGeneralSections(query, matches())
    if (query !== filteredQuery) {
      filteredQuery = query
      window.dispatchEvent(new Event(settingsFilterEvent))
    }
    if (shown === shownCards) return
    shownCards = shown
    handle.update()
  }

  function setQuery(next: string) {
    query = next
    handle.update()
  }

  function jumpToFirst() {
    if (onGeneral() && normalizeQuery(query)) {
      let best = matches()
        .filter((entry) => entry.tab === 'general')
        .map((entry) => document.getElementById(entry.id))
        .find((section) => section && !section.hidden)
      let target = best ?? firstShownSection()
      if (target) {
        revealSection(target)
        return
      }
    }
    let first = otherMatches()[0]
    if (first) openSetting(first)
  }

  handle.queueTask(() => {
    if (input?.value && !query) setQuery(input.value)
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
    let elsewhere = otherMatches()
    let nothing = wanted && !tabsFilteredBySearch.includes(handle.props.current) && elsewhere.length === 0 && (onGeneral() ? shownCards === 0 : found.length === 0)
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
                if (composingText(event)) return
                if (event.key === 'Enter') {
                  event.preventDefault()
                  if (matchMedia('(pointer: coarse)').matches) event.currentTarget.blur()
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
        {nothing && <p class="settings-search-empty" role="status">No settings match “{query.trim()}”</p>}
      </div>
    )
  }
}
