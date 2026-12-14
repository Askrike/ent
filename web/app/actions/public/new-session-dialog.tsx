import { on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage, mySandboxesPath } from './api.ts'
import { AttachMenu } from './attach-menu.tsx'
import { AttachmentList, AttachmentStrip, clipboardFiles, dropZone, withAttachments } from './attachments.tsx'
import { Icon } from './icons.tsx'
import type { IconName } from './icons.tsx'
import { altShortcutLabel, applePlatform, type Shortcut } from './shortcuts.ts'
import { byUpdated, sessionHref, shortenPath } from './session-format.ts'
import { accountDefaultModel, modelOptions } from './session-models.ts'
import type { ClaudeSession, Integrations, Sandbox, SessionFolders } from './types.ts'
import { Dialog, ErrorText, Spinner, prefersAutofocus } from './ui.tsx'

const home = '~'
const otherFolder = '\u0000other'
const recentFolderLimit = 5

const repoCache = new Map<string, string[]>()
let runningCache: ComposerSandbox[] | null = null
let defaultModelCache: string | null = null

const memoryKey = 'bat-new-session'
const draftKey = 'bat-new-session-draft'

function readDraft() {
  flushDraft()
  try {
    return sessionStorage.getItem(draftKey) ?? ''
  } catch {
    return ''
  }
}

let draftTimer: ReturnType<typeof setTimeout> | undefined
let pendingDraft: string | null = null

function writeDraft(text: string) {
  clearTimeout(draftTimer)
  pendingDraft = null
  try {
    if (text) sessionStorage.setItem(draftKey, text)
    else sessionStorage.removeItem(draftKey)
  } catch {}
}

function saveDraftSoon(text: string) {
  clearTimeout(draftTimer)
  pendingDraft = text
  draftTimer = setTimeout(flushDraft, 400)
}

function flushDraft() {
  if (pendingDraft !== null) writeDraft(pendingDraft)
}

if (typeof window !== 'undefined') window.addEventListener('pagehide', flushDraft)

export interface Remembered {
  sandboxId?: string
  model?: string
  folders?: Record<string, string>
}

const rememberedCookie = 'bat_new_session'
const rememberedFolderLimit = 12

export function rememberedFromCookies(cookieHeader: string | null): Remembered {
  let match = cookieHeader?.match(new RegExp(`(?:^|;\\s*)${rememberedCookie}=([^;]*)`))
  if (!match) return {}
  try {
    let parsed = JSON.parse(decodeURIComponent(match[1]!))
    return parsed && typeof parsed === 'object' ? (parsed as Remembered) : {}
  } catch {
    return {}
  }
}

function recall(): Remembered {
  if (typeof document === 'undefined') return {}
  let fromCookie = rememberedFromCookies(document.cookie)
  if (fromCookie.sandboxId || fromCookie.model) return fromCookie
  try {
    let legacy = JSON.parse(localStorage.getItem(memoryKey) ?? 'null') as Remembered | null
    if (!legacy) return {}
    store(legacy)
    return legacy
  } catch {
    return {}
  }
}

function store(remembered: Remembered) {
  let folders = Object.entries(remembered.folders ?? {}).slice(-rememberedFolderLimit)
  let value = encodeURIComponent(JSON.stringify({ ...remembered, folders: Object.fromEntries(folders) }))
  document.cookie = `${rememberedCookie}=${value}; path=/; max-age=${60 * 60 * 24 * 365}; samesite=lax`
  try {
    localStorage.removeItem(memoryKey)
  } catch {}
}

function remember(sandboxId: string, folder: string, model: string) {
  let previous = recall()
  let { [sandboxId]: _, ...others } = previous.folders ?? {}
  store({ sandboxId, model, folders: { ...others, [sandboxId]: folder } })
}

function forgetSandbox(sandboxId: string) {
  let previous = recall()
  let { [sandboxId]: _, ...folders } = previous.folders ?? {}
  store({ ...previous, sandboxId: previous.sandboxId === sandboxId ? undefined : previous.sandboxId, folders })
}

export interface ComposerSandbox {
  id: string
  name: string
}

