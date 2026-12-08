import { clientEntry, navigate, on, ref, updateUrl } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { formatDate, formatDuration, formatMemory, since } from './format.ts'
import { Icon, type IconName } from './icons.tsx'
import { subscribe } from './live.ts'
import { SandboxSessions } from './session-parts.tsx'
import { canStart, canStop, deleteSandbox, powerSandbox, sandboxHref, type PowerAction } from './sandbox-actions.ts'
import type { ConsoleState } from './terminal-session.ts'
import { toast } from './toast.ts'
import type { AccessUrl, Port, Sandbox, SandboxStats } from './types.ts'
import { CodeBlock, ConfirmDialog, Dialog, ErrorText, Meter, RenameDialog, Spinner, StatusPill, Switch, namePattern } from './ui.tsx'

type Tab = 'overview' | 'terminal' | 'desktop' | 'ports'

const tabs: { key: Tab; label: string; icon: IconName }[] = [
  { key: 'overview', label: 'Overview', icon: 'overview' },
  { key: 'terminal', label: 'Terminal', icon: 'terminal' },
  { key: 'desktop', label: 'Desktop', icon: 'monitor' },
  { key: 'ports', label: 'Ports', icon: 'link' },
]

export const SandboxView = clientEntry(import.meta.url, function SandboxView(handle: Handle<{ sandbox: Sandbox; tab: Tab; now: number; admin?: boolean }>) {
  let sandbox = handle.props.sandbox
  let tab: Tab = handle.props.tab
  let visited = new Set<Tab>([tab])
  let shown = handle.props.sandbox

  function showProps() {
    shown = handle.props.sandbox
    sandbox = shown
    tab = handle.props.tab
    visited = new Set<Tab>([tab])
    busy = null
    confirmDelete = false
    renameOpen = false
    forkOpen = false
  }
  let now = handle.props.now
  let busy: PowerAction | null = null
  let confirmDelete = false
  let renameOpen = false
  let forkOpen = false

  handle.queueTask(() => {
    now = Date.now()
    let timer = setInterval(() => {
      now = Date.now()
      handle.update()
    }, 15_000)
    handle.signal.addEventListener('abort', () => clearInterval(timer))
    subscribe((event) => {
      if (event.type === 'sandbox' && event.sandbox.id === sandbox.id) {
        sandbox = event.sandbox
        handle.update()
      } else if (event.type === 'sandbox.deleted' && event.deleted === sandbox.id) {
        toast.info(`${sandbox.name} was deleted`)
        navigate('/sandboxes')
      } else if (event.type === 'resync') {
        api<Sandbox>(`/api/v1/sandboxes/${sandbox.id}`)
          .then((fresh) => {
            sandbox = fresh
            handle.update()
          })
          .catch(() => {})
      }
    }, handle.signal)
    handle.update()
  })

  function selectTab(next: Tab) {
    tab = next
    visited.add(next)
    handle.update()
    updateUrl(sandboxHref(sandbox, next === 'overview' ? undefined : next), { signal: handle.signal }).catch(() => {})
  }

  async function power(action: PowerAction) {
    busy = action
    handle.update()
    let updated = await powerSandbox(sandbox, action)
    if (updated) sandbox = updated
    busy = null
    handle.update()
  }

  return () => {
    if (handle.props.sandbox !== shown) showProps()
    let running = sandbox.state === 'running'
    return (
      <div class="page" key={sandbox.id}>
        <nav class="breadcrumb" aria-label="Breadcrumb">
          <a href="/sandboxes">Sandboxes</a>
          <Icon name="chevronRight" size={13} />
          <span class="mono">{sandbox.name}</span>
        </nav>
        <div class="detail-header">
          <div class="detail-title">
            <div style={{ minWidth: 0 }}>
              <div class="row">
                <h1 class="truncate">{sandbox.name}</h1>
                <button
                  type="button"
                  class="icon-btn"
                  title="Rename"
                  aria-label="Rename sandbox"
                  mix={on('click', () => {
                    renameOpen = true
                    handle.update()
                  })}
                >
                  <Icon name="pencil" size={14} />
                </button>
                <StatusPill state={sandbox.state} />
              </div>
              <div class="sub">
                {sandbox.cpus} vCPU · {formatMemory(sandbox.memoryMB)} · {sandbox.diskGB} GB on{' '}
                {handle.props.admin ?? true ? (
                  <a class="link" href={`/workers/${encodeURIComponent(sandbox.nodeName || sandbox.nodeId)}`}>
                    {sandbox.nodeName || 'unknown worker'}
                  </a>
                ) : (
                  sandbox.nodeName || 'unknown worker'
                )}
                {running && sandbox.startedAt ? ` · up ${since(sandbox.startedAt, now)}` : ''}
              </div>
            </div>
          </div>
          <div class="row">
            {canStart(sandbox) ? (
              <button type="button" class="btn btn-primary" disabled={busy !== null} mix={on('click', () => power('start'))}>
                {busy === 'start' ? <Spinner /> : <Icon name="play" size={14} />}
                Start
              </button>
            ) : (
              <button type="button" class="btn" disabled={busy !== null || !canStop(sandbox)} mix={on('click', () => power('stop'))}>
                {busy === 'stop' ? <Spinner /> : <Icon name="stop" size={14} />}
                Stop
              </button>
            )}
            <button type="button" class="btn" disabled={busy !== null || !running} mix={on('click', () => power('restart'))}>
              {busy === 'restart' ? <Spinner /> : <Icon name="restart" size={14} />}
              Restart
            </button>
            <button
              type="button"
              class="btn"
              disabled={!canFork(sandbox)}
              title="Copy this sandbox into a new one"
              mix={on('click', () => {
                forkOpen = true
                handle.update()
              })}
            >
              <Icon name="fork" size={14} />
              Fork
            </button>
            <button
              type="button"
              class="btn btn-danger"
              disabled={sandbox.state === 'deleting'}
              mix={on('click', () => {
                confirmDelete = true
                handle.update()
              })}
            >
              <Icon name="trash" size={14} />
              Delete
            </button>
          </div>
        </div>

        {sandbox.state === 'error' && sandbox.error && (
          <div class="error-text" style={{ marginBottom: '20px' }}>
            <Icon name="alert" size={14} />
            <span>{sandbox.error}</span>
          </div>
        )}

        <div class="tabs" role="tablist">
          {tabs.map((item) => (
            <button
              key={item.key}
              type="button"
              role="tab"
              class="tab"
              aria-selected={tab === item.key ? 'true' : 'false'}
              mix={on('click', () => selectTab(item.key))}
            >
              <Icon name={item.icon} size={15} />
              {item.label}
              {item.key === 'ports' && (sandbox.ports?.length ?? 0) > 0 && <span class="badge">{sandbox.ports?.length}</span>}
            </button>
          ))}
        </div>

        {tab === 'overview' && <Overview
            sandbox={sandbox}
            admin={handle.props.admin ?? true}
            now={now}
            onSandbox={(next) => {
              sandbox = next
              handle.update()
            }}
          />}
        {visited.has('terminal') && (
          <div hidden={tab !== 'terminal'}>
            <ConsolePane kind="terminal" active={tab === 'terminal'} sandbox={sandbox} onStart={() => power('start')} />
          </div>
        )}
        {visited.has('desktop') && (
          <div hidden={tab !== 'desktop'}>
            <ConsolePane kind="desktop" active={tab === 'desktop'} sandbox={sandbox} onStart={() => power('start')} />
          </div>
        )}
        {tab === 'ports' && (
          <Ports
            sandbox={sandbox}
            onChange={(ports) => {
              sandbox = { ...sandbox, ports }
              handle.update()
            }}
          />
        )}

        <RenameDialog
          open={renameOpen}
          title="Rename sandbox"
          description="CLI commands and links use the new name right away."
          name={sandbox.name}
          hint="Lowercase letters, digits and dashes, up to 40 characters."
          onClose={() => {
            renameOpen = false
            handle.update()
          }}
          onRename={async (name) => {
            let renamed = await api<Sandbox>(`/api/v1/sandboxes/${sandbox.id}`, { method: 'PATCH', body: { name } })
            toast.success(`Renamed to ${renamed.name}`)
            sandbox = renamed
            renameOpen = false
            handle.update()
            updateUrl(sandboxHref(renamed, tab === 'overview' ? undefined : tab), { signal: handle.signal }).catch(() => {})
          }}
        />
        <ForkDialog
          open={forkOpen}
          sandbox={sandbox}
          onClose={() => {
            forkOpen = false
            handle.update()
          }}
        />
        <ConfirmDialog
          open={confirmDelete}
          title={`Delete ${sandbox.name}?`}
          body="This permanently destroys the VM and its disk, including any uncommitted work. Pushed branches on GitHub are not affected."
          confirmLabel="Delete sandbox"
          onClose={() => {
            confirmDelete = false
            handle.update()
          }}
          onConfirm={async () => {
            if (await deleteSandbox(sandbox)) {
              confirmDelete = false
              navigate('/sandboxes')
            }
          }}
        />
      </div>
    )
  }
})

