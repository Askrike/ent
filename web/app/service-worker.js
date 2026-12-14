const version = 'v3'
const shellCache = `bat-shell-${version}`
const assetCache = `bat-assets-${version}`
const pageCache = `bat-pages-${version}`
const fontCache = `bat-fonts-${version}`
const currentCaches = new Set([shellCache, assetCache, pageCache, fontCache])
const shellUrls = [
  '/favicon.svg',
  '/manifest.webmanifest',
  '/icons/icon.svg',
  '/icons/icon-192.png',
  '/icons/icon-512.png',
  '/icons/apple-touch-icon.png',
]
const maxCachedPages = 40
const maxCachedAssets = 400

const offlinePage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<meta name="color-scheme" content="dark light">
<title>Offline · ent</title>
<style>
:root { color-scheme: light dark; font-family: ui-sans-serif, system-ui, -apple-system, sans-serif; }
body { margin: 0; min-height: 100vh; display: grid; place-items: center; background: Canvas; color: CanvasText; padding: env(safe-area-inset-top) 24px env(safe-area-inset-bottom); text-align: center; }
h1 { font-size: 20px; letter-spacing: -0.02em; margin: 0 0 8px; }
p { margin: 0 0 20px; opacity: 0.7; font-size: 14px; }
button { font: inherit; font-size: 14px; padding: 8px 16px; border-radius: 6px; border: 1px solid currentColor; background: transparent; color: inherit; }
</style>
</head>
<body>
<main>
<h1>You are offline</h1>
<p>ent needs a connection to reach your sandboxes.</p>
<button onclick="location.reload()">Try again</button>
</main>
<script>addEventListener('online', () => location.reload())</script>
</body>
</html>`

self.addEventListener('install', (event) => {
  event.waitUntil(
    caches
      .open(shellCache)
      .then((cache) => cache.addAll(shellUrls))
      .catch(() => {})
      .then(() => self.skipWaiting()),
  )
})

self.addEventListener('activate', (event) => {
  event.waitUntil(
    (async () => {
      for (let key of await caches.keys()) {
        if (key.startsWith('bat-') && !currentCaches.has(key)) await caches.delete(key)
      }
      if (self.registration.navigationPreload) await self.registration.navigationPreload.enable()
      await self.clients.claim()
    })(),
  )
})

self.addEventListener('message', (event) => {
  if (event.data === 'clear-pages') event.waitUntil(caches.delete(pageCache))
})

function isNetworkOnly(url, request) {
  if (url.pathname === '/api' || url.pathname.startsWith('/api/')) return true
  if (url.pathname === '/sw.js') return true
  if (url.pathname.startsWith('/files/')) return true
  return (request.headers.get('Accept') || '').includes('text/event-stream')
}

function isCacheable(response) {
  return response.ok && !response.redirected && (response.type === 'basic' || response.type === 'cors' || response.type === 'default')
}

async function trimCache(cache, limit) {
  let keys = await cache.keys()
  for (let key of keys.slice(0, Math.max(0, keys.length - limit))) await cache.delete(key)
}

async function networkFirstPage(event) {
  try {
    let response = (await event.preloadResponse) || (await fetch(event.request))
    let type = response.headers.get('Content-Type') || ''
    if (isCacheable(response) && type.includes('text/html')) {
      let copy = response.clone()
      event.waitUntil(
        caches.open(pageCache).then(async (cache) => {
          await cache.put(event.request, copy)
          await trimCache(cache, maxCachedPages)
        }),
      )
    }
    return response
  } catch (error) {
    let cached = await caches.match(event.request, { cacheName: pageCache })
    if (cached) return cached
    return new Response(offlinePage, { status: 503, headers: { 'Content-Type': 'text/html; charset=utf-8' } })
  }
}

function isFingerprinted(url) {
  return /\.@[\w-]+\.[a-z]+$/i.test(url.pathname)
}

async function cacheFirst(event, cacheName) {
  let cache = await caches.open(cacheName)
  let cached = await cache.match(event.request)
  if (cached) return cached
  let response = await fetch(event.request)
  if (isCacheable(response)) {
    let copy = response.clone()
    event.waitUntil(cache.put(event.request, copy).then(() => trimCache(cache, maxCachedAssets)))
  }
  return response
}

async function staleWhileRevalidate(event, cacheName, allowOpaque, limit = maxCachedAssets) {
  let cache = await caches.open(cacheName)
  let cached = await cache.match(event.request)
  let network = fetch(event.request).then((response) => {
    if (isCacheable(response) || (allowOpaque && response.type === 'opaque')) {
      let copy = response.clone()
      event.waitUntil(cache.put(event.request, copy).then(() => trimCache(cache, limit)))
    }
    return response
  })
  if (cached) {
    event.waitUntil(network.catch(() => {}))
    return cached
  }
  return network
}

self.addEventListener('fetch', (event) => {
  let request = event.request
  if (request.method !== 'GET') return
  let url = new URL(request.url)

  if (url.origin === self.location.origin) {
    if (isNetworkOnly(url, request)) return
    if (request.mode === 'navigate') {
      event.respondWith(networkFirstPage(event))
      return
    }
    if (url.pathname.startsWith('/assets/')) {
      event.respondWith(isFingerprinted(url) ? cacheFirst(event, assetCache) : staleWhileRevalidate(event, assetCache, false))
      return
    }
    if (shellUrls.includes(url.pathname) || url.pathname.startsWith('/icons/')) {
      event.respondWith(staleWhileRevalidate(event, shellCache, false))
    }
    return
  }

  if (url.hostname === 'fonts.googleapis.com' || url.hostname === 'fonts.gstatic.com') {
    event.respondWith(staleWhileRevalidate(event, fontCache, true))
  }
})

self.addEventListener('push', (event) => {
  let message = {}
  try {
    message = event.data ? event.data.json() : {}
  } catch {
    message = { title: 'ent', body: event.data ? event.data.text() : '' }
  }
  event.waitUntil(
    (async () => {
      let windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true })
      let watching = windows.some((client) => client.focused && message.url && new URL(client.url).pathname === message.url)
      if (watching) return
      await self.registration.showNotification(message.title || 'ent', {
        body: message.body || '',
        tag: message.tag || undefined,
        renotify: Boolean(message.tag),
        icon: '/icons/icon-192.png',
        badge: '/icons/icon-192.png',
        data: { url: message.url || '/sessions' },
      })
    })(),
  )
})

self.addEventListener('notificationclick', (event) => {
  event.notification.close()
  let target = new URL((event.notification.data && event.notification.data.url) || '/sessions', self.location.origin).href
  event.waitUntil(
    (async () => {
      let windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true })
      let open = windows.find((client) => client.url === target) || windows.find((client) => new URL(client.url).origin === self.location.origin)
      if (open) {
        if (open.url !== target && 'navigate' in open) await open.navigate(target)
        return open.focus()
      }
      return self.clients.openWindow(target)
    })(),
  )
})
