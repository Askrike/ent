import type { RemixNode } from 'remix/component'
import { createFetchProxy } from 'remix/fetch-proxy'
import { redirect } from 'remix/response/redirect'
import { createController } from 'remix/router'

import { assets, documentAssets } from '../assets.ts'
import { ServerApiError, ServerApiUnreachable, serverApiUrl, createServerApi, type ServerApi } from '../server-api.ts'
import type { AppContext } from '../router.ts'
import { loadServiceWorker, manifest } from '../pwa.ts'
import { routes } from '../routes.ts'
import { AuthFrame, Document, Shell, type Flash, type Section } from './document.tsx'
import { loginErrorFromCookies, loginErrorMessage } from './login-error.ts'
import { errorMessage, mySandboxesPath, mySessionsPath, othersSandboxesPath, othersSessionsPath, sharedSandboxesPath } from './public/api.ts'
import { DeviceApproval, LoginView, SetupView } from './public/auth-views.tsx'
import { FileView } from './public/file-view.tsx'
import { SiteLoginView } from './public/login-view.tsx'
import { LoginsView } from './public/logins-view.tsx'
import { AdminAppsView } from './public/admin-apps-view.tsx'
import { AppsView } from './public/apps-view.tsx'
import { renamedSandboxUrl } from './public/renamed-sandbox.ts'
import { safeNext } from './public/safe-next.ts'
import { newSandboxRoom } from './public/capacity.ts'
import { Icon } from './public/icons.tsx'
import { SandboxView } from './public/sandbox-view.tsx'
import { SandboxesView } from './public/sandboxes-view.tsx'
import { sessionTitle } from './public/session-format.ts'
import { SessionView } from './public/session-view.tsx'
import { SessionsView, sortFromCookies } from './public/sessions-view.tsx'
import { sidebarSnapshot } from './public/shell-parts.tsx'
import { composerSandboxes, rememberedFromCookies } from './public/new-session-dialog.tsx'
import { childrenOf, parentOf } from './public/session-family.ts'
import { SettingsView } from './public/settings-view.tsx'
import { PublicPageView } from './public/public-page-view.tsx'
import { ExtPageView } from './public/ext-page-view.tsx'
import { pageApiPath, withQuery } from './public/page-format.ts'
import { sidebarWidthFromCookies } from './public/sidebar-width.ts'
import { SharedSessionView } from './public/shared-session-view.tsx'
import { TemplatesView } from './public/templates-view.tsx'
import { RoutineView } from './public/routine-view.tsx'
import { routineLabel } from './public/routine-format.ts'
import { RoutinesView } from './public/routines-view.tsx'
import type { ApiToken, AppRequest, AppsList, ClaudeAccount, ClaudeSession, EnvVar, FileLink, Integrations, Message, Repo, Sandbox, SavedLogin, SharedSession, SiteLoginRequest, SlackStatus, Routine, RoutinesHealth, Run, Size, Status, Template, User, Worker, AdminOverview, AdminUserDetail, AdminUserPage, AuditPage, ExtensionPage } from './public/types.ts'
import { UsersView } from './public/users-view.tsx'
import { UserView } from './public/user-view.tsx'
import { AdminOverviewView } from './public/admin-overview-view.tsx'
import { AuditView, auditFiltersFrom, auditQuery } from './public/audit-view.tsx'
import { parseUserFilters, usersApiPath } from './public/admin-format.ts'
import { EveryoneView } from './public/everyone-view.tsx'
import { WorkerView } from './public/worker-view.tsx'
import { WorkersView } from './public/workers-view.tsx'

const isProduction = process.env.NODE_ENV === 'production'
const devApiProxy = createFetchProxy(serverApiUrl)

function documentCacheHeaders(request: Request, status: number): Record<string, string> {
  if (status !== 200 || request.headers.get('X-Remix-Prefetch') !== 'true') return { 'Cache-Control': 'no-store' }
  return { 'Cache-Control': 'private, max-age=5', Vary: 'X-Remix-Frame' }
}

async function renderDocument(context: AppContext, title: string, body: RemixNode, init?: { status?: number; flash?: Flash; signedIn?: boolean }) {
  let documentAssetsValue = await documentAssets()
  let status = init?.status ?? 200
  return context.render(
    <Document assets={documentAssetsValue} title={title} flash={init?.flash} signedIn={init?.signedIn}>
      {body}
    </Document>,
    { status, headers: documentCacheHeaders(context.request, status) },
  )
}

