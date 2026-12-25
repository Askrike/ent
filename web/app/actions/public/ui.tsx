import { navigate, on, ref } from 'remix/component'
import type { Handle, RemixNode } from 'remix/component'

import { errorMessage, type ServerLink } from './api.ts'
import { asSentence, asTypedName, invalidNameMessage, percent, stateLabels, transitionalStates } from './format.ts'
import { Icon, type IconName } from './icons.tsx'
import { browserCliPlatform, cliPlatforms, installCliCommand, type CliPlatform } from './install-cli.ts'
import { inAppDestination } from './local-links.ts'
import { isQuietPop, quietBack, whenQuietBacksSettle } from './quiet-back.ts'
import { sameOriginPath } from './page-format.ts'

export function StatusPill(handle: Handle<{ state: string; label?: string }>) {
  return () => {
    let { state, label } = handle.props
    return (
      <span class={`pill tone-${state}`} data-transitional={transitionalStates.has(state) || state === 'building' ? '' : undefined}>
        <span class="dot" />
        {label ?? stateLabels[state] ?? state}
      </span>
    )
  }
}

export function SandboxStatusPill(handle: Handle<{ sandbox: { state: string; workerOffline?: boolean } }>) {
  return () => {
    let { state, workerOffline } = handle.props.sandbox
    if (workerOffline && state !== 'stopped' && state !== 'error') return <StatusPill state="offline" label="Worker offline" />
    if (workerOffline && state === 'stopped') return <StatusPill state={state} label="Worker offline" />
    return <StatusPill state={state} />
  }
}

export function Spinner(handle: Handle<{ size?: number }>) {
  return () => <Icon name="spinner" size={handle.props.size ?? 14} class="spin" />
}

export function prefersAutofocus() {
  return typeof matchMedia === 'function' && !matchMedia('(pointer: coarse)').matches
}

export function focusComposerIfLost() {
  if (!prefersAutofocus()) return
  if (document.activeElement !== document.body && document.activeElement !== null) return
  document.querySelector<HTMLTextAreaElement>('.transcript-dock textarea')?.focus({ preventScroll: true })
}

const doubleClickGrace = 500

let lastPressed: { element: HTMLElement; at: number } | null = null

if (typeof document !== 'undefined') {
  document.addEventListener(
    'pointerdown',
    (event) => {
      let element = event.target instanceof Element ? event.target.closest<HTMLElement>('button, a[href], summary, [role="button"], [role="menuitem"]') : null
      lastPressed = element ? { element, at: performance.now() } : null
    },
    { capture: true, passive: true },
  )
}

function focusedOrPressedElement() {
  let active = document.activeElement
  if (active instanceof HTMLElement && active !== document.body) return active
  if (lastPressed && lastPressed.element.isConnected && performance.now() - lastPressed.at < 1000) return lastPressed.element
  return null
}

const heldEnterWatchMs = 3000

function ignoreHeldEnterOn(target: HTMLElement) {
  let watch = new AbortController()
  window.addEventListener(
    'keydown',
    (event) => {
      if (event.key !== 'Enter') return
      if (!event.repeat) return watch.abort()
      if (event.target !== target) return
      event.preventDefault()
      event.stopPropagation()
    },
    { capture: true, signal: watch.signal },
  )
  window.addEventListener('keyup', (event) => event.key === 'Enter' && watch.abort(), { capture: true, signal: watch.signal })
  setTimeout(() => watch.abort(), heldEnterWatchMs)
}

