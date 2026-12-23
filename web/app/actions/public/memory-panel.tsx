import { reachable } from './sandbox-actions.ts'
import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { parseMarkdown } from './markdown.ts'
import { deleteTarget, filterProjects, hasAutoMemory, isInstruction, linkMemories, matchesQuery, memoryAnchor, memoryLabel, memoryTitle, shortPath } from './memories.ts'
import { Markdown } from './session-markdown.tsx'
import type { ClaudeMemories, ClaudeMemory, ClaudeMemoryProject, Sandbox } from './types.ts'
import { toast } from './toast.ts'
import { ConfirmDialog, ErrorText, Spinner } from './ui.tsx'

function openMemory(event: MouseEvent) {
  let link = (event.target as Element | null)?.closest?.('a[href^="#memory-"]')
  if (!link) return
  event.preventDefault()
  let target = document.getElementById(link.getAttribute('href')!.slice(1))
  if (!(target instanceof HTMLDetailsElement)) return
  if (!target.open) target.querySelector('summary')?.click()
  target.scrollIntoView({ block: 'start', behavior: 'smooth' })
  target.querySelector('summary')?.focus({ preventScroll: true })
}

function MemoryItem(handle: Handle<{ memory: ClaudeMemory; siblings: ClaudeMemory[]; now: number; onDelete: (memory: ClaudeMemory) => void }>) {
  let bodyShown = false
  function showBody() {
    if (bodyShown) return
    bodyShown = true
    handle.update()
  }
  return () => {
    let { memory, siblings, now } = handle.props
    let instruction = isInstruction(memory)
    return (
      <details
        class="memory-item"
        id={memoryAnchor(memory.path)}
        mix={on('toggle', (event) => {
          if (event.currentTarget.open) showBody()
        })}
      >
        <summary mix={[on('click', showBody), on('pointerenter', showBody), on('focus', showBody)]}>
          <Icon name={instruction ? 'file' : 'bot'} size={14} />
          <span class="memory-heading">
            <span class="memory-title">
              <span class={instruction ? 'memory-name mono' : 'memory-name'}>{memoryTitle(memory)}</span>
              <span class={memory.scope === 'policy' ? 'badge accent' : 'badge'}>{memoryLabel(memory)}</span>
            </span>
            {memory.description && <span class="memory-description">{memory.description}</span>}
          </span>
          <span class="memory-when muted small" title={new Date(memory.updatedAt).toLocaleString()}>
            {timeAgo(memory.updatedAt, now)}
          </span>
        </summary>
        <div class="memory-body">
          {memory.scope === 'policy' && (
            <p class="hint">ent writes this file when the sandbox starts, so changes to it do not last. Put your own instructions in ~/.claude/CLAUDE.md instead.</p>
          )}
          {!bodyShown ? null : memory.content.trim() ? (
            <div class="md">
              <Markdown blocks={parseMarkdown(linkMemories(memory, siblings))} />
            </div>
          ) : (
            <p class="muted">This file is empty.</p>
          )}
          {memory.truncated && <p class="hint">Only the first 256 KB of this file is shown.</p>}
          <div class="memory-footer">
            <p class="memory-path mono small muted">{memory.path}</p>
            {deleteTarget(memory) && (
              <button type="button" class="btn btn-sm btn-ghost btn-danger" mix={on('click', () => handle.props.onDelete(memory))}>
                <Icon name="trash" size={13} />
                Delete
              </button>
            )}
          </div>
        </div>
      </details>
    )
  }
}

