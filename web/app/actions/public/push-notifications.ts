import { api } from './api.ts'

export type PushSupport = { supported: true } | { supported: false; reason: string }

export function pushSupport(): PushSupport {
  if (!('serviceWorker' in navigator) || document.documentElement.dataset.serviceWorker !== 'on') {
    return { supported: false, reason: 'Notifications need the installed web app, which this server only offers over HTTPS in production.' }
  }
  if (!('PushManager' in window) || !('Notification' in window)) {
    let ios = /iPhone|iPad|iPod/.test(navigator.userAgent)
    return {
      supported: false,
      reason: ios ? 'On iPhone and iPad, add ent to your Home Screen first (Share → Add to Home Screen), then open it from there.' : 'This browser cannot receive push notifications.',
    }
  }
  return { supported: true }
}

async function registration() {
  return navigator.serviceWorker.ready
}

export async function currentSubscription() {
  if (!pushSupport().supported) return null
  let existing = await navigator.serviceWorker.getRegistration()
  if (!existing) return null
  return existing.pushManager.getSubscription()
}

function applicationServerKey(base64url: string) {
  let base64 = base64url.replace(/-/g, '+').replace(/_/g, '/')
  let raw = atob(base64 + '='.repeat((4 - (base64.length % 4)) % 4))
  return Uint8Array.from(raw, (c) => c.charCodeAt(0))
}

export async function enablePush() {
  let permission = await Notification.requestPermission()
  if (permission !== 'granted') {
    throw new Error(permission === 'denied' ? 'Notifications are blocked for this site. Allow them in your browser settings and try again.' : 'Notifications were not allowed.')
  }
  let { publicKey } = await api<{ publicKey: string }>('/api/v1/push/key')
  let reg = await registration()
  let existing = await reg.pushManager.getSubscription()
  if (existing && !sameKey(existing, publicKey)) await existing.unsubscribe()
  let subscription = (existing && sameKey(existing, publicKey) ? existing : null) ?? (await subscribe(reg, publicKey))
  await api('/api/v1/push/subscriptions', { method: 'POST', body: subscription.toJSON() })
  return subscription
}

async function subscribe(reg: ServiceWorkerRegistration, publicKey: string) {
  try {
    return await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: applicationServerKey(publicKey) })
  } catch (caught) {
    if (caught instanceof DOMException && caught.name === 'NotAllowedError') {
      throw new Error('This browser window cannot receive push notifications. Private and incognito windows never can; try a normal window.')
    }
    throw caught
  }
}

function sameKey(subscription: PushSubscription, publicKey: string) {
  let key = subscription.options.applicationServerKey
  if (!key) return false
  let current = btoa(String.fromCharCode(...new Uint8Array(key))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
  return current === publicKey
}

export async function disablePush() {
  let subscription = await currentSubscription()
  if (!subscription) return
  await api('/api/v1/push/subscriptions', { method: 'DELETE', body: { endpoint: subscription.endpoint } })
  await subscription.unsubscribe()
}

export async function testPush() {
  let subscription = await currentSubscription()
  if (!subscription) throw new Error('This device is not subscribed.')
  await api('/api/v1/push/test', { method: 'POST', body: { endpoint: subscription.endpoint } })
}
