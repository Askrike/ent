export function renamedSandboxUrl(url: URL, requested: string, sandbox: { id: string; name: string }) {
  if (requested === sandbox.name || requested === sandbox.id) return null
  let prefix = `/sandboxes/${encodeURIComponent(requested)}`
  let rest = url.pathname.startsWith(prefix) ? url.pathname.slice(prefix.length) : ''
  return `/sandboxes/${encodeURIComponent(sandbox.name)}${rest}${url.search}`
}