export function Dialog(
  handle: Handle<{
    open: boolean
    onClose: () => void
    title: RemixNode
    description?: RemixNode
    icon?: IconName
    tone?: 'danger'
    wide?: boolean
    children?: RemixNode
    footer?: RemixNode
  }>,
) {
  let element: HTMLDialogElement | undefined
  let titleId = `dialog-title-${handle.id}`
  let descriptionId = `dialog-description-${handle.id}`

  let historyKey = `dialog-${handle.id}`

  function ownsHistoryEntry() {
    return history.state?.dialog === historyKey
  }

  let pushedHistoryEntry = false
  let openedAt = 0

  function secondClickOfOpener(event: MouseEvent) {
    return event.detail > 1 && performance.now() - openedAt < doubleClickGrace
  }

  function leftoverEnterOfOpener(event: KeyboardEvent) {
    if (event.key !== 'Enter' || event.isComposing) return false
    if (performance.now() - openedAt < doubleClickGrace) return true
    return event.repeat && !(event.target instanceof HTMLTextAreaElement)
  }

  let opener: HTMLElement | null = null
  let openerSection: HTMLElement | null = null

  function returnFocus() {
    let target = opener
    let section = openerSection
    opener = null
    openerSection = null
    if (document.activeElement !== document.body && document.activeElement !== null) return
    let closedMenu = target?.closest('details:not([open])')
    if (closedMenu) target = closedMenu.querySelector<HTMLElement>(':scope > summary')
    if (target?.isConnected) {
      target.focus({ preventScroll: true })
      ignoreHeldEnterOn(target)
      return
    }
    if (!section?.isConnected || !prefersAutofocus()) return
    let candidates = Array.from(section.querySelectorAll<HTMLElement>(tabbableSelector)).filter(isTabbable)
    let fallback = candidates.find((element) => element.matches('input, textarea')) ?? candidates[0]
    fallback?.focus({ preventScroll: true })
  }

  function sync() {
    if (!element) return
    if (handle.props.open) {
      if (!element.open) {
        opener = focusedOrPressedElement()
        openerSection = opener?.closest('section, .card') ?? null
        element.showModal()
        openedAt = performance.now()
        if (!element.querySelector('[autofocus]')) element.focus()
      }
      if (!pushedHistoryEntry) {
        pushedHistoryEntry = true
        whenQuietBacksSettle(() => {
          if (handle.props.open && !ownsHistoryEntry()) history.pushState({ ...history.state, dialog: historyKey }, '')
        })
      }
      return
    }
    if (element.open) {
      element.close()
      if (document.activeElement instanceof HTMLElement && document.activeElement !== document.body) ignoreHeldEnterOn(document.activeElement)
    }
    if (pushedHistoryEntry) {
      pushedHistoryEntry = false
      if (ownsHistoryEntry()) {
        quietBack()
        whenQuietBacksSettle(returnFocus)
      } else returnFocus()
    }
  }

  function leaveThroughLink(event: MouseEvent) {
    if (event.defaultPrevented || !pushedHistoryEntry || !ownsHistoryEntry()) return
    let link = event.target instanceof Element ? event.target.closest('a[href]') : null
    if (!(link instanceof HTMLAnchorElement)) return
    let destination = inAppDestination(event, { href: link.href, target: link.target, download: link.hasAttribute('download'), documentLoad: link.hasAttribute('data-rmx-document') }, location.href)
    if (!destination) return
    event.preventDefault()
    pushedHistoryEntry = false
    quietBack()
    whenQuietBacksSettle(() => setTimeout(() => navigate(destination).catch(() => {})))
    handle.props.onClose()
  }

  handle.queueTask(() => {
    window.addEventListener(
      'popstate',
      () => {
        if (isQuietPop()) return
        if (handle.props.open && !ownsHistoryEntry()) handle.props.onClose()
      },
      { signal: handle.signal },
    )
    handle.signal.addEventListener('abort', () => {
      if (pushedHistoryEntry && ownsHistoryEntry()) quietBack()
    })
  })

  return () => {
    handle.queueTask(sync)
    let { open, title, description, icon, tone, wide, children, footer } = handle.props
    return (
      <dialog
        class={wide ? 'dialog wide' : 'dialog'}
        tabIndex={-1}
        role={tone === 'danger' ? 'alertdialog' : undefined}
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={description ? descriptionId : undefined}
        mix={[
          ref((node) => {
            if (element === node) return sync()
            element = node
            node.addEventListener(
              'click',
              (event) => {
                if (secondClickOfOpener(event)) {
                  event.preventDefault()
                  event.stopPropagation()
                }
              },
              { capture: true, signal: handle.signal },
            )
            node.addEventListener('click', leaveThroughLink, { signal: handle.signal })
            node.addEventListener(
              'keydown',
              (event) => {
                if (leftoverEnterOfOpener(event)) {
                  event.preventDefault()
                  event.stopPropagation()
                }
              },
              { capture: true, signal: handle.signal },
            )
            sync()
          }),
          on('cancel', (event) => {
            event.preventDefault()
            handle.props.onClose()
          }),
          on('close', () => {
            if (handle.props.open) handle.props.onClose()
          }),
          on('mousedown', (event) => {
            if (secondClickOfOpener(event)) event.preventDefault()
            else if (event.target === element) handle.props.onClose()
          }),
        ]}
      >
        {open && (
          <div class="dialog-inner">
            <div class="dialog-header">
              {icon && (
                <div class={tone === 'danger' ? 'dialog-header-icon danger' : 'dialog-header-icon'}>
                  <Icon name={icon} size={18} />
                </div>
              )}
              <div class="spacer">
                <h2 class="dialog-title" id={titleId}>
                  {title}
                </h2>
                {description && (
                  <p class="dialog-description" id={descriptionId}>
                    {description}
                  </p>
                )}
              </div>
              <button type="button" class="icon-btn" aria-label="Close" mix={on('click', () => handle.props.onClose())}>
                <Icon name="x" />
              </button>
            </div>
            <div class="dialog-body">{children}</div>
            {footer && <div class="dialog-footer">{footer}</div>}
          </div>
        )}
      </dialog>
    )
  }
}

