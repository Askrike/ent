import type { SiteLoginRequest } from './types.ts'

export function loginPageHref(request: Pick<SiteLoginRequest, 'id' | 'sandboxName' | 'sandboxId'>) {
  return `/sandboxes/${encodeURIComponent(request.sandboxName || request.sandboxId)}/logins/${encodeURIComponent(request.id)}`
}