function unreachablePage(context: AppContext, error: unknown) {
  return renderDocument(
    context,
    'Server unreachable',
    <AuthFrame>
      <div class="auth-card">
        <h1>Can’t reach the ent API</h1>
        <p class="auth-sub">The dashboard is running, but the control plane at <code>{serverApiUrl}</code> is not answering.</p>
        <div class="error-text">
          <Icon name="alert" size={14} />
          <span>{errorMessage(error)}</span>
        </div>
        <p class="auth-foot">
          <a class="link" href="">
            Try again
          </a>
        </p>
      </div>
    </AuthFrame>,
    { status: 503 },
  )
}

type Session = { api: ServerApi; status: Status }

function isAdmin(status: Status) {
  return Boolean(status.user?.admin)
}

async function loadStatus(context: AppContext) {
  let api = createServerApi(context.request)
  return { api, status: await api<Status>('/api/v1/status') }
}

async function withAdmin(context: AppContext, handler: (session: Session) => Promise<Response>): Promise<Response> {
  return withSession(context, async (session) => {
    if (!isAdmin(session.status)) return redirect(routes.sessions.href(), 303)
    return handler(session)
  })
}

async function withSession(context: AppContext, handler: (session: Session) => Promise<Response>): Promise<Response> {
  let session: Session
  try {
    session = await loadStatus(context)
    if (session.status.authenticated && !session.status.setupRequired) startInbox(context, session.api)
  } catch (error) {
    return unreachablePage(context, error)
  }
  if (session.status.setupRequired) return redirect(routes.setup.href(), 303)
  let next = context.url.pathname + context.url.search
  let toLogin = redirect(`${routes.login.href()}?next=${encodeURIComponent(next)}`, 303)
  if (!session.status.authenticated) return toLogin
  try {
    return await handler(session)
  } catch (error) {
    if (error instanceof ServerApiError && error.status === 401) return toLogin
    if (error instanceof ServerApiUnreachable) return unreachablePage(context, error)
    if (error instanceof ServerApiError) return serverErrorPage(context, session.status, error)
    throw error
  }
}

const inboxes = new WeakMap<AppContext, Promise<ClaudeSession[] | undefined>>()

function startInbox(context: AppContext, api: ServerApi) {
  let inbox = api<ClaudeSession[]>(mySessionsPath).then(
    (sessions) => sessions ?? [],
    () => undefined,
  )
  inboxes.set(context, inbox)
  return inbox
}

async function page(context: AppContext, status: Status, section: Section | undefined, title: string, body: RemixNode, init?: { status?: number; flash?: Flash }) {
  let sessions = await inboxes.get(context)
  let path = context.url.pathname
  return renderDocument(
    context,
    section === 'admin' && title !== 'Admin' ? `${title} · Admin` : title,
    <Shell
      status={status}
      section={section}
      sessions={sessions && sidebarSnapshot(sessions, path)}
      path={path}
      sidebarWidth={sidebarWidthFromCookies(context.request.headers.get('Cookie'))}
    >
      {body}
    </Shell>,
    { ...init, signedIn: true },
  )
}

function notFound(context: AppContext, status: Status, section: Section, what: string, back: string) {
  return page(
    context,
    status,
    section,
    'Not found',
    <div class="page">
      <div class="empty not-found">
        <span class="empty-code">404</span>
        <h2>{what} not found</h2>
        <p>{what === 'Sandbox' ? 'It may have been deleted, renamed, or the link is wrong.' : 'It may have been deleted, or the link is wrong.'}</p>
        <a class="btn" href={back}>
          <Icon name="chevronLeft" size={14} />
          Back to {section}
        </a>
      </div>
    </div>,
    { status: 404 },
  )
}

function serverErrorPage(context: AppContext, status: Status, error: ServerApiError) {
  let forbidden = error.status === 403
  return page(
    context,
    status,
    undefined,
    forbidden ? 'No access' : 'Something went wrong',
    <div class="page">
      <div class="empty not-found">
        <span class="empty-code">{error.status}</span>
        <h2>{forbidden ? 'You can’t open this page' : 'Could not load this page'}</h2>
        <p>{forbidden ? 'Your account does not have access to it.' : `The server answered: ${error.message || 'an error'}. Try again in a moment.`}</p>
        <a class="btn" href="">
          Try again
        </a>
      </div>
    </div>,
    { status: error.status >= 400 && error.status < 600 ? error.status : 500 },
  )
}

const reposWaitMs = 400

type RepoChip = Pick<Repo, 'fullName' | 'private'>

const lastReposByUser = new Map<string, RepoChip[]>()

async function quickRepos(api: ServerApi, userId: string | undefined) {
  let listed = api<Repo[]>('/api/v1/github/repos')
    .then((repos) => {
      let chips = (repos ?? []).map(({ fullName, private: isPrivate }) => ({ fullName, private: isPrivate }))
      if (userId) lastReposByUser.set(userId, chips)
      return chips
    })
    .catch(() => null)
  let earlier = userId ? (lastReposByUser.get(userId) ?? null) : null
  return Promise.race([listed, new Promise<RepoChip[] | null>((resolve) => setTimeout(() => resolve(earlier), reposWaitMs))])
}

