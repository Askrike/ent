import { api } from './api.ts'
import { safeNext } from './safe-next.ts'

export async function createGitHubApp(org: string, setupToken?: string) {
  let { action, manifest } = await api<{ action: string; manifest: string }>('/api/v1/integrations/github/manifest', {
    method: 'POST',
    body: { org: org.trim() || undefined, token: setupToken },
  })
  let form = document.createElement('form')
  form.method = 'post'
  form.action = action
  let input = document.createElement('input')
  input.type = 'hidden'
  input.name = 'manifest'
  input.value = manifest
  form.append(input)
  form.setAttribute('data-rmx-document', '')
  document.body.append(form)
  form.submit()
}

export function githubSignInHref(next: string | undefined | null) {
  return `/auth/github?next=${encodeURIComponent(safeNext(next))}`
}
