import { on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { Icon } from './icons.tsx'
import type { IconName } from './icons.tsx'
import { byUpdated, sessionHref, shortenPath } from './session-format.ts'
import { accountDefaultModel, modelOptions } from './session-models.ts'
import type { ClaudeSession, Integrations, Sandbox, SessionFolders } from './types.ts'
import { Dialog, ErrorText, Spinner } from './ui.tsx'

const home = '~'
const otherFolder = '\u0000other'
const recentFolderLimit = 5

const repoCache = new Map<string, string[]>()
let runningCache: Sandbox[] | null = null
let defaultModelCache: string | null = null

const memoryKey = 'bat-new-session'

interface Remembered {
  sandboxId?: string
  model?: string
  folders?: Record<string, string>
}

function recall(): Remembered {
  try {
    return JSON.parse(localStorage.getItem(memoryKey) ?? '{}') ?? {}
  } catch {
    return {}
  }
}

function remember(sandboxId: string, folder: string, model: string) {
  try {
    let previous = recall()
    localStorage.setItem(memoryKey, JSON.stringify({ sandboxId, model, folders: { ...previous.folders, [sandboxId]: folder } }))
  } catch {}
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
    disabled?: boolean
    onChange: (value: string) => void
  }>,
) {
  return () => {
    let { icon, label, value, choices, disabled, onChange } = handle.props
    let current = choices.find((choice) => choice.value === value)
    return (
      <label class="ns-pick" data-disabled={disabled ? 'true' : undefined}>
        <Icon name={icon} size={13} />
        <span class="ns-pick-value">{current?.label ?? value}</span>
        {choices.length > 1 && <Icon name="chevronDown" size={12} class="ns-pick-caret" />}
        {choices.length > 1 && (
          <select
            class="ns-pick-select"
            aria-label={label}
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
  let platform = typeof navigator === 'undefined' ? '' : navigator.platform
  return /Mac|iPhone|iPad/.test(platform) ? '⌘' : 'Ctrl'
}

function unique(values: string[]) {
  return [...new Set(values.filter(Boolean))]
}

export function NewSessionDialog(
  handle: Handle<{
    open: boolean
    onClose: () => void
    sandbox?: { id: string; name: string }
    sessions?: ClaudeSession[]
  }>,
) {
  let running: Sandbox[] | null = runningCache
  let sandboxId = ''
  let folder = home
  let customFolder = false
  let folderTouched = false
  let model = defaultModelCache ?? ''
  let modelTouched = false
  let prompt = ''
  let pending = false
  let error: string | null = null
  let wasOpen = false
  let field: HTMLTextAreaElement | null = null

  function rememberedModel() {
    let stored = recall().model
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
      folder = recall().folders?.[next] ?? recentFolders(next)[0] ?? home
      customFolder = false
    }
    loadRepos(next)
  }

  function initialSandbox() {
    if (handle.props.sandbox) return handle.props.sandbox.id
    let candidates = running?.map((sandbox) => sandbox.id)
    let last = recall().sandboxId
    if (last && (!candidates || candidates.includes(last))) return last
    let recent = recentSessions().find((session) => !candidates || candidates.includes(session.sandboxId))
    return recent?.sandboxId ?? candidates?.[0] ?? ''
  }

  function onOpen() {
    pending = false
    error = null
    folderTouched = false
    modelTouched = false
    model = rememberedModel() ?? defaultModelCache ?? ''
    pickSandbox(initialSandbox())
    if (!handle.props.sandbox) loadSandboxes()
    loadDefaultModel()
  }

  async function loadSandboxes() {
    try {
      let all = (await api<Sandbox[]>('/api/v1/sandboxes', { signal: handle.signal })) ?? []
      running = all.filter((sandbox) => sandbox.state === 'running')
      runningCache = running
    } catch (caught) {
      if (handle.signal.aborted) return
      if (!running) error = errorMessage(caught)
    }
    let next = initialSandbox()
    if (next !== sandboxId) pickSandbox(next)
    handle.update()
  }

  async function loadDefaultModel() {
    try {
      let integrations = await api<Integrations>('/api/v1/integrations', { signal: handle.signal })
      defaultModelCache = integrations?.sessionModel?.model ?? ''
    } catch {
      defaultModelCache = defaultModelCache ?? ''
    }
    if (!modelTouched) model = rememberedModel() ?? defaultModelCache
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
    if (running) return running.map((sandbox) => ({ value: sandbox.id, label: sandbox.name }))
    let known = recentSessions().find((session) => session.sandboxId === sandboxId)
    return sandboxId ? [{ value: sandboxId, label: known?.sandboxName ?? 'Loading…' }] : []
  }

  function folderChoices(): Choice[] {
    let paths = unique([...recentFolders(sandboxId), ...(repoCache.get(sandboxId) ?? []), home])
    if (!paths.includes(folder) && folder.trim()) paths.unshift(folder)
    return [...paths.map((path) => ({ value: path, label: path === home ? '~ home' : path })), { value: otherFolder, label: 'Other folder…' }]
  }

  function modelChoices(): Choice[] {
    let defaultModel = defaultModelCache ?? ''
    let choices = modelOptions.map((option) => ({ value: option.value, label: option.value === defaultModel ? `${option.label} (default)` : option.label }))
    if (!modelOptions.some((option) => option.value === defaultModel)) choices.push(accountDefaultModel)
    return choices
  }

  async function submit() {
    if (pending) return
    if (!sandboxId) {
      error = 'Start a sandbox first.'
      handle.update()
      return
    }
    if (!prompt.trim()) {
      error = 'Write what Claude should do.'
      field?.focus()
      handle.update()
      return
    }
    error = null
    pending = true
    handle.update()
    try {
      let created = await api<ClaudeSession>(`/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/sessions`, {
        method: 'POST',
        body: { prompt: prompt.trim(), cwd: folder.trim() || undefined, model: model || undefined },
      })
      prompt = ''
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

  return () => {
    let { open, sandbox } = handle.props
    if (open && !wasOpen) onOpen()
    wasOpen = open
    let noSandboxes = !sandbox && running !== null && running.length === 0
    let ready = !!sandboxId && prompt.trim() !== '' && !pending

    return (
      <Dialog
        open={open}
        onClose={handle.props.onClose}
        title="New Claude session"
        wide
        footer={
          <>
            <span class="left ns-hint">
              <kbd>{submitModifier()}</kbd>
              <kbd>↵</kbd> to start · runs in tmux, attach with <code class="inline-code">bat sessions</code>
            </span>
            <button type="button" class="btn btn-ghost" mix={on('click', () => handle.props.onClose())}>
              Cancel
            </button>
            <button type="submit" form="new-session-form" class="btn btn-primary" disabled={!ready}>
              {pending ? <Spinner /> : <Icon name="play" size={15} />}
              {pending ? 'Starting…' : 'Start session'}
            </button>
          </>
        }
      >
        <form
          id="new-session-form"
          class="stack"
          mix={on('submit', (event) => {
            event.preventDefault()
            submit()
          })}
        >
          {noSandboxes ? (
            <div class="ns-empty">
              <Icon name="sandbox" size={18} />
              <p>No sandbox is running. Claude sessions run inside one.</p>
              <a class="btn btn-sm" href="/sandboxes">
                Go to sandboxes
              </a>
            </div>
          ) : (
            <div class="ns-box" data-pending={pending ? 'true' : undefined}>
              <textarea
                class="ns-prompt"
                rows={5}
                value={prompt}
                placeholder="What should Claude do?"
                aria-label="Prompt"
                autofocus
                disabled={pending}
                mix={[
                  ref((node) => {
                    field = node
                  }),
                  on('input', (event) => {
                    prompt = event.currentTarget.value
                    if (error) error = null
                    handle.update()
                  }),
                  on('keydown', (event) => {
                    if (event.key === 'Enter' && (event.metaKey || event.ctrlKey)) {
                      event.preventDefault()
                      submit()
                    }
                  }),
                ]}
              />
              <div class="ns-bar">
                <Picker
                  icon="sandbox"
                  label="Sandbox"
                  value={sandboxId}
                  choices={sandboxChoices()}
                  disabled={pending || !!sandbox}
                  onChange={(next) => {
                    pickSandbox(next)
                    handle.update()
                  }}
                />
                <Picker
                  icon="folder"
                  label="Folder"
                  value={customFolder ? otherFolder : folder}
                  choices={customFolder ? [{ value: otherFolder, label: folder.trim() || 'Other folder…' }, ...folderChoices().filter((choice) => choice.value !== otherFolder)] : folderChoices()}
                  disabled={pending}
                  onChange={(next) => {
                    folderTouched = true
                    customFolder = next === otherFolder
                    if (!customFolder) folder = next
                    handle.update()
                  }}
                />
                <Picker
                  icon="sparkles"
                  label="Model"
                  value={model}
                  choices={modelChoices()}
                  disabled={pending}
                  onChange={(next) => {
                    modelTouched = true
                    model = next
                    handle.update()
                  }}
                />
              </div>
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
            </div>
          )}
          <ErrorText message={error} />
        </form>
      </Dialog>
    )
  }
}
