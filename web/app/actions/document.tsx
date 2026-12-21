import { unsafeHTML } from 'remix/component'
import type { Handle, RemixNode } from 'remix/component'
import { ImportMap } from 'remix/component/server'

import type { documentAssets } from '../assets.ts'
import { Avatar, Wordmark, EntMarkShapes, Icon, IconSprite, type IconName } from './public/icons.tsx'
import { SessionSwitcher } from './public/session-switcher.tsx'
import { InboxBadge, NavMore, inboxEntries, NewSessionButton, SessionMenu, SidebarResizer, WorkingSessions } from './public/shell-parts.tsx'
import { Toaster } from './public/toaster.tsx'
import { defaultSidebarWidth } from './public/sidebar-width.ts'
import { holdEarlyClicksScript } from './public/early-clicks.ts'
import { PublicPageLinks } from './public/public-page-view.tsx'
import type { ClaudeSession, PageRef, Status } from './public/types.ts'

export type DocumentAssets = Awaited<ReturnType<typeof documentAssets>>

export interface Flash {
  tone: 'success' | 'error'
  title: string
  detail?: string
}

export function Document(handle: Handle<{ assets: DocumentAssets; title?: string; children?: RemixNode; flash?: Flash; signedIn?: boolean }>) {
  return () => {
    let { assets, title, children, flash, signedIn } = handle.props
    let { href, importMap, preloads } = assets.scriptEntry
    return (
      <html lang="en" data-service-worker={assets.serviceWorker ? 'on' : 'off'}>
        <head>
          <meta charSet="utf-8" />
          <meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover, interactive-widget=resizes-content" />
          <meta name="description" content="ent gives coding agents their own cloud sandboxes: start, watch and steer Claude sessions from any device." />
          <meta name="color-scheme" content="dark light" />
          <meta name="theme-color" content="#ffffff" media="(prefers-color-scheme: light)" />
          <meta name="theme-color" content="#151517" media="(prefers-color-scheme: dark)" />
          <link rel="icon" type="image/svg+xml" href="/favicon.svg" />
          <link rel="manifest" href="/manifest.webmanifest" />
          <link rel="apple-touch-icon" href="/icons/apple-touch-icon.png" />
          <meta name="mobile-web-app-capable" content="yes" />
          <meta name="apple-mobile-web-app-capable" content="yes" />
          <meta name="apple-mobile-web-app-title" content="ent" />
          <meta name="apple-mobile-web-app-status-bar-style" content="default" />
          <title>{title ? `${title} · ent` : 'ent'}</title>
          <link rel="preload" href="/fonts/Geist-Variable.woff2" as="font" type="font/woff2" crossOrigin="anonymous" />
          <link rel="stylesheet" href={assets.xtermStylesheetHref} />
          <link rel="stylesheet" href={assets.stylesheetHref} />
          <link rel="expect" href="#content-end" {...renderBlocking} />
          <script innerHTML={unsafeHTML(holdEarlyClicksScript)} />
          <ImportMap value={importMap} />
          {preloads.map((preloadHref) => (
            <link key={preloadHref} rel="modulepreload" href={preloadHref} />
          ))}
          <script type="module" src={href}></script>
        </head>
        <body>
          <IconSprite />
          {children}
          <span id="content-end" hidden />
          <Toaster flash={flash} announceSignInRequests={Boolean(signedIn)} />
        </body>
      </html>
    )
  }
}

const renderBlocking: Record<string, string> = { blocking: 'render' }

export type Section = 'sandboxes' | 'templates' | 'sessions' | 'routines' | 'admin' | 'workers' | 'users' | 'everyone' | 'settings'

