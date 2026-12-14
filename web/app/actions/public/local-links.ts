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
  let tokenParams = ['_ent', '_bat'].filter((name) => url.searchParams.has(name))
  if (tokenParams.length === 0) return null
  for (let name of tokenParams) url.searchParams.delete(name)
  return url.toString()
}
