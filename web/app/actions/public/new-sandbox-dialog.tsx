import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { cliQuote, formatMemory } from './format.ts'
import { Icon } from './icons.tsx'
import { toast } from './toast.ts'
import type { Repo, Sandbox, Size, Worker } from './types.ts'
import { CodeBlock, Dialog, ErrorText, Spinner } from './ui.tsx'

const sizeBlurbs: Record<string, string> = {
  small: 'Scripts and quick fixes',
  medium: 'Most agent sessions',
  large: 'Big builds and test suites',
}

const repoPattern = /^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/

export function NewSandboxDialog(
  handle: Handle<{
    open: boolean
    onClose: () => void
    sizes: Size[]
    workers: Worker[]
    githubInstalled: boolean
    onCreated: (sandbox: Sandbox) => void
  }>,
) {
  let name = ''
  let size = 'medium'
  let node = ''
  let repos: string[] = []
  let repoQuery = ''
  let repoList: Repo[] | null = null
  let repoError: string | null = null
  let env: { id: number; key: string; value: string }[] = []
  let nextEnvId = 1
  let pending = false
  let error: string | null = null
  let wasOpen = false

  function reset() {
    name = ''
    size = handle.props.sizes.some((option) => option.name === 'medium') ? 'medium' : (handle.props.sizes[0]?.name ?? 'medium')
    node = ''
    repos = []
    repoQuery = ''
    env = []
    pending = false
    error = null
  }

  async function loadRepos() {
    if (!handle.props.githubInstalled || repoList) return
    repoError = null
    try {
      repoList = (await api<Repo[]>('/api/v1/github/repos', { signal: handle.signal })) ?? []
    } catch (caught) {
      if (handle.signal.aborted) return
      repoError = errorMessage(caught)
    }
    handle.update()
  }

  function toggleRepo(fullName: string) {
    repos = repos.includes(fullName) ? repos.filter((repo) => repo !== fullName) : [...repos, fullName]
    handle.update()
  }

  function addTypedRepo() {
    let value = repoQuery.trim().replace(/^https?:\/\/github\.com\//, '').replace(/\.git$/, '')
    if (!repoPattern.test(value)) return false
    if (!repos.includes(value)) repos = [...repos, value]
    repoQuery = ''
    handle.update()
    return true
  }

  function cliCommand() {
    let parts = ['bat new']
    if (name.trim()) parts.push(cliQuote(name.trim()))
    parts.push(`--size ${size}`)
    if (node) parts.push(`--node ${cliQuote(node)}`)
    for (let repo of repos) parts.push(`--repo ${repo}`)
    for (let row of env) if (row.key.trim()) parts.push(`--env ${cliQuote(`${row.key.trim()}=${row.value}`)}`)
    return parts.join(' ')
  }

  async function submit() {
    if (repoQuery.trim() && !addTypedRepo()) {
      error = 'Repositories must look like owner/name.'
      handle.update()
      return
    }
    error = null
    pending = true
    handle.update()
    let envVars: Record<string, string> = {}
    for (let row of env) if (row.key.trim()) envVars[row.key.trim()] = row.value
    try {
      let created = await api<Sandbox>('/api/v1/sandboxes', {
        method: 'POST',
        body: {
          name: name.trim() || undefined,
          size,
          node: node || undefined,
          repos: repos.length ? repos : undefined,
          env: Object.keys(envVars).length ? envVars : undefined,
        },
      })
      toast.success(`Creating ${created.name}`, `Scheduled on ${created.nodeName || 'a worker'}. It boots in a few seconds.`)
      handle.props.onCreated(created)
      handle.props.onClose()
    } catch (caught) {
      error = errorMessage(caught)
    }
    pending = false
    handle.update()
  }

  return () => {
    let { open, sizes, workers, githubInstalled } = handle.props
    if (open && !wasOpen) {
      reset()
      handle.queueTask(loadRepos)
    }
    wasOpen = open
    let query = repoQuery.trim().toLowerCase()
    let visibleRepos = (repoList ?? []).filter((repo) => !query || repo.fullName.toLowerCase().includes(query)).slice(0, 100)
    let schedulable = workers.filter((worker) => worker.schedulable)

    return (
      <Dialog
        open={open}
        onClose={handle.props.onClose}
        wide
        icon="sandbox"
        title="New sandbox"
        description="A persistent microVM with Claude Code, git and a desktop, ready in seconds."
        footer={
          <>
            <button type="button" class="btn btn-ghost" mix={on('click', () => handle.props.onClose())}>
              Cancel
            </button>
            <button type="submit" form="new-sandbox-form" class="btn btn-primary" disabled={pending}>
              {pending ? <Spinner /> : <Icon name="plus" size={15} />}
              Create sandbox
            </button>
          </>
        }
      >
        <form
          id="new-sandbox-form"
          class="stack"
          mix={on('submit', (event) => {
            event.preventDefault()
            submit()
          })}
        >
          <div class="grid-2">
            <label class="field">
              <span class="label">Name</span>
              <input
                class="input mono"
                name="name"
                value={name}
                placeholder="auto-generated, like salty-sloop"
                pattern="[a-z0-9]([a-z0-9\-]{0,38}[a-z0-9])?"
                title="Lowercase letters, digits and dashes"
                autocomplete="off"
                autofocus
                mix={on('input', (event) => {
                  name = event.currentTarget.value.toLowerCase()
                  handle.update()
                })}
              />
            </label>
            <label class="field">
              <span class="label">Worker</span>
              <select
                class="select"
                value={node}
                mix={on('change', (event) => {
                  node = event.currentTarget.value
                  handle.update()
                })}
              >
                <option value="">Automatic (best fit)</option>
                {schedulable.map((worker) => (
                  <option key={worker.id} value={worker.name}>
                    {worker.name} · {worker.info.cpus - worker.allocCPUs} CPUs free
                  </option>
                ))}
              </select>
            </label>
          </div>

          <div class="field">
            <span class="label">Size</span>
            <div class="size-options" role="radiogroup" aria-label="Size">
              {sizes.map((option) => (
                <button
                  key={option.name}
                  type="button"
                  role="radio"
                  class="size-option"
                  aria-checked={size === option.name ? 'true' : 'false'}
                  mix={on('click', () => {
                    size = option.name
                    handle.update()
                  })}
                >
                  <span class="size-check">
                    <Icon name="circleCheck" size={16} />
                  </span>
                  <span class="size-name">{option.name}</span>
                  <span class="size-specs">
                    <span>
                      <Icon name="cpu" size={12} />
                      {option.cpus} vCPU
                    </span>
                    <span>
                      <Icon name="memory" size={12} />
                      {formatMemory(option.memoryMB)} memory
                    </span>
                    <span>
                      <Icon name="disk" size={12} />
                      {option.diskGB} GB disk
                    </span>
                  </span>
                  <span class="hint">{sizeBlurbs[option.name] ?? ''}</span>
                </button>
              ))}
            </div>
          </div>

          <div class="field">
            <div class="row">
              <span class="label">Repositories</span>
              <span class="spacer" />
              {repos.length > 0 && <span class="hint">{repos.length} selected</span>}
            </div>
            {repos.length > 0 && (
              <div class="row-wrap">
                {repos.map((repo) => (
                  <button key={repo} type="button" class="chip" title="Remove" mix={on('click', () => toggleRepo(repo))}>
                    <Icon name="github" size={12} />
                    {repo}
                    <Icon name="x" size={12} />
                  </button>
                ))}
              </div>
            )}
            <div class="picker">
              <div class="picker-search">
                <Icon name="search" size={14} />
                <input
                  value={repoQuery}
                  placeholder={githubInstalled ? 'Search repositories or type owner/name' : 'owner/name, then press Enter'}
                  aria-label="Repository"
                  autocomplete="off"
                  mix={[
                    on('input', (event) => {
                      repoQuery = event.currentTarget.value
                      handle.update()
                    }),
                    on('keydown', (event) => {
                      if (event.key !== 'Enter') return
                      event.preventDefault()
                      let exact = visibleRepos.length === 1 ? visibleRepos[0].fullName : null
                      if (exact) {
                        toggleRepo(exact)
                        repoQuery = ''
                        handle.update()
                      } else {
                        addTypedRepo()
                      }
                    }),
                  ]}
                />
              </div>
              {githubInstalled && (
                <div class="picker-list">
                  {repoError ? (
                    <div class="picker-empty">{repoError}</div>
                  ) : repoList === null ? (
                    <div class="stack-sm" style={{ padding: '8px' }}>
                      <span class="skeleton" style={{ height: '14px', width: '60%' }} />
                      <span class="skeleton" style={{ height: '14px', width: '45%' }} />
                      <span class="skeleton" style={{ height: '14px', width: '52%' }} />
                    </div>
                  ) : visibleRepos.length === 0 ? (
                    <div class="picker-empty">{query && repoPattern.test(repoQuery.trim()) ? `Press Enter to add ${repoQuery.trim()}` : 'No matching repositories'}</div>
                  ) : (
                    visibleRepos.map((repo) => (
                      <button
                        key={repo.fullName}
                        type="button"
                        role="checkbox"
                        class="picker-item"
                        aria-checked={repos.includes(repo.fullName) ? 'true' : 'false'}
                        mix={on('click', () => toggleRepo(repo.fullName))}
                      >
                        <span class="box">
                          <Icon name="check" size={11} />
                        </span>
                        <span class="repo-name">{repo.fullName}</span>
                        {repo.private && <Icon name="lock" size={12} class="faint" />}
                        <span class="spacer" />
                        <span class="hint truncate" style={{ maxWidth: '240px' }}>
                          {repo.description}
                        </span>
                      </button>
                    ))
                  )}
                </div>
              )}
            </div>
            {!githubInstalled && (
              <span class="hint">
                Public repositories work without GitHub. <a class="link" href="/settings#github">Connect GitHub</a> to pick private ones and push.
              </span>
            )}
          </div>

          <div class="field">
            <div class="row">
              <span class="label">Environment overrides</span>
              <span class="spacer" />
              <button
                type="button"
                class="btn btn-ghost btn-sm"
                mix={on('click', () => {
                  env = [...env, { id: nextEnvId++, key: '', value: '' }]
                  handle.update()
                })}
              >
                <Icon name="plus" size={13} />
                Add variable
              </button>
            </div>
            {env.length === 0 ? (
              <span class="hint">
                Global variables from <a class="link" href="/settings#env">Settings</a> are always set. Add per-sandbox values here.
              </span>
            ) : (
              <div class="env-rows">
                {env.map((row) => (
                  <div key={row.id} class="env-row">
                    <input
                      class="input mono"
                      placeholder="KEY"
                      value={row.key}
                      aria-label="Variable name"
                      mix={on('input', (event) => {
                        row.key = event.currentTarget.value.toUpperCase().replace(/[^A-Z0-9_]/g, '_')
                        handle.update()
                      })}
                    />
                    <input
                      class="input mono"
                      placeholder="value"
                      value={row.value}
                      aria-label="Variable value"
                      mix={on('input', (event) => {
                        row.value = event.currentTarget.value
                        handle.update()
                      })}
                    />
                    <button
                      type="button"
                      class="icon-btn danger"
                      aria-label="Remove variable"
                      style={{ height: '36px', width: '36px' }}
                      mix={on('click', () => {
                        env = env.filter((other) => other.id !== row.id)
                        handle.update()
                      })}
                    >
                      <Icon name="trash" size={14} />
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>

          <ErrorText message={error} />

          <div class="field">
            <span class="label faint">Or from your terminal</span>
            <CodeBlock code={cliCommand()} wrap />
          </div>
        </form>
      </Dialog>
    )
  }
}
