const sessionPath = /^\/sandboxes\/([^/?#]+)\/sessions\/([^/?#]+)\/?$/

export interface ThreadTarget {
  sandbox: string
  sessionId: string
  href: string
}

export function threadLink(href: string, origin: string): ThreadTarget | null {
  let url: URL
  try {
    url = new URL(href, origin)
  } catch {
    return null
  }
  if (url.origin !== origin) return null
  let match = sessionPath.exec(url.pathname)
  if (!match) return null
  try {
    return { sandbox: decodeURIComponent(match[1]), sessionId: decodeURIComponent(match[2]), href: url.pathname + url.search + url.hash }
  } catch {
    return null
  }
}

export function matchesThread(candidate: { id: string }, sessionId: string) {
  return candidate.id === sessionId || (sessionId.length >= 8 && candidate.id.startsWith(sessionId))
}
