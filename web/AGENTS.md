# ent dashboard agent guide

The web dashboard for ent, built with Remix 3 (the `remix` package, not React Router or Remix 2). The Go control plane (`ent server`, the rest of this repository) is the public entrypoint: it serves `/api/*`, `/install.sh` and `/download/*` itself and reverse-proxies every other path here.

## Commands

```sh
pnpm install
pnpm dev
pnpm hmr
pnpm start
pnpm test
pnpm typecheck
```

`pnpm dev` restarts the server on changes, `pnpm hmr` also hot-reloads the browser, `pnpm start` runs in production mode with no build step (this is what `ent server --web-dir web` runs as `node --import remix/node-tsx server.ts`). The dashboard listens on `PORT` (default 44200) and `HOST`.

## Environment

- `ENT_API_URL`: internal URL of the Go API (default `http://127.0.0.1:8080`). Server-side rendering calls it, forwarding the browser's `Cookie` header (the `ent_session` cookie set by the API).
- `ENT_PUBLIC_URL`: public URL of the server, set by `ent server`.
- Browser code calls `/api/...` on the same origin with `credentials: 'same-origin'`.

## Running locally

From the repository root, start the API and point it at the dashboard:

```sh
go run ./cmd/ent server --url http://localhost:8080 --addr 127.0.0.1:8080 --data /tmp/ent-dev --web-upstream http://127.0.0.1:44200
```

Then run `pnpm dev` here and open http://localhost:8080, so cookies, `/api`, the event stream and WebSockets all go through the Go server. Outside production the dashboard also proxies `/api/*` to `ENT_API_URL`, which helps when opening it directly, but WebSockets (terminal, desktop) only work through the Go server.

## Tooling

- Use **pnpm**, never npm or yarn. `pnpm install` downloads the Node 24 runtime declared in `package.json` `devEngines`, and every `pnpm <script>` / `pnpm exec` runs on it.
- Remix docs for the installed version live in `node_modules/remix/INDEX.md` and `node_modules/remix/guides/`. Prefer them over memory or the web.
- Agent skills live in `.agents/skills/` (source of truth): `remix` and `karpathy-guidelines`. They are mirrored to `.claude/skills/`; after editing `.agents/skills`, run `pnpm skills:sync`.
- The `playwright` MCP server (`.mcp.json`) gives agents a browser. After UI changes, open the page, take a screenshot and check the console.

## Conventions

- Never write code comments of any kind: not in TypeScript, TSX, CSS, JSON or shell. Names and structure carry the meaning.
- Remix components are not React: the setup function runs once and returns a render function, local variables hold state, `handle.update()` re-renders, events use `mix={on('click', ...)}`, `handle.queueTask` runs browser-only work after render.
- One hand-written stylesheet, `app/actions/public/app.css`, with CSS variables for the theme. No Tailwind. Icons are SVG paths in `app/actions/public/icons.tsx`, rendered once per document as a `<symbol>` sprite (`IconSprite` in `document.tsx`) and drawn with `<Icon>`, which emits a small `<svg><use>`; stroke styling comes from the `.icon` rule in `app.css`.
- Browser dependencies (xterm.js, noVNC) are served by the Remix asset server; add new ones to `allowPackages` in `app/assets.ts`. Modules that touch the DOM at import time are loaded with dynamic `import()` from the component that needs them.

## Layout

- `server.ts`: Node entry. `hmr.ts`: dev server with hot reload.
- `app/routes.ts`: the URL contract. `app/router.ts`: middleware and controller mapping. `app/assets.ts`: asset server and document assets.
- `app/server-api.ts`: server-side client for the Go API.
- Page responses are `Cache-Control: no-store`, except replies to Remix prefetches (`X-Remix-Prefetch: true`), which the browser may keep privately for five seconds so a hovered link opens without another round trip.
- `app/actions/controller.tsx`: every page action (session checks, initial data, rendering). `app/actions/document.tsx`: document shell and app sidebar.
- `app/actions/public/`: browser-reachable code. One `clientEntry` per page (`sandboxes-view`, `sandbox-view`, `templates-view`, `sessions-view`, `session-view`, `routines-view`, `routine-view`, `workers-view`, `worker-view`, `settings-view`, `logins-view`, `apps-view`, `ext-page-view`, `admin-overview-view`, `users-view`, `user-view`, `audit-view`, `auth-views`), the admin console's shared parts (Admin tabs, daily bar chart, flag list, suspend dialog) in `admin-parts.tsx` with pure helpers in `admin-format.ts`, shared UI in `ui.tsx`, routine editing in `routine-parts.tsx` with pure helpers in `routine-format.ts` and `routine-draft.ts`, the session mailbox and routine transcript cards in `session-mailbox.tsx`, the app catalogue helpers in `app-catalog.ts` and the `connect_app` card in `app-card.tsx`, the Slack card in `slack-card.tsx` with pure helpers in `slack-format.ts`, extension pages (sections of cards, stats, tables, choices, fields and buttons, drawn for Settings tabs, admin tabs and Admin → Users → a person) in `page-sections.tsx` with pure helpers in `page-format.ts`, public extension pages drawn as documents in `public-page-view.tsx`, the live event stream in `live.ts`, toasts in `toast.ts`, terminal and desktop sessions in `terminal-session.ts` and `desktop-session.ts`.
- `app/pwa.ts` and `app/service-worker.js`: the web app manifest and service worker, served at `/manifest.webmanifest` and `/sw.js`. The worker is registered only in production; it caches the app shell and assets and never touches `/api/*`. Icons live in `public/icons/` (PNGs rendered from the SVGs there with `rsvg-convert`).
- `public/`: static files served as-is.

## URLs

The CLI links into these, so keep them stable: `/sandboxes`, `/sandboxes/<id-or-name>?tab=overview|terminal|desktop|ports|memory`, `/templates`, `/sessions`, `/routines`, `/routines/<id-or-name>`, `/sandboxes/<id-or-name>/sessions/<session-id>`, `/workers`, `/workers/<id-or-name>`, `/admin`, `/admin/audit` (also `?actor=&action=&target=&since=`), `/users` (also `?q=&status=&signedUp=&seen=&sort=&order=&page=`), `/users/<user-id>`, `/settings` (also `?github=connected|error&message=`), `/settings/passwords` (`/settings/logins` redirects there), `/settings/apps` (also `?connect=<app-id>&request=<request-id>`, which the Go API redirects to for key-based apps, and `?slack=installed|linked`, where Slack sign-ins return), `/settings/x/<extension>/<page>` and `/admin/x/<extension>/<page>` (pages that server extensions add; the query string is passed on to the extension, so `?ok=topup` from a checkout reaches it), `/pages/<page>` (public documents from extensions, such as terms, privacy and help, readable signed out), `/device?code=XXXX-XXXX`, `/login` (also `?next=` and `?error=`, where `error=suspended` shows the suspension reason), `/setup`. Sign-in itself is `/auth/github?next=<path>`, served by the Go API. `/admin*`, `/workers*` and `/users*` are admin only.
