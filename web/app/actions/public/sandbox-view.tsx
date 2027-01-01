import { clientEntry, navigate, on, ref, updateUrl } from 'remix/component'
import type { Handle } from 'remix/component'

import { ApiError, api, errorLink, errorMessage, failureMessage, type ServerLink } from './api.ts'
import { formatCopied, formatDate, formatDisk, formatDuration, forkNameFor, formatMemory, since, sizeSummary } from './format.ts'
import { Icon, type IconName } from './icons.tsx'
import { subscribe } from './live.ts'
import { ConsolePane, prefetchConsole } from './console-pane.tsx'
import { Memories } from './memory-panel.tsx'
import { Ports } from './ports-panel.tsx'
import { SandboxSessions } from './session-parts.tsx'
import { canStart, canStop, deleteSandbox, leaveWhileDeleting, powerSandbox, reachable, sandboxHref, settledSandbox, type PowerAction } from './sandbox-actions.ts'
import { defaultGroup, forkRoomProblem } from './capacity.ts'
import { MoveDialog, canMove } from './move-dialog.tsx'
import { logTail, saveTemplateCommand, versionLabel } from './templates.ts'
import { replaceInTitle } from './page-title.ts'
import { toast } from './toast.ts'
import { ShareDialog } from './share-dialog.tsx'
import type { ClaudeSession, Sandbox, SandboxSetup, SandboxStats, SetupState, Template, UsageSample, Worker } from './types.ts'
import { UsageChart } from './usage-chart.tsx'
import { mergeUsage, usageRanges, type UsageRangeKey } from './usage-data.ts'
import { every, pollWhileVisible } from './poll.ts'
import { autoStopOptions, autoStopSummary, defaultAutoStopLabel, deletionNotice, idleNote } from './auto-stop.ts'
import {
  CodeBlock,
  ConfirmDialog,
  Dialog,
  ErrorText,
  InstallCli,
  nameInPlace,
  Meter,
  RenameDialog,
  Spinner,
  Switch,
  SandboxStatusPill,
  ToggleCard,
  moveRovingFocus,
  namePattern,
  invalidNameShownInline,
  prefersAutofocus,
  revealSelectedTab,
} from './ui.tsx'

type Tab = 'overview' | 'terminal' | 'desktop' | 'ports' | 'memory'

const tabs: { key: Tab; label: string; icon: IconName }[] = [
  { key: 'overview', label: 'Overview', icon: 'overview' },
  { key: 'terminal', label: 'Terminal', icon: 'terminal' },
  { key: 'desktop', label: 'Desktop', icon: 'monitor' },
  { key: 'ports', label: 'Ports', icon: 'link' },
  { key: 'memory', label: 'Memory', icon: 'bot' },
]

function offlineHost(sandbox: Sandbox, admin: boolean) {
  return admin && sandbox.nodeName ? sandbox.nodeName : 'The machine this sandbox runs on'
}