const navItems: { section: Section; href: string; label: string; icon: IconName; tab?: boolean; admin?: boolean }[] = [
  { section: 'sessions', href: '/sessions', label: 'Sessions', icon: 'message', tab: true },
  { section: 'sandboxes', href: '/sandboxes', label: 'Sandboxes', icon: 'sandbox', tab: true },
  { section: 'routines', href: '/routines', label: 'Routines', icon: 'repeat', tab: true },
  { section: 'templates', href: '/templates', label: 'Templates', icon: 'template', tab: true },
  { section: 'admin', href: '/admin', label: 'Admin', icon: 'shield', admin: true },
  { section: 'settings', href: '/settings', label: 'Settings', icon: 'settings' },
]

const adminSections: Section[] = ['admin', 'workers', 'users', 'everyone']

function navSection(section: Section | undefined) {
  return section && adminSections.includes(section) ? 'admin' : section
}

function UserBadge(handle: Handle<{ login: string; avatarUrl?: string; admin: boolean }>) {
  return () => {
    let { login, avatarUrl, admin } = handle.props
    return (
      <a class="sidebar-user" href="/settings" title={`Signed in as ${login}`}>
        <Avatar login={login} avatarUrl={avatarUrl} size={22} />
        <span class="sidebar-user-login">{login}</span>
        {admin && <span class="badge">Admin</span>}
      </a>
    )
  }
}

const docsUrl = 'https://github.com/Askrike/ent'

export function Shell(
  handle: Handle<{ status: Status; section?: Section; sessions?: ClaudeSession[]; path?: string; sidebarWidth?: number; children?: RemixNode }>,
) {
  return () => {
    let { status, section, sessions, path = '', sidebarWidth = defaultSidebarWidth, children } = handle.props
    let current = navSection(section)
    let items = navItems.filter((item) => !item.admin || status.user?.admin)
    let updates = status.user?.admin ? status.updatesNeeded ?? 0 : 0
    let updatesLabel = `${updates} ${updates === 1 ? 'part of ent needs' : 'parts of ent need'} updating`
    return (
      <div
        class="app"
        data-timezone={status.user ? status.user.timezone || 'unset' : undefined}
        data-account={status.user?.id}
        style={{ '--sidebar-width': `${sidebarWidth}px` }}
      >
        <a class="skip-link" href="#content">
          Skip to content
        </a>
        <aside class="sidebar">
          <a class="brand" href="/sessions" aria-label="ent home">
            <Wordmark size={17} />
          </a>
          <nav class="nav" aria-label="Main">
            {items.map((item) => {
              let link = (
                <a
                  key={item.section}
                  class={item.tab ? 'nav-link' : 'nav-link nav-extra'}
                  href={item.href}
                  aria-current={item.section === current ? 'page' : undefined}
                  data-rmx-prefetch="intent"
                >
                  <Icon name={item.icon} />
                  {item.label}
                  {item.section === 'sessions' && <InboxBadge initial={sessions ? inboxEntries(sessions, path).attention : 0} />}
                  {item.section === 'admin' && updates > 0 && (
                    <span class="nav-badge warn" title={updatesLabel}>
                      <Icon name="download" size={11} />
                      <span aria-hidden="true">{updates}</span>
                      <span class="sr-only">{updatesLabel}</span>
                    </span>
                  )}
                </a>
              )
              if (item.section !== 'sessions') return link
              return (
                <div key={item.section} class="nav-row">
                  {link}
                  <NewSessionButton placement="nav" />
                </div>
              )
            })}
            <NavMore
              items={[
                ...items
                  .filter((item) => !item.tab)
                  .map((item) => ({
                    href: item.href,
                    label: item.label,
                    icon: item.icon,
                    current: item.section === current,
                    ...(item.section === 'admin' && updates > 0 ? { badge: updates, badgeLabel: updatesLabel } : {}),
                  })),
                { href: docsUrl, label: 'Docs', icon: 'book', current: false, external: true },
                ...(status.publicPages ?? []).map((ref) => ({ href: ref.path || `/pages/${ref.id}`, label: ref.title, icon: 'fileText' as IconName, current: path === ref.path })),
              ]}
            />
          </nav>
          <NewSessionButton placement="bar" />
          <WorkingSessions sessions={sessions} path={path} />
          <div class="sidebar-footer">
            <a class="nav-link" href={docsUrl} target="_blank" rel="noopener">
              <Icon name="book" />
              Docs
              <Icon name="external" size={12} class="nav-trail" />
            </a>
            <PublicPageLinks pages={status.publicPages} current={path.startsWith('/pages/') ? path.slice('/pages/'.length) : undefined} class="public-links sidebar-pages" />
            {status.user && <UserBadge login={status.user.login || 'admin'} avatarUrl={status.user.avatarUrl} admin={status.user.admin} />}
            <SessionMenu version={status.version || 'dev'} />
          </div>
          <SidebarResizer width={sidebarWidth} />
        </aside>
        <SessionSwitcher pages={status.pages} />
        <main class="main" id="content" tabIndex={-1}>
          {children}
        </main>
      </div>
    )
  }
}