export const slowAfterMs = 300

export async function pageLeaving() {
  let transition = typeof navigation === 'undefined' ? null : navigation.transition
  if (!transition) return
  try {
    await transition.finished
  } catch {}
}

export function ConfirmDialog(
  handle: Handle<{
    open: boolean
    title: string
    body: RemixNode
    confirmLabel: string
    confirmIcon?: IconName
    onConfirm: () => Promise<void> | void
    onClose: () => void
  }>,
) {
  let pending = false
  let slow = false

  return () => {
    let { open, title, body, confirmLabel } = handle.props
    return (
      <Dialog
        open={open}
        onClose={() => {
          if (!pending) handle.props.onClose()
        }}
        title={title}
        icon="alert"
        tone="danger"
        footer={
          <>
            <button
              type="button"
              class="btn btn-ghost"
              disabled={slow}
              autofocus={prefersAutofocus()}
              mix={on('click', () => {
                if (!pending) handle.props.onClose()
              })}
            >
              Cancel
            </button>
            <button
              type="button"
              class="btn btn-danger-solid"
              disabled={slow}
              mix={on('click', async () => {
                if (pending) return
                pending = true
                let slowTimer = setTimeout(() => {
                  slow = true
                  handle.update()
                }, slowAfterMs)
                try {
                  await handle.props.onConfirm()
                  await pageLeaving()
                } finally {
                  clearTimeout(slowTimer)
                  pending = false
                  slow = false
                  handle.update()
                }
              })}
            >
              {slow ? <Spinner /> : <Icon name={handle.props.confirmIcon ?? 'trash'} size={14} />}
              {confirmLabel}
            </button>
          </>
        }
      >
        <div class="muted">{body}</div>
      </Dialog>
    )
  }
}

export function lowercaseInPlace(input: HTMLInputElement) {
  return rewriteInPlace(input, input.value.toLowerCase())
}

export function nameInPlace(input: HTMLInputElement) {
  return rewriteInPlace(input, asTypedName(input.value))
}

function rewriteInPlace(input: HTMLInputElement, rewritten: string) {
  if (rewritten !== input.value) {
    let { selectionStart, selectionEnd } = input
    input.value = rewritten
    input.setSelectionRange(selectionStart, selectionEnd)
  }
  return rewritten
}

export function rovingIndex(key: string, index: number, count: number) {
  if (count === 0) return null
  if (key === 'ArrowRight' || key === 'ArrowDown') return (index + 1) % count
  if (key === 'ArrowLeft' || key === 'ArrowUp') return (index - 1 + count) % count
  if (key === 'Home') return 0
  if (key === 'End') return count - 1
  return null
}

export function moveRovingFocus(event: KeyboardEvent, selector: string) {
  let group = event.currentTarget as HTMLElement
  let items = Array.from(group.querySelectorAll<HTMLElement>(selector)).filter((item) => !item.matches(':disabled'))
  let index = items.indexOf(document.activeElement as HTMLElement)
  let next = rovingIndex(event.key, Math.max(index, 0), items.length)
  if (next === null) return null
  event.preventDefault()
  items[next].focus()
  return items[next]
}

const tabbableSelector =
  'a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), [tabindex]'

function isTabbable(element: HTMLElement) {
  return element.tabIndex >= 0 && element.checkVisibility() && !element.closest('[inert]')
}

