import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { ApiError, api, errorMessage } from './api.ts'
import { timeAgo, timeUntil } from './format.ts'
import { Icon } from './icons.tsx'
import { subscribe } from './live.ts'
import {
  formatInstant,
  formatWhen,
  messageSender,
  messageStateText,
  parseRoutineId,
  parseToolInput,
  routineHref,
  routineToolKind,
  sentBesideTerminal,
  suggestionPlace,
  suggestionWhen,
  troubledMessages,
  userZone,
  waitingMessages,
  type ScheduleInput,
  type SuggestInput,
} from './routine-format.ts'
import { cancelMessage, resendMessage, sendMessage, type SessionTarget } from './session-input.ts'
import { toast } from './toast.ts'
import type { Message, Routine, SessionEvent } from './types.ts'
import { Spinner } from './ui.tsx'

const dismissedKey = 'bat-dismissed-messages'

function readDismissed() {
  try {
    return new Set<string>(JSON.parse(sessionStorage.getItem(dismissedKey) ?? '[]'))
  } catch {
    return new Set<string>()
  }
}

function writeDismissed(ids: Set<string>) {
  try {
    sessionStorage.setItem(dismissedKey, JSON.stringify([...ids].slice(-200)))
  } catch {}
}

const sourceLabels: Record<string, string> = {
  dashboard: 'dashboard',
  api: 'API',
  cli: 'CLI',
  slack: 'Slack',
  routine: 'routine',
}

export function MessageQueue(handle: Handle<{ messages: Message[]; target: SessionTarget; onChange: (message: Message) => void }>) {
  let busy = new Set<string>()
  let dismissed = new Set<string>()
  let now = Date.now()

  handle.queueTask(() => {
    dismissed = readDismissed()
    let timer = setInterval(() => {
      now = Date.now()
      handle.update()
    }, 30_000)
    handle.signal.addEventListener('abort', () => clearInterval(timer))
    handle.update()
  })

  async function act(message: Message, work: () => Promise<Message | undefined | void>, failure: string) {
    busy.add(message.id)
    handle.update()
    try {
      let changed = await work()
      if (changed) handle.props.onChange(changed)
    } catch (caught) {
      toast.error(failure, errorMessage(caught))
    }
    busy.delete(message.id)
    handle.update()
  }

  function cancel(message: Message) {
    act(
      message,
      async () => {
        await cancelMessage(handle.props.target, message.id)
        return { ...message, status: 'cancelled' }
      },
      'Could not cancel the message',
    )
  }

  function sendNow(message: Message) {
    act(
      message,
      async () => {
        await cancelMessage(handle.props.target, message.id)
        handle.props.onChange({ ...message, status: 'cancelled' })
        return sendMessage(handle.props.target, message.text, 'interrupt')
      },
      'Could not send it now',
    )
  }

  function sendAgain(message: Message) {
    act(
      message,
      async () => {
        let sent = await resendMessage(handle.props.target, message.id)
        dismissed.add(message.id)
        writeDismissed(dismissed)
        return sent
      },
      'Could not send it again',
    )
  }

  function dismiss(message: Message) {
    dismissed.add(message.id)
    writeDismissed(dismissed)
    handle.update()
  }

  return () => {
    let { messages } = handle.props
    let waiting = waitingMessages(messages)
    let troubled = troubledMessages(messages).filter((message) => !dismissed.has(message.id))
    if (waiting.length === 0 && troubled.length === 0) return null
    return (
      <section class="mailbox" aria-label="Queued for this session">
        {waiting.length > 0 && (
          <div class="mailbox-head">
            <span class="mailbox-title">Queued for this session</span>
            <span class="hint hide-sm">sent one at a time, after the current turn</span>
          </div>
        )}
        <ol class="mailbox-list">
          {waiting.map((message, index) => (
            <li key={message.id} class="mailbox-item" data-status={message.status}>
              <span class="mailbox-index">{index + 1}</span>
              <div class="mailbox-body">
                <div class="mailbox-text">
                  {message.kind === 'routine' && <Icon name="clock" size={13} />}
                  {message.text}
                </div>
                <div class="mailbox-meta">
                  {messageSender(message)}
                  {sourceLabels[message.source] && message.kind === 'person' && ` · ${sourceLabels[message.source]}`}
                  {` · ${timeAgo(message.createdAt, now)} · `}
                  {message.status === 'delivering' && <Spinner size={10} />}
                  {sentBesideTerminal(message) ? 'sent beside the terminal' : messageStateText(message)}
                </div>
              </div>
              <div class="mailbox-actions">
                {busy.has(message.id) ? (
                  <Spinner size={13} />
                ) : (
                  message.status === 'pending' && (
                    <>
                      {message.mode !== 'interrupt' && (
                        <button type="button" class="btn btn-sm" title="Interrupt Claude and send this now" mix={on('click', () => sendNow(message))}>
                          Send now
                        </button>
                      )}
                      <button type="button" class="btn btn-sm btn-danger" mix={on('click', () => cancel(message))}>
                        Cancel
                      </button>
                    </>
                  )
                )}
              </div>
            </li>
          ))}
          {troubled.map((message) => (
            <li key={message.id} class="mailbox-item" data-status={message.status}>
              <span class="mailbox-index">
                <Icon name="alert" size={13} />
              </span>
              <div class="mailbox-body">
                <div class="mailbox-text">{message.text}</div>
                <div class="mailbox-meta" data-tone={message.status === 'failed' ? 'error' : 'warn'}>
                  {message.status === 'expired' ? 'Expired · not delivered within 24 h' : messageStateText(message)}
                </div>
              </div>
              <div class="mailbox-actions">
                {busy.has(message.id) ? (
                  <Spinner size={13} />
                ) : (
                  <>
                    <button type="button" class="btn btn-sm" mix={on('click', () => sendAgain(message))}>
                      <Icon name="restart" size={12} />
                      Send again
                    </button>
                    <button type="button" class="icon-btn" aria-label="Dismiss" title="Dismiss" mix={on('click', () => dismiss(message))}>
                      <Icon name="x" size={13} />
                    </button>
                  </>
                )}
              </div>
            </li>
          ))}
        </ol>
      </section>
    )
  }
}

