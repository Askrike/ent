import { api, holdRequestsWhileLeaving } from './api.ts'
import { closeLiveEvents } from './live.ts'
import { disablePush } from './push-notifications.ts'
import { leaveDocument } from './quiet-back.ts'

const accountKey = 'ent-account'
const signedOutKey = 'ent-signed-out'

function stored(storage: Storage) {
  try {
    return storage.getItem(accountKey)
  } catch {
    return null
  }
}

function remember(storage: Storage, userId: string) {
  try {
    storage.setItem(accountKey, userId)
  } catch {}
}

function forgetPages() {
  navigator.serviceWorker?.controller?.postMessage('clear-pages')
}

async function unsubscribeThisDevice() {
  try {
    let subscription = await navigator.serviceWorker?.getRegistration().then((registration) => registration?.pushManager?.getSubscription())
    await subscription?.unsubscribe()
  } catch {}
}

export function forgetOtherAccounts(userId: string | undefined) {
  if (!userId) return
  let thisTab = stored(sessionStorage)
  if (thisTab && thisTab !== userId) {
    try {
      sessionStorage.clear()
    } catch {}
  }
  let thisDevice = stored(localStorage)
  if (thisDevice && thisDevice !== userId) {
    forgetPages()
    unsubscribeThisDevice()
  }
  remember(sessionStorage, userId)
  remember(localStorage, userId)
}

export async function forgetThisAccount() {
  await Promise.race([disablePush().catch(() => {}), new Promise((resolve) => setTimeout(resolve, 3000))])
  try {
    sessionStorage.clear()
    localStorage.removeItem(accountKey)
  } catch {}
  forgetPages()
}

export const signOutBody = 'You will need to sign in with GitHub again to use the dashboard on this device, and it stops getting notifications.'

export function stopTalkingToTheServer() {
  holdRequestsWhileLeaving()
  closeLiveEvents()
}

export async function signOutThisDevice() {
  await forgetThisAccount()
  stopTalkingToTheServer()
  try {
    await api('/api/v1/auth/logout', { method: 'POST' })
  } catch {}
  tellOtherTabsSignedOut()
  leaveDocument('/login')
}

export function tellOtherTabsSignedOut() {
  try {
    localStorage.setItem(signedOutKey, String(Date.now()))
  } catch {}
}

export function followSignOutInOtherTabs(userId: string | undefined) {
  if (!userId) return
  window.addEventListener('storage', (event) => {
    if (event.key !== signedOutKey || !event.newValue) return
    stopTalkingToTheServer()
    leaveDocument(`/login?next=${encodeURIComponent(location.pathname + location.search)}`)
  })
}
