import { sessionState } from './session-format.ts'
import { sessionFamilies, type Family } from './session-family.ts'
import type { ClaudeSession } from './types.ts'

export function isUnread(session: ClaudeSession) {
  return Boolean(session.unread) && sessionState(session) === 'ready'
}

export function familyNeedsInput(family: Family<ClaudeSession>) {
  return [family.root, ...family.members].some((member) => sessionState(member) === 'waiting')
}

export function familyIsUnread(family: Family<ClaudeSession>) {
  return !familyNeedsInput(family) && [family.root, ...family.members].some(isUnread)
}

export function unreadFamilies(sessions: ClaudeSession[]) {
  return sessionFamilies(sessions.filter((session) => !session.archived)).families.filter(familyIsUnread)
}
