import { clientEntry, on, ref } from 'remix/component'
import type { Handle, RemixNode } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { Icon } from './icons.tsx'
import { parseInline, parseMarkdown, type Block, type Inline } from './markdown.ts'
import { EventLog, prettyToolInput, shortenPath, sessionState, sessionTitle, toolLabel, toolSummary } from './session-format.ts'
import { SessionStatus, pollWhileVisible } from './session-parts.tsx'
import { sessionEventsUrl, streamSessionEvents, type StreamState } from './session-stream.ts'
import { toast } from './toast.ts'
import type { ClaudeSession, SessionEvent } from './types.ts'
import { CopyButton, Spinner } from './ui.tsx'

const maxRenderedOutput = 20_000
const bottomSlack = 96

export const SessionView = clientEntry(
  import.meta.url,
  function SessionView(handle: Handle<{ session: ClaudeSession; sandboxId: string; sandboxName: string }>) {
    let session = handle.props.session
    let log = new EventLog()
    let expanded = new Set<string>()
    let streamState: StreamState = 'connecting'
    let stuck = true
    let unseen = 0
    let renderQueued = false
    let connection: AbortController | null = null
    let connectedTo = ''

    function isAtBottom() {
      return window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - bottomSlack
    }

    function scrollToBottom(behavior: ScrollBehavior = 'auto') {
      window.scrollTo({ top: document.documentElement.scrollHeight, behavior })
    }

    function scheduleRender() {
      if (renderQueued) return
      renderQueued = true
      requestAnimationFrame(() => {
        renderQueued = false
        handle.update()
        if (stuck) handle.queueTask(() => scrollToBottom())
      })
    }

    function connect() {
      connection?.abort()
      connection = new AbortController()
      let signal = connection.signal
      let { sandboxId } = handle.props
      let sessionId = session.id
      connectedTo = `${sandboxId}/${sessionId}`
      log = new EventLog()
      expanded = new Set()
      unseen = 0
      stuck = true
      streamSessionEvents(
        sessionEventsUrl(sandboxId, sessionId),
        {
          onEvent(event) {
            if (!log.add(event)) return
            if (!stuck && event.kind !== 'tool_result') unseen++
            scheduleRender()
          },
          onState(next) {
            streamState = next
            scheduleRender()
          },
        },
        signal,
      )
      pollWhileVisible(
        5000,
        async (pollSignal) => {
          let sessions = await api<ClaudeSession[]>(`/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/sessions`, { signal: pollSignal })
          let fresh = (sessions ?? []).find((candidate) => candidate.id === sessionId)
          if (!fresh || signal.aborted) return
          session = fresh
          scheduleRender()
        },
        signal,
      )
    }

    handle.signal.addEventListener('abort', () => connection?.abort())

    handle.queueTask(() => {
      window.addEventListener(
        'scroll',
        () => {
          let next = isAtBottom()
          if (next === stuck) return
          stuck = next
          if (stuck) unseen = 0
          handle.update()
        },
        { signal: handle.signal, passive: true },
      )
      connect()
    })

    function toggle(id: string) {
      if (expanded.has(id)) expanded.delete(id)
      else expanded.add(id)
      handle.update()
    }

    return () => {
      let { sandboxId, sandboxName } = handle.props
      if (handle.props.session.id !== session.id) session = handle.props.session
      if (connectedTo && connectedTo !== `${sandboxId}/${session.id}`) handle.queueTask(connect)
      let state = sessionState(session)
      let events = log.events.filter((event) => !log.isPairedResult(event))
      let sandboxHref = `/sandboxes/${encodeURIComponent(sandboxName || sandboxId)}`

      return (
        <div class="page transcript-page">
          <header class="transcript-header">
            <nav class="breadcrumb" aria-label="Breadcrumb">
              <a href="/sessions">Sessions</a>
              <Icon name="chevronRight" size={13} />
              <a class="mono" href={sandboxHref}>
                {sandboxName || sandboxId}
              </a>
            </nav>
            <h1 class="transcript-title">{sessionTitle(session)}</h1>
            <div class="transcript-meta">
              <SessionStatus session={session} />
              {session.cwd && (
                <span class="session-meta-item mono truncate">
                  <Icon name="folder" size={12} />
                  {shortenPath(session.cwd)}
                </span>
              )}
              {session.model && <span class="session-meta-item mono hide-sm">{session.model}</span>}
              <span class="spacer" />
              <span class="live" data-state={streamState === 'live' ? 'live' : 'connecting'} title="Transcript stream">
                <span class="live-dot" />
                {streamState === 'live' ? 'Live' : streamState === 'connecting' ? 'Connecting…' : 'Reconnecting…'}
              </span>
            </div>
          </header>

          <div class="transcript" role="log" aria-live="polite" aria-busy={state === 'working' ? 'true' : 'false'}>
            {events.length === 0 && streamState !== 'live' ? (
              <div class="transcript-loading">
                <Spinner />
                Loading transcript…
              </div>
            ) : events.length === 0 ? (
              <div class="transcript-notice">No messages yet.</div>
            ) : (
              events.map((event) => (
                <TranscriptEvent
                  key={event.id}
                  event={event}
                  result={event.toolUseId && event.kind === 'tool_use' ? log.results.get(event.toolUseId) : undefined}
                  open={expanded.has(event.id)}
                  working={state === 'working'}
                  onToggle={() => toggle(event.id)}
                />
              ))
            )}
            {state === 'working' && (
              <div class="transcript-working" role="status">
                <span class="working-dots" aria-hidden="true">
                  <span />
                  <span />
                  <span />
                </span>
                Claude is working…
              </div>
            )}
          </div>

          <div class="transcript-dock">
            {!stuck && events.length > 0 && (
              <button
                type="button"
                class="jump-latest"
                mix={on('click', () => {
                  stuck = true
                  unseen = 0
                  scrollToBottom('smooth')
                  handle.update()
                })}
              >
                <Icon name="arrowDown" size={14} />
                {unseen > 0 ? `${unseen} new` : 'Jump to latest'}
              </button>
            )}
            {session.running ? (
              <Composer
                sandboxId={sandboxId}
                sessionId={session.id}
                working={state === 'working'}
                onSent={() => {
                  session = { ...session, working: true }
                  stuck = true
                  scheduleRender()
                }}
              />
            ) : (
              <div class="transcript-ended">This session has ended.</div>
            )}
          </div>
        </div>
      )
    }
  },
)

