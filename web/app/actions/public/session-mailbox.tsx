import { on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { ApiError, api, errorMessage } from './api.ts'
import { timeAgo, timeUntil } from './format.ts'
import { Icon } from './icons.tsx'
import { subscribe } from './live.ts'
import {
  createdDirectly,
  describeWhen,
  describeWhere,
  formatInstant,
  formatWhen,
  humanName,
  isReminder,
  lowerFirst,
  messageSender,
  messageStateText,
  parseRoutineId,
  parseToolInput,
  routineHref,
  routineLabel,
  routineToolKind,
  suggestionPlace,
  suggestionWhen,
  troubledMessages,
  userZone,
  waitingMessages,
  wallTimeInZone,
  zonedWallTimeToISO,
  type ScheduleInput,
  type SuggestInput,
} from './routine-format.ts'
import { cancelMessage, resendMessage, sendMessage, type SessionTarget } from './session-input.ts'
import { toast } from './toast.ts'
import type { Message, Routine, SessionEvent } from './types.ts'
import { Spinner, prefersAutofocus } from './ui.tsx'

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

export function MessageQueue(handle: Handle<{ messages: Message[]; target: SessionTarget; routines?: Routine[]; onChange: (message: Message) => void }>) {
  let busy = new Set<string>()
  let dismissed = new Set<string>()
  let now = Date.now()
  let reminders = new Set((handle.props.routines ?? []).filter(isReminder).map((routine) => routine.id))
  let lookedUp = new Set((handle.props.routines ?? []).map((routine) => routine.id))

  async function lookUpRoutines(ids: string[]) {
    for (let id of ids) lookedUp.add(id)
    try {
      let routines = await knownRoutines().routines
      for (let routine of routines) if (ids.includes(routine.id) && isReminder(routine)) reminders.add(routine.id)
    } catch {
      return
    }
    if (!handle.signal.aborted && ids.some((id) => reminders.has(id))) handle.update()
  }

  function sender(message: Message) {
    return message.routineId && reminders.has(message.routineId) ? 'reminder' : messageSender(message)
  }

  handle.queueTask(() => {
    dismissed = readDismissed()
    subscribe((event) => {
      if (event.type !== 'routine') return
      lookedUp.add(event.routine.id)
      if (isReminder(event.routine)) reminders.add(event.routine.id)
    }, handle.signal)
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
        let replacement = await sendMessage(handle.props.target, message.text, 'interrupt').catch((caught) => {
          handle.props.onChange({ ...message, status: 'cancelled' })
          throw caught
        })
        if (replacement) handle.props.onChange(replacement)
        handle.props.onChange({ ...message, status: 'cancelled' })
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
    let unknownRoutines = waiting.flatMap((message) => (message.kind === 'routine' && message.routineId && !lookedUp.has(message.routineId) ? [message.routineId] : []))
    if (unknownRoutines.length > 0) handle.queueTask(() => lookUpRoutines(unknownRoutines))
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
                  <span class="truncate">{message.text}</span>
                </div>
                <div class="mailbox-meta">
                  {sender(message)}
                  {sourceLabels[message.source] && message.kind === 'person' && ` · ${sourceLabels[message.source]}`}
                  {` · ${timeAgo(message.createdAt, now)} · `}
                  {message.status === 'delivering' && <Spinner size={10} />}
                  {messageStateText(message)}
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

const routineListTtlMs = 5000
let routineList: { at: number; routines: Promise<Routine[]> } | null = null

function knownRoutines() {
  if (!routineList || Date.now() - routineList.at > routineListTtlMs) {
    let routines = api<Routine[]>('/api/v1/routines').then((list) => list ?? [])
    routineList = { at: Date.now(), routines }
    routines.catch(() => {
      routineList = null
    })
  }
  return routineList
}

function listedBefore(list: { at: number }, time: string | undefined) {
  let made = time ? Date.parse(time) : NaN
  return Number.isFinite(made) && made < list.at - routineListTtlMs
}

export function RoutineToolCard(handle: Handle<{ event: SessionEvent; result?: SessionEvent; sandboxName: string; readOnly?: boolean }>) {
  let routine: Routine | null = null
  let state: CardState = 'loading'
  let busy = false
  let fetchedFor: string | null = null
  let now = Date.now()
  let editingTime: string | null = null

  function stopEditing(from: Element) {
    let card = from.closest('.routine-card')
    editingTime = null
    handle.update()
    handle.queueTask(() => card?.querySelector<HTMLButtonElement>('.routine-card-actions button')?.focus())
  }

  function routineId() {
    let { result } = handle.props
    return result && !result.isError ? parseRoutineId(result.text) : null
  }

  async function routineById(id: string) {
    try {
      return await api<Routine>(`/api/v1/routines/${encodeURIComponent(id)}`)
    } catch (error) {
      if (error instanceof ApiError && error.status === 404) return null
      throw error
    }
  }

  async function load(id: string) {
    try {
      let list = knownRoutines()
      let found = (await list.routines).find((candidate) => candidate.id === id) ?? (listedBefore(list, handle.props.result?.time) ? null : await routineById(id))
      if (handle.signal.aborted) return
      routine = found ?? null
      state = found ? 'ready' : 'gone'
    } catch {
      if (handle.signal.aborted) return
      state = 'ready'
    }
    handle.update()
  }

  handle.queueTask(() => {
    if (handle.props.readOnly) return
    subscribe((event) => {
      let id = routineId()
      if (!id) return
      if (event.type === 'resync') {
        load(id)
        return
      }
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

  function remove(id: string, failure: string) {
    change(async () => {
      await api(`/api/v1/routines/${encodeURIComponent(id)}`, { method: 'DELETE' })
      state = 'gone'
    }, failure)
  }

  function add(id: string) {
    change(async () => {
      routine = await api<Routine>(`/api/v1/routines/${encodeURIComponent(id)}`, { method: 'PATCH', body: { status: 'active' } })
      state = 'ready'
    }, 'Could not create the routine')
  }

  function moveReminder(id: string, wall: string) {
    let zone = routine?.timezone || userZone()
    let at = zonedWallTimeToISO(wall, zone)
    let trigger = routine?.triggers?.find((candidate) => candidate.kind === 'once')
    if (!at || !trigger) return
    change(async () => {
      routine = await api<Routine>(`/api/v1/routines/${encodeURIComponent(id)}`, { method: 'PATCH', body: { triggers: [{ id: trigger.id, kind: 'once', at }] } })
      editingTime = null
    }, 'Could not change the time')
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
            <span class="routine-card-title">{kind === 'schedule' ? 'Setting a reminder…' : 'Making a routine…'}</span>
          </div>
        </div>
      )
    }

    if (result.isError || !id) {
      return (
        <div class="routine-card" data-tone="error">
          <div class="routine-card-head">
            <Icon name="alert" size={14} />
            <span class="routine-card-title">{kind === 'schedule' ? 'Could not set the reminder' : 'Could not make the routine'}</span>
          </div>
          <div class="routine-card-detail">{result.text?.trim() || 'The tool returned no routine.'}</div>
        </div>
      )
    }

    let href = routineHref({ id, name: routine?.name ?? '' })
    let gone = state === 'gone'

    if (kind === 'schedule') {
      let input = parseToolInput<ScheduleInput>(event.input)
      let at = routine?.triggers?.find((trigger) => trigger.at)?.at ?? routine?.nextFireAt ?? (input.at && !Number.isNaN(Date.parse(input.at)) ? input.at : undefined)
      let done = routine?.status === 'done'
      let expired = routine?.status === 'expired'
      let waiting = !gone && !done && !expired
      let tone = gone ? 'muted' : done ? 'success' : expired ? 'warn' : 'accent'
      let label = gone ? 'Reminder cancelled' : done ? 'Reminder delivered' : expired ? 'Reminder expired' : 'Reminder'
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
            {at && waiting && <span class="routine-card-sub">{timeUntil(at, now)}</span>}
            <span class="spacer" />
            {!readOnly && waiting && routine && editingTime === null && (
              <span class="routine-card-actions">
                <button
                  type="button"
                  class="btn btn-sm"
                  disabled={busy}
                  mix={on('click', () => {
                    editingTime = at ? wallTimeInZone(at, routine?.timezone || zone) : ''
                    handle.update()
                  })}
                >
                  Change time
                </button>
                <button type="button" class="btn btn-sm btn-ghost" disabled={busy} mix={on('click', () => remove(id, 'Could not cancel the reminder'))}>
                  {busy && <Spinner size={12} />}
                  Cancel
                </button>
              </span>
            )}
          </div>
          {editingTime !== null && waiting && (
            <form
              class="routine-card-edit"
              mix={[
                on('submit', (submitEvent) => {
                  submitEvent.preventDefault()
                  if (editingTime) moveReminder(id, editingTime)
                }),
                on('keydown', (keyEvent) => {
                  if (keyEvent.key !== 'Escape') return
                  keyEvent.preventDefault()
                  stopEditing(keyEvent.currentTarget)
                }),
              ]}
            >
              <input
                class="input"
                type="datetime-local"
                aria-label="New time"
                value={editingTime}
                required
                mix={[
                  ref((node) => {
                    if (prefersAutofocus()) (node as HTMLInputElement).focus()
                  }),
                  on('input', (inputEvent) => {
                    editingTime = inputEvent.currentTarget.value
                  }),
                ]}
              />
              <button type="submit" class="btn btn-sm btn-primary" disabled={busy}>
                {busy && <Spinner size={12} />}
                Save
              </button>
              <button
                type="button"
                class="btn btn-sm btn-ghost"
                mix={on('click', (clickEvent) => stopEditing(clickEvent.currentTarget))}
              >
                Keep
              </button>
            </form>
          )}
          <div class="routine-card-detail">
            {waiting ? 'Claude continues here: ' : ''}“{routine?.prompt ?? input.prompt ?? ''}”
          </div>
        </div>
      )
    }

    let input = parseToolInput<SuggestInput>(event.input)
    let direct = createdDirectly(result.text)
    let label = routine ? routineLabel(routine) : input.name ? (/^[a-z0-9-]+$/.test(input.name) ? humanName(input.name) : input.name) : 'Routine'
    let when = routine ? describeWhen(routine, zone, now) : suggestionWhen(input)
    let where = routine ? describeWhere(routine) : suggestionPlace(input.place, sandboxName)
    let wasAdded = routine?.status === 'active' || routine?.status === 'paused' || routine?.status === 'done' || routine?.status === 'expired'
    let added = wasAdded && !gone
    let outcome = gone ? (routine && !wasAdded ? 'dismissed' : 'removed') : added ? 'created' : ''

    if (direct) {
      return (
        <div class="routine-event" data-gone={gone ? '' : undefined}>
          <Icon name="repeat" size={13} />
          <span class="routine-event-text">
            {gone ? 'Removed routine ' : 'Created routine '}
            {gone || readOnly ? <span class="routine-event-name">{label}</span> : <a class="link" href={href}>{label}</a>}
            {!gone && when && <span class="routine-card-sub"> · {lowerFirst(when)}</span>}
          </span>
          <span class="spacer" />
          {!readOnly && !gone && routine && (
            <button type="button" class="btn btn-sm btn-ghost" disabled={busy} mix={on('click', () => remove(id, 'Could not undo it'))}>
              {busy && <Spinner size={12} />}
              Undo
            </button>
          )}
        </div>
      )
    }

    return (
      <div class="routine-card" data-tone={gone ? 'muted' : added ? 'success' : 'neutral'}>
        <div class="routine-card-head">
          <span class="routine-card-dot" />
          <span class="routine-card-title">{label}</span>
          <span class="routine-card-sub">{[when, where, outcome].filter(Boolean).join(' · ')}</span>
          <span class="spacer" />
          {!readOnly && added && (
            <span class="routine-card-actions">
              <a class="btn btn-sm btn-ghost" href={href}>
                Open
              </a>
            </span>
          )}
        </div>
        <div class="routine-card-detail">“{routine?.prompt ?? input.prompt ?? ''}”</div>
        {!readOnly && !added && !gone && (
          <div class="routine-card-foot">
            <button type="button" class="btn btn-sm btn-primary" disabled={busy || !routine} mix={on('click', () => add(id))}>
              {busy ? <Spinner size={12} /> : <Icon name="plus" size={12} />}
              Create routine
            </button>
            <a class="btn btn-sm" href={href}>
              Change…
            </a>
            <button type="button" class="btn btn-sm btn-ghost" disabled={busy} mix={on('click', () => remove(id, 'Could not dismiss it'))}>
              Dismiss
            </button>
            <span class="hint">or reply “yes” here or in the terminal</span>
          </div>
        )}
      </div>
    )
  }
}

function belongsTo(routine: Routine, claudeId: string, sandboxId: string) {
  if (routine.status === 'done' || routine.status === 'expired') return false
  let target = routine.action === 'message' && routine.session?.claudeId === claudeId && routine.session.sandboxId === sandboxId
  let madeHere = routine.createdIn?.claudeId === claudeId && routine.createdIn.sandboxId === sandboxId
  return target || madeHere
}

function countWords(count: number, word: string) {
  return count === 1 ? `1 ${word}` : `${count} ${word}s`
}

export function SessionRoutines(handle: Handle<{ claudeId: string; sandboxId: string; initial?: Routine[]; zone?: string }>) {
  let routines: Routine[] = handle.props.initial ?? []
  let details: HTMLDetailsElement | null = null
  let now = Date.now()

  async function load() {
    try {
      routines = (await api<Routine[]>('/api/v1/routines', { signal: handle.signal })) ?? []
      now = Date.now()
      handle.update()
    } catch {}
  }

  handle.queueTask(() => {
    load()
    subscribe((event) => {
      if (event.type === 'routine') {
        let index = routines.findIndex((routine) => routine.id === event.routine.id)
        routines = index === -1 ? [...routines, event.routine] : routines.map((routine, i) => (i === index ? event.routine : routine))
      } else if (event.type === 'routine.deleted') routines = routines.filter((routine) => routine.id !== event.deleted)
      else if (event.type === 'resync') {
        load()
        return
      } else return
      now = Date.now()
      handle.update()
    }, handle.signal)
    document.addEventListener(
      'pointerdown',
      (event) => {
        if (details?.open && !details.contains(event.target as Node)) details.open = false
      },
      { signal: handle.signal },
    )
  })

  return () => {
    let { claudeId, sandboxId } = handle.props
    let mine = routines.filter((routine) => belongsTo(routine, claudeId, sandboxId))
    if (mine.length === 0) return null
    let reminders = mine.filter(isReminder)
    let recurring = mine.filter((routine) => !isReminder(routine))
    let summary = [recurring.length > 0 && countWords(recurring.length, 'routine'), reminders.length > 0 && countWords(reminders.length, 'reminder')].filter(Boolean).join(' · ')
    let zone = userZone(handle.props.zone)
    return (
      <details class="more-menu session-routines" mix={ref((node) => (details = node as HTMLDetailsElement))}>
        <summary class="session-meta-item" title="Routines and reminders for this session">
          <Icon name="repeat" size={13} />
          {summary}
        </summary>
        <div class="more-menu-list" role="menu">
          {mine.map((routine) => (
            <a key={routine.id} class="more-menu-item session-routine-item" role="menuitem" href={routineHref(routine)}>
              <span class="truncate">{routineLabel(routine)}</span>
              <span class="hint truncate">
                {routine.status === 'suggested'
                  ? 'suggested, not added'
                  : routine.status === 'paused'
                    ? 'paused'
                    : isReminder(routine) && routine.nextFireAt
                      ? formatWhen(routine.nextFireAt, zone, now)
                      : lowerFirst(describeWhen(routine, zone, now))}
              </span>
            </a>
          ))}
        </div>
      </details>
    )
  }
}