const forestClearing = { from: 800, to: 960 }

const forestRows = Array.from({ length: 4 }, (_, index) => {
  let base = 120 + index * 40 + index * index * 4
  let height = 22 + index * 14
  let width = height * 0.5
  let x = -((index * 71) % 120)
  let silhouette = `M${x} ${base}`
  let peaks = ''
  for (let tree = 0; x < 1460; tree++) {
    let rise = height * (0.72 + ((tree * 37 + index * 11) % 10) / 24)
    let gap = 4 + ((tree * 29 + index * 7) % 6) * 9 + index * 6
    let inClearing = index >= 2 && x + width > forestClearing.from && x < forestClearing.to
    let half = (width / 2).toFixed(1)
    if (inClearing) {
      silhouette += ` h${width.toFixed(1)}`
    } else {
      silhouette += ` l${half} ${(-rise).toFixed(1)} l${half} ${rise.toFixed(1)}`
      peaks += ` M${x.toFixed(1)} ${base} l${half} ${(-rise).toFixed(1)} l${half} ${rise.toFixed(1)}`
    }
    silhouette += ` h${gap}`
    x += width + gap
  }
  return { silhouette: `${silhouette} V300 H-200 Z`, peaks, opacity: 0.35 + index * 0.17 }
})

export function AuthFrame(handle: Handle<{ children?: RemixNode; pages?: PageRef[]; current?: string; document?: boolean }>) {
  return () => (
    <div class={handle.props.document ? 'auth-page auth-page-doc' : 'auth-page'}>
      <a class="skip-link" href="#content">
        Skip to content
      </a>
      <header class="auth-top">
        <a class="auth-brand" href="/sessions" aria-label="ent home">
          <Wordmark size={17} />
        </a>
        <span class="auth-top-actions">
          <a class="btn btn-ghost btn-sm" href="https://github.com/Askrike/ent" target="_blank" rel="noopener">
            Docs
          </a>
          {handle.props.document && (
            <a class="btn btn-secondary btn-sm" href="/login">
              Sign in
            </a>
          )}
        </span>
      </header>
      <main class={handle.props.document ? 'auth-main auth-main-doc' : 'auth-main'} id="content" tabIndex={-1}>
        {handle.props.children}
      </main>
      {!handle.props.document && <PublicPageLinks pages={handle.props.pages} current={handle.props.current} class="public-links auth-links" />}
      <svg class="forest" viewBox="0 0 1440 260" preserveAspectRatio="xMidYMax slice" aria-hidden="true">
        {forestRows.map((row, index) => (
          <g key={row.peaks}>
            {index === 3 && <g class="forest-ent" transform="translate(864 204) scale(1.3)">
                <EntMarkShapes />
              </g>}
            <path class="forest-ground" d={row.silhouette} />
            <path class="forest-trees" d={row.peaks} style={{ opacity: String(row.opacity) }} />
          </g>
        ))}
      </svg>
    </div>
  )
}
