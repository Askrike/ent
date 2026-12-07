import * as http from 'node:http'
import type { AddressInfo } from 'node:net'

import * as assert from 'remix/assert'
import { after, before, describe, it } from 'remix/test'

let fakeApi = {
  status: { version: 'test', setupRequired: false, authenticated: true, baseUrl: 'http://localhost', previewDomain: 'localhost' },
  cookies: [] as string[],
}

let sandbox = {
  id: 'sb1',
  name: 'salty-sloop',
  nodeId: 'n1',
  nodeName: 'hetzner-ax102',
  state: 'running',
  size: 'medium',
  cpus: 4,
  memoryMB: 8192,
  diskGB: 50,
  repos: ['acme/api'],
  ports: [],
  createdAt: new Date().toISOString(),
  updatedAt: new Date().toISOString(),
  startedAt: new Date().toISOString(),
}

let session = {
  id: 'cs1',
  sandboxId: 'sb1',
  sandboxName: 'salty-sloop',
  title: 'Fix the flaky reconnect test',
  cwd: '/home/user/acme-api',
  startedAt: new Date().toISOString(),
  updatedAt: new Date().toISOString(),
  running: true,
  working: true,
  size: 1024,
}

let apiServer = http.createServer((request, response) => {
  fakeApi.cookies.push(request.headers.cookie ?? '')
  let body: unknown = { error: 'not found' }
  let status = 200
  if (request.url === '/api/v1/status') body = fakeApi.status
  else if (request.url === '/api/v1/sandboxes') body = [sandbox]
  else if (request.url === '/api/v1/sandboxes/salty-sloop' || request.url === '/api/v1/sandboxes/sb1') body = sandbox
  else if (request.url === '/api/v1/sessions' || request.url === '/api/v1/sandboxes/sb1/sessions') body = [session]
  else if (request.url === '/api/v1/nodes') body = []
  else if (request.url === '/api/v1/sizes') body = [{ name: 'medium', cpus: 4, memoryMB: 8192, diskGB: 50 }]
  else if (request.url === '/api/v1/integrations') body = { github: { configured: false, installed: false }, claude: { configured: false }, git: { name: '', email: '' } }
  else status = 404
  response.writeHead(status, { 'Content-Type': 'application/json' })
  response.end(JSON.stringify(body))
})

let router: typeof import('../router.ts').router

before(async () => {
  await new Promise<void>((resolve) => apiServer.listen(0, '127.0.0.1', resolve))
  process.env.BAT_API_URL = `http://127.0.0.1:${(apiServer.address() as AddressInfo).port}`
  router = (await import('../router.ts')).router
})

after(async () => {
  await new Promise((resolve) => apiServer.close(resolve))
})

function get(path: string, headers?: Record<string, string>) {
  return router.fetch(new Request(new URL(path, 'http://localhost'), { headers }))
}

describe('dashboard routes', () => {
  it('redirects the root to the sandboxes page', async () => {
    let response = await get('/')
    assert.equal(response.status, 302)
    assert.equal(response.headers.get('Location'), '/sandboxes')
  })

  it('renders the sandboxes page with data from the API and forwards the session cookie', async () => {
    fakeApi.cookies = []
    let response = await get('/sandboxes', { Cookie: 'bat_session=abc' })
    assert.equal(response.status, 200)
    assert.match(response.headers.get('Content-Type') ?? '', /text\/html/)
    let html = await response.text()
    assert.match(html, /salty-sloop/)
    assert.match(html, /hetzner-ax102/)
    assert.ok(fakeApi.cookies.every((cookie) => cookie === 'bat_session=abc'))
  })

  it('sends signed-out visitors to the login page and keeps where they were going', async () => {
    fakeApi.status = { ...fakeApi.status, authenticated: false }
    let response = await get('/sandboxes/salty-sloop?tab=terminal')
    assert.equal(response.status, 303)
    assert.equal(response.headers.get('Location'), '/login?next=%2Fsandboxes%2Fsalty-sloop%3Ftab%3Dterminal')
    let login = await get('/login')
    assert.equal(login.status, 200)
    assert.match(await login.text(), /Sign in to båt/)
    fakeApi.status = { ...fakeApi.status, authenticated: true }
  })

  it('sends a fresh server to setup', async () => {
    fakeApi.status = { ...fakeApi.status, setupRequired: true, authenticated: false }
    let response = await get('/workers')
    assert.equal(response.status, 303)
    assert.equal(response.headers.get('Location'), '/setup')
    let setup = await get('/setup')
    assert.equal(setup.status, 200)
    assert.match(await setup.text(), /Welcome aboard/)
    fakeApi.status = { ...fakeApi.status, setupRequired: false, authenticated: true }
  })

  it('shows a not found page for unknown sandboxes', async () => {
    let response = await get('/sandboxes/nope')
    assert.equal(response.status, 404)
    assert.match(await response.text(), /Sandbox not found/)
  })

  it('serves the browser entry and stylesheet', async () => {
    let script = await get('/assets/app/actions/public/entry.ts')
    assert.equal(script.status, 200)
    assert.match(script.headers.get('Content-Type') ?? '', /javascript/)
    let stylesheet = await get('/assets/app/actions/public/app.css')
    assert.equal(stylesheet.status, 200)
  })

  it('lists Claude sessions across sandboxes', async () => {
    let response = await get('/sessions')
    assert.equal(response.status, 200)
    let html = await response.text()
    assert.match(html, /Fix the flaky reconnect test/)
    assert.match(html, /href="\/sandboxes\/salty-sloop\/sessions\/cs1"/)
  })

  it('renders a session transcript page and 404s unknown sessions', async () => {
    let response = await get('/sandboxes/salty-sloop/sessions/cs1')
    assert.equal(response.status, 200)
    assert.match(await response.text(), /Fix the flaky reconnect test/)
    let missing = await get('/sandboxes/salty-sloop/sessions/nope')
    assert.equal(missing.status, 404)
    assert.match(await missing.text(), /Session not found/)
  })

  it('serves the web app manifest and service worker with the right content types', async () => {
    let manifest = await get('/manifest.webmanifest')
    assert.equal(manifest.status, 200)
    assert.match(manifest.headers.get('Content-Type') ?? '', /application\/manifest\+json/)
    let body = (await manifest.json()) as { start_url: string; display: string; icons: { sizes: string; purpose: string }[] }
    assert.equal(body.start_url, '/sessions')
    assert.equal(body.display, 'standalone')
    assert.ok(body.icons.some((icon) => icon.purpose === 'maskable' && icon.sizes === '512x512'))
    let worker = await get('/sw.js')
    assert.equal(worker.status, 200)
    assert.match(worker.headers.get('Content-Type') ?? '', /javascript/)
    assert.equal(worker.headers.get('Cache-Control'), 'no-cache')
    let icon = await get('/icons/icon-192.png')
    assert.equal(icon.status, 200)
    assert.match(icon.headers.get('Content-Type') ?? '', /image\/png/)
  })

  it('links the manifest and lets content extend under the notch', async () => {
    let html = await (await get('/sessions')).text()
    assert.match(html, /rel="manifest"/)
    assert.match(html, /viewport-fit=cover/)
    assert.match(html, /apple-touch-icon/)
  })
})
