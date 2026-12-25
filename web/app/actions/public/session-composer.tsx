import { on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { AttachMenu } from './attach-menu.tsx'
import { AttachmentList, AttachmentStrip, clipboardFiles, watchPageDrops, withAttachments } from './attachments.tsx'
import { Icon } from './icons.tsx'
import { trackKeyboardCapture } from './keyboard-capture.ts'
import { usesTouchKeyboard } from './shortcuts.ts'
import { interruptSession, newIdempotencyKey, sendKeys, sendMessage, type SessionTarget } from './session-input.ts'
import { matchCommands, slashQuery } from './slash-commands.ts'
import { withEditedText } from './session-state.ts'
import { toast } from './toast.ts'
import type { Message, MessageMode, SlashCommand } from './types.ts'
import { Spinner } from './ui.tsx'

const maxHeight = 220
const draftSaveDelayMs = 400
const leavingGraceMs = 10_000
const spinnerDelayMs = 300

function draftKey(sessionId: string) {
  return `ent-draft:${sessionId}`
}

function readDraft(sessionId: string) {
  try {
    return sessionStorage.getItem(draftKey(sessionId)) ?? ''
  } catch {
    return ''
  }
}

function writeDraft(sessionId: string, text: string) {
  try {
    if (text) sessionStorage.setItem(draftKey(sessionId), text)
    else sessionStorage.removeItem(draftKey(sessionId))
  } catch {}
}

const quickKeys: { label: string; keys: string[]; title: string }[] = [
  { label: 'Esc', keys: ['Escape'], title: 'Interrupt or cancel' },
  { label: '↑', keys: ['Up'], title: 'Move selection up' },
  { label: '↓', keys: ['Down'], title: 'Move selection down' },
  { label: 'Enter', keys: ['Enter'], title: 'Confirm' },
  { label: '1', keys: ['1'], title: 'Choose option 1 (usually Yes)' },
  { label: '2', keys: ['2'], title: 'Choose option 2' },
  { label: '3', keys: ['3'], title: 'Choose option 3 (usually No)' },
]

const escapeAfterFocusGraceMs = 600

export function Composer(
  handle: Handle<{
    target: SessionTarget
    working: boolean
    waiting: boolean
    stoppable: boolean
    queued: number
    history: string[]
    cwd?: string
    fill?: { text: string; at: number }
    insert?: { text: string; at: number }
    onSubmit: (text: string, mode: MessageMode, key: string) => void
    onSent?: (key: string, message?: Message) => void
    onFailed?: (key: string, problem: string) => void
    onStopped: () => void
    onStopping?: () => void
    onStopFailed?: () => void
  }>,
) {
  let text = readDraft(handle.props.target.sessionId)
  let uploading = false
  let inFlight = 0
  let sendingSlowly = false
  let delivered: Promise<void> = Promise.resolve()
  let waiting = new Set<{ target: SessionTarget; prompt: string; mode: MessageMode; key: string; dispatched: boolean }>()
  let stopping = false
  let stoppingSlowly = false
  let keysOpen = false
  let field: HTMLTextAreaElement | null = null
  let recall = -1
  let focusArrivedAt = 0
  let draftSession = handle.props.target.sessionId
  let filledAt = handle.props.fill?.at ?? 0
  let insertedAt = handle.props.insert?.at ?? 0
  let commands: SlashCommand[] | null = null
  let loadingCommands = false
  let menuIndex = 0
  let menuDismissedFor: string | null = null
  let menuId = `slash-menu-${handle.id}`
  let attachments = new AttachmentList(() => handle.update())
  let dragging = false

  function attach(files: File[]) {
    attachments.add(files, handle.props.target.sandboxId)
    field?.focus()
  }

  async function loadCommands() {
    if (commands || loadingCommands) return
    loadingCommands = true
    let { target, cwd } = handle.props
    try {
      let query = cwd ? `?cwd=${encodeURIComponent(cwd)}` : ''
      commands = (await api<SlashCommand[]>(`/api/v1/sandboxes/${encodeURIComponent(target.sandboxId)}/commands${query}`, { signal: handle.signal })) ?? []
    } catch {
      commands = []
    }
    loadingCommands = false
    handle.update()
  }

  function menuMatches() {
    let query = slashQuery(text)
    if (query === null || menuDismissedFor === text) return null
    if (!commands) {
      loadCommands()
      return []
    }
    return matchCommands(commands, query)
  }

  function chooseCommand(command: SlashCommand) {
    menuIndex = 0
    setText(`/${command.name} `)
    field?.focus()
  }

  let draftTimer: ReturnType<typeof setTimeout> | undefined
  let pendingDraft: (() => void) | null = null
  let measuredLength = 0

  function saveDraftSoon() {
    let sessionId = handle.props.target.sessionId
    let value = text
    clearTimeout(draftTimer)
    pendingDraft = () => writeDraft(sessionId, value)
    draftTimer = setTimeout(flushDraft, draftSaveDelayMs)
  }

  function flushDraft() {
    clearTimeout(draftTimer)
    let save = pendingDraft
    pendingDraft = null
    save?.()
  }

  let leavingUntil = 0

  function leaving() {
    return Date.now() < leavingUntil
  }

  function dispatch(item: { target: SessionTarget; prompt: string; mode: MessageMode; key: string; dispatched: boolean }) {
    item.dispatched = true
    sendMessage(item.target, item.prompt, item.mode, item.key).catch(() => {})
  }

  function leave() {
    leavingUntil = Date.now() + leavingGraceMs
    for (let item of waiting) dispatch(item)
    waiting.clear()
  }

  if (typeof window !== 'undefined') {
    window.addEventListener('pagehide', flushDraft, { signal: handle.signal })
    window.addEventListener('beforeunload', leave, { signal: handle.signal })
    window.addEventListener('pagehide', leave, { signal: handle.signal })
    window.addEventListener(
      'pageshow',
      () => {
        leavingUntil = 0
      },
      { signal: handle.signal },
    )
  }
  handle.signal.addEventListener('abort', flushDraft)

  function resize() {
    if (!field) return
    let grown = field.value.length >= measuredLength
    measuredLength = field.value.length
    if (grown && field.style.overflowY === 'auto') return
    field.style.height = 'auto'
    field.style.height = `${Math.min(field.scrollHeight, maxHeight)}px`
    field.style.overflowY = field.scrollHeight > maxHeight ? 'auto' : 'hidden'
  }

  function setText(next: string) {
    text = next
    if (field) field.value = next
    clearTimeout(draftTimer)
    pendingDraft = null
    writeDraft(handle.props.target.sessionId, next)
    resize()
    handle.update()
  }

  async function send(mode: MessageMode = 'queue') {
    let typed = text.trim()
    if ((!typed && attachments.items.length === 0) || uploading) return
    let prompt = typed
    if (attachments.items.length > 0) {
      uploading = true
      handle.update()
      try {
        prompt = withAttachments(typed, await attachments.paths(handle.props.target.sandboxId))
      } catch (error) {
        uploading = false
        handle.update()
        toast.error('Could not attach files', errorMessage(error))
        return
      }
      uploading = false
    }
    if (new TextEncoder().encode(prompt).length > messageLimitBytes) {
      toast.error('This message is too long to send', 'Messages can be up to 100 KB. Attach long text as a file instead.')
      return
    }
    let sentAttachments = attachments.items
    let pending = { target: handle.props.target, prompt, mode, key: newIdempotencyKey(), dispatched: false }
    handle.props.onSubmit(prompt, mode, pending.key)
    let target = handle.props.target
    recall = -1
    setText('')
    attachments.items = []
    inFlight++
    let slowTimer = setTimeout(() => {
      sendingSlowly = true
      handle.update()
    }, spinnerDelayMs)
    handle.update()
    let previous = delivered
    waiting.add(pending)
    let delivery = previous.then(async () => {
      waiting.delete(pending)
      if (pending.dispatched) return
      if (leaving()) {
        dispatch(pending)
        return
      }
      try {
        let message = await sendMessage(target, prompt, mode, pending.key)
        handle.props.onSent?.(pending.key, message)
      } catch (error) {
        if (leaving()) return
        handle.props.onFailed?.(pending.key, errorMessage(error))
      }
      for (let item of sentAttachments) if (item.preview) URL.revokeObjectURL(item.preview)
    })
    delivered = delivery
    await delivery
    clearTimeout(slowTimer)
    inFlight--
    if (inFlight === 0) sendingSlowly = false
    handle.update()
    focusUnlessCaptured()
  }

  function focusAtEnd() {
    if (!field) return
    field.focus()
    field.setSelectionRange(field.value.length, field.value.length)
  }

  async function stop() {
    if (stopping) return
    stopping = true
    let slowTimer = setTimeout(() => {
      stoppingSlowly = true
      handle.update()
    }, spinnerDelayMs)
    handle.props.onStopping?.()
    handle.update()
    try {
      await interruptSession(handle.props.target)
      handle.props.onStopped()
    } catch (error) {
      handle.props.onStopFailed?.()
      toast.error('Could not interrupt Claude', errorMessage(error))
    }
    clearTimeout(slowTimer)
    stopping = false
    stoppingSlowly = false
    handle.update()
  }

  async function pressKey(keys: string[]) {
    try {
      await sendKeys(handle.props.target, keys)
    } catch (error) {
      toast.error('Could not send the key', errorMessage(error))
    }
  }

  let keyboardCaptured = () => false

  function focusUnlessCaptured() {
    if (!keyboardCaptured()) field?.focus()
  }

  function focusIfDesktop() {
    if (!usesTouchKeyboard()) focusUnlessCaptured()
  }

  handle.queueTask(() => {
    keyboardCaptured = trackKeyboardCapture(handle.signal)
    resize()
    focusIfDesktop()
    watchPageDrops(
      handle.signal,
      (next) => {
        dragging = next
        handle.update()
      },
      attach,
    )
    document.addEventListener(
      'keydown',
      (event) => {
        let target = event.target as HTMLElement | null
        let typing = target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable)
        if (event.key === '/' && !typing && !keyboardCaptured() && !event.metaKey && !event.ctrlKey && !event.altKey) {
          event.preventDefault()
          field?.focus()
        }
      },
      { signal: handle.signal },
    )
  })

  return () => {
    let { working, waiting, stoppable, queued, target, fill, insert } = handle.props
    if (insert && insert.at !== insertedAt) {
      insertedAt = insert.at
      handle.queueTask(() => {
        setText(withEditedText(text, insert.text))
        focusAtEnd()
      })
    }
    if (fill && fill.at !== filledAt) {
      filledAt = fill.at
      if (!text.trim()) handle.queueTask(() => {
        setText(fill.text)
        focusUnlessCaptured()
      })
    }
    let matches = menuMatches()
    let menuOpen = matches !== null
    let active = matches && matches.length > 0 ? Math.min(menuIndex, matches.length - 1) : -1
    if (draftSession !== target.sessionId) {
      flushDraft()
      draftSession = target.sessionId
      text = readDraft(target.sessionId)
      recall = -1
      menuDismissedFor = null
      handle.queueTask(() => {
        if (attachments.items.length > 0) attachments.clear()
        if (field) field.value = text
        resize()
        if (!document.activeElement || document.activeElement === document.body) focusIfDesktop()
      })
    }
    let hasText = text.trim().length > 0 || attachments.items.length > 0
    let busy = working || waiting
    let placeholder = queued > 0 || busy ? 'Add to Up next…' : 'Message Claude…'

    return (
      <div class="composer-wrap">
        {menuOpen && (
          <div class="slash-menu" id={menuId} role="listbox" aria-label="Commands">
            {matches!.length === 0 ? (
              <div class="slash-menu-empty">{commands ? 'No matching command. Send it anyway to let Claude Code decide.' : 'Loading commands…'}</div>
            ) : (
              matches!.map((command, index) => (
                <button
                  key={command.name}
                  id={`${menuId}-${index}`}
                  type="button"
                  role="option"
                  aria-selected={index === active ? 'true' : 'false'}
                  class="slash-option"
                  mix={[on('pointerdown', (event) => event.preventDefault()), on('click', () => chooseCommand(command))]}
                >
                  <span class="slash-option-name">/{command.name}</span>
                  {command.source !== 'built-in' && <span class="slash-option-source">{command.source}</span>}
                  {command.description && <span class="slash-option-description">{command.description}</span>}
                </button>
              ))
            )}
          </div>
        )}
        {keysOpen && (
          <div class="quick-keys" role="toolbar" aria-label="Send a key to the terminal">
            <span class="quick-keys-label">Send key</span>
            {quickKeys.map((key) => (
              <button key={key.label} type="button" class="quick-key" title={key.title} mix={on('click', () => pressKey(key.keys))}>
                {key.label}
              </button>
            ))}
          </div>
        )}
        <form
          class="composer"
          data-working={working ? '' : undefined}
          data-dragging={dragging ? '' : undefined}
          data-attachments={attachments.items.length > 0 ? '' : undefined}
          mix={on('submit', (event) => {
            event.preventDefault()
            send()
          })}
        >
          <AttachmentStrip
            items={attachments.items}
            onRemove={(id) => {
              attachments.remove(id)
              field?.focus()
            }}
            onRetry={(id) => attachments.retry(id, handle.props.target.sandboxId)}
          />
          <textarea
            class="composer-input"
            rows={1}
            value={text}
            placeholder={placeholder}
            aria-label="Message Claude"
            aria-autocomplete="list"
            aria-controls={menuOpen ? menuId : undefined}
            aria-activedescendant={active >= 0 ? `${menuId}-${active}` : undefined}
            enterkeyhint={usesTouchKeyboard() ? 'enter' : 'send'}
            mix={[
              ref((node) => {
                field = node
              }),
              on('focus', () => {
                focusArrivedAt = performance.now()
              }),
              on('input', (event) => {
                text = event.currentTarget.value
                recall = -1
                menuIndex = 0
                saveDraftSoon()
                resize()
                handle.update()
              }),
              on('paste', (event) => {
                let files = clipboardFiles(event)
                if (files.length === 0) return
                event.preventDefault()
                attach(files)
              }),
              on('keydown', (event) => {
                if (event.isComposing) return
                let matches = menuMatches()
                if (matches && matches.length > 0) {
                  if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
                    event.preventDefault()
                    menuIndex = (menuIndex + (event.key === 'ArrowDown' ? 1 : matches.length - 1)) % matches.length
                    handle.update()
                    handle.queueTask(() => document.getElementById(`${menuId}-${menuIndex}`)?.scrollIntoView({ block: 'nearest' }))
                    return
                  }
                  if (event.key === 'Tab' || (event.key === 'Enter' && !event.shiftKey)) {
                    let chosen = matches[Math.min(menuIndex, matches.length - 1)]
                    let picked = menuIndex > 0 || chosen.name.toLowerCase().includes(slashQuery(text) ?? '')
                    if (event.key === 'Tab' || (picked && `/${chosen.name}` !== text)) {
                      event.preventDefault()
                      chooseCommand(chosen)
                      return
                    }
                  }
                  if (event.key === 'Escape') {
                    event.preventDefault()
                    menuDismissedFor = text
                    handle.update()
                    return
                  }
                }
                if (event.key === 'Escape' && handle.props.stoppable && (handle.props.working || handle.props.waiting) && !text) {
                  event.preventDefault()
                  if (event.repeat || performance.now() - focusArrivedAt < escapeAfterFocusGraceMs) return
                  stop()
                  return
                }
                if (event.key === 'ArrowUp' && (!text || recall >= 0) && !event.shiftKey) {
                  let prompts = handle.props.history
                  if (prompts.length === 0) return
                  event.preventDefault()
                  recall = Math.min(prompts.length - 1, recall + 1)
                  setText(prompts[prompts.length - 1 - recall])
                  return
                }
                if (event.key === 'ArrowDown' && recall >= 0) {
                  event.preventDefault()
                  recall--
                  setText(recall >= 0 ? handle.props.history[handle.props.history.length - 1 - recall] : '')
                  return
                }
                if (event.key !== 'Enter' || event.shiftKey) return
                if (usesTouchKeyboard() && !event.metaKey && !event.ctrlKey) return
                event.preventDefault()
                if (event.repeat) return
                send((event.metaKey || event.ctrlKey) && handle.props.stoppable ? 'interrupt' : 'queue')
              }),
            ]}
          />
          <div class="composer-actions">
            <AttachMenu variant="composer" onFiles={attach} />
            <button
              type="button"
              class="composer-tool"
              aria-pressed={keysOpen ? 'true' : 'false'}
              aria-label="Send a key to the terminal"
              title="Send a key to the terminal, for permission prompts and menus"
              mix={on('click', () => {
                keysOpen = !keysOpen
                handle.update()
              })}
            >
              <Icon name="keyboard" size={16} />
            </button>
            {stoppable && (working || waiting) && (
              <button type="button" class="composer-stop" aria-label="Interrupt Claude" title="Interrupt Claude (Esc)" disabled={stopping} mix={on('click', stop)}>
                {stoppingSlowly ? <Spinner size={13} /> : <Icon name="stop" size={13} />}
              </button>
            )}
            <button
              type="submit"
              class="composer-send"
              aria-label={busy ? 'Queue message' : 'Send message'}
              title={busy ? 'Queue message (Enter)' : 'Send (Enter)'}
              disabled={uploading || !hasText}
              mix={on('pointerdown', (event) => event.preventDefault())}
            >
              {uploading || (sendingSlowly && inFlight > 0 && !hasText) ? <Spinner size={15} /> : <Icon name="arrowUp" size={16} />}
            </button>
          </div>
        </form>
        <div class="composer-hint">
          <span>
            <kbd>Enter</kbd> {busy ? 'queue' : 'send'}
          </span>
          <span>
            <kbd>Shift</kbd>
            <kbd>Enter</kbd> new line
          </span>
          {busy && stoppable ? (
            <>
              <span>
                <kbd>{isMac() ? '⌘' : 'Ctrl'}</kbd>
                <kbd>Enter</kbd> interrupt and send
              </span>
              <span>
                <kbd>Esc</kbd> interrupt
              </span>
            </>
          ) : (
            <span>
              <kbd>↑</kbd> last message
            </span>
          )}
          <span>
            <kbd>/</kbd> focus
          </span>
        </div>
      </div>
    )
  }
}

const messageLimitBytes = 100 << 10

function isMac() {
  return typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent)
}