function MemoryProject(handle: Handle<{ project: ClaudeMemoryProject; now: number; onDelete: (memory: ClaudeMemory) => void }>) {
  return () => {
    let { project, now } = handle.props
    let memories = project.memories.filter((memory) => memory.scope === 'auto' && memory.type !== 'index')
    let instructions = project.memories.filter(isInstruction)
    return (
      <section class="card memory-card">
        <div class="card-header">
          <div class="memory-card-title">
            <h2 class="card-title">
              <Icon name="folder" size={15} />
              <span class="mono">{project.dir ? shortPath(project.dir) : project.key}</span>
            </h2>
            <p class="hint">
              {memories.length > 0 ? `${memories.length} ${memories.length === 1 ? 'memory' : 'memories'}` : 'No memories yet'}
              {instructions.length > 0 && ` · ${instructions.length} CLAUDE.md ${instructions.length === 1 ? 'file' : 'files'}`}
              {project.activeAt && ` · last session ${timeAgo(project.activeAt, now)}`}
            </p>
          </div>
        </div>
        <div class="memory-list">
          {project.memories.map((memory) => (
            <MemoryItem key={memory.path} memory={memory} siblings={project.memories} now={now} onDelete={handle.props.onDelete} />
          ))}
        </div>
      </section>
    )
  }
}