export function focusOutOf(container: HTMLElement) {
  let outside = Array.from(document.querySelectorAll<HTMLElement>(tabbableSelector)).filter(
    (element) => !container.contains(element) && isTabbable(element),
  )
  let next =
    outside.find((element) => container.compareDocumentPosition(element) & Node.DOCUMENT_POSITION_FOLLOWING) ??
    outside.findLast((element) => container.compareDocumentPosition(element) & Node.DOCUMENT_POSITION_PRECEDING)
  if (next) next.focus()
  else (document.activeElement as HTMLElement | null)?.blur()
}

export function scrollParent(element: HTMLElement) {
  for (let parent = element.parentElement; parent; parent = parent.parentElement) {
    let overflow = getComputedStyle(parent).overflowY
    if ((overflow === 'auto' || overflow === 'scroll') && parent.scrollHeight > parent.clientHeight) return parent
  }
  return document.scrollingElement as HTMLElement | null
}

export function holdInPlace(element: HTMLElement | null, top: number | undefined) {
  if (!element || top === undefined) return
  let shift = element.getBoundingClientRect().top - top
  if (Math.abs(shift) >= 1) scrollParent(element)?.scrollBy(0, shift)
}

export function revealSelectedTab(list: HTMLElement | null) {
  let selected = list?.querySelector<HTMLElement>('[role="tab"][aria-selected="true"], a[aria-current="page"]')
  if (!list || !selected) return
  let listBox = list.getBoundingClientRect()
  let tabBox = selected.getBoundingClientRect()
  if (tabBox.left >= listBox.left && tabBox.right <= listBox.right) return
  list.scrollLeft += tabBox.left - listBox.left - (listBox.width - tabBox.width) / 2
}

export async function writeClipboard(value: string) {
  try {
    await navigator.clipboard.writeText(value)
    return
  } catch {}
  let textarea = document.createElement('textarea')
  textarea.value = value
  textarea.style.position = 'fixed'
  textarea.style.opacity = '0'
  document.body.append(textarea)
  textarea.select()
  document.execCommand('copy')
  textarea.remove()
}

export function CopyButton(handle: Handle<{ value: string; label?: string; name?: string; class?: string }>) {
  let copied = false
  let timer: ReturnType<typeof setTimeout> | undefined
  handle.signal.addEventListener('abort', () => clearTimeout(timer))

  return () => (
    <button
      type="button"
      class={handle.props.label ? `btn btn-sm ${handle.props.class ?? ''}` : `icon-btn copy ${handle.props.class ?? ''}`}
      aria-label={handle.props.name ?? handle.props.label ?? 'Copy to clipboard'}
      title="Copy to clipboard"
      mix={on('click', async () => {
        await writeClipboard(handle.props.value)
        copied = true
        handle.update()
        clearTimeout(timer)
        timer = setTimeout(() => {
          copied = false
          handle.update()
        }, 1600)
      })}
    >
      <Icon name={copied ? 'check' : 'copy'} size={14} class={copied ? 'copied' : undefined} />
      {handle.props.label && (copied ? 'Copied' : handle.props.label)}
    </button>
  )
}

function copyValue(code: string) {
  return code.split('\n').filter((line) => !line.startsWith('#')).join('\n')
}

function copyName(value: string) {
  let lines = value.split('\n')
  if (lines.length === 1) return `Copy ${lines[0]}`
  return `Copy ${lines[0]} and ${lines.length - 1} more ${lines.length === 2 ? 'line' : 'lines'}`
}

export function CodeBlock(handle: Handle<{ code: string; prompt?: boolean; wrap?: boolean; hero?: boolean; copy?: boolean; copyName?: string }>) {
  return () => {
    let { code, prompt = true, wrap, hero, copy = true } = handle.props
    let classes = ['code', wrap ? 'wrap' : '', hero ? 'hero' : ''].filter(Boolean).join(' ')
    return (
      <div class={classes}>
        <pre>
          <code>
            {code.split('\n').map((line, index) => (
              <div key={index}>
                {line.startsWith('#') ? (
                  <span class="comment">{line}</span>
                ) : (
                  <>
                    {prompt && <span class="prompt">$ </span>}
                    {line}
                  </>
                )}
              </div>
            ))}
          </code>
        </pre>
        {copy && <CopyButton value={copyValue(code)} name={handle.props.copyName ?? copyName(copyValue(code))} />}
      </div>
    )
  }
}