function eventTime(event: SessionEvent) {
  let time = Date.parse(event.time)
  return Number.isNaN(time) ? undefined : new Date(time).toLocaleString()
}

function TranscriptEvent(
  handle: Handle<{ event: SessionEvent; result?: SessionEvent; open: boolean; working: boolean; onToggle: () => void }>,
) {
  let blocks: Block[] | null = null
  let parsedText: string | undefined

  return () => {
    let { event, result, open, working, onToggle } = handle.props
    if (event.kind === 'user') {
      return (
        <div class="msg-user" title={eventTime(event)}>
          <div class="msg-user-bubble">{event.text}</div>
        </div>
      )
    }
    if (event.kind === 'assistant') {
      if (!event.text?.trim()) return null
      if (parsedText !== event.text) {
        parsedText = event.text
        blocks = parseMarkdown(event.text)
      }
      return (
        <div class="msg-assistant md" title={eventTime(event)}>
          <Markdown blocks={blocks ?? []} />
        </div>
      )
    }
    if (event.kind === 'notice') {
      return <div class="transcript-notice">{event.text}</div>
    }
    if (event.kind === 'tool_use') {
      let failed = result?.isError === true
      let status = failed ? 'error' : result ? 'done' : working ? 'running' : 'idle'
      let summary = toolSummary(event.input)
      return (
        <div class="tool" data-status={status} data-open={open ? '' : undefined}>
          <button type="button" class="tool-head" aria-expanded={open ? 'true' : 'false'} mix={on('click', onToggle)}>
            <Icon name="chevronRight" size={13} class="tool-chevron" />
            <span class="tool-name">{toolLabel(event.tool)}</span>
            <span class="tool-summary">{summary}</span>
            <span class="tool-status">
              {status === 'error' ? (
                <Icon name="alert" size={13} />
              ) : status === 'done' ? (
                <Icon name="check" size={13} />
              ) : status === 'running' ? (
                <Spinner size={12} />
              ) : null}
            </span>
          </button>
          {open && (
            <div class="tool-body">
              {event.input && <ToolOutput label="Input" text={prettyToolInput(event.input)} />}
              {result ? (
                <ToolOutput label={failed ? 'Error' : 'Output'} text={result.text ?? ''} error={failed} truncated={result.truncated} />
              ) : (
                <div class="tool-pending">{working ? 'Waiting for output…' : 'No output recorded.'}</div>
              )}
            </div>
          )}
        </div>
      )
    }
    let failed = event.isError === true
    return (
      <div class="tool" data-status={failed ? 'error' : 'done'} data-open={open ? '' : undefined}>
        <button type="button" class="tool-head" aria-expanded={open ? 'true' : 'false'} mix={on('click', onToggle)}>
          <Icon name="chevronRight" size={13} class="tool-chevron" />
          <span class="tool-name">{failed ? 'Error' : 'Result'}</span>
          <span class="tool-summary">{toolSummary(event.text)}</span>
          <span class="tool-status">{failed ? <Icon name="alert" size={13} /> : <Icon name="check" size={13} />}</span>
        </button>
        {open && (
          <div class="tool-body">
            <ToolOutput label={failed ? 'Error' : 'Output'} text={event.text ?? ''} error={failed} truncated={event.truncated} />
          </div>
        )}
      </div>
    )
  }
}