const lastClaudeAccountsByUser = new Map<string, ClaudeAccount[]>()

async function quickClaudeAccounts(api: ServerApi, userId: string | undefined) {
  let listed = api<ClaudeAccount[]>('/api/v1/integrations/claude/accounts')
    .then((accounts) => {
      if (userId && accounts) lastClaudeAccountsByUser.set(userId, accounts)
      return accounts ?? null
    })
    .catch(() => null)
  let earlier = userId ? (lastClaudeAccountsByUser.get(userId) ?? null) : null
  let withoutUsage = () => api<ClaudeAccount[]>('/api/v1/integrations/claude/accounts?usage=0').catch(() => null)
  let fallback = new Promise<void>((resolve) => setTimeout(resolve, reposWaitMs)).then(() => earlier ?? withoutUsage())
  return Promise.race([listed, fallback])
}

async function quickSandboxSessions(api: ServerApi, sandboxId: string) {
  let listed = api<ClaudeSession[]>(`/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/sessions`)
    .then((sessions) => sessions ?? [])
    .catch(() => null)
  return Promise.race([listed, new Promise<null>((resolve) => setTimeout(() => resolve(null), reposWaitMs))])
}

async function softFail<T, F>(request: Promise<T>, fallback: (error: ServerApiError) => F): Promise<T | F> {
  try {
    return await request
  } catch (error) {
    if (error instanceof ServerApiError && error.status !== 401) return fallback(error)
    throw error
  }
}

function sessionsOrUndefined(api: ServerApi, path: string) {
  return softFail(api<ClaudeSession[]>(path).then((sessions) => sessions ?? []), () => undefined)
}

function sessionsOrError(api: ServerApi, path: string): Promise<ClaudeSession[] | Error> {
  return softFail(api<ClaudeSession[]>(path).then((sessions) => sessions ?? []), (error) => error)
}

function unreachableSession(sandbox: Sandbox, sessionId: string): ClaudeSession {
  let now = new Date().toISOString()
  return { id: sessionId, sandboxId: sandbox.id, sandboxName: sandbox.name, title: '', startedAt: now, updatedAt: now, running: false, working: false, size: 0 }
}

function sandboxesOrNull(api: ServerApi) {
  return softFail(api<Sandbox[]>(mySandboxesPath).then((sandboxes) => sandboxes ?? []), () => null)
}

function integrationsOrUndefined(api: ServerApi) {
  return softFail(api<Integrations>('/api/v1/integrations').then((integrations) => integrations ?? undefined), () => undefined)
}

function healthOrNull(api: ServerApi) {
  return softFail(api<RoutinesHealth>('/api/v1/routines/health'), () => null)
}

function userZone(status: Status) {
  return status.user?.timezone || 'UTC'
}

export async function pageNotFound(context: AppContext) {
  let status: Status | undefined
  try {
    status = (await loadStatus(context)).status
  } catch {}
  if (status?.authenticated && !status.setupRequired) {
    return page(
      context,
      status,
      undefined,
      'Page not found',
      <div class="page">
        <div class="empty not-found">
          <span class="empty-code">404</span>
          <h2>Page not found</h2>
          <p>The link may be wrong, or the page has moved.</p>
          <a class="btn" href={routes.sandboxes.href()}>
            <Icon name="chevronLeft" size={14} />
            Back to sandboxes
          </a>
        </div>
      </div>,
      { status: 404 },
    )
  }
  return renderDocument(
    context,
    'Page not found',
    <AuthFrame pages={status?.publicPages}>
      <div class="auth-card">
        <h1>Page not found</h1>
        <p class="auth-sub">The link may be wrong, or the page has moved.</p>
        <a class="btn btn-primary btn-lg" href={routes.login.href()}>
          Sign in
        </a>
      </div>
    </AuthFrame>,
    { status: 404 },
  )
}

const extensionPageBudgetMs = 500

function settleWithin<T>(promise: Promise<T>, ms: number): Promise<{ value: T } | { error: unknown } | null> {
  let timer: ReturnType<typeof setTimeout> | undefined
  let late = new Promise<null>((resolve) => {
    timer = setTimeout(() => resolve(null), ms)
  })
  let outcome = promise.then(
    (value) => ({ value }),
    (error: unknown) => ({ error }),
  )
  return Promise.race([outcome, late]).finally(() => clearTimeout(timer))
}