export function InstallCli(handle: Handle<{ title?: string; next?: RemixNode }>) {
  let platform: CliPlatform = 'unix'
  let origin = ''

  handle.queueTask(() => {
    platform = browserCliPlatform()
    origin = location.origin
    handle.update()
  })

  function choose(next: CliPlatform) {
    platform = next
    handle.update()
  }

  return () => {
    let current = cliPlatforms.find((item) => item.key === platform) ?? cliPlatforms[0]
    let command = origin ? installCliCommand(platform, origin) : ''
    return (
      <div class="install-cli">
        <div class="install-cli-head">
          <span class="install-cli-title">
            <Icon name="download" size={14} />
            {handle.props.title ?? 'Install the ent CLI'}
          </span>
          <div
            class="install-cli-os"
            role="tablist"
            aria-label="Your computer’s system"
            mix={on('keydown', (event) => {
              let next = moveRovingFocus(event, '[role="tab"]')
              if (next) choose(next.dataset.platform as CliPlatform)
            })}
          >
            {cliPlatforms.map((item) => (
              <button
                key={item.key}
                type="button"
                role="tab"
                data-platform={item.key}
                aria-selected={platform === item.key ? 'true' : 'false'}
                tabIndex={platform === item.key ? 0 : -1}
                mix={on('click', () => choose(item.key))}
              >
                {item.label}
              </button>
            ))}
          </div>
        </div>
        <span class="hint">Paste this into {current.shell} on your computer:</span>
        {command ? <CodeBlock code={command} prompt={platform === 'unix'} wrap /> : <div class="code install-cli-pending" aria-hidden="true" />}
        <span class="hint install-cli-next">{handle.props.next ?? (
            <>
              It signs you in with GitHub and sets up Claude. After that, run <code>ent claude</code> to work with Claude in a sandbox.
            </>
          )}</span>
      </div>
    )
  }
}

export function Meter(
  handle: Handle<{ label: string; icon?: IconName; value: number; max: number; display: RemixNode; animated?: boolean; calm?: boolean }>,
) {
  return () => {
    let { label, icon, value, max, display, animated, calm } = handle.props
    let pct = percent(value, max)
    let tone = calm ? undefined : pct >= 90 ? 'danger' : pct >= 75 ? 'warn' : undefined
    return (
      <div class="meter">
        <div class="meter-head">
          <span class="meter-label">
            {icon && <Icon name={icon} size={13} />}
            {label}
          </span>
          <span class="meter-value">{display}</span>
        </div>
        <div class="bar" data-tone={tone} data-animated={animated ? '' : undefined} role="meter" aria-valuenow={Math.round(pct)} aria-valuemin={0} aria-valuemax={100} aria-label={label}>
          <span style={{ width: `${pct}%` }} />
        </div>
      </div>
    )
  }
}

export function Switch(handle: Handle<{ checked: boolean; label: string; onChange: (checked: boolean) => void; disabled?: boolean }>) {
  return () => (
    <button
      type="button"
      role="switch"
      class="switch"
      aria-checked={handle.props.checked ? 'true' : 'false'}
      aria-label={handle.props.label}
      disabled={handle.props.disabled}
      mix={on('click', () => handle.props.onChange(!handle.props.checked))}
    />
  )
}

function ServerLinkAnchor(handle: Handle<{ link: ServerLink }>) {
  return () => {
    let { link } = handle.props
    let local = typeof location === 'undefined' ? null : sameOriginPath(link.href, location.origin)
    return local ? (
      <a class="link" href={local}>
        {link.label}
      </a>
    ) : (
      <a class="link" href={link.href} data-rmx-document="">
        {link.label}
      </a>
    )
  }
}

export function ErrorText(handle: Handle<{ message: string | null | undefined; link?: ServerLink }>) {
  return () =>
    handle.props.message ? (
      <div class="error-text" role="alert">
        <Icon name="alert" size={14} />
        <span>
          {asSentence(handle.props.message)}
          {handle.props.link && (
            <>
              {' '}
              <ServerLinkAnchor link={handle.props.link} />
            </>
          )}
        </span>
      </div>
    ) : null
}

export function invalidNameShownInline(show: (message: string) => void) {
  return on<HTMLInputElement>('invalid', (event) => {
    event.preventDefault()
    let input = event.currentTarget
    show(invalidNameMessage(input.value))
    input.focus()
  })
}

export function selectAllAfterFocus(input: HTMLInputElement) {
  input.select()
  requestAnimationFrame(() => {
    if (document.activeElement === input) input.select()
  })
}

export const namePattern = '(?=.*[a-z])[a-z0-9]([a-z0-9\\-]{0,38}[a-z0-9])?'

