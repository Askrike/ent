import { on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { ApiError, api, errorMessage } from './api.ts'
import { timeUntil } from './format.ts'
import { Icon } from './icons.tsx'
import { knownRoutines, lastKnownRoutine, listedBefore, type CardState } from './known-routines.ts'
import { subscribe } from './live.ts'
import { textWithoutPreviewTokens } from './local-links.ts'
import {
  createdDirectly,
  describeWhen,
  describeWhere,
  formatInstant,
  formatWhen,
  humanName,
  isReminder,
  lowerFirst,
  parseRoutineId,
  parseToolInput,
  routineHref,
  routineLabel,
  routineToolKind,
  suggestionPlace,
  suggestionWhen,
  userZone,
  wallTimeInZone,
  zonedWallTimeToISO,
  type ScheduleInput,
  scheduledInstant,
  scheduledInstantFromResult,
  type SuggestInput,
} from './routine-format.ts'
import { editable, type TrayItem } from './session-state.ts'
import { toast } from './toast.ts'
import type { Routine, SessionEvent } from './types.ts'
import { Spinner, prefersAutofocus } from './ui.tsx'
import { parseMarkdown } from './markdown.ts'
import { Markdown } from './session-markdown.tsx'
import { every } from './poll.ts'

const focusOwedMs = 10_000

export function UpNext(
  handle: Handle<{
    heading: string
    items: TrayItem[]
    canInterrupt: boolean
    interruptLabel: string
    stale: boolean
    onInterrupt: () => Promise<void>
    onEdit: (item: TrayItem) => Promise<void>
    onRemove: (item: TrayItem) => Promise<void>
    onRetry: (item: TrayItem) => Promise<void>
  }>,
) {
  let busy = new Set<string>()
  let owedAction: { key: string; text: string; work: (item: TrayItem) => Promise<void> } | null = null
  let interrupting = false
  let open = new Set<string>()
  let focusOwedUntil = 0

  function oweFocus() {
    let active = document.activeElement
    if (active instanceof HTMLElement && active.closest('.mailbox') && prefersAutofocus()) focusOwedUntil = Date.now() + focusOwedMs
  }

  function payFocus() {
    if (Date.now() > focusOwedUntil) return
    let active = document.activeElement
    if (active !== null && active !== document.body) return
    focusOwedUntil = 0
    document.querySelector<HTMLTextAreaElement>('.transcript-dock textarea')?.focus({ preventScroll: true })
  }

  async function act(item: TrayItem, work: (item: TrayItem) => Promise<void>) {
    if (busy.has(item.key)) return
    if (item.saving) {
      owedAction = { key: item.key, text: item.text, work }
      busy.add(item.key)
      handle.update()
      return
    }
    oweFocus()
    busy.add(item.key)
    handle.update()
    try {
      await work(item)
    } finally {
      busy.delete(item.key)
      handle.update()
    }
  }

  async function interrupt() {
    if (interrupting) return
    oweFocus()
    interrupting = true
    handle.update()
    try {
      await handle.props.onInterrupt()
    } finally {
      interrupting = false
      handle.update()
    }
  }

  function toggle(key: string) {
    if (open.has(key)) open.delete(key)
    else open.add(key)
    handle.update()
  }

  function settleOwedAction(items: TrayItem[]) {
    if (!owedAction) return
    let { key, text, work } = owedAction
    let item = items.find((candidate) => candidate.key === key) ?? items.find((candidate) => candidate.messageId && candidate.text === text && !busy.has(candidate.key))
    if (item?.saving) return
    owedAction = null
    busy.delete(key)
    if (item) handle.queueTask(() => act(item, work))
  }

  return () => {
    let { items, heading, canInterrupt, interruptLabel, stale, onEdit, onRemove, onRetry } = handle.props
    settleOwedAction(items)
    if (focusOwedUntil) handle.queueTask(payFocus)
    if (items.length === 0) return null
    return (
      <section class="mailbox" aria-label="Up next" data-stale={stale ? '' : undefined} inert={stale}>
        <header class="mailbox-head">
          <span class="mailbox-title">Up next</span>
          <span class="mailbox-when">{stale ? 'Reconnecting…' : heading.includes('://') ? <Markdown blocks={parseMarkdown(heading)} /> : heading}</span>
          {canInterrupt && (
            <button type="button" class="btn btn-sm btn-ghost mailbox-now" disabled={interrupting} title="Send everything in Up next to Claude now, as one message" mix={on('click', interrupt)}>
              {interrupting ? <Spinner size={12} /> : null}
              {interruptLabel}
            </button>
          )}
        </header>
        <ol class="mailbox-list">
          {items.map((item) => (
            <li key={item.key} class="mailbox-item" data-status={item.failed ? 'failed' : 'waiting'} data-problem={item.failed ? '' : undefined}>
              <button type="button" class="mailbox-text" data-open={open.has(item.key) ? '' : undefined} title={open.has(item.key) ? 'Show less' : 'Show all'} mix={on('click', () => toggle(item.key))}>
                <span class="mailbox-text-body">{item.text}</span>
              </button>
              {item.tag && <span class="mailbox-from">{item.tag}</span>}
              {busy.has(item.key) ? (
                <Spinner size={12} />
              ) : item.tag === 'terminal' ? null : (
                <span class="mailbox-actions">
                  {item.failed && (
                    <button type="button" class="btn btn-sm btn-ghost" mix={on('click', () => act(item, onRetry))}>
                      Retry
                    </button>
                  )}
                  {editable(item) && (
                    <button type="button" class="btn btn-sm btn-ghost" title="Take it out of Up next and back into the message box" mix={on('click', () => act(item, onEdit))}>
                      Edit
                    </button>
                  )}
                  <button type="button" class="icon-btn" aria-label="Remove" title="Remove" mix={on('click', () => act(item, onRemove))}>
                    <Icon name="x" size={13} />
                  </button>
                </span>
              )}
              {item.failed && <div class="mailbox-problem">{`Not sent · ${item.failed}`}</div>}
            </li>
          ))}
        </ol>
      </section>
    )
  }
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
    every(30_000, handle.signal, () => {
      now = Date.now()
      handle.update()
    })
  })

  function keepFocusIn(card: HTMLElement | null | undefined) {
    if (!card?.isConnected) return
    if (document.activeElement && document.activeElement !== document.body) return
    let action = card.querySelector<HTMLButtonElement>('.routine-card-actions button:not(:disabled)')
    if (action) return action.focus({ preventScroll: true })
    card.tabIndex = -1
    card.focus({ preventScroll: true })
  }

  async function change(work: () => Promise<void>, failure: string) {
    let card = document.activeElement?.closest<HTMLElement>('.routine-card')
    busy = true
    handle.update()
    try {
      await work()
    } catch (caught) {
      toast.error(failure, errorMessage(caught))
    }
    busy = false
    handle.update()
    handle.queueTask(() => keepFocusIn(card))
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
      let known = state === 'loading' ? lastKnownRoutine(id, result?.time) : null
      if (known) {
        routine = known.routine
        state = known.state
      }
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
      let askedFor = scheduledInstant(input, zone) ?? scheduledInstantFromResult(result.text, result.time)
      let at = gone ? undefined : routine?.triggers?.find((trigger) => trigger.at)?.at ?? routine?.nextFireAt ?? askedFor
      let done = routine?.status === 'done'
      let expired = routine?.status === 'expired'
      let unsettledPast = state === 'loading' && !routine && !!at && Date.parse(at) <= now
      let waiting = !gone && !done && !expired && !unsettledPast
      let tone = gone ? 'muted' : done ? 'success' : expired ? 'warn' : unsettledPast ? undefined : 'accent'
      let label = gone ? (askedFor && Date.parse(askedFor) <= now ? 'Reminder removed' : 'Reminder cancelled') : done ? 'Reminder delivered' : expired ? 'Reminder expired' : 'Reminder'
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
                    handle.update()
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
            {waiting ? 'Claude continues here: ' : ''}“{textWithoutPreviewTokens(routine?.prompt ?? input.prompt ?? '')}”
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
    let outcome = gone ? 'removed' : added ? 'created' : ''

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
          <span class="routine-card-sub routine-card-sub-line">{[when, where, outcome].filter(Boolean).join(' · ')}</span>
          <span class="spacer" />
          {!readOnly && added && (
            <span class="routine-card-actions">
              <a class="btn btn-sm btn-ghost" href={href}>
                Open
              </a>
            </span>
          )}
        </div>
        <div class="routine-card-detail">“{textWithoutPreviewTokens(routine?.prompt ?? input.prompt ?? '')}”</div>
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
    if (details?.open) placeMenuUnderChip(details)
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

  function placeMenuUnderChip(menu: HTMLDetailsElement) {
    let chip = menu.querySelector('summary')
    if (!menu.open || !chip) return
    menu.style.setProperty('--routines-menu-top', `${chip.offsetTop + chip.offsetHeight + 4}px`)
  }

  return () => {
    let { claudeId, sandboxId } = handle.props
    let mine = routines.filter((routine) => belongsTo(routine, claudeId, sandboxId))
    if (mine.length === 0) return null
    let reminders = mine.filter(isReminder)
    let suggested = mine.filter((routine) => !isReminder(routine) && routine.status === 'suggested')
    let recurring = mine.filter((routine) => !isReminder(routine) && routine.status !== 'suggested')
    let summary = [
      recurring.length > 0 && countWords(recurring.length, 'routine'),
      reminders.length > 0 && countWords(reminders.length, 'reminder'),
      suggested.length > 0 && countWords(suggested.length, 'suggestion'),
    ]
      .filter(Boolean)
      .join(' · ')
    let zone = userZone(handle.props.zone)
    return (
      <details class="more-menu session-routines" mix={[ref((node) => (details = node as HTMLDetailsElement)), on('toggle', (event) => placeMenuUnderChip(event.currentTarget))]}>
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