function Overview(handle: Handle<{ sandbox: Sandbox; now: number; admin: boolean; onSandbox: (sandbox: Sandbox) => void }>) {
  let adminBusy = false
  let adminError: string | null = null

  async function setAdmin(admin: boolean) {
    adminBusy = true
    adminError = null
    handle.update()
    try {
      let updated = await api<Sandbox>(`/api/v1/sandboxes/${handle.props.sandbox.id}`, { method: 'PATCH', body: { admin } })
      handle.props.onSandbox(updated)
      toast.success(admin ? 'Admin sandbox turned on' : 'Admin sandbox turned off', 'The sandbox is being updated.')
    } catch (caught) {
      adminError = errorMessage(caught)
    }
    adminBusy = false
    handle.update()
  }

  let stats: SandboxStats | null = null
  let statsError: string | null = null
  let polling: AbortController | null = null

  function startPolling() {
    polling?.abort()
    polling = new AbortController()
    let signal = polling.signal
    let poll = async () => {
      while (!signal.aborted) {
        try {
          stats = await api<SandboxStats>(`/api/v1/sandboxes/${handle.props.sandbox.id}/stats`, { signal })
          statsError = null
        } catch (error) {
          if (signal.aborted) return
          statsError = errorMessage(error)
        }
        handle.update()
        await new Promise((resolve) => setTimeout(resolve, 5000))
      }
    }
    poll()
  }

  handle.signal.addEventListener('abort', () => polling?.abort())
  let wasRunning = false

  return () => {
    let { sandbox, now } = handle.props
    let running = sandbox.state === 'running'
    if (running && !wasRunning) handle.queueTask(startPolling)
    if (!running && wasRunning) {
      polling?.abort()
      stats = null
      statsError = null
    }
    wasRunning = running
    let repos = sandbox.repos ?? []
    let name = sandbox.name

    return (
      <div class="stack">
        <div class="stat-tiles">
          <div class="stat-tile">
            <span class="stat-label">
              vCPUs
            </span>
            <span class="stat-value">
              {sandbox.cpus}
              {stats && <span>load {stats.load1.toFixed(2)}</span>}
            </span>
          </div>
          <div class="stat-tile">
            <span class="stat-label">
              Memory
            </span>
            <span class="stat-value">{formatMemory(sandbox.memoryMB)}</span>
          </div>
          <div class="stat-tile">
            <span class="stat-label">
              Disk
            </span>
            <span class="stat-value">
              {sandbox.diskGB}
              <span>GB</span>
            </span>
          </div>
          <div class="stat-tile">
            <span class="stat-label">
              Uptime
            </span>
            <span class="stat-value">{stats ? formatDuration(stats.uptime) : running ? (since(sandbox.startedAt, now) ?? '—') : '—'}</span>
          </div>
        </div>

        <div class="grid-2">
          <section class="card">
            <div class="card-header">
              <h2 class="card-title">
                Details
              </h2>
            </div>
            <div class="card-body">
              <dl class="kv">
                <dt>ID</dt>
                <dd class="mono">{sandbox.id}</dd>
                <dt>Status</dt>
                <dd>
                  <StatusPill state={sandbox.state} />
                </dd>
                <dt>Size</dt>
                <dd style={{ textTransform: 'capitalize' }}>{sandbox.size || 'custom'}</dd>
                <dt>Worker</dt>
                <dd>
                  {handle.props.admin ? (
                    <a class="link" href={`/workers/${encodeURIComponent(sandbox.nodeName || sandbox.nodeId)}`}>
                      {sandbox.nodeName || sandbox.nodeId}
                    </a>
                  ) : (
                    sandbox.nodeName || sandbox.nodeId
                  )}
                </dd>
                {sandbox.owner && (
                  <>
                    <dt>Owner</dt>
                    <dd>
                      <a class="link" href={`https://github.com/${encodeURIComponent(sandbox.owner)}`} target="_blank" rel="noopener">
                        {sandbox.owner}
                      </a>
                    </dd>
                  </>
                )}
                <dt>IP address</dt>
                <dd class="mono">{sandbox.ip || '—'}</dd>
                <dt>Repositories</dt>
                <dd>
                  {repos.length === 0 ? (
                    <span class="faint">None</span>
                  ) : (
                    <div class="row-wrap">
                      {repos.map((repo) => (
                        <a key={repo} class="chip" href={`https://github.com/${repo}`} target="_blank" rel="noopener">
                          <Icon name="github" size={11} />
                          {repo}
                        </a>
                      ))}
                    </div>
                  )}
                </dd>
                <dt>Created</dt>
                <dd>{formatDate(sandbox.createdAt)}</dd>
                <dt>Started</dt>
                <dd>{running ? formatDate(sandbox.startedAt) : '—'}</dd>
              </dl>
            </div>
          </section>

          <section class="card">
            <div class="card-header">
              <h2 class="card-title">
                Live usage
              </h2>
              {running && !stats && !statsError && <Spinner />}
              {stats && <span class="badge success">Live</span>}
            </div>
            <div class="card-body stack">
              {!running ? (
                <p class="muted">Usage is shown while the sandbox is running.</p>
              ) : statsError && !stats ? (
                <ErrorText message={`Stats unavailable: ${statsError}`} />
              ) : stats ? (
                <>
                  <Meter
                    label="Memory"
                    icon="memory"
                    value={stats.memUsedMB}
                    max={stats.memTotalMB}
                    display={
                      <>
                        {formatMemory(stats.memUsedMB)} <span>/ {formatMemory(stats.memTotalMB)}</span>
                      </>
                    }
                  />
                  <Meter
                    label="Disk"
                    icon="disk"
                    value={stats.diskUsedGB}
                    max={stats.diskTotalGB}
                    display={
                      <>
                        {stats.diskUsedGB.toFixed(1)} GB <span>/ {stats.diskTotalGB.toFixed(0)} GB</span>
                      </>
                    }
                  />
                  <Meter
                    label="Load (1 min)"
                    icon="cpu"
                    value={stats.load1}
                    max={sandbox.cpus}
                    display={
                      <>
                        {stats.load1.toFixed(2)} <span>/ {sandbox.cpus}</span>
                      </>
                    }
                  />
                  <div class="row small muted">
                    <Icon name="monitor" size={13} />
                    Desktop {stats.desktop ? 'running' : 'not running'}
                  </div>
                </>
              ) : (
                <div class="stack">
                  <span class="skeleton" style={{ height: '28px' }} />
                  <span class="skeleton" style={{ height: '28px' }} />
                  <span class="skeleton" style={{ height: '28px' }} />
                </div>
              )}
            </div>
          </section>
        </div>

        <section class="card">
          <div class="card-body stack">
            <div class="integration-head">
              <div class="integration-logo">
                <Icon name="key" size={20} />
              </div>
              <div class="spacer">
                <div class="integration-title">
                  Admin sandbox
                  {sandbox.admin ? <span class="badge success">On</span> : <span class="badge">Off</span>}
                </div>
                <p class="muted small" style={{ marginTop: '4px' }}>
                  Gives this sandbox full access to its owner’s account instead of only the sandboxes it created. Claude Code inside can sign in to the
                  dashboard as that person, change their settings and manage all of their sandboxes. Only turn this on for a sandbox you trust.
                </p>
              </div>
              {adminBusy && <Spinner />}
              <Switch checked={sandbox.admin} label="Admin sandbox" disabled={adminBusy} onChange={(admin) => setAdmin(admin)} />
            </div>
            <ErrorText message={adminError} />
          </div>
        </section>

        <SandboxSessions sandboxId={sandbox.id} sandboxName={sandbox.name} running={running} now={now} />

        <section class="card">
          <div class="card-header">
            <h2 class="card-title">
              Connect from your machine
            </h2>
            <a class="btn btn-ghost btn-sm" href="https://github.com/anforsm/bat.dev#cli" target="_blank" rel="noopener">
              <Icon name="book" size={13} />
              CLI docs
            </a>
          </div>
          <div class="card-body grid-2">
            <div class="stack-sm">
              <span class="label">Shell</span>
              <CodeBlock code={`bat ssh ${name}`} />
            </div>
            <div class="stack-sm">
              <span class="label">Claude Code</span>
              <CodeBlock code={`bat use ${name}\nbat claude`} />
            </div>
            <div class="stack-sm">
              <span class="label">One-shot prompt</span>
              <CodeBlock code={`bat prompt ${name} "fix the failing tests"`} />
            </div>
            <div class="stack-sm">
              <span class="label">Run a command</span>
              <CodeBlock code={`bat exec ${name} -- git status`} />
            </div>
            <div class="stack-sm">
              <span class="label">Desktop</span>
              <CodeBlock code={`bat desktop ${name}`} />
            </div>
            <div class="stack-sm">
              <span class="label">Forward a port to localhost</span>
              <CodeBlock code={`bat forward ${name} 3000`} />
            </div>
          </div>
        </section>
      </div>
    )
  }
}

