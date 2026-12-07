import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { Icon } from './icons.tsx'
import { sessionHref, shortenPath } from './session-format.ts'
import { accountDefaultModel, modelOptions } from './session-models.ts'
import type { ClaudeSession, Integrations, Sandbox, SessionFolders } from './types.ts'
import { Dialog, ErrorText, Spinner } from './ui.tsx'

const appearTimeoutMs = 45_000
const appearPollMs = 1_000

export function NewSessionDialog(
  handle: Handle<{
    open: boolean
    onClose: () => void
    sandbox?: { id: string; name: string }
  }>,
) {
  let sandboxes: Sandbox[] | null = null
  let sandboxId = ''
  let folders: string[] = []
  let foldersFor = ''
  let cwd = ''
  let model = ''
  let defaultModel = ''
  let prompt = ''
  let pending = false
  let phase = ''
  let error: string | null = null
  let wasOpen = false

  function reset() {
    sandboxId = handle.props.sandbox?.id ?? sandboxId
    cwd = ''
    model = defaultModel
    prompt = ''
    pending = false
    phase = ''
    error = null
  }

  async function loadDefaultModel() {
    try {
      let integrations = await api<Integrations>('/api/v1/integrations', { signal: handle.signal })
      defaultModel = integrations?.sessionModel?.model ?? ''
    } catch {
      defaultModel = ''
    }
    if (!pending) model = defaultModel
    handle.update()
  }

  async function loadSandboxes() {
    if (handle.props.sandbox) {
      loadFolders()
      return
    }
    try {
      let all = (await api<Sandbox[]>('/api/v1/sandboxes', { signal: handle.signal })) ?? []
      sandboxes = all.filter((sandbox) => sandbox.state === 'running')
      if (!sandboxes.some((sandbox) => sandbox.id === sandboxId)) sandboxId = sandboxes[0]?.id ?? ''
    } catch (caught) {
      if (handle.signal.aborted) return
      error = errorMessage(caught)
    }
    handle.update()
    loadFolders()
  }

  async function loadFolders() {
    let target = sandboxId
    if (!target || foldersFor === target) return
    foldersFor = target
    folders = []
    handle.update()
    try {
      let found = await api<SessionFolders>(`/api/v1/sandboxes/${encodeURIComponent(target)}/folders`, { signal: handle.signal })
      if (sandboxId !== target) return
      folders = found?.folders ?? []
    } catch {
      folders = []
    }
    handle.update()
  }

  async function waitUntilListed(session: ClaudeSession) {
    let deadline = Date.now() + appearTimeoutMs
    while (Date.now() < deadline) {
      try {
        let listed = await api<ClaudeSession[]>(`/api/v1/sandboxes/${encodeURIComponent(session.sandboxId)}/sessions`, { signal: handle.signal })
        if ((listed ?? []).some((candidate) => candidate.id === session.id)) return true
      } catch {}
      await new Promise((resolve) => setTimeout(resolve, appearPollMs))
    }
    return false
  }

  async function submit() {
    if (!sandboxId) {
      error = 'Pick a running sandbox.'
      handle.update()
      return
    }
    if (!prompt.trim()) {
      error = 'Write what Claude should do.'
      handle.update()
      return
    }
    error = null
    pending = true
    phase = 'Starting Claude…'
    handle.update()
    try {
      let created = await api<ClaudeSession>(`/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/sessions`, {
        method: 'POST',
        body: { prompt: prompt.trim(), cwd: cwd.trim() || undefined, model: model || undefined },
      })
      phase = 'Waiting for the first message…'
      handle.update()
      await waitUntilListed(created)
      window.location.assign(sessionHref(created))
      return
    } catch (caught) {
      if (handle.signal.aborted) return
      error = errorMessage(caught)
    }
    pending = false
    phase = ''
    handle.update()
  }

  return () => {
    let { open, sandbox } = handle.props
    if (open && !wasOpen) {
      reset()
      handle.queueTask(loadSandboxes)
      handle.queueTask(loadDefaultModel)
    }
    wasOpen = open
    let noSandboxes = !sandbox && sandboxes !== null && sandboxes.length === 0

    return (
      <Dialog
        open={open}
        onClose={handle.props.onClose}
        icon="message"
        title="New Claude session"
        description={sandbox ? `Starts Claude Code in ${sandbox.name}. Follow it live and keep typing from here.` : 'Starts Claude Code in a sandbox. Follow it live and keep typing from here.'}
        footer={
          <>
            <button type="button" class="btn btn-ghost" mix={on('click', () => handle.props.onClose())}>
              Cancel
            </button>
            <button type="submit" form="new-session-form" class="btn btn-primary" disabled={pending || noSandboxes}>
              {pending ? <Spinner /> : <Icon name="play" size={15} />}
              {pending ? phase : 'Start session'}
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
          {!sandbox && (
            <label class="field">
              <span class="label">Sandbox</span>
              {sandboxes === null ? (
                <span class="skeleton" style={{ height: '38px' }} />
              ) : noSandboxes ? (
                <p class="muted">No sandbox is running. Start one first.</p>
              ) : (
                <select
                  class="select"
                  value={sandboxId}
                  disabled={pending}
                  mix={on('change', (event) => {
                    sandboxId = event.currentTarget.value
                    handle.update()
                    loadFolders()
                  })}
                >
                  {sandboxes.map((option) => (
                    <option key={option.id} value={option.id}>
                      {option.name}
                    </option>
                  ))}
                </select>
              )}
            </label>
          )}

          <label class="field">
            <span class="label">Folder</span>
            <input
              class="input mono"
              value={cwd}
              placeholder="~ (home)"
              list="new-session-folders"
              autocomplete="off"
              autocapitalize="off"
              spellcheck={false}
              disabled={pending}
              mix={on('input', (event) => {
                cwd = event.currentTarget.value
                handle.update()
              })}
            />
            <datalist id="new-session-folders">
              {folders.map((folder) => (
                <option key={folder} value={shortenPath(folder)} />
              ))}
            </datalist>
            {folders.length > 0 && (
              <div class="row-wrap">
                {folders.slice(0, 8).map((folder) => (
                  <button
                    key={folder}
                    type="button"
                    class="chip"
                    aria-pressed={shortenPath(folder) === cwd.trim() ? 'true' : 'false'}
                    disabled={pending}
                    mix={on('click', () => {
                      cwd = shortenPath(folder) === cwd.trim() ? '' : shortenPath(folder)
                      handle.update()
                    })}
                  >
                    <Icon name="branch" size={12} />
                    {shortenPath(folder).replace(/^~\//, '')}
                  </button>
                ))}
              </div>
            )}
          </label>

          <label class="field">
            <span class="label">Model</span>
            <select
              class="select"
              value={model}
              disabled={pending}
              mix={on('change', (event) => {
                model = event.currentTarget.value
                handle.update()
              })}
            >
              {[...modelOptions, accountDefaultModel].map((option) => (
                <option key={option.value} value={option.value} selected={option.value === model}>
                  {option.label}
                  {option.value === defaultModel && option.value !== '' ? ' (default)' : ''}
                </option>
              ))}
            </select>
          </label>

          <label class="field">
            <span class="label">Prompt</span>
            <textarea
              class="textarea"
              rows={5}
              value={prompt}
              placeholder="What should Claude do?"
              autofocus
              disabled={pending}
              mix={on('input', (event) => {
                prompt = event.currentTarget.value
                handle.update()
              })}
            />
            <span class="hint">Runs in auto mode, inside tmux, so you can also attach from the terminal.</span>
          </label>

          <ErrorText message={error} />
        </form>
      </Dialog>
    )
  }
}