export function RenameDialog(
  handle: Handle<{
    open: boolean
    title: string
    description?: string
    name: string
    hint: RemixNode
    label?: string
    submitLabel?: string
    pattern?: string
    patternTitle?: string
    optional?: boolean
    onClose: () => void
    onRename: (name: string) => Promise<void>
  }>,
) {
  let error: string | null = null
  let pending = false
  let slow = false
  let wasOpen = false
  let formId = `rename-${handle.id}`
  let selectOnFocus = false

  function close() {
    if (!pending) handle.props.onClose()
  }

  return () => {
    let {
      open,
      title,
      description,
      name,
      hint,
      label = 'Name',
      submitLabel = 'Rename',
      pattern = namePattern,
      patternTitle = 'Lowercase letters, digits and dashes, up to 40 characters, with at least one letter',
      optional = false,
    } = handle.props
    if (open && !wasOpen) {
      error = null
      selectOnFocus = true
    }
    wasOpen = open
    return (
      <Dialog
        open={open}
        onClose={close}
        icon="pencil"
        title={title}
        description={description}
        footer={
          <>
            <button type="button" class="btn btn-ghost" disabled={slow} mix={on('click', close)}>
              Cancel
            </button>
            <button type="submit" form={formId} class="btn btn-primary" disabled={slow}>
              {slow && <Spinner />}
              {submitLabel}
            </button>
          </>
        }
      >
        <form
          id={formId}
          class="stack"
          mix={on('submit', async (event) => {
            event.preventDefault()
            let next = String(new FormData(event.currentTarget).get('name') ?? '').trim()
            if (pending) return
            if (next === handle.props.name.trim()) return close()
            pending = true
            let slowTimer = setTimeout(() => {
              slow = true
              handle.update()
            }, slowAfterMs)
            try {
              await handle.props.onRename(next)
              error = null
              await pageLeaving()
            } catch (caught) {
              error = errorMessage(caught)
            }
            clearTimeout(slowTimer)
            pending = false
            slow = false
            handle.update()
          })}
        >
          <label class="field">
            <span class="label">{label}</span>
            <input
              class="input"
              name="name"
              defaultValue={name}
              required={!optional}
              autofocus
              pattern={pattern}
              maxLength={40}
              title={patternTitle}
              mix={[
                on('focus', (event) => {
                  if (!selectOnFocus) return
                  selectOnFocus = false
                  selectAllAfterFocus(event.currentTarget)
                }),
                on('input', (event) => {
                  if (pattern === namePattern) nameInPlace(event.currentTarget)
                  if (error) {
                    error = null
                    handle.update()
                  }
                }),
                ...(pattern === namePattern
                  ? [
                      invalidNameShownInline((message) => {
                        error = message
                        handle.update()
                      }),
                    ]
                  : []),
              ]}
            />
            <span class="hint">{hint}</span>
          </label>
          <ErrorText message={error} />
        </form>
      </Dialog>
    )
  }
}

export function StatTile(handle: Handle<{ label: string; children?: RemixNode }>) {
  return () => (
    <div class="stat-tile">
      <span class="stat-label">{handle.props.label}</span>
      <span class="stat-value">{handle.props.children}</span>
    </div>
  )
}

export function ToggleCard(
  handle: Handle<{
    id?: string
    icon: IconName
    title: string
    enabled: boolean
    busy: boolean
    error?: string | null
    onChange: (enabled: boolean) => void
    children?: RemixNode
  }>,
) {
  let wanted: boolean | null = null
  let sawBusy = false
  return () => {
    let { id, icon, title, busy, error, onChange, children } = handle.props
    if (busy) sawBusy = true
    else if (sawBusy) {
      sawBusy = false
      wanted = null
    }
    let enabled = wanted ?? handle.props.enabled
    let titleId = `${id ?? `toggle-card-${handle.id}`}-title`
    return (
      <section id={id} class="card settings-section" aria-labelledby={titleId}>
        <div class="card-body stack">
          <div class="integration-head">
            <div class="integration-logo">
              <Icon name={icon} size={20} />
            </div>
            <div class="spacer">
              <h2 class="integration-title" id={titleId}>
                {title}
                {enabled ? <span class="badge success">On</span> : <span class="badge">Off</span>}
              </h2>
              <p class="muted small" style={{ marginTop: '4px' }}>
                {children}
              </p>
            </div>
            <Switch
              checked={enabled}
              label={title}
              onChange={(next) => {
                if (busy) return
                onChange(next)
                wanted = next
                handle.update()
              }}
            />
          </div>
          <ErrorText message={error} />
        </div>
      </section>
    )
  }
}

