import { detectMultipleImportMapSupport, importModule, preloadShim } from 'remix/multiple-import-maps-polyfill'
import { run } from 'remix/component'

import { installPendingNavLinks } from './nav-pending.ts'
import { installQuietTraversals } from './quiet-back.ts'
import { installRouteAnnouncer } from './route-announcer.ts'
import { installRowLinks } from './row-links.ts'
import { replayEarlyClicks } from './early-clicks.ts'
import { universalZone } from './routine-format.ts'
import { followSignOutInOtherTabs, forgetOtherAccounts } from './signed-in-account.ts'

const signedInAccount = document.querySelector<HTMLElement>('.app[data-account]')?.dataset.account
forgetOtherAccounts(signedInAccount)
followSignOutInOtherTabs(signedInAccount)
installQuietTraversals()
installPendingNavLinks()
installRowLinks()
installRouteAnnouncer()

const app = run({
  async loadModule(moduleUrl, exportName) {
    let mod = await importModule(moduleUrl)
    let Component = mod[exportName]
    if (typeof Component !== 'function') {
      throw new Error(`Unknown component: ${moduleUrl}#${exportName}`)
    }
    return Component
  },
  async processClientEntryPreloads(preloads) {
    if (await detectMultipleImportMapSupport()) return preloads
    preloadShim(preloads)
    return []
  },
})

app.addEventListener('error', (event) => {
  console.error('Component error:', event.error)
})

app.ready().then(replayEarlyClicks, replayEarlyClicks)

let navigationApi = (window as { navigation?: EventTarget & { transition: unknown; reload(options: { info: unknown }): unknown } }).navigation
let slowNavigationTimer: ReturnType<typeof setTimeout> | undefined
let navigatingShownAt = 0
const navigatingMinimumMs = 250

function hideNavigating() {
  navigatingShownAt = 0
  document.documentElement.removeAttribute('data-navigating')
}

function settleNavigation() {
  clearTimeout(slowNavigationTimer)
  let shownFor = navigatingShownAt ? performance.now() - navigatingShownAt : Infinity
  if (shownFor < navigatingMinimumMs) slowNavigationTimer = setTimeout(hideNavigating, navigatingMinimumMs - shownFor)
  else hideNavigating()
}

navigationApi?.addEventListener('navigate', () => {
  clearTimeout(slowNavigationTimer)
  if (navigatingShownAt) return
  slowNavigationTimer = setTimeout(() => {
    if (!navigationApi.transition) return
    navigatingShownAt = performance.now()
    document.documentElement.setAttribute('data-navigating', '')
  }, 300)
})
navigationApi?.addEventListener('navigatesuccess', settleNavigation)
navigationApi?.addEventListener('navigateerror', (event) => {
  settleNavigation()
  let error = (event as ErrorEvent).error
  if (!(error instanceof DOMException && error.name === 'AbortError')) navigationApi.reload({ info: 'remix-document-reload' })
})

if ('serviceWorker' in navigator) {
  if (document.documentElement.dataset.serviceWorker === 'on') {
    navigator.serviceWorker.register('/sw.js', { scope: '/' }).catch((error) => console.error('Service worker registration failed', error))
  } else {
    navigator.serviceWorker.getRegistrations().then((registrations) => registrations.forEach((registration) => registration.unregister()))
  }
}

if (import.meta.hot) {
  import.meta.hot.on('server:update', async () => {
    try {
      await app.ready()
      await app.frames.top.reload()
    } catch (error) {
      console.error('Error reloading top frame on server update', error)
    }
  })
}

function saveBrowserTimezone() {
  let app = document.querySelector<HTMLElement>('.app[data-timezone="unset"]')
  if (!app) return
  let browser = Intl.DateTimeFormat().resolvedOptions().timeZone
  if (!browser || universalZone(browser)) return
  app.dataset.timezone = browser
  fetch('/api/v1/me/timezone', {
    method: 'PUT',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ timezone: browser, detected: true }),
  }).catch(() => {})
}

if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', saveBrowserTimezone, { once: true })
} else {
  saveBrowserTimezone()
}