function ToolOutput(handle: Handle<{ label: string; text: string; error?: boolean; truncated?: boolean }>) {
  return () => {
    let { label, text, error, truncated } = handle.props
    let clipped = text.length > maxRenderedOutput
    let shown = clipped ? `${text.slice(0, maxRenderedOutput)}\n…` : text
    return (
      <div class={error ? 'tool-output error' : 'tool-output'}>
        <div class="tool-output-label">
          {label}
          {(truncated || clipped) && <span class="faint"> · truncated</span>}
        </div>
        <pre>{shown || ' '}</pre>
      </div>
    )
  }
}

function renderInline(nodes: Inline[]): RemixNode[] {
  return nodes.map((node, index) => {
    if (node.kind === 'text') return node.text
    if (node.kind === 'code') return <code key={index}>{node.text}</code>
    if (node.kind === 'strong') return <strong key={index}>{renderInline(node.children)}</strong>
    if (node.kind === 'em') return <em key={index}>{renderInline(node.children)}</em>
    return (
      <a key={index} class="link" href={node.href} target="_blank" rel="noopener noreferrer">
        {renderInline(node.children)}
      </a>
    )
  })
}

function inline(text: string) {
  return renderInline(parseInline(text))
}

function Markdown(handle: Handle<{ blocks: Block[] }>) {
  return () => (
    <>
      {handle.props.blocks.map((block, index) => {
        if (block.kind === 'paragraph') return <p key={index}>{inline(block.text)}</p>
        if (block.kind === 'heading') return block.level <= 2 ? <h3 key={index}>{inline(block.text)}</h3> : <h4 key={index}>{inline(block.text)}</h4>
        if (block.kind === 'rule') return <hr key={index} />
        if (block.kind === 'quote') return <blockquote key={index}>{inline(block.text)}</blockquote>
        if (block.kind === 'table') {
          return (
            <pre key={index} class="md-table">
              {block.text}
            </pre>
          )
        }
        if (block.kind === 'code') {
          return (
            <div key={index} class="md-code">
              {block.lang && <span class="md-code-lang">{block.lang}</span>}
              <pre>
                <code>{block.code}</code>
              </pre>
              <CopyButton value={block.code} />
            </div>
          )
        }
        let items = block.items.map((item, itemIndex) => (
          <li key={itemIndex} style={item.depth ? { marginLeft: `${item.depth * 18}px` } : undefined}>
            {inline(item.text)}
          </li>
        ))
        return block.ordered ? (
          <ol key={index} start={block.start}>
            {items}
          </ol>
        ) : (
          <ul key={index}>{items}</ul>
        )
      })}
    </>
  )
}

function Composer(handle: Handle<{ sandboxId: string; sessionId: string; working: boolean; onSent: () => void }>) {
  let text = ''
  let sending = false
  let field: HTMLTextAreaElement | null = null

  function resize() {
    if (!field) return
    field.style.height = 'auto'
    field.style.height = `${Math.min(field.scrollHeight, 180)}px`
  }

  async function send() {
    let prompt = text.trim()
    if (!prompt || sending) return
    sending = true
    handle.update()
    try {
      await api(
        `/api/v1/sandboxes/${encodeURIComponent(handle.props.sandboxId)}/sessions/${encodeURIComponent(handle.props.sessionId)}/input`,
        { method: 'POST', body: { text: prompt } },
      )
      text = ''
      if (field) field.value = ''
      resize()
      handle.props.onSent()
    } catch (error) {
      toast.error('Could not send prompt', errorMessage(error))
    }
    sending = false
    handle.update()
  }

  return () => (
    <form
      class="composer"
      mix={on('submit', (event) => {
        event.preventDefault()
        send()
      })}
    >
      <textarea
        class="composer-input"
        rows={1}
        placeholder={handle.props.working ? 'Queue a message for Claude…' : 'Message Claude…'}
        aria-label="Message Claude"
        enterkeyhint="send"
        mix={[
          ref((node) => {
            field = node
          }),
          on('input', (event) => {
            text = event.currentTarget.value
            resize()
            handle.update()
          }),
          on('keydown', (event) => {
            if (event.key !== 'Enter' || event.shiftKey || event.isComposing) return
            if (window.matchMedia('(pointer: coarse)').matches) return
            event.preventDefault()
            send()
          }),
        ]}
      />
      <button type="submit" class="composer-send" aria-label="Send" disabled={sending || !text.trim()}>
        {sending ? <Spinner size={15} /> : <Icon name="arrowUp" size={16} />}
      </button>
    </form>
  )
}