export interface MenuItem {
  label: string
  icon?: IconName
  tone?: 'danger'
  disabled?: boolean
  href?: string
  onSelect?: () => void
}

const dismissTapWindowMs = 600

function swallowNextClick() {
  let timer = setTimeout(stopSwallowing, dismissTapWindowMs)
  function swallow(event: MouseEvent) {
    event.preventDefault()
    event.stopPropagation()
    stopSwallowing()
  }
  function stopSwallowing() {
    clearTimeout(timer)
    window.removeEventListener('click', swallow, true)
    window.removeEventListener('pointercancel', stopSwallowing, true)
  }
  window.addEventListener('click', swallow, true)
  window.addEventListener('pointercancel', stopSwallowing, true)
}

export function dismissOnOutside(handle: Pick<Handle, 'queueTask' | 'signal'>, current: () => HTMLDetailsElement | null) {
  function close() {
    let details = current()
    if (details) details.open = false
  }

  handle.queueTask(() => {
    document.addEventListener(
      'pointerdown',
      (event) => {
        let details = current()
        if (!details?.open || details.contains(event.target as Node)) return
        close()
        if (event.pointerType === 'touch') swallowNextClick()
      },
      { signal: handle.signal },
    )
    document.addEventListener(
      'keydown',
      (event) => {
        let details = current()
        if (event.key !== 'Escape' || !details?.open) return
        close()
        details.querySelector('summary')?.focus()
      },
      { signal: handle.signal },
    )
  })

  return close
}

function menuItems(details: HTMLDetailsElement) {
  return Array.from(details.querySelectorAll<HTMLElement>('[role="menuitem"]')).filter((item) => !item.matches(':disabled'))
}

function moveInMenu(event: KeyboardEvent, details: HTMLDetailsElement) {
  let items = menuItems(details)
  if (items.length === 0) return
  if (event.target instanceof HTMLElement && event.target.matches('summary')) {
    if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return
    event.preventDefault()
    details.open = true
    items[event.key === 'ArrowDown' ? 0 : items.length - 1].focus()
    return
  }
  let next = rovingIndex(event.key, Math.max(items.indexOf(document.activeElement as HTMLElement), 0), items.length)
  if (next === null) return
  event.preventDefault()
  items[next].focus()
}

function focusFirstItemWhenOpenedByKeyboard(details: HTMLDetailsElement) {
  let summary = details.querySelector('summary')
  if (!details.open || !summary || document.activeElement !== summary || !summary.matches(':focus-visible')) return
  menuItems(details)[0]?.focus()
}

export function MoreMenu(handle: Handle<{ label: string; items: MenuItem[]; children?: RemixNode }>) {
  let details: HTMLDetailsElement | null = null
  let close = dismissOnOutside(handle, () => details)

  return () => {
    let { label, items, children } = handle.props
    return (
      <details
        class="more-menu"
        mix={[
          ref((node) => (details = node as HTMLDetailsElement)),
          on('keydown', (event) => {
            if (details) moveInMenu(event, details)
          }),
          on('toggle', () => {
            if (details) focusFirstItemWhenOpenedByKeyboard(details)
          }),
          on('focusout', (event) => {
            if (details?.open && event.relatedTarget instanceof Node && !details.contains(event.relatedTarget)) details.open = false
          }),
        ]}
      >
        <summary class="icon-btn" aria-label={label} title={label}>
          <Icon name="more" size={16} />
        </summary>
        <div class="more-menu-list" role="menu">
          {children}
          {items.map((item) =>
            item.href ? (
              <a key={item.label} class="more-menu-item" role="menuitem" href={item.href} mix={on('click', close)}>
                {item.icon && <Icon name={item.icon} size={14} />}
                {item.label}
              </a>
            ) : (
              <button
                key={item.label}
                type="button"
                class="more-menu-item"
                role="menuitem"
                data-tone={item.tone}
                disabled={item.disabled}
                mix={on('click', () => {
                  close()
                  item.onSelect?.()
                })}
              >
                {item.icon && <Icon name={item.icon} size={14} />}
                {item.label}
              </button>
            ),
          )}
        </div>
      </details>
    )
  }
}