export function Memories(handle: Handle<{ sandbox: Sandbox; onStart: () => void }>) {
  let listing: ClaudeMemories | null = null
  let error: string | null = null
  let loading = false
  let query = ''
  let loadedFor: string | null = null

  async function load() {
    loading = true
    error = null
    handle.update()
    try {
      listing = await api<ClaudeMemories>(`/api/v1/sandboxes/${handle.props.sandbox.id}/memories`, { signal: handle.signal })
    } catch (caught) {
      if (handle.signal.aborted) return
      error = errorMessage(caught)
    }
    loading = false
    handle.update()
  }

  function loadWhenRunning() {
    let { sandbox } = handle.props
    if (!reachable(sandbox) || loadedFor === sandbox.id) return
    loadedFor = sandbox.id
    load()
  }

  let pendingDelete: ClaudeMemory | null = null

  function askDelete(memory: ClaudeMemory) {
    pendingDelete = memory
    handle.update()
  }

  async function confirmDelete() {
    let memory = pendingDelete
    let target = memory && deleteTarget(memory)
    if (!memory || !target) return
    try {
      await api(`/api/v1/sandboxes/${handle.props.sandbox.id}/memories`, { method: 'DELETE', body: target })
      toast.success(`Deleted ${memoryTitle(memory)}`, 'Claude will not see it in new sessions. Sessions already running keep what they read at the start.')
    } catch (caught) {
      toast.error(`Could not delete ${memoryTitle(memory)}`, errorMessage(caught))
    }
    pendingDelete = null
    await load()
  }

  handle.queueTask(loadWhenRunning)

  return () => {
    let { sandbox } = handle.props
    if (reachable(sandbox)) handle.queueTask(loadWhenRunning)
    else loadedFor = null

    if (!reachable(sandbox)) {
      let stopped = sandbox.state === 'stopped' || sandbox.state === 'error'
      return (
        <div class="card empty">
          <div class="empty-icon">
            <Icon name="bot" size={18} />
          </div>
          <h2>
            {sandbox.workerOffline && sandbox.state === 'running'
              ? `${sandbox.nodeName} is offline`
              : stopped
                ? `${sandbox.name} is ${sandbox.state}`
                : `${sandbox.name} is ${sandbox.state}…`}
          </h2>
          <p>
            {sandbox.workerOffline
              ? "Claude’s memories are files inside the sandbox, so its worker has to be online and the sandbox running to read them."
              : stopped
                ? "Claude’s memories are files inside the sandbox. Start it to read them."
                : "Claude’s memories are files inside the sandbox. They show once it is running."}
          </p>
          {stopped && (
            <button type="button" class="btn btn-primary" disabled={Boolean(sandbox.workerOffline)} mix={on('click', () => handle.props.onStart())}>
              <Icon name="play" size={14} />
              Start sandbox
            </button>
          )}
        </div>
      )
    }

    if (!listing) {
      return error ? (
        <div class="card card-body">
          <ErrorText message={`Could not read memories: ${error}`} />
          <button type="button" class="btn btn-sm" style={{ marginTop: '12px' }} mix={on('click', load)}>
            Try again
          </button>
        </div>
      ) : (
        <div class="card empty loading-late">
          <Spinner size={20} />
          <p>Reading Claude’s memory files…</p>
        </div>
      )
    }

    let now = Date.now()
    let everywhere = listing.global.filter((memory) => matchesQuery(memory, query))
    let projects = filterProjects(listing.projects, query)
    let remembered = projects.filter(hasAutoMemory)
    let instructionsOnly = projects.filter((project) => !hasAutoMemory(project))
    let total = listing.global.length + listing.projects.reduce((sum, project) => sum + project.memories.length, 0)
    let nothingFound = everywhere.length === 0 && projects.length === 0

    return (
      <div class="stack memories" mix={on<HTMLDivElement, 'click'>('click', openMemory)}>
        <div class="memory-toolbar">
          <p class="hint">
            What Claude Code reads at the start of every session in this sandbox: <strong>CLAUDE.md</strong> files with instructions, and <strong>memories</strong> Claude saved for
            itself while working. Memories are kept per project, which is the folder Claude was started in.
          </p>
          <div class="row">
            {total > 0 && (
              <label class="session-search">
                <Icon name="search" size={14} />
                <input
                  type="search"
                  placeholder="Search memories"
                  aria-label="Search memories"
                  value={query}
                  mix={on('input', (event) => {
                    query = event.currentTarget.value
                    handle.update()
                  })}
                />
              </label>
            )}
            <button type="button" class="btn btn-sm" title="Read the files again" disabled={loading} mix={on('click', load)}>
              {loading ? <Spinner size={13} /> : <Icon name="restart" size={13} />}
              <span class="hide-sm">Refresh</span>
            </button>
          </div>
        </div>
        {error && <ErrorText message={`Could not refresh: ${error}`} />}

        {total === 0 ? (
          <div class="card empty">
            <div class="empty-icon">
              <Icon name="bot" size={18} />
            </div>
            <h2>No memories yet</h2>
            <p>Claude saves memories when you tell it something worth keeping, like "remember that we deploy on Fridays". CLAUDE.md files you add show up here too.</p>
          </div>
        ) : nothingFound ? (
          <div class="session-none">
            <Icon name="search" size={18} />
            <p>No memories match “{query.trim()}”.</p>
            <button
              type="button"
              class="btn btn-sm"
              mix={on('click', () => {
                query = ''
                handle.update()
              })}
            >
              Clear search
            </button>
          </div>
        ) : (
          <>
            {remembered.map((project) => (
              <MemoryProject key={project.key} project={project} now={now} onDelete={askDelete} />
            ))}
            {everywhere.length > 0 && (
              <section class="card memory-card">
                <div class="card-header">
                  <div class="memory-card-title">
                    <h2 class="card-title">
                      <Icon name="globe" size={15} />
                      Every project
                    </h2>
                    <p class="hint">Instructions Claude reads in every session, wherever it starts.</p>
                  </div>
                </div>
                <div class="memory-list">
                  {everywhere.map((memory) => (
                    <MemoryItem key={memory.path} memory={memory} siblings={everywhere} now={now} onDelete={askDelete} />
                  ))}
                </div>
              </section>
            )}
            {instructionsOnly.length > 0 && (
              <details class="memory-more" open={query.trim() !== '' || remembered.length === 0}>
                <summary>
                  {instructionsOnly.length} more {instructionsOnly.length === 1 ? 'folder' : 'folders'} with CLAUDE.md files and no memories
                </summary>
                <div class="stack">
                  {instructionsOnly.map((project) => (
                    <MemoryProject key={project.key} project={project} now={now} onDelete={askDelete} />
                  ))}
                </div>
              </details>
            )}
          </>
        )}
        <ConfirmDialog
          open={pendingDelete !== null}
          title={`Delete ${pendingDelete ? memoryTitle(pendingDelete) : 'memory'}?`}
          body="Claude forgets this in new sessions. The file is removed from the sandbox along with its line in MEMORY.md, and it cannot be restored."
          confirmLabel="Delete memory"
          onClose={() => {
            pendingDelete = null
            handle.update()
          }}
          onConfirm={confirmDelete}
        />
      </div>
    )
  }
}
