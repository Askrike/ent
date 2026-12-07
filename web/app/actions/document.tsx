import type { Handle, RemixNode } from 'remix/component'
import { ImportMap } from 'remix/component/server'

import type { documentAssets } from '../assets.ts'
import { Logo, Icon, type IconName } from './public/icons.tsx'
import { SessionMenu, Toaster } from './public/shell-parts.tsx'
import type { Status } from './public/types.ts'

export type DocumentAssets = Awaited<ReturnType<typeof documentAssets>>

export interface Flash {
  tone: 'success' | 'error'
  title: string
  detail?: string
}

export function Document(handle: Handle<{ assets: DocumentAssets; title?: string; children?: RemixNode; flash?: Flash }>) {
  return () => {
    let { assets, title, children, flash } = handle.props
    let { href, importMap, preloads } = assets.scriptEntry
    return (
      <html lang="en">
        <head>
          <meta charSet="utf-8" />
          <meta name="viewport" content="width=device-width, initial-scale=1" />
          <meta name="color-scheme" content="dark light" />
          <meta name="theme-color" content="#0a0c10" />
          <link rel="icon" type="image/svg+xml" href="/favicon.svg" />
          <title>{title ? `${title} · båt` : 'båt'}</title>
          <link rel="preconnect" href="https://fonts.googleapis.com" />
          <link rel="preconnect" href="https://fonts.gstatic.com" crossOrigin="anonymous" />
          <link
            rel="stylesheet"
            href="https://fonts.googleapis.com/css2?family=Inter:wght@400;500;600;700&family=JetBrains+Mono:wght@400;500;600&display=swap"
          />
          <link rel="stylesheet" href={assets.xtermStylesheetHref} />
          <link rel="stylesheet" href={assets.stylesheetHref} />
          <ImportMap value={importMap} />
          {preloads.map((preloadHref) => (
            <link key={preloadHref} rel="modulepreload" href={preloadHref} />
          ))}
          <script type="module" src={href}></script>
        </head>
        <body>
          {children}
          <Toaster flash={flash} />
        </body>
      </html>
    )
  }
}

export type Section = 'sandboxes' | 'workers' | 'settings'

const navItems: { section: Section; href: string; label: string; icon: IconName }[] = [
  { section: 'sandboxes', href: '/sandboxes', label: 'Sandboxes', icon: 'sandbox' },
  { section: 'workers', href: '/workers', label: 'Workers', icon: 'server' },
  { section: 'settings', href: '/settings', label: 'Settings', icon: 'settings' },
]

export function Shell(handle: Handle<{ status: Status; section?: Section; children?: RemixNode }>) {
  return () => {
    let { status, section, children } = handle.props
    return (
      <div class="app">
        <aside class="sidebar">
          <a class="brand" href="/sandboxes" aria-label="båt home">
            <Logo size={28} />
            <span class="brand-name">
              båt<span>.dev</span>
            </span>
          </a>
          <nav class="nav" aria-label="Main">
            <div class="nav-label">Workspace</div>
            {navItems.map((item) => (
              <a
                key={item.section}
                class="nav-link"
                href={item.href}
                aria-current={item.section === section ? 'page' : undefined}
                data-rmx-prefetch="intent"
              >
                <Icon name={item.icon} />
                {item.label}
              </a>
            ))}
          </nav>
          <div class="sidebar-footer">
            <SessionMenu />
            <div class="sidebar-meta">
              <span class="mono">{status.version || 'dev'}</span>
              <a href="https://github.com/anforsm/bat.dev" target="_blank" rel="noopener">
                <Icon name="book" size={13} />
                Docs
              </a>
            </div>
          </div>
        </aside>
        <main class="main">{children}</main>
      </div>
    )
  }
}
