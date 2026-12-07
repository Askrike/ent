import { on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { errorMessage } from './api.ts'
import { Icon } from './icons.tsx'
import { sendKeys, sendText, type SessionTarget } from './session-input.ts'
import { toast } from './toast.ts'
import { Spinner } from './ui.tsx'

const maxHeight = 220

function draftKey(sessionId: string) {
  return `bat-draft:${sessionId}`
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

export function Composer(
  handle: Handle<{
    target: SessionTarget
    working: boolean
    waiting: boolean
    queued: number
    history: string[]
    onSubmit: (text: string) => () => void
    onStopped: () => void
  }>,
) {
  let text = readDraft(handle.props.target.sessionId)
  let sending = false
  let stopping = false
  let keysOpen = false
  let field: HTMLTextAreaElement | null = null
  let recall = -1
  let draftSession = handle.props.target.sessionId

  function resize() {
    if (!field) return
    field.style.height = 'auto'
    field.style.height = `${Math.min(field.scrollHeight, maxHeight)}px`
    field.style.overflowY = field.scrollHeight > maxHeight ? 'auto' : 'hidden'
  }

  function setText(next: string) {
    text = next
    if (field) field.value = next
    writeDraft(handle.props.target.sessionId, next)
    resize()
    handle.update()
  }

  async function send() {
    let prompt = text.trim()
    if (!prompt || sending) return
    sending = true
    let rollback = handle.props.onSubmit(prompt)
    recall = -1
    setText('')
    try {
      await sendText(handle.props.target, prompt)
    } catch (error) {
      rollback()
      if (!text) setText(prompt)
      toast.error('Could not send message', errorMessage(error))
    }
    sending = false
    handle.update()
    field?.focus()
  }

  async function stop() {
    if (stopping) return
    stopping = true
    handle.update()
    try {
      await sendKeys(handle.props.target, ['Escape'])
      handle.props.onStopped()
    } catch (error) {
      toast.error('Could not interrupt Claude', errorMessage(error))
    }
    stopping = false
    handle.update()
  }

  async function pressKey(keys: string[]) {
    try {
      await sendKeys(handle.props.target, keys)
    } catch (error) {
      toast.error('Could not send key', errorMessage(error))
    }
  }

  function focusIfDesktop() {
    if (!window.matchMedia('(pointer: coarse)').matches) field?.focus()
  }

  handle.queueTask(() => {
    resize()
    focusIfDesktop()
    document.addEventListener(
      'keydown',
      (event) => {
        let target = event.target as HTMLElement | null
        let typing = target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable)
        if (event.key === '/' && !typing && !event.metaKey && !event.ctrlKey && !event.altKey) {
          event.preventDefault()
          field?.focus()
        }
      },
      { signal: handle.signal },
    )
  })

  return () => {
    let { working, waiting, queued, history, target } = handle.props
    if (draftSession !== target.sessionId) {
      draftSession = target.sessionId
      text = readDraft(target.sessionId)
      recall = -1
      handle.queueTask(() => {
        if (field) field.value = text
        resize()
      })
    }
    let hasText = text.trim().length > 0
    let placeholder = waiting
      ? 'Claude is waiting for you above…'
      : working
      ? queued > 0
        ? `${queued} queued · add another…`
        : 'Queue a message…'
      : 'Message Claude…'

    return (
      <div class="composer-wrap">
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
          mix={on('submit', (event) => {
            event.preventDefault()
            send()
          })}
        >
          <textarea
            class="composer-input"
            rows={1}
            value={text}
            placeholder={placeholder}
            aria-label="Message Claude"
            enterkeyhint="send"
            mix={[
              ref((node) => {
                field = node
              }),
              on('input', (event) => {
                text = event.currentTarget.value
                recall = -1
                writeDraft(handle.props.target.sessionId, text)
                resize()
                handle.update()
              }),
              on('keydown', (event) => {
                if (event.isComposing) return
                if (event.key === 'Escape' && (handle.props.working || handle.props.waiting) && !text) {
                  event.preventDefault()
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
                if (window.matchMedia('(pointer: coarse)').matches && !event.metaKey && !event.ctrlKey) return
                event.preventDefault()
                send()
              }),
            ]}
          />
          <div class="composer-actions">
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
            {(working || waiting) && (
              <button type="button" class="composer-stop" aria-label="Interrupt Claude" title="Interrupt Claude (Esc)" disabled={stopping} mix={on('click', stop)}>
                {stopping ? <Spinner size={13} /> : <Icon name="stop" size={13} />}
              </button>
            )}
            <button
              type="submit"
              class="composer-send"
              aria-label={working ? 'Queue message' : 'Send message'}
              title={working ? 'Queue message (Enter)' : 'Send (Enter)'}
              disabled={sending || !hasText}
            >
              {sending ? <Spinner size={15} /> : <Icon name="arrowUp" size={16} />}
            </button>
          </div>
        </form>
        <div class="composer-hint">
          <span>
            <kbd>Enter</kbd> {working ? 'queue' : 'send'}
          </span>
          <span>
            <kbd>Shift</kbd>
            <kbd>Enter</kbd> new line
          </span>
          {working ? (
            <span>
              <kbd>Esc</kbd> interrupt
            </span>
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