interface Choice {
  value: string
  label: string
}

function Picker(
  handle: Handle<{
    icon: IconName
    label: string
    value: string
    choices: Choice[]
    shortcut: Shortcut
    showShortcut: boolean
    disabled?: boolean
    onChange: (value: string) => void
  }>,
) {
  return () => {
    let { icon, label, value, choices, shortcut, showShortcut, disabled, onChange } = handle.props
    let current = choices.find((choice) => choice.value === value)
    let choosable = choices.length > 1 && !disabled
    return (
      <label class="ns-pick" data-disabled={disabled ? 'true' : undefined} title={choosable ? `${label} (${altShortcutLabel(shortcut)})` : undefined}>
        <Icon name={icon} size={13} />
        <span class="ns-pick-value">{current?.label ?? value}</span>
        {choices.length > 1 && <Icon name="chevronDown" size={12} class="ns-pick-caret" />}
        {choosable && showShortcut && <kbd class="ns-key">{altShortcutLabel(shortcut)}</kbd>}
        {choices.length > 1 && (
          <select
            class="ns-pick-select"
            aria-label={label}
            aria-keyshortcuts={`Alt+${shortcut.key}`}
            data-shortcut={shortcut.key}
            value={value}
            disabled={disabled}
            mix={on('change', (event) => onChange(event.currentTarget.value))}
          >
            {choices.map((choice) => (
              <option key={choice.value} value={choice.value} selected={choice.value === value}>
                {choice.label}
              </option>
            ))}
          </select>
        )}
      </label>
    )
  }
}

function submitModifier() {
  return applePlatform() ? '⌘' : 'Ctrl'
}

const shortcuts = {
  sandbox: { key: 'S', code: 'KeyS' },
  folder: { key: 'F', code: 'KeyF' },
  model: { key: 'M', code: 'KeyM' },
  attach: { key: 'A', code: 'KeyA' },
} satisfies Record<string, Shortcut>

function onlyAlt(event: KeyboardEvent) {
  return event.altKey && !event.ctrlKey && !event.metaKey && !event.shiftKey
}

function openPicker(select: HTMLSelectElement) {
  select.focus()
  try {
    select.showPicker()
  } catch {}
}

function unique(values: string[]) {
  return [...new Set(values.filter(Boolean))]
}