type CardState = 'loading' | 'ready' | 'gone'

export function RoutineToolCard(handle: Handle<{ event: SessionEvent; result?: SessionEvent; sandboxName: string; readOnly?: boolean }>) {
  let routine: Routine | null = null
  let state: CardState = 'loading'
  let busy = false
  let fetchedFor: string | null = null
  let now = Date.now()

  function routineId() {
    let { result } = handle.props
    return result && !result.isError ? parseRoutineId(result.text) : null
  }

  async function load(id: string) {
    try {
      routine = await api<Routine>(`/api/v1/routines/${encodeURIComponent(id)}`, { signal: handle.signal })
      state = 'ready'
    } catch (caught) {
      if (handle.signal.aborted) return
      state = caught instanceof ApiError && caught.status === 404 ? 'gone' : 'ready'
    }
    handle.update()
  }

  handle.queueTask(() => {
    if (handle.props.readOnly) return
    subscribe((event) => {
      let id = routineId()
      if (!id) return
      if (event.type === 'routine' && event.routine.id === id) {
        routine = event.routine
        state = 'ready'
      } else if (event.type === 'routine.deleted' && event.deleted === id) state = 'gone'
      else return
      handle.update()
    }, handle.signal)
    let timer = setInterval(() => {
      now = Date.now()
      handle.update()
    }, 30_000)
    handle.signal.addEventListener('abort', () => clearInterval(timer))
  })

  async function change(work: () => Promise<void>, failure: string) {
    busy = true
    handle.update()
    try {
      await work()
    } catch (caught) {
      toast.error(failure, errorMessage(caught))
    }
    busy = false
    handle.update()
  }

  function remove(id: string) {
    change(async () => {
      await api(`/api/v1/routines/${encodeURIComponent(id)}`, { method: 'DELETE' })
      state = 'gone'
    }, 'Could not cancel it')
  }

  function add(id: string) {
    change(async () => {
      routine = await api<Routine>(`/api/v1/routines/${encodeURIComponent(id)}`, { method: 'PATCH', body: { status: 'active' } })
      state = 'ready'
    }, 'Could not add the routine')
  }

  return () => {
    let { event, result, sandboxName, readOnly } = handle.props
    let kind = routineToolKind(event.tool) ?? 'schedule'
    let id = routineId()
    if (id && !readOnly && fetchedFor !== id) {
      fetchedFor = id
      handle.queueTask(() => load(id))
    }
    let zone = userZone()

    if (!result) {
      return (
        <div class="routine-card" data-tone="pending" role="status">
          <div class="routine-card-head">
            <Spinner size={12} />
            <span class="routine-card-title">{kind === 'schedule' ? 'Scheduling…' : 'Suggesting a routine…'}</span>
          </div>
        </div>
      )
    }

    if (result.isError || !id) {
      return (
        <div class="routine-card" data-tone="error">
          <div class="routine-card-head">
            <Icon name="alert" size={14} />
            <span class="routine-card-title">{kind === 'schedule' ? 'Could not schedule' : 'Could not suggest the routine'}</span>
          </div>
          <div class="routine-card-detail">{result.text?.trim() || 'The tool returned no routine.'}</div>
        </div>
      )
    }

    let href = routineHref({ id, name: routine?.name ?? '' })
    let gone = state === 'gone'

    if (kind === 'schedule') {
      let input = parseToolInput<ScheduleInput>(event.input)
      let at = routine?.nextFireAt ?? routine?.triggers?.find((trigger) => trigger.at)?.at ?? (input.at && !Number.isNaN(Date.parse(input.at)) ? input.at : undefined)
      let done = routine?.status === 'done'
      let expired = routine?.status === 'expired'
      let tone = gone ? 'muted' : done ? 'success' : expired ? 'warn' : 'accent'
      let label = gone ? 'Cancelled' : done ? 'Delivered' : expired ? 'Expired' : 'Scheduled'
      return (
        <div class="routine-card" data-tone={tone}>
          <div class="routine-card-head">
            <span class="routine-card-dot" />
            <span class="routine-card-title">
              {label}
              {at && (
                <>
                  {' · '}
                  <time dateTime={at} title={formatInstant(at, zone)}>
                    {formatWhen(at, zone, now)}
                  </time>
                </>
              )}
            </span>
            {at && !gone && !done && !expired && <span class="routine-card-sub">{timeUntil(at, now)}</span>}
            <span class="spacer" />
            {!readOnly && (
              <span class="routine-card-actions">
                {!gone && (
                  <a class="btn btn-sm" href={href}>
                    Open
                  </a>
                )}
                {!gone && !done && !expired && (
                  <button type="button" class="btn btn-sm btn-danger" disabled={busy} mix={on('click', () => remove(id))}>
                    {busy && <Spinner size={12} />}
                    Cancel
                  </button>
                )}
              </span>
            )}
          </div>
          <div class="routine-card-detail">
            Messages this session · “{routine?.prompt ?? input.prompt ?? ''}”
            {(routine?.name || input.name) && <span class="mono"> · {routine?.name ?? input.name}</span>}
          </div>
        </div>
      )
    }

    let input = parseToolInput<SuggestInput>(event.input)
    let added = routine?.status === 'active' || routine?.status === 'paused'
    let when = routine?.describe ?? suggestionWhen(input)
    let where = routine?.target ?? suggestionPlace(input.place, sandboxName)
    return (
      <div class="routine-card" data-tone={gone ? 'muted' : added ? 'success' : 'neutral'}>
        <div class="routine-card-head">
          <span class="routine-card-dot" />
          <span class="routine-card-title">{gone ? 'Dismissed routine' : added ? 'Routine added' : 'Suggested routine'}</span>
          <span class="routine-card-sub">{[when, where].filter(Boolean).join(' · ')}</span>
          <span class="spacer" />
          {!readOnly && (
            <span class="routine-card-actions">
              {added ? (
                <a class="btn btn-sm" href={href}>
                  Open
                </a>
              ) : (
                !gone && (
                  <>
                    <button type="button" class="btn btn-sm" disabled={busy} mix={on('click', () => remove(id))}>
                      Dismiss
                    </button>
                    <button type="button" class="btn btn-sm btn-primary" disabled={busy} mix={on('click', () => add(id))}>
                      {busy ? <Spinner size={12} /> : <Icon name="plus" size={12} />}
                      Add
                    </button>
                  </>
                )
              )}
            </span>
          )}
        </div>
        <div class="routine-card-detail">
          “{routine?.prompt ?? input.prompt ?? ''}”{!added && !gone && ' · runs only after you add it'}
        </div>
      </div>
    )
  }
}
