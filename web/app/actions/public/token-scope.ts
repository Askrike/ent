import type { ApiToken } from './types.ts'

export type TokenReach = 'all' | 'own' | 'chosen'

export function tokenAccessLabel(token: ApiToken) {
  if (token.connector) return 'Connected app'
  let access = token.readOnly ? 'Read-only' : 'Full access'
  if (!token.limited) return `${access}, all sandboxes`
  let sandboxes = token.sandboxes ?? []
  let chosen = sandboxes.filter((sandbox) => !sandbox.created).map((sandbox) => sandbox.name)
  let created = sandboxes.length - chosen.length
  let reach = token.readOnly ? `only ${chosen.join(', ') || 'no sandboxes'}` : chosen.length > 0 ? `${chosen.join(', ')} and sandboxes it creates` : 'only sandboxes it creates'
  if (created > 0) reach += ` (${created} so far)`
  return `${access}, ${reach}`
}

export function tokenReachHint(reach: TokenReach, readOnly: boolean) {
  if (readOnly) {
    switch (reach) {
      case 'own':
        return 'A read-only token can’t create sandboxes, so it would reach none. Pick sandboxes instead.'
      case 'chosen':
        return 'It can read only the sandboxes you pick and their sessions, and change nothing.'
    }
    return 'It can list and read your sandboxes, sessions, templates and routines, and change nothing.'
  }
  switch (reach) {
    case 'own':
      return 'It starts with no sandboxes and reaches only the ones it creates, never your settings, tokens, routines or other sandboxes.'
    case 'chosen':
      return 'It reaches only the sandboxes you pick and the ones it creates, never your settings, tokens, routines or other sandboxes.'
  }
  return 'It can do everything you can.'
}
