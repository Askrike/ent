const sameOrigin = 'http://same-origin.invalid'

export function safeNext(next: string | undefined | null) {
  if (!next || !next.startsWith('/')) return '/sandboxes'
  let url: URL
  try {
    url = new URL(next, sameOrigin)
  } catch {
    return '/sandboxes'
  }
  if (url.origin !== sameOrigin || url.pathname.startsWith('//')) return '/sandboxes'
  return url.pathname + url.search + url.hash
}
