import type { Handle, RemixNode } from 'remix/component'

import { Icon } from './icons.tsx'
import { sessionState, sessionTitle } from './session-format.ts'
import { currentSessionSandbox } from './session-images.tsx'
import { matchesThread, type ThreadTarget } from './thread-links.ts'
import type { ClaudeSession } from './types.ts'

const listingTtlMs = 15000
const listings = new Map<string, { at: number; sessions: Promise<ClaudeSession[]> }>()

function sandboxSessions(sandbox: string) {
  let cached = listings.get(sandbox)
  if (cached && Date.now() - cached.at < listingTtlMs) return cached.sessions
  let sessions = fetch(`/api/v1/sandboxes/${encodeURIComponent(sandbox)}/sessions`, { credentials: 'same-origin', headers: { Accept: 'application/json' } })
    .then((response) => (response.ok ? response.json() : []))
    .then((data: unknown) => (Array.isArray(data) ? (data as ClaudeSession[]) : []))
    .catch(() => [])
  listings.set(sandbox, { at: Date.now(), sessions })
  return sessions
}

const stateLabels = { working: 'Working', waiting: 'Needs input', ready: 'Ready' }

export function ThreadLink(handle: Handle<{ target: ThreadTarget; label: RemixNode[] | null }>) {
  let session: ClaudeSession | undefined
  let lookedUp = ''

  function lookUp() {
    let { sandbox, sessionId } = handle.props.target
    let key = `${sandbox}/${sessionId}`
    if (lookedUp === key || !currentSessionSandbox()) return
    lookedUp = key
    sandboxSessions(sandbox).then((sessions) => {
      if (handle.signal.aborted || lookedUp !== key) return
      session = sessions.find((candidate) => matchesThread(candidate, sessionId))
      if (session) handle.update()
    })
  }

  return () => {
    let { target, label } = handle.props
    handle.queueTask(lookUp)
    let title = session ? sessionTitle(session) : `Session ${target.sessionId.slice(0, 8)}`
    let state = session && !session.archived ? sessionState(session) : undefined
    let otherSandbox = session && session.sandboxId !== currentSessionSandbox()
    let status = session?.archived ? 'Archived' : state ? stateLabels[state] : ''
    return (
      <a
        class="thread-link"
        href={target.href}
        data-archived={session?.archived ? '' : undefined}
        title={[title, session?.sandboxName || target.sandbox, status].filter(Boolean).join(' · ')}
      >
        <Icon name={session?.archived ? 'archive' : 'message'} size={13} class="thread-link-icon" />
        <span class="thread-link-title">{label ?? title}</span>
        {otherSandbox && <span class="thread-link-sandbox">{session?.sandboxName || target.sandbox}</span>}
        {(state === 'working' || state === 'waiting') && <span class={`thread-link-dot tone-${state}`} aria-label={stateLabels[state]} />}
      </a>
    )
  }
}
