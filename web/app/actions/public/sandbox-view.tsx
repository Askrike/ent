import { clientEntry, navigate, on, ref, updateUrl } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { formatDate, formatDuration, formatMemory, since, sizeSummary } from './format.ts'
import { Icon, type IconName } from './icons.tsx'
import { subscribe } from './live.ts'
import { Ports } from './ports-panel.tsx'
import { SandboxSessions } from './session-parts.tsx'
import { canStart, canStop, deleteSandbox, powerSandbox, sandboxHref, type PowerAction } from './sandbox-actions.ts'
import type { ExtraKey } from './terminal-protocol.ts'
import type { ConsoleState } from './terminal-session.ts'
import { logTail, saveTemplateCommand, versionLabel } from './templates.ts'
import { toast } from './toast.ts'
import type { Sandbox, SandboxSetup, SandboxStats, SetupState, Template, UsageSample } from './types.ts'
import { UsageChart } from './usage-chart.tsx'
import { mergeUsage, usageRanges, type UsageRangeKey } from './usage-data.ts'
import {
  CodeBlock,
  ConfirmDialog,
  Dialog,
  ErrorText,
  focusOutOf,
  Meter,
  RenameDialog,
  Spinner,
  Switch,
  StatTile,
  StatusPill,
  ToggleCard,
  moveRovingFocus,
  namePattern,
  prefersAutofocus,
  revealSelectedTab,
} from './ui.tsx'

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
    templateOpen = false
  }
  let now = handle.props.now
  let busy: PowerAction | null = null
  let confirmDelete = false
  let renameOpen = false
  let forkOpen = false
  let templateOpen = false
  let tabList: HTMLElement | null = null

  handle.queueTask(() => {
    revealSelectedTab(tabList)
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
    handle.queueTask(() => revealSelectedTab(tabList))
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
                {sizeSummary(sandbox)} on{' '}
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
              class="btn"
              disabled={!canFork(sandbox)}
              title="Save this sandbox as a template new sandboxes can start from"
              mix={on('click', () => {
                templateOpen = true
                handle.update()
              })}
            >
              <Icon name="template" size={14} />
              Save as template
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

        <div
          class="tabs"
          role="tablist"
          aria-label="Sandbox views"
          mix={[ref((node) => (tabList = node)), on('keydown', (event) => void moveRovingFocus(event, '[role="tab"]'))]}
        >
          {tabs.map((item) => (
            <button
              key={item.key}
              type="button"
              role="tab"
              class="tab"
              id={`sandbox-tab-${item.key}`}
              aria-controls={`sandbox-panel-${item.key}`}
              aria-selected={tab === item.key ? 'true' : 'false'}
              tabIndex={tab === item.key ? 0 : -1}
              mix={on('click', () => selectTab(item.key))}
            >
              <Icon name={item.icon} size={15} />
              {item.label}
              {item.key === 'ports' && (sandbox.ports?.length ?? 0) > 0 && <span class="badge">{sandbox.ports?.length}</span>}
            </button>
          ))}
        </div>

        {tab === 'overview' && (
          <div role="tabpanel" id="sandbox-panel-overview" aria-labelledby="sandbox-tab-overview">
            <Overview
              sandbox={sandbox}
              admin={handle.props.admin ?? true}
              now={now}
              onSandbox={(next) => {
                sandbox = next
                handle.update()
              }}
            />
          </div>
        )}
        {visited.has('terminal') && (
          <div role="tabpanel" id="sandbox-panel-terminal" aria-labelledby="sandbox-tab-terminal" hidden={tab !== 'terminal'}>
            <ConsolePane kind="terminal" active={tab === 'terminal'} sandbox={sandbox} onStart={() => power('start')} />
          </div>
        )}
        {visited.has('desktop') && (
          <div role="tabpanel" id="sandbox-panel-desktop" aria-labelledby="sandbox-tab-desktop" hidden={tab !== 'desktop'}>
            <ConsolePane kind="desktop" active={tab === 'desktop'} sandbox={sandbox} onStart={() => power('start')} />
          </div>
        )}
        {tab === 'ports' && (
          <div role="tabpanel" id="sandbox-panel-ports" aria-labelledby="sandbox-tab-ports">
            <Ports
              sandbox={sandbox}
              onChange={(ports) => {
                sandbox = { ...sandbox, ports }
                handle.update()
              }}
            />
          </div>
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
        <SaveTemplateDialog
          open={templateOpen}
          sandbox={sandbox}
          onClose={() => {
            templateOpen = false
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

const sandboxTools: { id: string; name: string; icon: IconName; description: string }[] = [
  {
    id: 'browser',
    name: 'Browser',
    icon: 'globe',
    description: 'Playwright drives the Chrome window on the desktop. agent-browser and playwright-cli add WebKit and Firefox, for Safari and Firefox bugs.',
  },
  {
    id: 'devtools',
    name: 'Chrome DevTools',
    icon: 'wrench',
    description: 'Console with stack traces, network requests, performance traces, Lighthouse audits and device emulation on the same Chrome.',
  },
  {
    id: 'android',
    name: 'Android',
    icon: 'phone',
    description: 'An Android 14 phone inside the sandbox, started on demand and mirrored on the desktop. Claude drives it with agent-device.',
  },
  {
    id: 'desktop',
    name: 'Desktop',
    icon: 'monitor',
    description: 'Sees the whole screen and uses the mouse and keyboard, so Claude can operate any app, not only the browser.',
  },
]

function ToolsCard(handle: Handle<{ sandbox: Sandbox; onSandbox: (sandbox: Sandbox) => void }>) {
  let busy = new Set<string>()
  let error: string | null = null

  async function setTool(id: string, name: string, enabled: boolean) {
    busy.add(id)
    error = null
    handle.update()
    try {
      let updated = await api<Sandbox>(`/api/v1/sandboxes/${handle.props.sandbox.id}`, { method: 'PATCH', body: { tools: { [id]: enabled } } })
      handle.props.onSandbox(updated)
      toast.success(`${name} turned ${enabled ? 'on' : 'off'}`, 'New Claude Code sessions in this sandbox pick it up.')
    } catch (caught) {
      error = errorMessage(caught)
    }
    busy.delete(id)
    handle.update()
  }

  return () => {
    let tools = handle.props.sandbox.tools ?? {}
    return (
      <section class="card" aria-labelledby="sandbox-tools-title">
        <div class="card-header">
          <h2 class="card-title" id="sandbox-tools-title">
            Tools
          </h2>
          <span class="muted small">What Claude Code gets in this sandbox</span>
        </div>
        <div class="card-body stack">
          {sandboxTools.map((tool) => {
            let enabled = tools[tool.id] ?? true
            return (
              <div class="tool-row" key={tool.id}>
                <div class="integration-logo">
                  <Icon name={tool.icon} size={18} />
                </div>
                <div class="spacer">
                  <div class="tool-name">{tool.name}</div>
                  <p class="muted small">{tool.description}</p>
                </div>
                {busy.has(tool.id) && <Spinner />}
                <Switch checked={enabled} label={tool.name} disabled={busy.has(tool.id)} onChange={(next) => setTool(tool.id, tool.name, next)} />
              </div>
            )
          })}
          <ErrorText message={error} />
        </div>
      </section>
    )
  }
}

const usageRangeKey = 'bat.usageRange'

function readUsageRange(): UsageRangeKey {
  try {
    let stored = localStorage.getItem(usageRangeKey)
    let match = usageRanges.find((range) => range.key === stored)
    if (match) return match.key
  } catch {}
  return usageRanges[0].key
}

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
  let usage: UsageSample[] = []
  let usageRange: UsageRangeKey = readUsageRange()

  function chooseUsageRange(range: UsageRangeKey) {
    usageRange = range
    try {
      localStorage.setItem(usageRangeKey, range)
    } catch {}
    handle.update()
  }

  function startPolling() {
    polling?.abort()
    polling = new AbortController()
    usage = []
    let signal = polling.signal
    let poll = async () => {
      while (!signal.aborted) {
        try {
          let from = usage.length ? usage[usage.length - 1].t : 0
          stats = await api<SandboxStats>(`/api/v1/sandboxes/${handle.props.sandbox.id}/stats?usageFrom=${from}`, { signal })
          usage = mergeUsage(usage, stats.usage ?? [], Date.now() / 1000)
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
    let showUsageCharts = stats?.cpu !== undefined && usage.length > 0
    let usageTo = usage.length ? usage[usage.length - 1].t : 0
    let usageWindow = { from: usageTo - (usageRanges.find((range) => range.key === usageRange) ?? usageRanges[0]).seconds, to: usageTo }
    let repos = sandbox.repos ?? []
    let name = sandbox.name

    return (
      <div class="stack">
        <div class="stat-tiles">
          <StatTile label="vCPUs">
            {sandbox.cpus}
            {stats && <span>load {stats.load1.toFixed(2)}</span>}
          </StatTile>
          <StatTile label="Memory">{formatMemory(sandbox.memoryMB)}</StatTile>
          <StatTile label="Disk">
            {sandbox.diskGB}
            <span>GB</span>
          </StatTile>
          <StatTile label="Uptime">{stats ? formatDuration(stats.uptime) : running ? (since(sandbox.startedAt, now) ?? '—') : '—'}</StatTile>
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
                Usage
              </h2>
              {running && !stats && !statsError && <Spinner />}
              {showUsageCharts && (
                <div class="usage-ranges" role="radiogroup" aria-label="Usage history range">
                  {usageRanges.map((range) => (
                    <button
                      type="button"
                      role="radio"
                      class="usage-range"
                      aria-checked={range.key === usageRange ? 'true' : 'false'}
                      mix={on('click', () => chooseUsageRange(range.key))}
                    >
                      {range.label}
                    </button>
                  ))}
                </div>
              )}
            </div>
            <div class="card-body stack">
              {!running ? (
                <p class="muted">Usage is shown while the sandbox is running.</p>
              ) : statsError && !stats ? (
                <ErrorText message={`Stats unavailable: ${statsError}`} />
              ) : stats ? (
                <>
                  {showUsageCharts && stats.cpu !== undefined ? (
                    <>
                      <UsageChart
                        label="CPU"
                        icon="cpu"
                        points={usage.map((sample) => ({ t: sample.t, v: sample.cpu }))}
                        from={usageWindow.from}
                        to={usageWindow.to}
                        max={100}
                        format={(value) => `${Math.round(value)}%`}
                        display={
                          <>
                            {Math.round(stats.cpu)}% <span>of {sandbox.cpus} vCPU</span>
                          </>
                        }
                      />
                      <UsageChart
                        label="Memory"
                        icon="memory"
                        points={usage.map((sample) => ({ t: sample.t, v: sample.memUsedMB }))}
                        from={usageWindow.from}
                        to={usageWindow.to}
                        max={stats.memTotalMB}
                        format={formatMemory}
                        display={
                          <>
                            {formatMemory(stats.memUsedMB)} <span>/ {formatMemory(stats.memTotalMB)}</span>
                          </>
                        }
                      />
                    </>
                  ) : (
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
                  )}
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
                  {!showUsageCharts && (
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
                  )}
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

        {sandbox.template && <TemplateOrigin sandbox={sandbox} />}

        <ToolsCard sandbox={sandbox} onSandbox={handle.props.onSandbox} />

        <ToggleCard icon="key" title="Admin sandbox" enabled={sandbox.admin} busy={adminBusy} error={adminError} onChange={(admin) => setAdmin(admin)}>
          Gives this sandbox full access to its owner’s account instead of only the sandboxes it created. Claude Code inside can sign in to the
          dashboard as that person, change their settings and manage all of their sandboxes. Only turn this on for a sandbox you trust.
        </ToggleCard>

        <div class="overview-sessions">
          <SandboxSessions sandboxId={sandbox.id} sandboxName={sandbox.name} running={running} now={now} />
        </div>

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

type Session = {
  reconnect(): void
  restart?(): void
  focus(): void
  dispose(): void
  fit?(): void
  pressKey?(key: ExtraKey): void
  toggleCtrl?(): void
  paste?(text: string): void
  fontSize?(): number
  setFontSize?(size: number): void
  hideKeyboard?(): void
  keyboardShown?(): boolean
  jumpToLatest?(): void
}

type ConsoleKey = ExtraKey | 'ctrl' | 'paste' | 'keyboard'

const extraKeys: { key: ConsoleKey; label: string; title: string; repeat?: boolean; icon?: IconName }[] = [
  { key: 'keyboard', label: 'Keyboard', title: 'Show or hide the keyboard', icon: 'keyboard' },
  { key: 'escape', label: 'Esc', title: 'Escape' },
  { key: 'tab', label: 'Tab', title: 'Tab' },
  { key: 'ctrl', label: 'Ctrl', title: 'Hold Ctrl for the next key' },
  { key: 'interrupt', label: '^C', title: 'Ctrl-C, stop the running command' },
  { key: 'left', label: '←', title: 'Left', repeat: true },
  { key: 'up', label: '↑', title: 'Up', repeat: true },
  { key: 'down', label: '↓', title: 'Down', repeat: true },
  { key: 'right', label: '→', title: 'Right', repeat: true },
  { key: 'paste', label: 'Paste', title: 'Paste from the clipboard' },
  { key: 'pipe', label: '|', title: 'Pipe' },
  { key: 'tilde', label: '~', title: 'Tilde' },
  { key: 'slash', label: '/', title: 'Slash' },
  { key: 'dash', label: '-', title: 'Dash' },
  { key: 'backtick', label: '`', title: 'Backtick' },
  { key: 'backslash', label: '\\', title: 'Backslash' },
]

const keyRepeatDelay = 400
const keyRepeatInterval = 70

function isPhone() {
  return window.matchMedia('(pointer: coarse) and (max-width: 900px)').matches
}

function canUseFullscreen(element: HTMLElement | null) {
  return Boolean(element && document.fullscreenEnabled && typeof element.requestFullscreen === 'function')
}

function ConsolePane(handle: Handle<{ kind: 'terminal' | 'desktop'; active: boolean; sandbox: Sandbox; onStart: () => void }>) {
  let state: ConsoleState = { kind: 'connecting' }
  let session: Session | null = null
  let container: HTMLElement | null = null
  let frame: HTMLElement | null = null
  let fullscreen = false
  let maximized = false
  let ctrl = false
  let wasRunning = false
  let wasActive = false
  let opening = false
  let confirmingNewShell = false
  let pastingByHand = false
  let readingText = false
  let scrolledBack = false
  let phone = typeof window !== 'undefined' && isPhone()
  let repeatTimer = 0
  let hintId = `console-hint-${handle.id}`

  function leaveOnShiftEscape(event: KeyboardEvent) {
    if (event.key !== 'Escape' || !event.shiftKey || event.ctrlKey || event.altKey || event.metaKey) return
    event.preventDefault()
    event.stopPropagation()
    if (fullscreen || maximized) {
      collapse()
      handle.queueTask(() => frame && focusOutOf(frame))
      return
    }
    if (frame) focusOutOf(frame)
  }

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
        if (stillWanted())
          session = openTerminal(target, handle.props.sandbox.id, {
            onState,
            onCtrl: (armed) => {
              ctrl = armed
              handle.update()
            },
            onScrolledBack: (back) => {
              scrolledBack = back
              handle.update()
            },
            onLongPress: () => {
              readingText = true
              handle.update()
            },
            describedBy: hintId,
            touch: phone,
          })
      } else {
        let { openDesktop } = await import('./desktop-session.ts')
        if (stillWanted()) session = openDesktop(target, handle.props.sandbox.id, onState, hintId)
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

  function trackKeyboard() {
    let viewport = window.visualViewport
    if (!frame) return
    let covered = viewport ? Math.max(0, window.innerHeight - viewport.height - viewport.offsetTop) : 0
    frame.style.setProperty('--keyboard-inset', `${Math.round(covered)}px`)
    frame.style.setProperty('--viewport-top', `${Math.round(viewport?.offsetTop ?? 0)}px`)
    frame.style.setProperty('--viewport-height', `${Math.round(viewport?.height ?? window.innerHeight)}px`)
    frame.toggleAttribute('data-keyboard', covered > 80 || (viewport !== undefined && viewport !== null && viewport.height < window.screen.height * 0.6))
  }

  async function expand() {
    if (!phone && canUseFullscreen(frame)) {
      try {
        await frame!.requestFullscreen()
        session?.focus()
        return
      } catch {}
    }
    maximized = true
    document.documentElement.dataset.consoleMaximized = ''
    handle.update()
    handle.queueTask(() => {
      trackKeyboard()
      session?.fit?.()
      session?.focus()
    })
  }

  function collapse() {
    if (document.fullscreenElement) document.exitFullscreen()
    if (!maximized) return
    if (phone) session?.hideKeyboard?.()
    maximized = false
    delete document.documentElement.dataset.consoleMaximized
    handle.update()
  }

  async function pasteFromClipboard() {
    let text: string
    try {
      text = await navigator.clipboard.readText()
    } catch {
      pastingByHand = true
      handle.update()
      return
    }
    if (text) session?.paste?.(text)
    else toast.error('The clipboard is empty', 'Copy some text first, then tap Paste.')
  }

  function pressExtraKey(key: ConsoleKey) {
    navigator.vibrate?.(8)
    if (key === 'paste') pasteFromClipboard()
    else if (key === 'keyboard') {
      if (session?.keyboardShown?.()) session.hideKeyboard?.()
      else session?.focus()
    } else if (key === 'ctrl') session?.toggleCtrl?.()
    else session?.pressKey?.(key)
  }

  function stopRepeat() {
    clearTimeout(repeatTimer)
    repeatTimer = 0
  }

  function startRepeat(key: ConsoleKey) {
    stopRepeat()
    pressExtraKey(key)
    let tick = () => {
      session?.pressKey?.(key as ExtraKey)
      repeatTimer = window.setTimeout(tick, keyRepeatInterval)
    }
    repeatTimer = window.setTimeout(tick, keyRepeatDelay)
  }

  function changeFontSize(step: number) {
    let current = session?.fontSize?.()
    if (current) session?.setFontSize?.(current + step)
  }

  handle.signal.addEventListener('abort', () => {
    stopRepeat()
    delete document.documentElement.dataset.consoleMaximized
  })

  handle.queueTask(() => {
    phone = isPhone()
    document.addEventListener(
      'fullscreenchange',
      () => {
        fullscreen = document.fullscreenElement === frame
        handle.update()
        handle.queueTask(trackKeyboard)
      },
      { signal: handle.signal },
    )
    window.visualViewport?.addEventListener('resize', trackKeyboard, { signal: handle.signal })
    window.visualViewport?.addEventListener('scroll', trackKeyboard, { signal: handle.signal })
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
    if (handle.props.active && !wasActive)
      handle.queueTask(() => {
        if (phone && kind === 'terminal' && handle.props.sandbox.state === 'running') expand()
        else session?.focus()
      })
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
          {kind === 'terminal' && <span class="hint hide-sm">Shell as the sandbox user in /home/user. It keeps running while you are away.</span>}
          <span class="spacer" />
          <button
            type="button"
            class="btn btn-sm console-action"
            disabled={!running}
            aria-label="Reconnect"
            title="Reconnect"
            mix={on('click', () => session?.reconnect() ?? open())}
          >
            <Icon name="restart" size={13} />
            <span class="console-action-label">Reconnect</span>
          </button>
          {kind === 'terminal' && (
            <button
              type="button"
              class="btn btn-sm console-action"
              disabled={!running}
              aria-label="Select text"
              title="Show the shell's output as plain text to select and copy"
              mix={on('click', () => {
                readingText = true
                handle.update()
              })}
            >
              <Icon name="copy" size={13} />
              <span class="console-action-label">Select text</span>
            </button>
          )}
          {kind === 'terminal' && (
            <button
              type="button"
              class="btn btn-sm console-action"
              disabled={!running}
              aria-label="New shell"
              title="End this shell and everything running in it, and start a new one"
              mix={on('click', () => {
                collapse()
                confirmingNewShell = true
                handle.update()
              })}
            >
              <Icon name="plus" size={13} />
              <span class="console-action-label">New shell</span>
            </button>
          )}
          <button
            type="button"
            class="btn btn-sm console-action"
            disabled={!running}
            aria-label="Fullscreen"
            title="Fullscreen"
            mix={on('click', () => (fullscreen || maximized ? collapse() : expand()))}
          >
            <Icon name="maximize" size={13} />
            <span class="console-action-label">Fullscreen</span>
          </button>
        </div>
        <div
          class={['console', fullscreen && 'fullscreen', maximized && 'maximized'].filter(Boolean).join(' ')}
          mix={ref((node) => (frame = node))}
        >
          {maximized && (
            <div class="console-bar">
              <button type="button" class="console-bar-btn" aria-label="Close full screen" title="Close full screen" mix={on('click', collapse)}>
                <Icon name="minimize" size={16} />
              </button>
              <span class={state.kind === 'connected' ? 'console-bar-dot live' : 'console-bar-dot'} aria-hidden="true" />
              <span class="console-bar-title" title={`${sandbox.name} · ${statusText}`}>
                {sandbox.name}
              </span>
              <span class="spacer" />
              {kind === 'terminal' && (
                <>
                  <button
                    type="button"
                    class="console-bar-btn text-size smaller"
                    aria-label="Smaller text"
                    title="Smaller text"
                    mix={[on('pointerdown', (event) => event.preventDefault()), on('click', () => changeFontSize(-1))]}
                  >
                    A
                  </button>
                  <button
                    type="button"
                    class="console-bar-btn text-size"
                    aria-label="Larger text"
                    title="Larger text"
                    mix={[on('pointerdown', (event) => event.preventDefault()), on('click', () => changeFontSize(1))]}
                  >
                    A
                  </button>
                  <button
                    type="button"
                    class="console-bar-btn"
                    aria-label="Select text"
                    title="Select text"
                    mix={on('click', () => {
                      readingText = true
                      handle.update()
                    })}
                  >
                    <Icon name="copy" size={16} />
                  </button>
                </>
              )}
              <button
                type="button"
                class="console-bar-btn"
                aria-label="Reconnect"
                title="Reconnect"
                mix={on('click', () => session?.reconnect() ?? open())}
              >
                <Icon name="restart" size={16} />
              </button>
              {kind === 'terminal' && (
                <button
                  type="button"
                  class="console-bar-btn"
                  aria-label="New shell"
                  title="New shell"
                  mix={on('click', () => {
                    confirmingNewShell = true
                    handle.update()
                  })}
                >
                  <Icon name="plus" size={16} />
                </button>
              )}
            </div>
          )}
          <div class="console-body">
            <div
              class={kind === 'desktop' ? 'console-screen vnc' : 'console-screen'}
              mix={[
                ref((node) => {
                  container = node
                  if (handle.props.sandbox.state === 'running') open()
                }),
                on('keydown', (event) => leaveOnShiftEscape(event), true),
              ]}
            />
            {kind === 'terminal' && running && state.kind === 'connected' && scrolledBack && (
              <button
                type="button"
                class="console-latest"
                mix={[on('pointerdown', (event) => event.preventDefault()), on('click', () => session?.jumpToLatest?.())]}
              >
                ↓ Latest
              </button>
            )}
            {phone && kind === 'terminal' && running && state.kind === 'connected' && !maximized && (
              <button type="button" class="console-open" mix={on('click', () => expand())}>
                <span class="console-open-pill">
                  <Icon name="maximize" size={13} />
                  Tap to open the terminal
                </span>
              </button>
            )}
          </div>
          {kind === 'terminal' && running && state.kind === 'connected' && (!phone || maximized) && (
            <div class="console-keys" role="toolbar" aria-label="Extra keys">
              {extraKeys.map((item) => (
                <button
                  key={item.key}
                  type="button"
                  class={item.icon ? 'console-key icon-key' : 'console-key'}
                  title={item.title}
                  aria-label={item.icon ? item.label : undefined}
                  aria-pressed={item.key === 'ctrl' ? (ctrl ? 'true' : 'false') : undefined}
                  mix={[
                    on('pointerdown', (event) => {
                      event.preventDefault()
                      if (item.repeat) startRepeat(item.key)
                    }),
                    on('pointerup', stopRepeat),
                    on('pointercancel', stopRepeat),
                    on('pointerleave', stopRepeat),
                    on('click', (event) => {
                      if (!item.repeat || event.detail === 0) pressExtraKey(item.key)
                    }),
                  ]}
                >
                  {item.icon ? <Icon name={item.icon} size={16} /> : item.label}
                </button>
              ))}
            </div>
          )}
          {fullscreen && (
            <button
              type="button"
              class="console-exit"
              aria-label="Exit fullscreen"
              title="Exit fullscreen"
              mix={[on('pointerdown', (event) => event.preventDefault()), on('click', collapse)]}
            >
              <Icon name="minimize" size={14} />
              <span>Exit</span>
            </button>
          )}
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
        {running && (
          <p class="hint console-hint" id={hintId}>
            <kbd>Shift</kbd>+<kbd>Esc</kbd> to leave the {label.toLowerCase()}
          </p>
        )}
        {kind === 'terminal' && (
          <TerminalTextDialog
            open={readingText}
            sandboxId={sandbox.id}
            onClose={() => {
              readingText = false
              handle.update()
            }}
          />
        )}
        {kind === 'terminal' && (
          <PasteDialog
            open={pastingByHand}
            onClose={() => {
              pastingByHand = false
              handle.update()
              session?.focus()
            }}
            onPaste={(text) => {
              pastingByHand = false
              handle.update()
              session?.paste?.(text)
            }}
          />
        )}
        {kind === 'terminal' && (
          <ConfirmDialog
            open={confirmingNewShell}
            title="Start a new shell?"
            body="This ends the current shell and everything still running in it, such as dev servers or long commands, then opens a fresh one."
            confirmLabel="End shell"
            onClose={() => {
              confirmingNewShell = false
              handle.update()
            }}
            onConfirm={() => {
              confirmingNewShell = false
              handle.update()
              if (session?.restart) session.restart()
              else open()
            }}
          />
        )}
      </div>
    )
  }
}

function TerminalTextDialog(handle: Handle<{ open: boolean; sandboxId: string; onClose: () => void }>) {
  let text: string | null = null
  let error: string | null = null
  let wasOpen = false
  let pre: HTMLElement | null = null

  async function load() {
    text = null
    error = null
    handle.update()
    try {
      let result = await api<{ text: string }>(`/api/v1/sandboxes/${encodeURIComponent(handle.props.sandboxId)}/terminal/text`, { signal: handle.signal })
      text = result?.text ?? ''
    } catch (caught) {
      error = errorMessage(caught)
    }
    handle.update()
    handle.queueTask(() => pre?.scrollTo({ top: pre.scrollHeight }))
  }

  async function copyAll() {
    if (!text) return
    try {
      await navigator.clipboard.writeText(text)
      toast.success('Copied the terminal text')
    } catch {
      toast.error('Could not copy', 'Select the text and copy it from the menu instead.')
    }
  }

  return () => {
    let { open, onClose } = handle.props
    if (open && !wasOpen) handle.queueTask(load)
    wasOpen = open
    return (
      <Dialog
        open={open}
        onClose={onClose}
        wide
        icon="copy"
        title="Terminal text"
        description="The shell's recent output as plain text. Select any part of it, or copy it all."
        footer={
          <>
            <button type="button" class="btn btn-ghost" mix={on('click', onClose)}>
              Close
            </button>
            <button type="button" class="btn btn-primary" disabled={!text} mix={on('click', copyAll)}>
              <Icon name="copy" size={14} />
              Copy all
            </button>
          </>
        }
      >
        {error ? (
          <ErrorText message={error} />
        ) : text === null ? (
          <div class="terminal-text loading">
            <Spinner />
          </div>
        ) : (
          <pre class="terminal-text" tabIndex={0} mix={ref((node) => (pre = node))}>
            {text || 'The terminal is empty.'}
          </pre>
        )}
      </Dialog>
    )
  }
}

function PasteDialog(handle: Handle<{ open: boolean; onClose: () => void; onPaste: (text: string) => void }>) {
  let text = ''
  let wasOpen = false
  let formId = `paste-${handle.id}`

  return () => {
    let { open, onClose, onPaste } = handle.props
    if (open && !wasOpen) text = ''
    wasOpen = open
    return (
      <Dialog
        open={open}
        onClose={onClose}
        icon="clipboard"
        title="Paste into the terminal"
        description="This browser does not let the page read your clipboard. Long-press the box, choose Paste, then send it."
        footer={
          <>
            <button type="button" class="btn btn-ghost" mix={on('click', onClose)}>
              Cancel
            </button>
            <button type="submit" form={formId} class="btn btn-primary" disabled={!text}>
              Send to terminal
            </button>
          </>
        }
      >
        <form
          id={formId}
          mix={on('submit', (event) => {
            event.preventDefault()
            if (text) onPaste(text)
          })}
        >
          <textarea
            class="input textarea mono"
            aria-label="Text to paste"
            rows={5}
            autofocus={prefersAutofocus()}
            autocomplete="off"
            autocapitalize="off"
            spellcheck={false}
            value={text}
            mix={on('input', (event) => {
              text = event.currentTarget.value
              handle.update()
            })}
          />
        </form>
      </Dialog>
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
            <input class="input mono" name="name" placeholder={`${sandbox.name}-fork`} autocomplete="off" autocapitalize="off" spellcheck={false} autofocus={prefersAutofocus()} pattern={namePattern} />
            <span class="hint">Optional. Lowercase letters, digits and dashes, up to 40 characters.</span>
          </label>
          <ErrorText message={error} />
        </form>
      </Dialog>
    )
  }
}

const setupLabels: Record<SetupState, string> = {
  pending: 'Waiting for first boot',
  running: 'Running',
  done: 'Done',
  failed: 'Failed',
}

const setupTones: Record<SetupState, string> = {
  pending: 'pending',
  running: 'starting',
  done: 'success',
  failed: 'error',
}

function SetupStatus(handle: Handle<{ setup: SandboxSetup }>) {
  return () => {
    let { setup } = handle.props
    return (
      <span class={`pill tone-${setupTones[setup.state]}`} data-transitional={setup.state === 'pending' || setup.state === 'running' ? '' : undefined}>
        <span class="dot" />
        {setupLabels[setup.state] ?? setup.state}
      </span>
    )
  }
}

function TemplateOrigin(handle: Handle<{ sandbox: Sandbox }>) {
  return () => {
    let { sandbox } = handle.props
    let setup = sandbox.setup
    let log = logTail(setup?.log, 80)
    let titleId = `template-origin-${handle.id}`
    return (
      <section class="card" aria-labelledby={titleId}>
        <div class="card-header">
          <h2 class="card-title" id={titleId}>
            <Icon name="template" size={15} />
            <span>
              From template{' '}
              <a class="link mono" href="/templates">
                {sandbox.template}
              </a>{' '}
              <span class="muted">{versionLabel(sandbox.templateVersion)}</span>
            </span>
          </h2>
          {setup && <SetupStatus setup={setup} />}
        </div>
        <div class="card-body stack">
          {setup ? (
            <>
              <div class="field">
                <span class="label">Setup command</span>
                <pre class="trigger-prompt-text">{setup.command}</pre>
                <span class="hint">
                  Runs once as user <code>user</code> in the home folder after the first boot.
                </span>
              </div>
              {log && setup.state === 'failed' && (
                <div class="field">
                  <span class="label">Output</span>
                  <pre class="trigger-prompt-text setup-log">{log}</pre>
                </div>
              )}
              {log && setup.state !== 'failed' && (
                <details class="setup-details">
                  <summary>Show output</summary>
                  <pre class="trigger-prompt-text setup-log">{log}</pre>
                </details>
              )}
            </>
          ) : (
            <p class="muted">The template has no setup command, so this sandbox started exactly as the template was saved.</p>
          )}
        </div>
      </section>
    )
  }
}

function SaveTemplateDialog(handle: Handle<{ open: boolean; sandbox: Sandbox; onClose: () => void }>) {
  let name = ''
  let setup = ''
  let setupEdited = false
  let templates: Template[] = []
  let error: string | null = null
  let pending = false
  let wasOpen = false
  let formId = `save-template-${handle.id}`

  function existing() {
    return templates.find((template) => template.name === name.trim())
  }

  function prefillSetup() {
    if (setupEdited) return
    setup = existing()?.setup ?? ''
  }

  async function loadTemplates() {
    try {
      templates = (await api<Template[]>('/api/v1/templates', { signal: handle.signal })) ?? []
      prefillSetup()
      handle.update()
    } catch {}
  }

  function close() {
    if (!pending) handle.props.onClose()
  }

  async function submit() {
    let { sandbox } = handle.props
    error = null
    pending = true
    handle.update()
    try {
      let saved = await api<Template>('/api/v1/templates', { method: 'POST', body: { name: name.trim(), sandbox: sandbox.id, setup: setup.trim() } })
      toast.success(
        `Saving ${saved.name} ${versionLabel(saved.version + 1)}`,
        `Copying the disk of ${sandbox.name}. The template is ready in a minute or two.`,
        { href: '/templates', label: 'View templates' },
      )
      pending = false
      handle.props.onClose()
      return
    } catch (caught) {
      error = errorMessage(caught)
    }
    pending = false
    handle.update()
  }

  return () => {
    let { open, sandbox } = handle.props
    if (open && !wasOpen) {
      error = null
      name = sandbox.template ?? sandbox.name
      setup = ''
      setupEdited = false
      handle.queueTask(loadTemplates)
    }
    wasOpen = open
    let current = existing()
    return (
      <Dialog
        open={open}
        onClose={close}
        wide
        icon="template"
        title={`Save ${sandbox.name} as a template`}
        description="New sandboxes and trigger runs can start from a frozen copy of this disk, with your repositories, packages and logins already in place."
        footer={
          <>
            <button type="button" class="btn btn-ghost" disabled={pending} mix={on('click', close)}>
              Cancel
            </button>
            <button type="submit" form={formId} class="btn btn-primary" disabled={pending}>
              {pending ? <Spinner /> : <Icon name="template" size={14} />}
              {current && current.version > 0 ? `Save as ${versionLabel(current.version + 1)}` : 'Save template'}
            </button>
          </>
        }
      >
        <form
          id={formId}
          class="stack"
          mix={on('submit', (event) => {
            event.preventDefault()
            submit()
          })}
        >
          <label class="field">
            <span class="label">Template name</span>
            <input
              class="input mono"
              name="name"
              value={name}
              required
              autofocus={prefersAutofocus()}
              autocomplete="off"
              autocapitalize="off"
              spellcheck={false}
              pattern={namePattern}
              title="Lowercase letters, digits and dashes, with at least one letter"
              mix={on('input', (event) => {
                name = event.currentTarget.value.toLowerCase()
                prefillSetup()
                handle.update()
              })}
            />
            <span class="hint">
              {current && current.version > 0
                ? `${current.name} exists at ${versionLabel(current.version)}. Saving makes ${versionLabel(current.version + 1)}; sandboxes made from older versions are unaffected.`
                : 'Saving under an existing template name creates a new version. Sandboxes made from older versions are unaffected.'}
            </span>
          </label>
          <label class="field">
            <span class="label">
              Setup command <span class="faint">(optional)</span>
            </span>
            <textarea
              class="textarea mono"
              name="setup"
              rows={3}
              value={setup}
              placeholder="cd ~/app && git pull && npm ci"
              mix={on('input', (event) => {
                setup = event.currentTarget.value
                setupEdited = true
                handle.update()
              })}
            />
            <span class="hint">Runs once as user <code>user</code> after each new sandbox’s first boot, to bring the copy up to date.</span>
          </label>
          <div class="callout">
            <Icon name="info" />
            <span>
              {sandbox.state === 'running'
                ? `${sandbox.name} is paused for a moment while its disk is copied, then keeps running.`
                : 'The disk is copied in the background; the template is ready when the copy finishes.'}
            </span>
          </div>
          <ErrorText message={error} />
          <div class="field">
            <span class="label faint">Or from your terminal</span>
            <CodeBlock code={saveTemplateCommand(sandbox.name, name, setup)} wrap />
          </div>
        </form>
      </Dialog>
    )
  }
}
