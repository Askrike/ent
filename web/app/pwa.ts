import { readFile } from 'node:fs/promises'

export const themeColors = { light: '#ffffff', dark: '#0a0a0a' }

export const manifest = {
  id: '/sessions',
  name: 'Ent',
  short_name: 'Ent',
  description: 'Self-hosted cloud sandboxes for coding agents.',
  start_url: '/sessions',
  scope: '/',
  display: 'standalone',
  orientation: 'any',
  background_color: themeColors.light,
  theme_color: themeColors.light,
  user_preferences: {
    color_scheme_dark: { background_color: themeColors.dark, theme_color: themeColors.dark },
  },
  icons: [
    { src: '/icons/icon-192.png', sizes: '192x192', type: 'image/png', purpose: 'any' },
    { src: '/icons/icon-512.png', sizes: '512x512', type: 'image/png', purpose: 'any' },
    { src: '/icons/icon-maskable-512.png', sizes: '512x512', type: 'image/png', purpose: 'maskable' },
    { src: '/icons/icon.svg', sizes: 'any', type: 'image/svg+xml', purpose: 'any' },
  ],
  shortcuts: [
    { name: 'Sessions', url: '/sessions' },
    { name: 'Sandboxes', url: '/sandboxes' },
  ],
}

let serviceWorkerSource: Promise<string> | undefined

export function loadServiceWorker() {
  serviceWorkerSource ??= readFile(new URL('./service-worker.js', import.meta.url), 'utf8')
  return serviceWorkerSource
}
