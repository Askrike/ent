import { get, route } from 'remix/routes'

export const routes = route({
  assets: get('/assets/*path'),
  api: '/api/*path',
  home: get('/'),
  setup: get('/setup'),
  login: get('/login'),
  device: get('/device'),
  sandboxes: get('/sandboxes'),
  sandbox: get('/sandboxes/:sandboxId'),
  templates: get('/templates'),
  sessions: get('/sessions'),
  schedules: get('/schedules'),
  triggers: get('/triggers'),
  trigger: get('/triggers/:triggerId'),
  session: get('/sandboxes/:sandboxId/sessions/:sessionId'),
  manifest: get('/manifest.webmanifest'),
  serviceWorker: get('/sw.js'),
  workers: get('/workers'),
  worker: get('/workers/:workerId'),
  users: get('/users'),
  settings: get('/settings'),
})
