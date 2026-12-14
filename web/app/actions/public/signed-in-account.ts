import { disablePush } from './push-notifications.ts'

const accountKey = 'bat-account'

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