export function NewSessionComposer(
  handle: Handle<{
    sandbox?: { id: string; name: string }
    sessions?: ClaudeSession[]
    running?: ComposerSandbox[]
    defaultModel?: string
    remembered?: Remembered
    inline?: boolean
  }>,
) {
  let hydrated = false
  let memory = () => (handle.props.remembered && !hydrated ? handle.props.remembered : recall())
  let running: ComposerSandbox[] | null = handle.props.running ?? runningCache
  let defaultModel: string | null = handle.props.defaultModel ?? defaultModelCache
  let sandboxId = ''
  let folder = home
  let customFolder = false
  let folderTouched = false
  let model = defaultModel ?? ''
  let modelTouched = false
  let prompt = ''
  let pending = false
  let error: string | null = null
  let field: HTMLTextAreaElement | null = null
  let attachments = new AttachmentList(() => handle.update())
  let dragging = false
  let form: HTMLFormElement | null = null
  let showShortcuts = false
  let pickedByShortcut = false

  function ownsKeyboard() {
    let active = document.activeElement
    if (form && active && form.contains(active)) return true
    return !!handle.props.inline && (!active || active === document.body) && !document.querySelector('dialog[open]')
  }

  function setShowShortcuts(next: boolean) {
    if (showShortcuts === next) return
    showShortcuts = next
    handle.update()
  }

  function runShortcut(event: KeyboardEvent) {
    if (!form || pending) return false
    if (event.code === shortcuts.attach.code) {
      let trigger = form.querySelector<HTMLButtonElement>('.attach-trigger')
      if (!trigger || trigger.disabled) return false
      trigger.click()
      return true
    }
    let target = Object.values(shortcuts).find((shortcut) => shortcut.code === event.code)
    let select = target && form.querySelector<HTMLSelectElement>(`select[data-shortcut="${target.key}"]`)
    if (!select || select.disabled) return false
    pickedByShortcut = true
    openPicker(select)
    return true
  }

  function afterPick() {
    if (!pickedByShortcut) return
    pickedByShortcut = false
    if (!customFolder) field?.focus()
  }

  handle.queueTask(() => {
    document.addEventListener(
      'keydown',
      (event) => {
        if (event.key === 'Alt') {
          if (ownsKeyboard()) setShowShortcuts(true)
          return
        }
        setShowShortcuts(false)
        if (!onlyAlt(event) || event.repeat || !ownsKeyboard()) return
        if (runShortcut(event)) event.preventDefault()
      },
      { signal: handle.signal },
    )
    document.addEventListener('keyup', (event) => event.key === 'Alt' && setShowShortcuts(false), { signal: handle.signal })
    window.addEventListener('blur', () => setShowShortcuts(false), { signal: handle.signal })
    document.addEventListener('focusout', (event) => {
      if (event.target instanceof HTMLSelectElement && form?.contains(event.target)) pickedByShortcut = false
    }, { signal: handle.signal })
  })

  function attach(files: File[]) {
    attachments.add(files, sandboxId || undefined)
    if (error) error = null
    field?.focus()
  }

  function rememberedModel() {
    let stored = memory().model
    return modelOptions.some((option) => option.value === stored) ? stored : undefined
  }

  function recentSessions() {
    return [...(handle.props.sessions ?? [])].sort(byUpdated)
  }

  function recentFolders(target: string) {
    return unique(
      recentSessions()
        .filter((session) => session.sandboxId === target)
        .map((session) => shortenPath(session.cwd)),
    ).slice(0, recentFolderLimit)
  }

  function pickSandbox(next: string) {
    sandboxId = next
    if (!folderTouched) {
      folder = memory().folders?.[next] ?? recentFolders(next)[0] ?? home
      customFolder = false
    }
    if (handle.props.sandbox || running) loadRepos(next)
  }

  function initialSandbox() {
    if (handle.props.sandbox) return handle.props.sandbox.id
    let candidates = running?.map((sandbox) => sandbox.id)
    let last = memory().sandboxId
    if (last && (!candidates || candidates.includes(last))) return last
    return candidates?.length === 1 ? candidates[0] : ''
  }

  function restore() {
    hydrated = true
    prompt = prompt || readDraft()
    if (!modelTouched) model = rememberedModel() ?? defaultModel ?? ''
    if (!folderTouched) pickSandbox(initialSandbox())
    if (!handle.props.sandbox) loadSandboxes()
    loadDefaultModel()
    handle.update()
  }

  async function loadSandboxes() {
    try {
      let all = (await api<Sandbox[]>(mySandboxesPath, { signal: handle.signal })) ?? []
      running = all.filter((sandbox) => sandbox.state === 'running' && !sandbox.workerOffline).map((sandbox) => ({ id: sandbox.id, name: sandbox.name }))
      runningCache = running
      let last = memory().sandboxId
      if (last && !all.some((sandbox) => sandbox.id === last)) forgetSandbox(last)
    } catch (caught) {
      if (handle.signal.aborted) return
      if (!running) error = errorMessage(caught)
    }
    let next = initialSandbox()
    if (next !== sandboxId) pickSandbox(next)
    else loadRepos(next)
    handle.update()
  }

  async function loadDefaultModel() {
    try {
      let integrations = await api<Integrations>('/api/v1/integrations', { signal: handle.signal })
      defaultModel = integrations?.sessionModel?.model ?? ''
    } catch {
      defaultModel = defaultModel ?? ''
    }
    defaultModelCache = defaultModel
    if (!modelTouched) model = rememberedModel() ?? defaultModel
    handle.update()
  }

  async function loadRepos(target: string) {
    if (!target || repoCache.has(target)) return
    repoCache.set(target, [])
    try {
      let found = await api<SessionFolders>(`/api/v1/sandboxes/${encodeURIComponent(target)}/folders`, { signal: handle.signal })
      repoCache.set(target, (found?.folders ?? []).map((path) => shortenPath(path)))
    } catch {
      repoCache.delete(target)
    }
    handle.update()
  }

  function sandboxChoices(): Choice[] {
    if (handle.props.sandbox) return [{ value: handle.props.sandbox.id, label: handle.props.sandbox.name }]
    if (running) {
      let choices = running.map((sandbox) => ({ value: sandbox.id, label: sandbox.name }))
      return sandboxId ? choices : [{ value: '', label: 'Choose a sandbox' }, ...choices]
    }
    let known = recentSessions().find((session) => session.sandboxId === sandboxId)
    return sandboxId ? [{ value: sandboxId, label: known?.sandboxName ?? 'Loading…' }] : []
  }

  function folderChoices(): Choice[] {
    let paths = unique([...recentFolders(sandboxId), ...(repoCache.get(sandboxId) ?? []), home])
    if (!paths.includes(folder) && folder.trim()) paths.unshift(folder)
    return [...paths.map((path) => ({ value: path, label: path === home ? '~ home' : path })), { value: otherFolder, label: 'Other folder…' }]
  }

  function modelChoices(): Choice[] {
    let current = defaultModel ?? ''
    let choices = modelOptions.map((option) => ({ value: option.value, label: option.value === current ? `${option.label} (default)` : option.label }))
    if (defaultModel !== null && !modelOptions.some((option) => option.value === current)) choices.push(accountDefaultModel)
    return choices
  }

  async function submit() {
    if (pending) return
    if (!sandboxId) {
      error = running?.length ? 'Choose a sandbox for this session.' : 'Start a sandbox first.'
      handle.update()
      let picker = form?.querySelector<HTMLSelectElement>(`select[data-shortcut="${shortcuts.sandbox.key}"]`)
      if (running?.length && picker && !picker.disabled) openPicker(picker)
      return
    }
    if (!prompt.trim() && attachments.items.length === 0) {
      error = 'Write what Claude should do.'
      field?.focus()
      handle.update()
      return
    }
    error = null
    pending = true
    handle.update()
    try {
      let paths = await attachments.paths(sandboxId)
      let created = await api<ClaudeSession>(`/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/sessions`, {
        method: 'POST',
        body: { prompt: withAttachments(prompt, paths), cwd: folder.trim() || undefined, model: model || undefined },
      })
      prompt = ''
      writeDraft('')
      attachments.clear()
      remember(sandboxId, folder.trim() || home, model)
      window.location.assign(sessionHref(created))
      return
    } catch (caught) {
      if (handle.signal.aborted) return
      error = errorMessage(caught)
    }
    pending = false
    handle.update()
  }

  model = rememberedModel() ?? defaultModel ?? ''
  sandboxId = initialSandbox() ?? ''
  folder = memory().folders?.[sandboxId] ?? recentFolders(sandboxId)[0] ?? home
  handle.queueTask(restore)

  return () => {
    let { sandbox, inline } = handle.props
    let noSandboxes = !sandbox && running !== null && running.length === 0
    let ready = (prompt.trim() !== '' || attachments.items.length > 0) && !pending

    if (noSandboxes) {
      return (
        <div class="ns-empty" data-inline={inline ? 'true' : undefined}>
          <Icon name="sandbox" size={18} />
          <p>No sandbox is running. Claude sessions run inside one.</p>
          <a class="btn btn-sm" href="/sandboxes">
            Go to sandboxes
          </a>
        </div>
      )
    }

    return (
      <form
        class="ns-form"
        data-inline={inline ? 'true' : undefined}
        mix={[
          ref((node) => {
            form = node
          }),
          on('submit', (event) => {
            event.preventDefault()
            submit()
          }),
        ]}
      >
        <div
          class="ns-box"
          data-pending={pending ? 'true' : undefined}
          data-dragging={dragging ? 'true' : undefined}
          mix={dropZone((next) => {
            dragging = next
            handle.update()
          }, attach)}
        >
          <textarea
            class="ns-prompt"
            rows={inline ? 2 : 5}
            value={prompt}
            placeholder={inline ? 'Start a new session: what should Claude do?' : 'What should Claude do?'}
            aria-label="Prompt for a new session"
            autofocus={!inline && prefersAutofocus()}
            disabled={pending}
            mix={[
              ref((node) => {
                field = node
              }),
              on('input', (event) => {
                prompt = event.currentTarget.value
                saveDraftSoon(prompt)
                if (error) error = null
                handle.update()
              }),
              on('paste', (event) => {
                let files = clipboardFiles(event)
                if (files.length === 0) return
                event.preventDefault()
                attach(files)
              }),
              on('keydown', (event) => {
                if (event.key === 'Enter' && (event.metaKey || event.ctrlKey)) {
                  event.preventDefault()
                  submit()
                }
              }),
            ]}
          />
          <AttachmentStrip
            items={attachments.items}
            onRemove={(id) => attachments.remove(id)}
            onRetry={sandboxId ? (id) => attachments.retry(id, sandboxId) : undefined}
          />
          {customFolder && (
            <div class="ns-folder">
              <Icon name="folder" size={13} />
              <input
                class="ns-folder-input"
                value={folder === home ? '' : folder}
                placeholder="~/path/to/project"
                aria-label="Folder path"
                autocomplete="off"
                autocapitalize="off"
                spellcheck={false}
                disabled={pending}
                mix={[
                  ref((node) => node.focus()),
                  on('input', (event) => {
                    folder = event.currentTarget.value
                    handle.update()
                  }),
                  on('keydown', (event) => {
                    if (event.key === 'Enter') {
                      event.preventDefault()
                      field?.focus()
                    }
                  }),
                ]}
              />
            </div>
          )}
          <div class="ns-bar">
            <AttachMenu
              variant="new-session"
              onFiles={attach}
              disabled={pending}
              shortcut={altShortcutLabel(shortcuts.attach)}
              showShortcut={showShortcuts}
            />
            <div class="ns-picks">
              <Picker
                icon="sandbox"
                label="Sandbox"
                value={sandboxId}
                choices={sandboxChoices()}
                shortcut={shortcuts.sandbox}
                showShortcut={showShortcuts}
                disabled={pending || !!sandbox}
                onChange={(next) => {
                  pickSandbox(next)
                  error = null
                  afterPick()
                  handle.update()
                }}
              />
              <Picker
                icon="folder"
                label="Folder"
                value={customFolder ? otherFolder : folder}
                choices={customFolder ? [{ value: otherFolder, label: folder.trim() || 'Other folder…' }, ...folderChoices().filter((choice) => choice.value !== otherFolder)] : folderChoices()}
                shortcut={shortcuts.folder}
                showShortcut={showShortcuts}
                disabled={pending}
                onChange={(next) => {
                  folderTouched = true
                  customFolder = next === otherFolder
                  if (!customFolder) folder = next
                  afterPick()
                  handle.update()
                }}
              />
              <Picker
                icon="sparkles"
                label="Model"
                value={model}
                choices={modelChoices()}
                shortcut={shortcuts.model}
                showShortcut={showShortcuts}
                disabled={pending}
                onChange={(next) => {
                  modelTouched = true
                  model = next
                  afterPick()
                  handle.update()
                }}
              />
            </div>
            <span class="ns-hint">
              <kbd>{submitModifier()}</kbd>
              <kbd>↵</kbd>
            </span>
            <button type="submit" class="btn btn-primary btn-sm ns-start" disabled={!ready}>
              {pending ? <Spinner /> : <Icon name="arrowUp" size={14} />}
              {pending ? 'Starting…' : 'Start'}
            </button>
          </div>
        </div>
        <ErrorText message={error} />
      </form>
    )
  }
}

export function NewSessionDialog(
  handle: Handle<{
    open: boolean
    onClose: () => void
    sandbox?: { id: string; name: string }
    sessions?: ClaudeSession[]
  }>,
) {
  return () => {
    let { open, onClose, sandbox, sessions } = handle.props
    return (
      <Dialog open={open} onClose={onClose} title="New Claude session" wide>
        <NewSessionComposer sandbox={sandbox} sessions={sessions} />
      </Dialog>
    )
  }
}
