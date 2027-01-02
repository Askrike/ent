import { on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { ApiError, api, errorLink, errorMessage, failureMessage, mySandboxesPath, sharedSandboxesPath, type ServerLink } from './api.ts'
import { AttachMenu } from './attach-menu.tsx'
import { AttachmentList, AttachmentStrip, clipboardFiles, dropZone, withAttachments } from './attachments.tsx'
import { Icon } from './icons.tsx'
import type { IconName } from './icons.tsx'
import { arrivedByHistory } from './reading-position.ts'
import { altShortcutLabel, composingText, optionTypesCharacter, optionWritesInto, type Shortcut, usesTouchKeyboard } from './shortcuts.ts'
import { byUpdated, sessionHref, shortenPath } from './session-format.ts'
import { accountDefaultModel, modelChoice, modelOptions } from './session-models.ts'
import type { ClaudeSession, Integrations, Sandbox, SessionFolders, Size } from './types.ts'
import { Dialog, ErrorText, Spinner, prefersAutofocus, slowAfterMs } from './ui.tsx'
import { acpEnabled } from './engine.tsx'
import { leaveDocument } from './quiet-back.ts'

const home = '~'
const otherFolder = ':other'
const newSandbox = ':new'
const firstSandboxSize = 'small'
const desktopMemoryMB = 2048
const bootPollMs = 2000
const bootTimeoutMs = 5 * 60_000
const agentRetryMs = 3000
const agentTimeoutMs = 2 * 60_000
const recentFolderLimit = 5

const repoCache = new Map<string, string[]>()
let runningCache: ComposerSandbox[] | null = null
let stoppedCache: ComposerSandbox[] | null = null
let hasSandboxesCache: boolean | null = null
let firstSandboxPriceCache: string | undefined
let claudeMissingCache = false
let defaultModelCache: string | null = null

const memoryKey = 'ent-new-session'
const draftKey = 'ent-new-session-draft'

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

const rememberedCookie = 'ent_new_session'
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
  owner?: string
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
    shortcut?: Shortcut
    showShortcut?: boolean
    disabled?: boolean
    onChange: (value: string) => void
  }>,
) {
  return () => {
    let { icon, label, value, choices, shortcut, showShortcut, disabled, onChange } = handle.props
    let current = choices.find((choice) => choice.value === value)
    let choosable = choices.length > 1 && !disabled
    return (
      <label class="ns-pick" data-disabled={disabled ? 'true' : undefined} title={choosable ? (shortcut ? `${label} (${altShortcutLabel(shortcut)})` : label) : undefined}>
        <Icon name={icon} size={13} />
        <span class="ns-pick-value">{current?.label ?? value}</span>
        {choices.length > 1 && <Icon name="chevronDown" size={12} class="ns-pick-caret" />}
        {choosable && shortcut && showShortcut && <kbd class="ns-key">{altShortcutLabel(shortcut)}</kbd>}
        {choices.length > 1 && (
          <select
            class="ns-pick-select"
            aria-label={label}
            aria-keyshortcuts={shortcut ? `Alt+${shortcut.key}` : undefined}
            data-shortcut={shortcut?.key}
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

const engineChoices = [
  { value: '', label: 'Terminal' },
  { value: 'acp', label: 'ACP (experimental)' },
]

const shortcuts = {
  sandbox: { key: 'S', code: 'KeyS' },
  folder: { key: 'F', code: 'KeyF' },
  model: { key: 'M', code: 'KeyM' },
  engine: { key: 'E', code: 'KeyE' },
  attach: { key: 'A', code: 'KeyA' },
} satisfies Record<string, Shortcut>

function onlyAlt(event: KeyboardEvent) {
  return event.altKey && !event.ctrlKey && !event.metaKey && !event.shiftKey && !optionTypesCharacter(event)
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

function modelChoiceOrNull(model: string | null | undefined) {
  return model === null || model === undefined ? null : modelChoice(model)
}

export function NewSessionComposer(
  handle: Handle<{
    sandbox?: { id: string; name: string; owner?: string }
    sessions?: ClaudeSession[]
    running?: ComposerSandbox[]
    stopped?: ComposerSandbox[]
    hasSandboxes?: boolean
    defaultModel?: string
    claudeMissing?: boolean
    sizePrices?: Record<string, string>
    remembered?: Remembered
    inline?: boolean
    focus?: boolean
  }>,
) {
  let hydrated = false
  let memory = () => (handle.props.remembered && !hydrated ? handle.props.remembered : recall())
  let running: ComposerSandbox[] | null = handle.props.running ?? runningCache
  let stopped: ComposerSandbox[] = handle.props.stopped ?? stoppedCache ?? []
  let hasSandboxes: boolean | null = handle.props.hasSandboxes ?? hasSandboxesCache
  let booting: string | null = null
  let progress: string | null = null
  let errorHref: ServerLink | undefined
  let defaultModel: string | null = modelChoiceOrNull(handle.props.defaultModel ?? defaultModelCache)
  let claudeMissing = handle.props.claudeMissing ?? claudeMissingCache
  if (handle.props.sizePrices) firstSandboxPriceCache = handle.props.sizePrices[firstSandboxSize] ?? ''
  let sandboxId = ''
  let folder = home
  let customFolder = false
  let folderTouched = false
  let model = defaultModel ?? ''
  let engine = ''
  let claudeChoice: 'mine' | 'owner' | '' = ''
  let engineChoosable = false
  handle.queueTask(() => {
    engineChoosable = acpEnabled()
    if (engineChoosable) handle.update()
  })
  let modelTouched = false
  let prompt = ''
  let pending = false
  let slow = false
  let error: string | null = null
  let sandboxesFailed = false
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
          if (ownsKeyboard() && !optionWritesInto(document.activeElement)) setShowShortcuts(true)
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

  function firstSandbox() {
    return !handle.props.sandbox && hasSandboxes === false && running !== null && running.length === 0
  }

  function isStopped(target: string) {
    return stopped.some((sandbox) => sandbox.id === target)
  }

  function uploadTarget() {
    return sandboxId && sandboxId !== newSandbox && !isStopped(sandboxId) && booting !== sandboxId ? sandboxId : undefined
  }

  function attach(files: File[]) {
    attachments.add(files, uploadTarget())
    if (error) error = null
    field?.focus()
  }

  function rememberedModel() {
    let stored = modelChoice(memory().model)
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

  function mostRecentlyUsed(candidates: string[]) {
    let last = memory().sandboxId
    if (last && candidates.includes(last)) return last
    return recentSessions().find((session) => candidates.includes(session.sandboxId))?.sandboxId ?? candidates[0]
  }

  function initialSandbox() {
    if (handle.props.sandbox) return handle.props.sandbox.id
    if (firstSandbox()) return newSandbox
    let last = memory().sandboxId
    if (!running) return last ?? ''
    return mostRecentlyUsed(running.map((sandbox) => sandbox.id)) ?? mostRecentlyUsed(stopped.map((sandbox) => sandbox.id)) ?? ''
  }

  function restore() {
    hydrated = true
    prompt = prompt || readDraft()
    if (!modelTouched) model = rememberedModel() ?? defaultModel ?? ''
    if (!folderTouched) pickSandbox(initialSandbox())
    if (!handle.props.sandbox) loadSandboxes()
    loadDefaultModel()
    handle.update()
    if (handle.props.focus && prefersAutofocus() && !arrivedByHistory() && window.scrollY === 0) focusPrompt()
  }

  function focusPrompt() {
    let active = document.activeElement
    if (!field || (active && active !== document.body)) return
    field.focus()
    field.setSelectionRange(field.value.length, field.value.length)
  }

  async function loadSandboxes() {
    try {
      let sizes = firstSandboxPriceCache === undefined ? api<Size[]>('/api/v1/sizes', { signal: handle.signal }).catch(() => []) : undefined
      let [mine, shared] = await Promise.all([api<Sandbox[]>(mySandboxesPath, { signal: handle.signal }), api<Sandbox[]>(sharedSandboxesPath, { signal: handle.signal }).catch(() => [])])
      let own = mine ?? []
      let all = [...own, ...(shared ?? [])]
      if (sizes) firstSandboxPriceCache = ((await sizes) ?? []).find((size) => size.name === firstSandboxSize)?.price ?? ''
      running = composerSandboxes(all, 'running')
      runningCache = running
      stopped = composerSandboxes(all, 'stopped')
      stoppedCache = stopped
      hasSandboxes = own.length > 0
      hasSandboxesCache = hasSandboxes
      sandboxesFailed = false
      let last = memory().sandboxId
      if (last && !all.some((sandbox) => sandbox.id === last)) forgetSandbox(last)
    } catch (caught) {
      if (handle.signal.aborted) return
      if (!running) sandboxesFailed = true
    }
    let next = initialSandbox()
    if (next !== sandboxId) pickSandbox(next)
    else loadRepos(next)
    handle.update()
  }

  async function loadDefaultModel() {
    try {
      let integrations = await api<Integrations>('/api/v1/integrations', { signal: handle.signal })
      defaultModel = modelChoice(integrations?.sessionModel?.model ?? '')
      claudeMissing = integrations?.claude ? !integrations.claude.configured : false
      claudeMissingCache = claudeMissing
    } catch {
      defaultModel = defaultModel ?? ''
    }
    defaultModelCache = defaultModel
    if (!modelTouched) model = rememberedModel() ?? defaultModel
    handle.update()
  }

  async function loadRepos(target: string) {
    if (!target || target === newSandbox || isStopped(target) || repoCache.has(target)) return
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
    if (firstSandbox()) return [{ value: newSandbox, label: firstSandboxPriceCache ? `New ${firstSandboxSize} sandbox · ${firstSandboxPriceCache}` : `New ${firstSandboxSize} sandbox` }]
    if (running) {
      let choices = [
        ...running.map((sandbox) => ({ value: sandbox.id, label: sandbox.owner ? `${sandbox.name} (${sandbox.owner}'s)` : sandbox.name })),
        ...stopped.map((sandbox) => ({ value: sandbox.id, label: `${sandbox.name} (${sandbox.owner ? `${sandbox.owner}'s, ` : ''}stopped)` })),
      ]
      return sandboxId ? choices : [{ value: '', label: 'Choose a sandbox' }, ...choices]
    }
    let known = recentSessions().find((session) => session.sandboxId === sandboxId)
    return [{ value: sandboxId, label: known?.sandboxName ?? (error || sandboxesFailed ? 'No sandbox' : 'Loading…') }]
  }

  function folderChoices(): Choice[] {
    let paths = unique([...recentFolders(sandboxId), ...((hydrated && repoCache.get(sandboxId)) || []), home])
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
      let choosable = (running?.length ?? 0) + stopped.length > 0
      error = choosable ? 'Choose a sandbox for this session.' : 'Start a sandbox first.'
      handle.update()
      let picker = form?.querySelector<HTMLSelectElement>(`select[data-shortcut="${shortcuts.sandbox.key}"]`)
      if (choosable && picker && !picker.disabled) openPicker(picker)
      return
    }
    if (!prompt.trim() && attachments.items.length === 0) {
      error = 'Write what Claude should do.'
      field?.focus()
      handle.update()
      return
    }
    pending = true
    let slowTimer = setTimeout(() => {
      slow = true
      error = null
      errorHref = undefined
      handle.update()
    }, slowAfterMs)
    try {
      if (sandboxId === newSandbox) await createFirstSandbox()
      if (isStopped(sandboxId)) await startStoppedSandbox(sandboxId)
      if (booting === sandboxId) await waitUntilRunning(sandboxId)
      let paths = await attachments.paths(sandboxId)
      let created = await startSession(paths)
      clearTimeout(slowTimer)
      slow = true
      writeDraft('')
      remember(sandboxId, folder.trim() || home, model)
      handle.update()
      leaveDocument(sessionHref(created))
      return
    } catch (caught) {
      if (handle.signal.aborted) return
      error = failureMessage('Could not start the session', caught)
      errorHref = errorLink(caught)
    }
    clearTimeout(slowTimer)
    pending = false
    slow = false
    progress = null
    handle.update()
  }

  function showProgress(text: string) {
    progress = text
    if (slow) handle.update()
  }

  function pause(ms: number) {
    return new Promise((resolve) => setTimeout(resolve, ms))
  }

  async function requestFirstSandbox() {
    try {
      return await api<Sandbox>('/api/v1/sandboxes', { method: 'POST', body: { size: firstSandboxSize }, refusalShownInline: true })
    } catch (caught) {
      let fits = caught instanceof ApiError ? caught.fits : undefined
      if (!fits || fits.memoryMB < desktopMemoryMB) throw caught
      try {
        return await api<Sandbox>('/api/v1/sandboxes', { method: 'POST', body: fits.name && fits.name !== 'custom' ? { size: fits.name } : { cpus: fits.cpus, memoryMB: fits.memoryMB, diskGB: fits.diskGB }, refusalShownInline: true })
      } catch (retry) {
        throw retry instanceof ApiError && retry.status === 400 ? caught : retry
      }
    }
  }

  async function createFirstSandbox() {
    showProgress(`Creating a ${firstSandboxSize} sandbox…`)
    let created = await requestFirstSandbox()
    running = [{ id: created.id, name: created.name }]
    runningCache = running
    hasSandboxes = true
    hasSandboxesCache = true
    booting = created.id
    sandboxId = created.id
  }

  async function startStoppedSandbox(target: string) {
    let name = stopped.find((sandbox) => sandbox.id === target)?.name ?? 'the sandbox'
    showProgress(`Starting ${name}…`)
    await api<Sandbox>(`/api/v1/sandboxes/${encodeURIComponent(target)}/start`, { method: 'POST', refusalShownInline: true })
    stopped = stopped.filter((sandbox) => sandbox.id !== target)
    stoppedCache = stopped
    running = [...(running ?? []), { id: target, name }]
    runningCache = running
    booting = target
  }

  async function waitUntilRunning(target: string) {
    let deadline = Date.now() + bootTimeoutMs
    while (!handle.signal.aborted) {
      let current = await api<Sandbox>(`/api/v1/sandboxes/${encodeURIComponent(target)}`, { signal: handle.signal })
      if (current.state === 'running' && !current.workerOffline) return
      if (current.state === 'error') throw new Error(`${current.name} did not start${current.error ? `: ${current.error}` : ''}`)
      if (current.state === 'stopped' || current.state === 'stopping' || current.state === 'deleting') throw new Error(`${current.name} is ${current.state}`)
      if (Date.now() > deadline) throw new Error(`${current.name} is taking long to start. Try again in a minute.`)
      showProgress(`Starting ${current.name}…`)
      await pause(bootPollMs)
    }
  }

  function ownerOfPicked() {
    return handle.props.sandbox ? handle.props.sandbox.owner : [...(running ?? []), ...stopped].find((item) => item.id === sandboxId)?.owner
  }

  function guestClaude(): 'mine' | 'owner' | '' {
    if (!ownerOfPicked()) return ''
    return claudeMissing ? 'owner' : claudeChoice || 'owner'
  }

  async function startSession(paths: string[]) {
    let fresh = booting === sandboxId
    let deadline = Date.now() + agentTimeoutMs
    if (fresh) showProgress('Starting Claude…')
    for (;;) {
      try {
        let created = await api<ClaudeSession>(`/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/sessions`, {
          method: 'POST',
          body: { prompt: withAttachments(prompt, paths), cwd: folder.trim() || undefined, model: model || undefined, engine: (guestClaude() !== 'mine' && engine) || undefined, claude: guestClaude() || undefined },
        })
        booting = null
        return created
      } catch (caught) {
        let settling = caught instanceof ApiError && (caught.status === 0 || caught.status === 409 || caught.status >= 502)
        if (!fresh || !settling || Date.now() > deadline || handle.signal.aborted) throw caught
        await pause(agentRetryMs)
      }
    }
  }

  model = rememberedModel() ?? defaultModel ?? ''
  sandboxId = initialSandbox() ?? ''
  folder = memory().folders?.[sandboxId] ?? recentFolders(sandboxId)[0] ?? home
  handle.queueTask(restore)

  return () => {
    let { sandbox, inline } = handle.props
    let owner = ownerOfPicked()
    let noSandboxes = !sandbox && running !== null && running.length === 0 && stopped.length === 0 && !firstSandbox()
    let ready = (prompt.trim() !== '' || attachments.items.length > 0) && !slow
    let shownProgress = slow ? progress : null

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
          data-pending={slow ? 'true' : undefined}
          data-dragging={dragging ? 'true' : undefined}
          mix={dropZone((next) => {
            dragging = next
            handle.update()
          }, attach)}
        >
          <textarea
            class="ns-prompt"
            rows={inline ? 3 : 5}
            value={prompt}
            placeholder="What should Claude do?"
            aria-label="Prompt for a new session"
            autofocus={!inline && prefersAutofocus()}
            readOnly={slow}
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
                if (event.key !== 'Enter' || event.shiftKey || event.isComposing) return
                if (usesTouchKeyboard() && !event.metaKey && !event.ctrlKey) return
                event.preventDefault()
                if (event.repeat) return
                submit()
              }),
            ]}
          />
          <AttachmentStrip
            items={attachments.items}
            onRemove={(id) => attachments.remove(id)}
            onRetry={uploadTarget() ? (id) => attachments.retry(id, sandboxId) : undefined}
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
                disabled={slow}
                mix={[
                  ref((node) => node.focus()),
                  on('input', (event) => {
                    folder = event.currentTarget.value
                    handle.update()
                  }),
                  on('keydown', (event) => {
                    if (event.key === 'Enter' && !composingText(event)) {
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
              disabled={slow}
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
                disabled={slow || !!sandbox}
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
                disabled={slow}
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
                disabled={slow}
                onChange={(next) => {
                  modelTouched = true
                  model = next
                  afterPick()
                  handle.update()
                }}
              />
              {owner && !claudeMissing && (
                <Picker
                  icon="asterisk"
                  label="Claude account"
                  value={guestClaude()}
                  choices={[{ value: 'owner', label: `${owner}'s` }, { value: 'mine', label: 'Yours' }]}
                  disabled={slow}
                  onChange={(next) => {
                    claudeChoice = next === 'owner' ? 'owner' : 'mine'
                    afterPick()
                    handle.update()
                  }}
                />
              )}
              {engineChoosable && guestClaude() !== 'mine' && (
                <Picker
                  icon="plug"
                  label="Engine"
                  value={engine}
                  choices={engineChoices}
                  shortcut={shortcuts.engine}
                  showShortcut={showShortcuts}
                  disabled={slow}
                  onChange={(next) => {
                    engine = next
                    afterPick()
                    handle.update()
                  }}
                />
              )}
            </div>
            <span class="ns-hint">
              <kbd>↵</kbd>
            </span>
            <button type="submit" class="btn btn-primary btn-sm ns-start" disabled={!ready && !slow} aria-disabled={slow ? 'true' : undefined}>
              {slow ? <Spinner /> : <Icon name="arrowUp" size={14} />}
              {slow ? 'Starting…' : 'Start'}
            </button>
          </div>
        </div>
        {!shownProgress && owner && guestClaude() === 'mine' && (
          <p class="hint ns-progress">
            <Icon name="asterisk" size={13} />
            <span>{`Runs on your Claude account. ${owner}, and anyone with a shell there, could read its sign-in.`}</span>
          </p>
        )}
        {!shownProgress && owner && claudeMissing && (
          <p class="hint ns-progress">
            <Icon name="asterisk" size={13} />
            <span>
              {`Runs on ${owner}'s Claude account. `}
              <a class="link" href="/settings#claude">
                Sign in to Claude
              </a>{' '}
              to use your own.
            </span>
          </p>
        )}
        {!shownProgress && claudeMissing && !owner && (
          <p class="hint ns-progress">
            <Icon name="asterisk" size={13} />
            <span>
              Sessions run on your own Claude subscription.{' '}
              <a class="link" href="/settings#claude">
                Sign in to Claude
              </a>{' '}
              first.
            </span>
          </p>
        )}
        {!shownProgress && !(error && errorHref) && isStopped(sandboxId) && (
          <p class="hint ns-progress">
            <Icon name="sandbox" size={13} />
            <span>{stopped.find((item) => item.id === sandboxId)?.name} is stopped. It starts when you send your first message.</span>
          </p>
        )}
        {sandboxesFailed && !shownProgress && (
          <p class="hint ns-progress" role="status">
            <Icon name="alert" size={13} />
            <span>Could not load your sandboxes.</span>
            <button
              type="button"
              class="btn btn-sm btn-ghost"
              mix={on('click', () => {
                sandboxesFailed = false
                handle.update()
                loadSandboxes()
              })}
            >
              Try again
            </button>
          </p>
        )}
        {shownProgress && (
          <p class="hint ns-progress" role="status">
            <Spinner size={13} /> {shownProgress}
          </p>
        )}
        <ErrorText message={error} link={errorHref} />
      </form>
    )
  }
}

export function composerSandboxes(sandboxes: Sandbox[], state: 'running' | 'stopped'): ComposerSandbox[] {
  return sandboxes
    .filter((sandbox) => sandbox.state === state && !sandbox.workerOffline && sandbox.access !== 'view')
    .map((sandbox) => ({ id: sandbox.id, name: sandbox.name, owner: sandbox.access ? sandbox.owner ?? 'the owner' : undefined }))
}

export function NewSessionDialog(
  handle: Handle<{
    open: boolean
    onClose: () => void
    sandbox?: { id: string; name: string; owner?: string }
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
