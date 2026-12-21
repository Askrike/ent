import { on } from 'remix/component'
import type { Handle, RemixNode } from 'remix/component'

import { knownSessions } from './all-sessions.ts'
import { timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { plainText } from './markdown.ts'
import { promptSummary, sessionState, sessionTitle } from './session-format.ts'
import { currentSessionSandbox } from './session-images.tsx'
import { matchesThread, type ThreadTarget } from './thread-links.ts'
import type { ClaudeSession } from './types.ts'

const listingTtlMs = 15000
const openDelayMs = 250
const closeDelayMs = 120
const cardMargin = 12
const dockClearance = 140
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

function threadPreview(session: ClaudeSession) {
  if (session.signIn && session.running) return { label: 'Waiting for', text: `you to sign in to ${session.signIn}` }
  if (session.secret && session.running) return { label: 'Waiting for', text: `you to paste ${session.secret}` }
  if (sessionState(session) === 'waiting' && session.waitingFor?.trim()) return { label: 'Waiting for', text: session.waitingFor.trim() }
  let reply = plainText(session.lastMessage ?? '')
  if (reply) return { label: 'Claude', text: reply }
  let prompt = promptSummary(session.lastPrompt ?? session.firstPrompt ?? '').trim()
  return prompt ? { label: 'You', text: prompt } : null
}

export function ThreadLink(handle: Handle<{ target: ThreadTarget; label: RemixNode[] | null }>) {
  let session: ClaudeSession | undefined
  let lookedUp = ''
  let open = false
  let shift = 0
  let above = false
  let timer: ReturnType<typeof setTimeout> | undefined
  let wrap: HTMLElement | null = null

  handle.signal.addEventListener('abort', () => clearTimeout(timer))

  function lookUp(force = false) {
    let { sandbox, sessionId } = handle.props.target
    let key = `${sandbox}/${sessionId}`
    if ((!force && lookedUp === key) || !currentSessionSandbox()) return
    lookedUp = key
    sandboxSessions(sandbox).then((sessions) => {
      if (handle.signal.aborted || lookedUp !== key) return
      let found = sessions.find((candidate) => matchesThread(candidate, sessionId))
      if (!found) return
      session = found
      handle.update()
    })
  }

  function place() {
    let card = wrap?.querySelector<HTMLElement>('.thread-card')
    if (!card) return
    let rect = card.getBoundingClientRect()
    let overflow = rect.right - shift - (document.documentElement.clientWidth - cardMargin)
    let next = overflow > 0 ? -overflow : 0
    let chip = wrap?.getBoundingClientRect()
    let flip = Boolean(chip && rect.bottom > window.innerHeight - dockClearance && chip.top > rect.height + cardMargin)
    if (next !== shift || flip !== above) {
      shift = next
      above = flip
      handle.update()
    }
  }

  function showNow() {
    clearTimeout(timer)
    if (open) return
    lookUp(true)
    open = true
    shift = 0
    above = false
    handle.update()
    handle.queueTask(place)
  }

  function hideNow() {
    clearTimeout(timer)
    open = false
    handle.update()
  }

  function show(event: Event) {
    wrap = event.currentTarget as HTMLElement
    clearTimeout(timer)
    if (!open) timer = setTimeout(showNow, openDelayMs)
  }

  function hide() {
    clearTimeout(timer)
    if (!open) return
    timer = setTimeout(hideNow, closeDelayMs)
  }

  return () => {
    let { target, label } = handle.props
    handle.queueTask(() => lookUp())
    session ??= knownSessions().find((candidate) => matchesThread(candidate, target.sessionId))
    let title = session ? sessionTitle(session) : `Session ${target.sessionId.slice(0, 8)}`
    let state = session && !session.archived ? sessionState(session) : undefined
    let otherSandbox = session && session.sandboxId !== currentSessionSandbox()
    let sandboxName = session?.sandboxName || target.sandbox
    let preview = session ? threadPreview(session) : null
    return (
      <span
        class="thread-link-wrap"
        mix={[
          on('pointerenter', (event) => {
            if (event.pointerType === 'mouse') show(event)
          }),
          on('pointerleave', hide),
        ]}
      >
        <a
          class="thread-link"
          href={target.href}
          data-archived={session?.archived ? '' : undefined}
          mix={[
            on('focus', (event) => {
              wrap = (event.currentTarget as HTMLElement).parentElement
              if (wrap?.querySelector(':focus-visible')) showNow()
            }),
            on('blur', hide),
            on('keydown', (event) => {
              if (event.key === 'Escape' && open) hideNow()
            }),
          ]}
        >
          <Icon name={session?.archived ? 'archive' : 'message'} size={13} class="thread-link-icon" />
          <span class="thread-link-title">{label ?? title}</span>
          {otherSandbox && <span class="thread-link-sandbox">{sandboxName}</span>}
          {(state === 'working' || state === 'waiting') && <span class={`thread-link-dot tone-${state}`} aria-label={stateLabels[state]} />}
        </a>
        {open && session && (
          <span class="thread-card" role="tooltip" data-above={above ? '' : undefined} style={shift ? { transform: `translateX(${shift}px)` } : undefined}>
            <span class="thread-card-title">{title}</span>
            <span class="thread-card-meta">
              <span class={`thread-card-state tone-${session.archived ? 'archived' : state}`}>
                <span class="thread-card-dot" />
                {session.archived ? 'Archived' : state ? stateLabels[state] : ''}
              </span>
              <span class="mono">{sandboxName}</span>
              <span>{timeAgo(session.lastReplyAt || session.updatedAt, Date.now())}</span>
            </span>
            {preview && (
              <span class="thread-card-preview">
                <span class="thread-card-who">{preview.label}</span>
                {preview.text}
              </span>
            )}
          </span>
        )}
      </span>
    )
  }
}