type Session = { reconnect(): void; focus(): void; dispose(): void }

function ConsolePane(handle: Handle<{ kind: 'terminal' | 'desktop'; active: boolean; sandbox: Sandbox; onStart: () => void }>) {
  let state: ConsoleState = { kind: 'connecting' }
  let session: Session | null = null
  let container: HTMLElement | null = null
  let frame: HTMLElement | null = null
  let fullscreen = false
  let wasRunning = false
  let wasActive = false
  let opening = false

  async function open() {
    if (!container || session || opening) return
    opening = true
    let target = container
    let onState = (next: ConsoleState) => {
      state = next
      handle.update()
    }
    let stillWanted = () => !handle.signal.aborted && !session && handle.props.sandbox.state === 'running'
    try {
      if (handle.props.kind === 'terminal') {
        let { openTerminal } = await import('./terminal-session.ts')
        if (stillWanted()) session = openTerminal(target, handle.props.sandbox.id, onState)
      } else {
        let { openDesktop } = await import('./desktop-session.ts')
        if (stillWanted()) session = openDesktop(target, handle.props.sandbox.id, onState)
      }
    } catch (error) {
      state = { kind: 'error', message: `Could not load the ${handle.props.kind} client: ${errorMessage(error)}` }
      handle.update()
    } finally {
      opening = false
    }
  }

  function close() {
    session?.dispose()
    session = null
  }

  handle.signal.addEventListener('abort', close)

  handle.queueTask(() => {
    document.addEventListener(
      'fullscreenchange',
      () => {
        fullscreen = document.fullscreenElement === frame
        handle.update()
      },
      { signal: handle.signal },
    )
  })

  return () => {
    let { kind, sandbox } = handle.props
    let running = sandbox.state === 'running'
    if (running && !wasRunning) handle.queueTask(open)
    if (!running && wasRunning) {
      close()
      state = { kind: 'connecting' }
    }
    wasRunning = running
    if (handle.props.active && !wasActive) handle.queueTask(() => session?.focus())
    wasActive = handle.props.active
    let label = kind === 'terminal' ? 'Terminal' : 'Desktop'
    let statusText =
      state.kind === 'connected'
        ? 'Connected'
        : state.kind === 'connecting'
          ? 'Connecting…'
          : state.kind === 'exited'
            ? `Exited (${state.code})`
            : 'Disconnected'

    return (
      <div class="stack-sm">
        <div class="console-toolbar">
          <span class="console-status">
            {running ? (
              <StatusPill
                state={state.kind === 'connected' ? 'running' : state.kind === 'connecting' ? 'starting' : 'stopped'}
                label={statusText}
              />
            ) : (
              <StatusPill state={sandbox.state} />
            )}
          </span>
          {kind === 'desktop' && (
            <span class="hint hide-sm">1920×1080 XFCE with Chrome. Claude Code can drive this browser through its browser MCP.</span>
          )}
          {kind === 'terminal' && <span class="hint hide-sm">Shell as the sandbox user in /home/user.</span>}
          <span class="spacer" />
          <button type="button" class="btn btn-sm" disabled={!running} mix={on('click', () => session?.reconnect() ?? open())}>
            <Icon name="restart" size={13} />
            Reconnect
          </button>
          <button
            type="button"
            class="btn btn-sm"
            disabled={!running}
            mix={on('click', () => {
              if (document.fullscreenElement) document.exitFullscreen()
              else frame?.requestFullscreen().then(() => session?.focus())
            })}
          >
            <Icon name="maximize" size={13} />
            {fullscreen ? 'Exit fullscreen' : 'Fullscreen'}
          </button>
        </div>
        <div class={fullscreen ? 'console fullscreen' : 'console'} mix={ref((node) => (frame = node))}>
          <div
            class={kind === 'desktop' ? 'console-screen vnc' : 'console-screen'}
            mix={ref((node) => {
              container = node
              if (handle.props.sandbox.state === 'running') open()
            })}
          />
          {!running ? (
            <div class="console-overlay">
              <Icon name={kind === 'terminal' ? 'terminal' : 'monitor'} size={28} />
              <h3>{sandbox.state === 'stopped' || sandbox.state === 'error' ? `${sandbox.name} is ${sandbox.state}` : `${sandbox.name} is ${sandbox.state}…`}</h3>
              <p>
                {sandbox.state === 'stopped' || sandbox.state === 'error'
                  ? `Start the sandbox to open the ${label.toLowerCase()}.`
                  : `The ${label.toLowerCase()} connects automatically once the sandbox is running.`}
              </p>
              {(sandbox.state === 'stopped' || sandbox.state === 'error') && (
                <button type="button" class="btn btn-primary" mix={on('click', () => handle.props.onStart())}>
                  <Icon name="play" size={14} />
                  Start sandbox
                </button>
              )}
            </div>
          ) : state.kind === 'connecting' ? (
            <div class="console-overlay">
              <Spinner size={22} />
              <h3>Connecting to {label.toLowerCase()}…</h3>
            </div>
          ) : state.kind !== 'connected' ? (
            <div class="console-overlay">
              <Icon name={state.kind === 'exited' ? 'terminal' : 'plug'} size={28} />
              <h3>
                {state.kind === 'exited' ? `Session exited with code ${state.code}` : state.kind === 'error' ? `${label} unavailable` : `${label} disconnected`}
              </h3>
              <p>{state.kind === 'closed' ? state.reason : state.kind === 'error' ? state.message : 'Open a new session to keep working.'}</p>
              <button type="button" class="btn btn-primary" mix={on('click', () => session?.reconnect() ?? open())}>
                <Icon name="restart" size={14} />
                Reconnect
              </button>
            </div>
          ) : null}
        </div>
      </div>
    )
  }
}

