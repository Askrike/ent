const sameOrigin = 'http://same-origin.invalid'

export function safeNext(next: string | undefined | null) {
  if (!next || !next.startsWith('/')) return '/sessions'
  let url: URL
  try {
    url = new URL(next, sameOrigin)
  } catch {
    return '/sessions'
  }
  if (url.origin !== sameOrigin || url.pathname.startsWith('//')) return '/sessions'
  return url.pathname + url.search + url.hash
}
