const loopbackHosts = new Set(['localhost', '127.0.0.1', '0.0.0.0', '[::1]', '[::]'])

export function localPortLink(href: string, sandboxId: string) {
  if (!sandboxId) return null
  let url: URL
  try {
    url = new URL(href)
  } catch {
    return null
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') return null
  if (!loopbackHosts.has(url.hostname) || !url.port) return null
  let path = url.pathname + url.search + url.hash
  let query = path === '/' ? '' : `?path=${encodeURIComponent(path)}`
  return `/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/ports/${url.port}/open${query}`
}

export function linkWithoutPreviewToken(href: string) {
  let url: URL
  try {
    url = new URL(href)
  } catch {
    return null
  }
  if (!url.searchParams.has('_ent')) return null
  url.searchParams.delete('_ent')
  return url.toString()
}

export type PlainClick = { button: number; metaKey: boolean; ctrlKey: boolean; shiftKey: boolean; altKey: boolean }

export type ClickedLink = { href: string; target: string; download: boolean; documentLoad: boolean }

export function inAppDestination(click: PlainClick, link: ClickedLink, current: string) {
  if (click.button !== 0 || click.metaKey || click.ctrlKey || click.shiftKey || click.altKey) return null
  if (link.target || link.download || link.documentLoad) return null
  let here: URL
  let there: URL
  try {
    here = new URL(current)
    there = new URL(link.href, here)
  } catch {
    return null
  }
  if (there.origin !== here.origin || there.pathname + there.search === here.pathname + here.search) return null
  return there.pathname + there.search + there.hash
}
