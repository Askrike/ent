import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { Icon } from './icons.tsx'
import { sessionState } from './session-format.ts'
import type { ClaudeSession } from './types.ts'

export type FamilyState = 'waiting' | 'working' | 'unread' | 'idle'

export function familyState(session: ClaudeSession): FamilyState {
  if (session.archived) return 'idle'
  let state = sessionState(session)
  if (state === 'waiting' || state === 'working') return state
  return session.unread ? 'unread' : 'idle'
}

const rank: Record<FamilyState, number> = { waiting: 0, unread: 1, working: 2, idle: 3 }

export function mostUrgent(states: FamilyState[]) {
  return [...states].sort((a, b) => rank[a] - rank[b])[0] ?? 'idle'
}

export function FamilyToggle(handle: Handle<{ states: FamilyState[]; open: boolean; parentTitle: string; onToggle: () => void }>) {
  return () => {
    let { states, open, parentTitle, onToggle } = handle.props
    let count = states.length
    return (
      <button
        type="button"
        class="family-toggle"
        aria-expanded={open ? 'true' : 'false'}
        aria-label={`${open ? 'Hide' : 'Show'} ${count} session${count === 1 ? '' : 's'} started from ${parentTitle}`}
        title={open ? 'Fold the sessions this one started' : `${count} session${count === 1 ? '' : 's'} started from this one`}
        data-state={mostUrgent(states)}
        mix={on('click', onToggle)}
      >
        {open ? <Icon name="chevronDown" size={12} class="family-fold" /> : `+${count}`}
      </button>
    )
  }
}