export const SandboxView = clientEntry(import.meta.url, function SandboxView(handle: Handle<{ sandbox: Sandbox; tab: Tab; now: number; zone: string; admin?: boolean; sessions?: ClaudeSession[] | null; tcpHost?: string }>) {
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
    confirmPower = null
    renameOpen = false
    forkOpen = false
    templateOpen = false
  }
  let now = handle.props.now
  let busy: PowerAction | null = null
  let confirmDelete = false
  let deletingHere = false
  let confirmPower: 'stop' | 'restart' | null = null
  let renameOpen = false
  let forkOpen = false
  let templateOpen = false
  let shareOpen = false
  let confirmLeave = false
  let tabList: HTMLElement | null = null

  handle.queueTask(() => {
    revealSelectedTab(tabList)
    if (sandbox.state === 'running')
      whenIdle(() => {
        if (sandbox.access !== 'view') prefetchConsole('terminal')
        prefetchConsole('desktop')
      }, handle.signal)
    now = Date.now()
    every(15_000, handle.signal, () => {
      now = Date.now()
      handle.update()
    })
    subscribe((event) => {
      if (event.type === 'sandbox' && event.sandbox.id === sandbox.id) {
        followRename(event.sandbox)
        sandbox = event.sandbox
        now = Date.now()
        handle.update()
      } else if (event.type === 'sandbox.deleted' && event.deleted === sandbox.id) {
        leaveDeleted()
      } else if (event.type === 'sandbox.revoked' && event.deleted === sandbox.id && sandbox.access) {
        toast.info(`You no longer have access to ${sandbox.name}`)
        navigate('/sandboxes')
      } else if (event.type === 'resync') {
        api<Sandbox>(`/api/v1/sandboxes/${sandbox.id}`)
          .then((fresh) => {
            followRename(fresh)
            sandbox = fresh
            now = Date.now()
            handle.update()
          })
          .catch((error) => {
            if (error instanceof ApiError && error.status === 404) leaveDeleted()
          })
      }
    }, handle.signal)
    handle.update()
  })

  function visibleTabs() {
    if (sandbox.access === 'view') return tabs.filter((item) => item.key === 'overview' || item.key === 'desktop')
    return tabs
  }

  function leaveDeleted() {
    if (deletingHere) return
    toast.info(`${sandbox.name} was deleted`)
    navigate('/sandboxes')
  }

  function followRename(next: Sandbox) {
    if (next.name === sandbox.name) return
    let shownPath = sandboxHref(sandbox)
    replaceInTitle(sandbox.name, next.name)
    let apply = () => {
      if (location.pathname !== shownPath) return
      updateUrl(sandboxHref(next, tab === 'overview' ? undefined : tab), { signal: handle.signal }).catch(() => {})
    }
    if (history.state?.dialog) window.addEventListener('popstate', () => setTimeout(apply), { once: true, signal: handle.signal })
    else apply()
  }

  function whenIdle(task: () => void, signal: AbortSignal) {
    if ('requestIdleCallback' in window) {
      let id = window.requestIdleCallback(task, { timeout: 3000 })
      signal.addEventListener('abort', () => window.cancelIdleCallback(id))
      return
    }
    let id = setTimeout(task, 1500)
    signal.addEventListener('abort', () => clearTimeout(id))
  }

  function prefetchTab(key: Tab) {
    if (key === 'terminal' || key === 'desktop') prefetchConsole(key)
  }

  function selectTab(next: Tab) {
    tab = next
    visited.add(next)
    handle.update()
    handle.queueTask(() => revealSelectedTab(tabList))
    updateUrl(sandboxHref(sandbox, next === 'overview' ? undefined : next), { signal: handle.signal }).catch(() => {})
  }

  async function power(action: PowerAction) {
    if (busy) return
    busy = action
    handle.update()
    let before = sandbox
    let updated = await powerSandbox(sandbox, action)
    if (updated) sandbox = settledSandbox(sandbox, before, updated)
    busy = null
    handle.update()
  }

  return () => {
    if (handle.props.sandbox !== shown) showProps()
    let running = sandbox.state === 'running'
    let shared = sandbox.access
    let owns = !shared
    let canUse = shared !== 'view'
    if (!visibleTabs().some((item) => item.key === tab)) tab = 'overview'
    return (
      <div class="page" key={sandbox.id}>
        <nav class="breadcrumb" aria-label="Breadcrumb">
          <a href="/sandboxes">Sandboxes</a>
          <Icon name="chevronRight" size={13} />
          <span class="truncate">{sandbox.name}</span>
        </nav>
        <div class="detail-header">
          <div class="detail-title">
            <div style={{ minWidth: 0 }}>
              <div class="row title-row">
                <h1>{sandbox.name}</h1>
                {owns && <button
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
                </button>}
                <SandboxStatusPill sandbox={sandbox} />
              </div>
              <div class="sub sub-line">
                {handle.props.admin ?? true ? (
                  <>
                    <span>{sizeSummary(sandbox)} on{'\u00a0'}</span>
                    <a class="link truncate" title={sandbox.nodeName || undefined} href={`/workers/${encodeURIComponent(sandbox.nodeName || sandbox.nodeId)}`}>
                      {sandbox.nodeName || 'unknown worker'}
                    </a>
                  </>
                ) : (
                  <span>{sizeSummary(sandbox)}</span>
                )}
                {reachable(sandbox) && sandbox.startedAt ? <span>{`\u00a0· up ${since(sandbox.startedAt, now)}`}</span> : null}
                {sandbox.copiedBytes ? <span>{`\u00a0· ${formatCopied(sandbox.copiedBytes)} copied`}</span> : null}
              </div>
            </div>
          </div>
          <div class="row sandbox-actions">
            {owns && (
              <button
                type="button"
                class="btn"
                title="Let other people on this server watch or use this sandbox"
                mix={on('click', () => {
                  shareOpen = true
                  handle.update()
                })}
              >
                <Icon name="users" size={14} />
                Share
              </button>
            )}
            {!canUse ? null : canStart(sandbox) ? (
              <button
                type="button"
                class="btn btn-primary"
                disabled={sandbox.workerOffline}
                aria-disabled={busy !== null ? 'true' : undefined}
                title={sandbox.workerOffline ? offlineHost(sandbox, handle.props.admin ?? true) + ' is offline' : undefined}
                mix={on('click', () => power('start'))}
              >
                {busy === 'start' ? <Spinner /> : <Icon name="play" size={14} />}
                Start
              </button>
            ) : (
              <button
                type="button"
                class="btn"
                disabled={sandbox.workerOffline}
                aria-disabled={busy !== null || !canStop(sandbox) ? 'true' : undefined}
                mix={on('click', () => {
                  if (busy || !canStop(sandbox)) return
                  confirmPower = 'stop'
                  handle.update()
                })}
              >
                {busy === 'stop' ? <Spinner /> : <Icon name="stop" size={14} />}
                Stop
              </button>
            )}
            {canUse && <button
              type="button"
              class="btn"
              disabled={sandbox.workerOffline}
              aria-disabled={busy !== null || !running ? 'true' : undefined}
              mix={on('click', () => {
                if (busy || !running) return
                confirmPower = 'restart'
                handle.update()
              })}
            >
              {busy === 'restart' ? <Spinner /> : <Icon name="restart" size={14} />}
              Restart
            </button>}
            {owns && <>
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
              disabled={sandbox.state === 'deleting' || sandbox.state === 'moving'}
              title={sandbox.state === 'moving' ? 'It can be deleted once it has moved' : undefined}
              mix={on('click', () => {
                confirmDelete = true
                handle.update()
              })}
            >
              <Icon name="trash" size={14} />
              Delete
            </button>
            </>}
            {shared && (
              <button
                type="button"
                class="btn"
                title="Give up your access to this sandbox"
                mix={on('click', () => {
                  confirmLeave = true
                  handle.update()
                })}
              >
                <Icon name="logout" size={14} />
                Leave
              </button>
            )}
          </div>
        </div>

        {shared && (
          <div class="callout shared-callout" style={{ marginBottom: '20px' }} role="note">
            <Icon name={shared === 'use' ? 'users' : 'eye'} size={14} />
            <span>
              <strong>{`Shared with you by ${sandbox.owner ?? 'its owner'} · ${shared === 'use' ? 'you can use it' : 'you can watch it'}.`}</strong>{' '}
              {shared === 'use'
                ? `You can use its terminal and desktop, run commands, open ports, start and stop it, and work with Claude sessions, on your own Claude account or ${sandbox.owner ?? 'its owner'}'s. Your own account's sign-in is handed to the sessions you start on it, so anyone with a shell here could read it. Deleting, renaming, forking and sharing stay with the owner.`
                : 'You can watch its desktop and Claude sessions, but not type, click, open the terminal or run anything.'}
            </span>
          </div>
        )}

        {sandbox.workerOffline && (
          <p class="hint" style={{ marginBottom: '20px' }}>
            {sandbox.state === 'stopped' || sandbox.state === 'error'
              ? `${offlineHost(sandbox, handle.props.admin ?? true)} is offline and holds this sandbox’s disk, so it cannot start, move or be copied until it reconnects.`
              : `${offlineHost(sandbox, handle.props.admin ?? true)} is offline, so this sandbox cannot be reached. It comes back when the machine reconnects.`}
          </p>
        )}
        {(sandbox.state === 'error' || sandbox.state === 'stopped') && sandbox.error && (
          <div class="error-text" style={{ marginBottom: '20px' }}>
            <Icon name="alert" size={14} />
            <span>{sandbox.error}</span>
          </div>
        )}
        {deletionNotice(sandbox, handle.props.zone) && (
          <div class="callout warn" style={{ marginBottom: '20px' }} role="status">
            <Icon name="alert" size={14} />
            <span>
              <strong>{deletionNotice(sandbox, handle.props.zone)}</strong>
              {' · This server deletes sandboxes that stay stopped too long. Starting it resets the clock.'}
            </span>
          </div>
        )}
        {sandbox.state === 'stopped' && sandbox.stopReason && !sandbox.error && (
          <div class="callout" style={{ marginBottom: '20px' }}>
            <Icon name="clock" size={14} />
            <span>{`${sandbox.stopReason}. Start it to pick up where it left off.`}</span>
          </div>
        )}

        <div
          class="tabs"
          role="tablist"
          aria-label="Sandbox views"
          mix={[ref((node) => (tabList = node)), on('keydown', (event) => void moveRovingFocus(event, '[role="tab"]'))]}
        >
          {visibleTabs().map((item) => (
            <button
              key={item.key}
              type="button"
              role="tab"
              class="tab"
              id={`sandbox-tab-${item.key}`}
              aria-controls={`sandbox-panel-${item.key}`}
              aria-selected={tab === item.key ? 'true' : 'false'}
              tabIndex={tab === item.key ? 0 : -1}
              mix={[
                on('click', () => selectTab(item.key)),
                on('pointerenter', () => prefetchTab(item.key)),
                on('pointerdown', () => prefetchTab(item.key)),
                on('focus', () => prefetchTab(item.key)),
              ]}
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
              access={shared}
              admin={handle.props.admin ?? true}
              now={now}
              zone={handle.props.zone}
              sessions={handle.props.sessions}
              onSandbox={(next) => {
                sandbox = next
                handle.update()
              }}
            />
          </div>
        )}
        {visited.has('terminal') && canUse && (
          <div role="tabpanel" id="sandbox-panel-terminal" aria-labelledby="sandbox-tab-terminal" hidden={tab !== 'terminal'}>
            <ConsolePane kind="terminal" active={tab === 'terminal'} sandbox={sandbox} onStart={() => power('start')} />
          </div>
        )}
        {visited.has('desktop') && (
          <div role="tabpanel" id="sandbox-panel-desktop" aria-labelledby="sandbox-tab-desktop" hidden={tab !== 'desktop'}>
            <ConsolePane kind="desktop" active={tab === 'desktop'} sandbox={sandbox} viewOnly={shared === 'view'} onStart={() => power('start')} />
          </div>
        )}
        {tab === 'ports' && canUse && (
          <div role="tabpanel" id="sandbox-panel-ports" aria-labelledby="sandbox-tab-ports">
            <Ports
              sandbox={sandbox}
              tcpHost={handle.props.tcpHost ?? ''}
              onChange={(ports) => {
                sandbox = { ...sandbox, ports }
                handle.update()
              }}
            />
          </div>
        )}

        {tab === 'memory' && canUse && (
          <div role="tabpanel" id="sandbox-panel-memory" aria-labelledby="sandbox-tab-memory">
            <Memories sandbox={sandbox} onStart={() => power('start')} />
          </div>
        )}

        <RenameDialog
          open={renameOpen}
          title="Rename sandbox"
          description="CLI commands use the new name right away; dashboard links with the old name still open it."
          name={sandbox.name}
          hint="Lowercase letters, digits and dashes, up to 40 characters."
          onClose={() => {
            renameOpen = false
            handle.update()
          }}
          onRename={async (name) => {
            let renamed = await api<Sandbox>(`/api/v1/sandboxes/${sandbox.id}`, { method: 'PATCH', body: { name } })
            toast.success(`Renamed to ${renamed.name}`)
            followRename(renamed)
            sandbox = renamed
            renameOpen = false
            handle.update()
          }}
        />
        <ShareDialog
          open={shareOpen}
          sandbox={sandbox}
          onClose={() => {
            shareOpen = false
            handle.update()
          }}
        />
        <ConfirmDialog
          open={confirmLeave}
          title={`Leave ${sandbox.name}?`}
          body={`You lose access to this sandbox until ${sandbox.owner ?? 'its owner'} shares it with you again. Nothing in it changes.`}
          confirmLabel="Leave sandbox"
          confirmIcon="logout"
          onClose={() => {
            confirmLeave = false
            handle.update()
          }}
          onConfirm={async () => {
            try {
              await api(`/api/v1/sandboxes/${sandbox.id}/membership`, { method: 'DELETE' })
              confirmLeave = false
              toast.success(`You left ${sandbox.name}`)
              navigate('/sandboxes')
            } catch (caught) {
              toast.error('Could not leave', errorMessage(caught))
            }
          }}
        />
        <ForkDialog
          open={forkOpen}
          sandbox={sandbox}
          admin={handle.props.admin ?? true}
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
          open={confirmPower !== null}
          title={confirmPower === 'restart' ? `Restart ${sandbox.name}?` : `Stop ${sandbox.name}?`}
          body={
            confirmPower === 'restart'
              ? 'This reboots the sandbox and ends everything running in it, including terminals, dev servers and Claude sessions. Files on its disk are kept.'
              : 'This shuts down the sandbox and ends everything running in it, including terminals, dev servers and Claude sessions. Files on its disk are kept.'
          }
          confirmLabel={confirmPower === 'restart' ? 'Restart sandbox' : 'Stop sandbox'}
          confirmIcon={confirmPower === 'restart' ? 'restart' : 'stop'}
          onClose={() => {
            confirmPower = null
            handle.update()
          }}
          onConfirm={() => {
            let action = confirmPower
            confirmPower = null
            handle.update()
            if (action) power(action)
          }}
        />
        <ConfirmDialog
          open={confirmDelete}
          title={`Delete ${sandbox.name}?`}
          body={
            sandbox.workerOffline
              ? `This permanently deletes the sandbox and its disk, including any uncommitted work. Pushed branches on GitHub are not affected. ${sandbox.nodeName} is offline, so the sandbox shows as deleting until it reconnects.`
              : 'This permanently deletes the sandbox and its disk, including any uncommitted work. Pushed branches on GitHub are not affected.'
          }
          confirmLabel="Delete sandbox"
          onClose={() => {
            confirmDelete = false
            handle.update()
          }}
          onConfirm={async () => {
            deletingHere = true
            if (await deleteSandbox(sandbox)) {
              confirmDelete = false
              leaveWhileDeleting(sandbox)
              navigate('/sandboxes')
            } else {
              deletingHere = false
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
  let busy = new Map<string, boolean>()
  let error: string | null = null

  async function setTool(id: string, name: string, enabled: boolean) {
    busy.set(id, enabled)
    error = null
    handle.update()
    try {
      let updated = await api<Sandbox>(`/api/v1/sandboxes/${handle.props.sandbox.id}`, { method: 'PATCH', body: { tools: { [id]: enabled } } })
      handle.props.onSandbox(updated)
      toast.success(`${name} turned ${enabled ? 'on' : 'off'}`, 'New Claude Code sessions in this sandbox pick it up.')
    } catch (caught) {
      error = failureMessage(`Could not turn ${name} ${enabled ? 'on' : 'off'}`, caught)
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
            let enabled = busy.get(tool.id) ?? tools[tool.id] ?? true
            return (
              <div class="tool-row" key={tool.id}>
                <div class="integration-logo">
                  <Icon name={tool.icon} size={18} />
                </div>
                <div class="spacer">
                  <div class="tool-name">{tool.name}</div>
                  <p class="muted small">{tool.description}</p>
                </div>
                {busy.has(tool.id) && (
                  <span class="reveal-late">
                    <Spinner />
                  </span>
                )}
                <Switch checked={enabled} label={tool.name} onChange={(next) => busy.has(tool.id) || setTool(tool.id, tool.name, next)} />
              </div>
            )
          })}
          <ErrorText message={error} />
        </div>
      </section>
    )
  }
}

function AutoStopCard(handle: Handle<{ sandbox: Sandbox; now: number; onSandbox: (sandbox: Sandbox) => void }>) {
  let busy = false
  let error: string | null = null

  async function setAutoStop(autoStop: string) {
    busy = true
    error = null
    handle.update()
    try {
      let updated = await api<Sandbox>(`/api/v1/sandboxes/${handle.props.sandbox.id}`, { method: 'PATCH', body: { autoStop } })
      handle.props.onSandbox(updated)
      toast.success('Auto-stop saved', autoStopSummary(updated))
    } catch (caught) {
      error = failureMessage('Could not save auto-stop', caught)
    }
    busy = false
    handle.update()
  }

  return () => {
    let sandbox = handle.props.sandbox
    let own = sandbox.autoStop ?? ''
    let idle = idleNote(sandbox, handle.props.now)
    return (
      <section class="card" aria-labelledby="sandbox-auto-stop-title">
        <div class="card-header">
          <h2 class="card-title" id="sandbox-auto-stop-title">
            Auto-stop
          </h2>
          <span class="muted small">{busy ? <Spinner /> : (idle ?? autoStopSummary(sandbox))}</span>
        </div>
        <div class="card-body stack">
          <div class="integration-head">
            <div class="integration-logo">
              <Icon name="clock" size={18} />
            </div>
            <div class="spacer">
              <p class="muted small">
                Stops this sandbox cleanly once nothing has used it for this long: no Claude session working or waiting on a timer, no typing in a terminal or
                input on the desktop, no API calls, preview traffic or routine runs, and CPU under 10%. Its disk is kept.
              </p>
            </div>
            <select
              class="select"
              style={{ width: 'auto', flex: 'none' }}
              aria-label="Auto-stop for this sandbox"
              disabled={busy}
              mix={on('change', (event) => {
                let select = event.currentTarget
                setAutoStop(select.value).then(() => {
                  select.value = handle.props.sandbox.autoStop || 'default'
                })
              })}
            >
              <option value="default" selected={!own}>
                {defaultAutoStopLabel(sandbox)}
              </option>
              {autoStopOptions(own).map((option) => (
                <option key={option.value} value={option.value} selected={option.value === own}>
                  {option.label}
                </option>
              ))}
            </select>
          </div>
          <ErrorText message={error} />
        </div>
      </section>
    )
  }
}

const usageRangeKey = 'ent.usageRange'
const statsIntervalMs = 5000

function readUsageRange(): UsageRangeKey {
  try {
    let stored = localStorage.getItem(usageRangeKey)
    let match = usageRanges.find((range) => range.key === stored)
    if (match) return match.key
  } catch {}
  return usageRanges[0].key
}

function Overview(handle: Handle<{ sandbox: Sandbox; access?: 'view' | 'use'; now: number; zone: string; admin: boolean; sessions?: ClaudeSession[] | null; onSandbox: (sandbox: Sandbox) => void }>) {
  let moveOpen = false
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
    pollWhileVisible(
      statsIntervalMs,
      async (signal) => {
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
      },
      polling.signal,
    )
  }

  handle.signal.addEventListener('abort', () => polling?.abort())
  let wasRunning = false

  return () => {
    let { sandbox, now } = handle.props
    let running = reachable(sandbox)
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
    let uptime = running ? (since(sandbox.startedAt, now) ?? (stats ? formatDuration(stats.uptime) : null)) : null
    let usageNote = sandbox.workerOffline ? 'Shown while its machine is online' : !running ? 'Shown while running' : null

    return (
      <div class="stack">
        <section class="usage-section" aria-label="Usage">
          <div class="section-head">
            <h2 class="section-label">Usage</h2>
            {running && !stats && !statsError && (
              <span class="reveal-late">
                <Spinner />
              </span>
            )}
            {showUsageCharts && (
              <div
                class="usage-ranges"
                role="radiogroup"
                aria-label="Usage history range"
                mix={on('keydown', (event) => moveRovingFocus(event, '[role="radio"]')?.click())}
              >
                {usageRanges.map((range) => (
                  <button
                    type="button"
                    role="radio"
                    class="usage-range"
                    aria-checked={range.key === usageRange ? 'true' : 'false'}
                    tabIndex={range.key === usageRange ? 0 : -1}
                    mix={on('click', () => chooseUsageRange(range.key))}
                  >
                    {range.label}
                  </button>
                ))}
              </div>
            )}
          </div>
          {statsError && !stats && running ? (
            <div class="card card-body">
              <ErrorText message={`Stats unavailable: ${statsError}`} />
            </div>
          ) : (
            <div class="usage-meters">
              <div class="card usage-meter">
                {stats && showUsageCharts && stats.cpu !== undefined ? (
                  <UsageChart
                    label="CPU"
                    icon="cpu"
                    points={usage.map((sample) => ({ t: sample.t, v: sample.cpu }))}
                    from={usageWindow.from}
                    to={usageWindow.to}
                    zone={handle.props.zone}
                    max={100}
                    format={(value) => `${Math.round(value)}%`}
                    display={
                      <>
                        {Math.round(stats.cpu)}% <span>of {sandbox.cpus} vCPU</span>
                      </>
                    }
                  />
                ) : stats ? (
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
                ) : (
                  <IdleMeter label="CPU" icon="cpu" value={`${sandbox.cpus} vCPU`} note={usageNote} loading={running} />
                )}
              </div>
              <div class="card usage-meter">
                {stats && showUsageCharts ? (
                  <UsageChart
                    label="Memory"
                    icon="memory"
                    points={usage.map((sample) => ({ t: sample.t, v: sample.memUsedMB }))}
                    from={usageWindow.from}
                    to={usageWindow.to}
                    zone={handle.props.zone}
                    max={stats.memTotalMB}
                    format={formatMemory}
                    display={
                      <>
                        {formatMemory(stats.memUsedMB)} <span>of {formatMemory(sandbox.memoryMB || stats.memTotalMB)}</span>
                      </>
                    }
                  />
                ) : stats ? (
                  <Meter
                    label="Memory"
                    icon="memory"
                    value={stats.memUsedMB}
                    max={stats.memTotalMB}
                    display={
                      <>
                        {formatMemory(stats.memUsedMB)} <span>of {formatMemory(sandbox.memoryMB || stats.memTotalMB)}</span>
                      </>
                    }
                  />
                ) : (
                  <IdleMeter label="Memory" icon="memory" value={formatMemory(sandbox.memoryMB)} note={usageNote} loading={running} />
                )}
              </div>
              <div class="card usage-meter">
                {stats ? (
                  <Meter
                    label="Disk"
                    icon="disk"
                    value={stats.diskUsedGB}
                    max={stats.diskTotalGB}
                    display={
                      <>
                        {stats.diskUsedGB.toFixed(1)} GB <span>of {formatDisk(sandbox.diskGB || stats.diskTotalGB)}</span>
                      </>
                    }
                  />
                ) : (
                  <IdleMeter label="Disk" icon="disk" value={formatDisk(sandbox.diskGB)} note={usageNote} loading={running} />
                )}
              </div>
            </div>
          )}
        </section>

        <section class="card">
          <div class="card-header">
            <h2 class="card-title">Details</h2>
          </div>
          <div class="card-body">
            <dl class="kv kv-pairs">
              <dt>ID</dt>
              <dd class="mono">{sandbox.id}</dd>
              <dt>Status</dt>
              <dd>
                <SandboxStatusPill sandbox={sandbox} />
              </dd>
              <dt>Size</dt>
              <dd>
                <span style={{ textTransform: 'capitalize' }}>{sandbox.size || 'custom'}</span>
                <span class="muted num">{` · ${sizeSummary(sandbox)}`}</span>
              </dd>
              <dt>Worker</dt>
              <dd>
                <div class="row-wrap">
                  {handle.props.admin ? (
                    <a class="link" href={`/workers/${encodeURIComponent(sandbox.nodeName || sandbox.nodeId)}`}>
                      {sandbox.nodeName || sandbox.nodeId}
                    </a>
                  ) : (
                    sandbox.nodeName || sandbox.nodeId
                  )}
                  {sandbox.group && sandbox.group !== defaultGroup && <span class="badge">{sandbox.group}</span>}
                  {canMove(sandbox) && !handle.props.access && (
                    <button
                      type="button"
                      class="btn btn-sm"
                      title="Copy this stopped sandbox to another worker"
                      mix={on('click', () => {
                        moveOpen = true
                        handle.update()
                      })}
                    >
                      <Icon name="arrowRight" size={13} />
                      Move
                    </button>
                  )}
                </div>
                <MoveDialog
                  open={moveOpen}
                  sandbox={sandbox}
                  onClose={() => {
                    moveOpen = false
                    handle.update()
                  }}
                  onMoved={handle.props.onSandbox}
                />
              </dd>
              {!handle.props.access && (
                <>
                  <dt>Backup</dt>
                  <dd>
                    {sandbox.state === 'stopped' && !sandbox.workerOffline ? (
                      <a
                        class="btn btn-sm"
                        href={`/api/v1/sandboxes/${encodeURIComponent(sandbox.id)}/backup`}
                        download
                        title="Save this sandbox’s whole disk as a file on your computer; ent restore makes a new sandbox from it"
                      >
                        <Icon name="download" size={13} />
                        Download backup
                      </a>
                    ) : sandbox.workerOffline ? (
                      <span class="muted">Available once its machine is back online</span>
                    ) : (
                      <span class="muted">Stop the sandbox to download its disk as a file</span>
                    )}
                  </dd>
                </>
              )}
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
              <dd>
                {formatDate(sandbox.createdAt, handle.props.zone)}
                {sandbox.forkedFrom && <ForkOrigin origin={sandbox.forkedFrom} />}
              </dd>
              {sandbox.clean && (
                <>
                  <dt>Credentials</dt>
                  <dd>
                    None of yours
                    <span class="muted">{' · clean sandbox: no Claude sign-in, GitHub access, Settings variables, apps or saved logins'}</span>
                  </dd>
                </>
              )}
              <dt>Started</dt>
              <dd>
                {running ? formatDate(sandbox.startedAt, handle.props.zone) : '—'}
                {running && uptime && <span class="muted">{` · up ${uptime}`}</span>}
              </dd>
              <dt>Auto-stop</dt>
              <dd>
                {autoStopSummary(sandbox)}
                {idleNote(sandbox, now) && <span class="muted">{` · ${idleNote(sandbox, now)}`}</span>}
              </dd>
              {(stats || running) && (
                <>
                  <dt>Load</dt>
                  <dd class="num">
                    {stats ? stats.load1.toFixed(2) : '—'} <span class="muted">on {sandbox.cpus} vCPU</span>
                  </dd>
                  <dt>Desktop</dt>
                  <dd>{stats ? (stats.desktop ? 'Running' : 'Not running') : '—'}</dd>
                </>
              )}
            </dl>
          </div>
        </section>

        <div class="overview-sessions">
          <SandboxSessions sandboxId={sandbox.id} sandboxName={sandbox.name} owner={handle.props.access === 'use' ? (sandbox.owner ?? 'the owner') : undefined} running={reachable(sandbox)} now={now} readOnly={handle.props.access === 'view'} initial={handle.props.sessions} />
        </div>

        {sandbox.template && <TemplateOrigin sandbox={sandbox} />}

        {!handle.props.access && (
          <>
            <ToolsCard sandbox={sandbox} onSandbox={handle.props.onSandbox} />

            <AutoStopCard sandbox={sandbox} now={now} onSandbox={handle.props.onSandbox} />

            {!sandbox.clean && (
              <ToggleCard icon="key" title="Admin sandbox" enabled={sandbox.admin} busy={adminBusy} error={adminError} onChange={(admin) => setAdmin(admin)}>
                Gives this sandbox full access to its owner’s account instead of only the sandboxes it created. Claude Code inside can sign in to the
                dashboard as that person, change their settings and manage all of their sandboxes. Only turn this on for a sandbox you trust.
              </ToggleCard>
            )}
          </>
        )}


        {handle.props.access !== 'view' && <section class="card">
          <div class="card-header">
            <h2 class="card-title">
              Connect from your machine
            </h2>
            <a class="btn btn-ghost btn-sm" href="https://github.com/Askrike/ent#cli" target="_blank" rel="noopener">
              <Icon name="book" size={13} />
              CLI docs
            </a>
          </div>
          <div class="card-body grid-2">
            <InstallCli next="It signs you in with GitHub and sets up Claude. Then the commands below work from any terminal." />
            <div class="stack-sm">
              <span class="label">Shell</span>
              <CodeBlock code={`ent ssh ${name}`} />
            </div>
            <div class="stack-sm">
              <span class="label">Claude Code</span>
              <CodeBlock code={`ent use ${name}\nent claude`} />
            </div>
            <div class="stack-sm">
              <span class="label">Start a session</span>
              <CodeBlock code={`ent sessions start -s ${name} "fix the failing tests"`} />
            </div>
            <div class="stack-sm">
              <span class="label">Run a command</span>
              <CodeBlock code={`ent exec ${name} -- git status`} />
            </div>
            <div class="stack-sm">
              <span class="label">Desktop</span>
              <CodeBlock code={`ent desktop ${name}`} />
            </div>
            <div class="stack-sm">
              <span class="label">Forward a port to localhost</span>
              <CodeBlock code={`ent forward ${name} 3000`} />
            </div>
          </div>
        </section>}
      </div>
    )
  }
}

function IdleMeter(handle: Handle<{ label: string; icon: IconName; value: string; note: string | null; loading: boolean }>) {
  return () => {
    let { label, icon, value, note, loading } = handle.props
    return (
      <div class="usage-chart">
        <div class="meter-head">
          <span class="meter-label">
            <Icon name={icon} size={13} />
            {label}
          </span>
          <span class="meter-value">{value}</span>
        </div>
        {loading ? <span class="skeleton usage-idle" /> : <span class="usage-idle muted small">{note}</span>}
      </div>
    )
  }
}

function canFork(sandbox: Sandbox) {
  return !sandbox.workerOffline && (sandbox.state === 'running' || sandbox.state === 'stopped')
}

function ForkDialog(handle: Handle<{ open: boolean; sandbox: Sandbox; admin: boolean; onClose: () => void }>) {
  let error: string | null = null
  let errorHref: ServerLink | undefined
  let pending = false
  let wasOpen = false
  let workers: Worker[] | null = null

  async function loadWorkers() {
    workers = null
    try {
      workers = (await api<Worker[]>('/api/v1/nodes', { signal: handle.signal })) ?? []
    } catch {
      workers = []
    }
    handle.update()
  }

  function close() {
    if (!pending) handle.props.onClose()
  }

  return () => {
    let { open, sandbox } = handle.props
    if (open && !wasOpen) {
      error = null
      handle.queueTask(loadWorkers)
    }
    wasOpen = open
    let noRoom = workers ? forkRoomProblem(sandbox, workers) : null
    return (
      <Dialog
        open={open}
        onClose={close}
        icon="fork"
        title={`Fork ${sandbox.name}`}
        description={
          sandbox.state === 'running'
            ? `Copies the disk into a new sandbox${handle.props.admin ? ' on the same worker' : ''}. Files, packages and Claude history carry over; running processes don’t. Anything writing to this sandbox’s disk waits until the copy is made, which takes a minute or more with several GB of data; stop it first to avoid that.`
            : handle.props.admin
              ? 'Copies the disk into a new sandbox on the same worker, or on another worker in its group when that one is full. Files, packages and Claude history carry over.'
              : 'Copies the disk into a new sandbox. Files, packages and Claude history carry over.'
        }
        footer={
          <>
            <button type="button" class="btn btn-ghost" disabled={pending} mix={on('click', close)}>
              Cancel
            </button>
            <button type="submit" form="fork-form" class="btn btn-primary" disabled={!pending && noRoom !== null} aria-disabled={pending ? 'true' : undefined}>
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
            if (pending) return
            let name = String(new FormData(event.currentTarget).get('name') ?? '').trim()
            error = null
            errorHref = undefined
            pending = true
            handle.update()
            try {
              let forked = await api<Sandbox>(`/api/v1/sandboxes/${sandbox.id}/fork`, { method: 'POST', body: name ? { name } : {}, refusalShownInline: true })
              toast.success(`Forking ${sandbox.name} into ${forked.name}`)
              navigate(sandboxHref(forked))
              return
            } catch (caught) {
              error = failureMessage('Could not fork the sandbox', caught)
              errorHref = errorLink(caught)
            }
            pending = false
            handle.update()
          })}
        >
          <label class="field">
            <span class="label">Name</span>
            <input class="input" name="name" placeholder={forkNameFor(sandbox.name)} autocomplete="off" autocapitalize="off" spellcheck={false} autofocus={prefersAutofocus()} pattern={namePattern} maxLength={40} title="Lowercase letters, digits and dashes, up to 40 characters, with at least one letter" mix={[
                on('input', (event) => {
                  nameInPlace(event.currentTarget)
                  if (!error) return
                  error = null
                  errorHref = undefined
                  handle.update()
                }),
                invalidNameShownInline((message) => {
                  error = message
                  errorHref = undefined
                  handle.update()
                }),
              ]} />
            <span class="hint">Optional. Lowercase letters, digits and dashes, up to 40 characters.</span>
          </label>
          {noRoom && <p class="hint warn-text">{noRoom}</p>}
          <ErrorText message={error} link={errorHref} />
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

function ForkOrigin(handle: Handle<{ origin: NonNullable<Sandbox['forkedFrom']> }>) {
  return () => {
    let { origin } = handle.props
    return (
      <div class="muted small">
        {'Forked from '}
        {origin.deleted ? (
          `${origin.name} (deleted)`
        ) : (
          <a class="link" href={`/sandboxes/${encodeURIComponent(origin.name)}`}>
            {origin.name}
          </a>
        )}
      </div>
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
        description="New sandboxes and routine runs can start from a frozen copy of this disk, with your repositories, packages and logins already in place."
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
              class="input"
              name="name"
              value={name}
              required
              autofocus={prefersAutofocus()}
              autocomplete="off"
              autocapitalize="off"
              spellcheck={false}
              pattern={namePattern} maxLength={40}
              title="Lowercase letters, digits and dashes, with at least one letter"
              mix={[
                on('input', (event) => {
                  name = nameInPlace(event.currentTarget)
                  prefillSetup()
                  error = null
                  handle.update()
                }),
                invalidNameShownInline((message) => {
                  error = message
                  handle.update()
                }),
              ]}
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