function Ports(handle: Handle<{ sandbox: Sandbox; onChange: (ports: Port[]) => void }>) {
  let error: string | null = null
  let pending = false
  let makePublic = false
  let working = new Set<number>()

  async function host(port: number, isPublic: boolean) {
    let result = await api<Port>(`/api/v1/sandboxes/${handle.props.sandbox.id}/ports`, { method: 'POST', body: { port, public: isPublic } })
    let others = (handle.props.sandbox.ports ?? []).filter((existing) => existing.port !== port)
    handle.props.onChange([...others, result].sort((a, b) => a.port - b.port))
    return result
  }

  async function openPort(port: Port) {
    if (port.public && port.url) {
      window.open(port.url, '_blank', 'noopener')
      return
    }
    let popup = window.open('about:blank', '_blank')
    try {
      let access = await api<AccessUrl>(`/api/v1/sandboxes/${handle.props.sandbox.id}/ports/${port.port}/url`, { method: 'POST' })
      if (popup) popup.location.href = access.url
      else window.open(access.url, '_blank', 'noopener')
    } catch (caught) {
      popup?.close()
      toast.error(`Could not open port ${port.port}`, errorMessage(caught))
    }
  }

  return () => {
    let { sandbox } = handle.props
    let ports = [...(sandbox.ports ?? [])].sort((a, b) => a.port - b.port)
    return (
      <div class="stack">
        <section class="card">
          <div class="card-header">
            <div>
              <h2 class="card-title">
                Hosted ports
              </h2>
              <p class="hint" style={{ marginTop: '4px' }}>
                Serve a port from inside the sandbox on its own URL. Private URLs carry a signed token; public ones are open to anyone.
              </p>
            </div>
          </div>
          {ports.length === 0 ? (
            <div class="card-body">
              <p class="muted">No ports hosted yet. Add one below, or run this inside the sandbox:</p>
              <div style={{ marginTop: '12px', maxWidth: '420px' }}>
                <CodeBlock code="expose 3000 --public" />
              </div>
            </div>
          ) : (
            <table class="table">
              <thead>
                <tr>
                  <th>Port</th>
                  <th>Access</th>
                  <th class="hide-sm">URL</th>
                  <th class="actions" />
                </tr>
              </thead>
              <tbody>
                {ports.map((port) => (
                  <tr key={port.port}>
                    <td class="mono">{port.port}</td>
                    <td>
                      <div class="row">
                        <Switch
                          checked={port.public}
                          label={`Make port ${port.port} public`}
                          disabled={working.has(port.port)}
                          onChange={async (checked) => {
                            working.add(port.port)
                            handle.update()
                            try {
                              await host(port.port, checked)
                              toast.success(`Port ${port.port} is now ${checked ? 'public' : 'private'}`)
                            } catch (caught) {
                              toast.error('Could not change access', errorMessage(caught))
                            }
                            working.delete(port.port)
                            handle.update()
                          }}
                        />
                        <span class={port.public ? 'badge accent' : 'badge'}>
                          <Icon name={port.public ? 'globe' : 'lock'} size={11} />
                          {port.public ? 'Public' : 'Private'}
                        </span>
                      </div>
                    </td>
                    <td class="hide-sm url-cell">
                      <div class="truncate">
                        <span class="mono small muted">{port.public ? port.url : port.url.split('?')[0]}</span>
                      </div>
                    </td>
                    <td class="actions">
                      <div class="row-actions">
                        <button type="button" class="btn btn-sm" mix={on('click', () => openPort(port))}>
                          <Icon name="external" size={13} />
                          Open
                        </button>
                        <button
                          type="button"
                          class="icon-btn danger"
                          aria-label={`Stop hosting port ${port.port}`}
                          title="Stop hosting"
                          disabled={working.has(port.port)}
                          mix={on('click', async () => {
                            working.add(port.port)
                            handle.update()
                            try {
                              await api(`/api/v1/sandboxes/${sandbox.id}/ports/${port.port}`, { method: 'DELETE' })
                              handle.props.onChange((handle.props.sandbox.ports ?? []).filter((existing) => existing.port !== port.port))
                              toast.success(`Stopped hosting port ${port.port}`)
                            } catch (caught) {
                              toast.error('Could not remove port', errorMessage(caught))
                            }
                            working.delete(port.port)
                            handle.update()
                          })}
                        >
                          <Icon name="trash" size={14} />
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          <div class="card-footer" style={{ justifyContent: 'flex-start' }}>
            <form
              class="ports-form"
              mix={on('submit', async (event) => {
                event.preventDefault()
                let form = event.currentTarget
                let port = Number(new FormData(form).get('port'))
                error = null
                pending = true
                handle.update()
                try {
                  await host(port, makePublic)
                  toast.success(`Hosting port ${port}`, makePublic ? 'Anyone with the URL can open it.' : 'Only people with the signed link can open it.')
                  form.reset()
                  makePublic = false
                } catch (caught) {
                  error = errorMessage(caught)
                }
                pending = false
                handle.update()
              })}
            >
              <label class="field">
                <span class="label">Port</span>
                <input class="input mono" name="port" type="number" min={1} max={65535} required placeholder="3000" />
              </label>
              <label class="check" style={{ height: '36px' }}>
                <Switch
                  checked={makePublic}
                  label="Public"
                  onChange={(checked) => {
                    makePublic = checked
                    handle.update()
                  }}
                />
                Public
              </label>
              <button type="submit" class="btn btn-primary" disabled={pending}>
                {pending ? <Spinner /> : <Icon name="plus" size={14} />}
                Host port
              </button>
            </form>
          </div>
        </section>
        <ErrorText message={error} />
        <section class="card">
          <div class="card-body grid-2">
            <div class="stack-sm">
              <span class="label">From your machine</span>
              <CodeBlock code={`bat host ${sandbox.name} 3000 --public`} />
            </div>
            <div class="stack-sm">
              <span class="label">Inside the sandbox</span>
              <CodeBlock code="expose 3000 --public" />
            </div>
          </div>
        </section>
      </div>
    )
  }
}

function canFork(sandbox: Sandbox) {
  return sandbox.state === 'running' || sandbox.state === 'stopped'
}

function ForkDialog(handle: Handle<{ open: boolean; sandbox: Sandbox; onClose: () => void }>) {
  let error: string | null = null
  let pending = false
  let wasOpen = false

  function close() {
    if (!pending) handle.props.onClose()
  }

  return () => {
    let { open, sandbox } = handle.props
    if (open && !wasOpen) error = null
    wasOpen = open
    return (
      <Dialog
        open={open}
        onClose={close}
        icon="fork"
        title={`Fork ${sandbox.name}`}
        description="Copies the disk into a new sandbox on the same worker. Files, packages and Claude history carry over; running processes don't. Writes to this sandbox pause while the copy is made."
        footer={
          <>
            <button type="button" class="btn btn-ghost" disabled={pending} mix={on('click', close)}>
              Cancel
            </button>
            <button type="submit" form="fork-form" class="btn btn-primary" disabled={pending}>
              {pending ? <Spinner /> : <Icon name="fork" size={14} />}
              Fork sandbox
            </button>
          </>
        }
      >
        <form
          id="fork-form"
          class="stack"
          mix={on('submit', async (event) => {
            event.preventDefault()
            let name = String(new FormData(event.currentTarget).get('name') ?? '').trim()
            error = null
            pending = true
            handle.update()
            try {
              let forked = await api<Sandbox>(`/api/v1/sandboxes/${sandbox.id}/fork`, { method: 'POST', body: name ? { name } : {} })
              toast.success(`Forking ${sandbox.name} into ${forked.name}`)
              navigate(sandboxHref(forked))
              return
            } catch (caught) {
              error = errorMessage(caught)
            }
            pending = false
            handle.update()
          })}
        >
          <label class="field">
            <span class="label">Name</span>
            <input class="input mono" name="name" placeholder="auto-generated" autocomplete="off" autofocus pattern={namePattern} />
            <span class="hint">Optional. Lowercase letters, digits and dashes, up to 40 characters.</span>
          </label>
          <ErrorText message={error} />
        </form>
      </Dialog>
    )
  }
}