async function extensionPage(context: AppContext, session: Session, place: 'settings' | 'admin', extension: string, id: string) {
  let { api, status } = session
  let ref = (status.pages ?? []).find((entry) => entry.extension === extension && entry.id === id && entry.place === place)
  let section: Section = place === 'admin' ? 'admin' : 'settings'
  if (!ref) return notFound(context, status, section, 'Page', place === 'admin' ? routes.admin.href() : routes.settings.href())
  let loaded: ExtensionPage | null = null
  let error: string | undefined
  let settled = await settleWithin(api<ExtensionPage>(withQuery(pageApiPath({ extension, id, place }), context.url.search)), extensionPageBudgetMs)
  if (settled && 'error' in settled) {
    let caught = settled.error
    if (caught instanceof ServerApiError && caught.status === 404) return notFound(context, status, section, 'Page', place === 'admin' ? routes.admin.href() : routes.settings.href())
    if (!(caught instanceof ServerApiError) || caught.status === 401) throw caught
    error = caught.message
  } else if (settled) {
    loaded = settled.value
  }
  return page(
    context,
    status,
    section,
    loaded?.title || ref.title,
    <ExtPageView
      place={place}
      extension={extension}
      id={id}
      title={ref.title}
      page={loaded}
      error={error}
      deferred={settled === null}
      pages={status.pages ?? []}
      admin={isAdmin(status)}
      search={context.url.search}
    />,
  )
}

function authPage(context: AppContext, title: string, body: RemixNode) {
  return renderDocument(context, title, <AuthFrame>{body}</AuthFrame>)
}

export default createController(routes, {
  actions: {
    async assets(context) {
      return (await assets.fetch(context.request)) ?? new Response('Not Found', { status: 404 })
    },
    api(context) {
      if (isProduction) return Response.json({ error: 'not found' }, { status: 404 })
      let request = new Request(context.request)
      request.headers.delete('Origin')
      return devApiProxy(request)
    },
    manifest() {
      return new Response(JSON.stringify(manifest), {
        headers: { 'Content-Type': 'application/manifest+json; charset=utf-8', 'Cache-Control': 'no-cache' },
      })
    },
    async serviceWorker() {
      return new Response(await loadServiceWorker(), {
        headers: { 'Content-Type': 'text/javascript; charset=utf-8', 'Cache-Control': 'no-cache', 'Service-Worker-Allowed': '/' },
      })
    },
    home() {
      return redirect(routes.sessions.href(), 302)
    },
    async setup(context) {
      try {
        let { status } = await loadStatus(context)
        if (!status.setupRequired) return redirect(status.authenticated ? routes.sessions.href() : routes.login.href(), 303)
      } catch (error) {
        return unreachablePage(context, error)
      }
      return authPage(context, 'Set up', <SetupView token={context.url.searchParams.get('token') ?? ''} />)
    },
    async login(context) {
      let next = context.url.searchParams.get('next') ?? undefined
      let code = context.url.searchParams.get('error')
      let fromServer = loginErrorFromCookies(context.request.headers.get('Cookie'))
      let error = code ? loginErrorMessage(code, fromServer) : undefined
      let status: Status
      try {
        status = (await loadStatus(context)).status
        if (status.setupRequired) return redirect(routes.setup.href(), 303)
        if (status.authenticated) return redirect(safeNext(next), 303)
      } catch (caught) {
        return unreachablePage(context, caught)
      }
      return renderDocument(context, 'Sign in', <AuthFrame pages={status.publicPages}><LoginView
          next={next}
          error={error}
          suspended={code === 'suspended' && Boolean(fromServer)}
          passwordLogin={status.passwordLogin}
          openSignup={status.signup === 'open'}
          note={status.signInNote}
          links={status.signInLinks}
        /></AuthFrame>)
    },
    async device(context) {
      try {
        let { status } = await loadStatus(context)
        if (!status.authenticated && !status.setupRequired && !status.passwordLogin) {
          return redirect(`/auth/github?next=${encodeURIComponent(context.url.pathname + context.url.search)}`, 303)
        }
      } catch (error) {
        return unreachablePage(context, error)
      }
      return withSession(context, async (session) => authPage(context, 'Approve sign-in', <DeviceApproval login={session.status.user?.login} />))
    },
    sandboxes(context) {
      return withSession(context, async ({ api, status }) => {
        let [sandboxes, shared, workers, sizes, integrations] = await Promise.all([
          api<Sandbox[]>(mySandboxesPath),
          softFail(api<Sandbox[]>(sharedSandboxesPath), () => []),
          api<Worker[]>('/api/v1/nodes'),
          api<Size[]>('/api/v1/sizes'),
          api<Integrations>('/api/v1/integrations'),
        ])
        return page(
          context,
          status,
          'sandboxes',
          'Sandboxes',
          <SandboxesView
            sandboxes={sandboxes ?? []}
            shared={shared ?? []}
            workers={workers ?? []}
            sizes={sizes ?? []}
            customSizes={!status.fixedSizes}
            integrations={integrations}
            baseUrl={status.baseUrl}
            user={status.user}
            now={Date.now()}
          />,
        )
      })
    },
    sandbox(context) {
      return withSession(context, async ({ api, status }) => {
        let sandbox: Sandbox
        let sessions = quickSandboxSessions(api, context.params.sandboxId)
        try {
          sandbox = await api<Sandbox>(`/api/v1/sandboxes/${encodeURIComponent(context.params.sandboxId)}?followRename=1`)
        } catch (error) {
          if (error instanceof ServerApiError && error.status === 404) return notFound(context, status, 'sandboxes', 'Sandbox', routes.sandboxes.href())
          throw error
        }
        let renamed = renamedSandboxUrl(context.url, context.params.sandboxId, sandbox)
        if (renamed) return redirect(renamed, 302)
        let tab = context.url.searchParams.get('tab')
        return page(
          context,
          status,
          'sandboxes',
          sandbox.name,
          <SandboxView
            sandbox={sandbox}
            tab={tab === 'terminal' || tab === 'desktop' || tab === 'ports' || tab === 'memory' ? tab : 'overview'}
            admin={isAdmin(status)}
            now={Date.now()}
            zone={userZone(status)}
            sessions={await sessions}
            tcpHost={status.tcpHost ?? ''}
          />,
        )
      })
    },
    templates(context) {
      return withSession(context, async ({ api, status }) => {
        let templates = (await api<Template[]>('/api/v1/templates')) ?? []
        return page(context, status, 'templates', 'Templates', <TemplatesView templates={templates} currentUserId={status.user?.id ?? ''} admin={isAdmin(status)} now={Date.now()} zone={userZone(status)} />)
      })
    },
    sessions(context) {
      return withSession(context, async ({ api, status }) => {
        let [inbox, sandboxes, shared, integrations, sizes] = await Promise.all([inboxes.get(context), sandboxesOrNull(api), softFail(api<Sandbox[]>(sharedSandboxesPath).then((list) => list ?? []), () => []), integrationsOrUndefined(api), softFail(api<Size[]>('/api/v1/sizes'), () => null)])
        let defaultModel = integrations ? integrations.sessionModel?.model ?? '' : undefined
        let claudeMissing = integrations?.claude ? !integrations.claude.configured : undefined
        let sessions = inbox ?? (await sessionsOrUndefined(api, mySessionsPath))
        let running = sandboxes ? composerSandboxes([...sandboxes, ...shared], 'running') : undefined
        let stopped = sandboxes ? composerSandboxes([...sandboxes, ...shared], 'stopped') : undefined
        return page(
          context,
          status,
          'sessions',
          'Sessions',
          <SessionsView
            sessions={sessions}
            running={running}
            stopped={stopped}
            hasSandboxes={sandboxes ? sandboxes.length > 0 : undefined}
            defaultModel={defaultModel}
            claudeMissing={claudeMissing}
            sizePrices={sizes ? Object.fromEntries(sizes.map((size) => [size.name, size.price ?? ''])) : undefined}
            sort={sortFromCookies(context.request.headers.get('Cookie'))}
            remembered={rememberedFromCookies(context.request.headers.get('Cookie'))}
            now={Date.now()}
            zone={status.user?.timezone || undefined}
          />,
        )
      })
    },
    routines(context) {
      return withSession(context, async ({ api, status }) => {
        let [routines, health] = await Promise.all([api<Routine[]>('/api/v1/routines'), healthOrNull(api)])
        return page(
          context,
          status,
          'routines',
          'Routines',
          <RoutinesView routines={routines ?? []} health={health} zone={userZone(status)} currentUser={status.user?.login ?? ''} now={Date.now()} />,
        )
      })
    },
    routine(context) {
      return withSession(context, async ({ api, status }) => {
        let path = `/api/v1/routines/${encodeURIComponent(context.params.routineId)}`
        let routine: Routine
        try {
          routine = await api<Routine>(path)
        } catch (error) {
          if (error instanceof ServerApiError && error.status === 404) return notFound(context, status, 'routines', 'Routine', routes.routines.href())
          throw error
        }
        let runs = (await api<Run[]>(`/api/v1/routines/${encodeURIComponent(routine.id)}/runs?limit=50`)) ?? []
        return page(
          context,
          status,
          'routines',
          routineLabel(routine),
          <RoutineView routine={routine} runs={runs} zone={userZone(status)} baseUrl={status.baseUrl} now={Date.now()} />,
        )
      })
    },
    session(context) {
      return withSession(context, async ({ api, status }) => {
        let routines = api<Routine[]>('/api/v1/routines').then(
          (list) => list ?? [],
          () => undefined,
        )
        let sandbox: Sandbox
        try {
          sandbox = await api<Sandbox>(`/api/v1/sandboxes/${encodeURIComponent(context.params.sandboxId)}?followRename=1`)
        } catch (error) {
          if (error instanceof ServerApiError && error.status === 404) return notFound(context, status, 'sessions', 'Sandbox', routes.sessions.href())
          throw error
        }
        let renamed = renamedSandboxUrl(context.url, context.params.sandboxId, sandbox)
        if (renamed) return redirect(renamed, 302)
        let sessionsPath = `/api/v1/sandboxes/${encodeURIComponent(sandbox.id)}/sessions`
        let messages = api<Message[]>(`${sessionsPath}/${encodeURIComponent(context.params.sessionId)}/messages`).then(
          (list) => (list ?? []).filter((message) => message.status === 'pending' || message.status === 'delivering'),
          () => undefined,
        )
        let findSession = (sessions: ClaudeSession[]) => sessions.find((candidate) => candidate.id === context.params.sessionId)
        let listing = await sessionsOrError(api, sandbox.state === 'running' ? sessionsPath : `${sessionsPath}?known=1`)
        let session = Array.isArray(listing) ? findSession(listing) : undefined
        let shortId = context.params.sessionId
        let lengthened = !session && Array.isArray(listing) && shortId.length >= 4 ? listing.filter((candidate) => candidate.id.startsWith(shortId)) : []
        if (lengthened.length === 1) return redirect(`/sandboxes/${encodeURIComponent(context.params.sandboxId)}/sessions/${encodeURIComponent(lengthened[0]!.id)}${context.url.search}`, 302)
        if (!session && Array.isArray(listing) && sandbox.state !== 'running') session = unreachableSession(sandbox, context.params.sessionId)
        if (!session && Array.isArray(listing)) {
          let fresh = await sessionsOrError(api, `${sessionsPath}?fresh=1`)
          session = Array.isArray(fresh) ? findSession(fresh) : undefined
          if (!session) return notFound(context, status, 'sessions', 'Session', routes.sessions.href())
        }
        if (!session && listing instanceof ServerApiError && listing.status === 404) return notFound(context, status, 'sessions', 'Session', routes.sessions.href())
        session ??= unreachableSession(sandbox, context.params.sessionId)
        let everyone = (await inboxes.get(context)) ?? []
        let parent = parentOf(session, everyone)
        let relatives = [...(parent ? [parent] : []), ...childrenOf(session, everyone)]
        return page(
          context,
          status,
          'sessions',
          sessionTitle(session).slice(0, 80),
          <SessionView session={session} relatives={relatives} routines={await routines} zone={status.user?.timezone || undefined} sandboxId={sandbox.id} sandboxName={sandbox.name} sandboxState={sandbox.state} access={sandbox.access} owner={sandbox.owner} messages={await messages} />,
        )
      })
    },
    siteLogin(context) {
      return withSession(context, async ({ api, status }) => {
        let request: SiteLoginRequest
        try {
          let sandbox = await api<Sandbox>(`/api/v1/sandboxes/${encodeURIComponent(context.params.sandboxId)}`)
          request = await api<SiteLoginRequest>(`/api/v1/sandboxes/${encodeURIComponent(sandbox.id)}/login-requests/${encodeURIComponent(context.params.requestId)}`)
        } catch (error) {
          if (error instanceof ServerApiError && error.status === 404) return notFound(context, status, 'sandboxes', 'Sign-in request', routes.sandboxes.href())
          throw error
        }
        return page(context, status, 'sandboxes', `Sign in to ${request.site}`, <SiteLoginView request={request} now={Date.now()} />)
      })
    },
    logins(context) {
      return redirect(`${routes.passwords.href()}${context.url.search}`, 301)
    },
    passwords(context) {
      return withSession(context, async ({ api, status }) => {
        let [logins, sandboxes] = await Promise.all([api<SavedLogin[]>('/api/v1/logins'), sandboxesOrNull(api)])
        let admin = Boolean(status.user?.admin ?? true)
        return page(context, status, 'settings', 'Password manager', <LoginsView logins={logins ?? []} sandboxes={sandboxes ?? []} currentUserId={status.user?.id ?? ''} admin={admin} now={Date.now()} pages={status.pages} />)
      })
    },
    apps(context) {
      return withSession(context, async ({ api, status }) => {
        let requestId = context.url.searchParams.get('request') ?? ''
        let [list, requests, slack, sandboxes] = await Promise.all([
          api<AppsList>('/api/v1/apps'),
          requestId ? api<AppRequest[]>('/api/v1/apps/requests').catch(() => []) : Promise.resolve([]),
          api<SlackStatus>('/api/v1/slack').catch(() => null),
          sandboxesOrNull(api),
        ])
        let admin = Boolean(status.user?.admin ?? true)
        return page(
          context,
          status,
          'settings',
          'Apps',
          <AppsView
            list={list}
            admin={admin}
            focus={context.url.searchParams.get('connect') ?? ''}
            request={(requests ?? []).find((request) => request.id === requestId)}
            slack={slack}
            sandboxes={sandboxes ?? []}
            pages={status.pages}
          />,
        )
      })
    },
    settingsPage(context) {
      return withSession(context, (session) => extensionPage(context, session, 'settings', context.params.extension, context.params.page))
    },
    adminPage(context) {
      return withAdmin(context, (session) => extensionPage(context, session, 'admin', context.params.extension, context.params.page))
    },
    async publicPage(context) {
      let api = createServerApi(context.request)
      let status: Status
      try {
        status = await api<Status>('/api/v1/status')
      } catch (error) {
        return unreachablePage(context, error)
      }
      let id = context.params.page
      let ref = (status.publicPages ?? []).find((entry) => entry.id === id)
      if (!ref) return pageNotFound(context)
      let loaded: ExtensionPage | null = null
      let error: string | undefined
      try {
        loaded = await api<ExtensionPage>(withQuery(pageApiPath({ extension: ref.extension, id, place: 'public' }), context.url.search))
      } catch (caught) {
        if (!(caught instanceof ServerApiError)) return unreachablePage(context, caught)
        error = caught.message
      }
      let view = <PublicPageView id={id} title={ref.title} page={loaded} error={error} pages={status.publicPages ?? []} />
      let title = loaded?.title || ref.title
      if (status.authenticated && status.user) return page(context, status, undefined, title, view)
      return renderDocument(context, title, <AuthFrame document current={id} pages={status.publicPages}>{view}</AuthFrame>)
    },
    async share(context) {
      let api = createServerApi(context.request)
      let shared: SharedSession
      let status: Status
      try {
        status = await api<Status>('/api/v1/status')
        shared = await api<SharedSession>(`/api/v1/shared/${encodeURIComponent(context.params.token)}`)
      } catch (error) {
        if (error instanceof ServerApiError && error.status === 401) {
          return redirect(`${routes.login.href()}?next=${encodeURIComponent(context.url.pathname)}`, 303)
        }
        if (error instanceof ServerApiError && error.status === 404) {
          return renderDocument(
            context,
            'Link not found',
            <AuthFrame>
              <div class="auth-card">
                <h1>This link doesn’t work</h1>
                <p class="auth-sub">The session may have been unshared or deleted, or the link is incomplete.</p>
              </div>
            </AuthFrame>,
            { status: 404 },
          )
        }
        return unreachablePage(context, error)
      }
      let title = shared.session?.title || shared.session?.firstPrompt || 'Shared session'
      return renderDocument(
        context,
        title.slice(0, 80),
        <SharedSessionView token={context.params.token} shared={shared} signedIn={Boolean(status.authenticated)} />,
        { signedIn: Boolean(status.authenticated) },
      )
    },
    async file(context) {
      let api = createServerApi(context.request)
      let file: FileLink
      try {
        file = await api<FileLink>(`/api/v1/files/${encodeURIComponent(context.params.token)}`)
      } catch (error) {
        if (error instanceof ServerApiError && (error.status === 404 || error.status === 410)) {
          return renderDocument(
            context,
            error.status === 410 ? 'Link expired' : 'Link not found',
            <AuthFrame>
              <div class="auth-card">
                <h1>{error.status === 410 ? 'This link expired' : 'This link doesn’t work'}</h1>
                <p class="auth-sub">{error.message}</p>
              </div>
            </AuthFrame>,
            { status: error.status },
          )
        }
        return unreachablePage(context, error)
      }
      return renderDocument(
        context,
        file.name.slice(0, 80),
        <AuthFrame>
          <FileView href={context.url.pathname} file={file} />
        </AuthFrame>,
      )
    },
    workers(context) {
      return withAdmin(context, async ({ api, status }) => {
        let workers = await api<Worker[]>('/api/v1/nodes')
        return page(context, status, 'workers', 'Workers', <WorkersView workers={workers ?? []} now={Date.now()} pages={status.pages} />)
      })
    },
    worker(context) {
      return withAdmin(context, async ({ api, status }) => {
        let worker: Worker
        try {
          worker = await api<Worker>(`/api/v1/nodes/${encodeURIComponent(context.params.workerId)}`)
        } catch (error) {
          if (error instanceof ServerApiError && error.status === 404) return notFound(context, status, 'workers', 'Worker', routes.workers.href())
          throw error
        }
        let sandboxes = (await api<Sandbox[]>('/api/v1/sandboxes')) ?? []
        return page(
          context,
          status,
          'workers',
          worker.name,
          <WorkerView worker={worker} sandboxes={sandboxes.filter((sandbox) => sandbox.nodeId === worker.id)} now={Date.now()} zone={userZone(status)} />,
        )
      })
    },
    users(context) {
      return withAdmin(context, async ({ api, status }) => {
        let filters = parseUserFilters(context.url.searchParams)
        let users = (await api<AdminUserPage>(usersApiPath(filters))) ?? { users: [], total: 0, offset: 0, limit: 50 }
        return page(context, status, 'users', 'Users', <UsersView page={users} filters={filters} zone={userZone(status)} now={Date.now()} pages={status.pages} />)
      })
    },
    user(context) {
      return withAdmin(context, async ({ api, status }) => {
        let detail: AdminUserDetail
        try {
          detail = await api<AdminUserDetail>(`/api/v1/admin/users/${encodeURIComponent(context.params.userId)}`)
        } catch (error) {
          if (error instanceof ServerApiError && error.status === 404) return notFound(context, status, 'users', 'User', routes.users.href())
          throw error
        }
        return page(context, status, 'users', detail.login || 'User', <UserView detail={detail} currentUserId={status.user?.id ?? ''} zone={userZone(status)} now={Date.now()} pages={status.pages} />)
      })
    },
    admin(context) {
      return withAdmin(context, async ({ api, status }) => {
        let [overview, workers] = await Promise.all([api<AdminOverview>('/api/v1/admin/overview'), api<Worker[]>('/api/v1/nodes').catch(() => null)])
        return page(context, status, 'admin', 'Admin', <AdminOverviewView overview={overview} room={workers ? newSandboxRoom(workers) : 'room'} now={Date.now()} pages={status.pages} />)
      })
    },
    adminApps(context) {
      return withAdmin(context, async ({ api, status }) => {
        let requestId = context.url.searchParams.get('request') ?? ''
        let [list, requests] = await Promise.all([
          api<AppsList>('/api/v1/admin/apps'),
          requestId ? api<AppRequest[]>('/api/v1/apps/requests').catch(() => []) : Promise.resolve([]),
        ])
        return page(
          context,
          status,
          'admin',
          'Apps',
          <AdminAppsView list={list} focus={context.url.searchParams.get('connect') ?? ''} request={(requests ?? []).find((request) => request.id === requestId)} pages={status.pages} />,
        )
      })
    },
    audit(context) {
      return withAdmin(context, async ({ api, status }) => {
        let filters = auditFiltersFrom(context.url.searchParams)
        let audit = (await api<AuditPage>(`/api/v1/admin/audit?${auditQuery(filters)}`)) ?? { entries: [], actions: [] }
        return page(context, status, 'admin', 'Audit log', <AuditView page={audit} filters={filters} zone={userZone(status)} now={Date.now()} pages={status.pages} />)
      })
    },
    everyone(context) {
      return withAdmin(context, async ({ api, status }) => {
        let [sandboxes, sessions] = await Promise.all([api<Sandbox[]>(othersSandboxesPath), sessionsOrUndefined(api, othersSessionsPath)])
        return page(context, status, 'everyone', 'Everyone else', <EveryoneView sandboxes={sandboxes ?? []} sessions={sessions} now={Date.now()} pages={status.pages} />)
      })
    },
    settings(context) {
      return withSession(context, async ({ api, status }) => {
        let [integrations, env, tokens, me, repos, claudeAccounts] = await Promise.all([
          api<Integrations>('/api/v1/integrations'),
          softFail(api<EnvVar[]>('/api/v1/env').then((list) => list ?? []), () => null),
          softFail(api<ApiToken[]>('/api/v1/tokens').then((list) => list ?? []), () => null),
          api<User>('/api/v1/me').catch(() => status.user),
          quickRepos(api, status.user?.id),
          quickClaudeAccounts(api, status.user?.id),
        ])
        let github = context.url.searchParams.get('github')
        let flash: Flash | undefined =
          github === 'connected'
            ? { tone: 'success', title: 'GitHub connected', detail: 'Sandboxes can now clone and push to the repositories you granted.' }
            : github === 'error'
              ? { tone: 'error', title: 'GitHub connection failed', detail: context.url.searchParams.get('message') ?? undefined }
              : undefined
        return page(
          context,
          status,
          'settings',
          'Settings',
          <SettingsView
            integrations={integrations}
            env={env}
            tokens={tokens}
            baseUrl={status.baseUrl}
            user={me ?? status.user}
            repos={repos}
            claudeAccounts={integrations.claude.configured ? claudeAccounts : null}
            passwordLogin={status.passwordLogin}
            links={status.settingsLinks}
            pages={status.pages}
            now={Date.now()}
          />,
          { flash },
        )
      })
    },
  },
})
