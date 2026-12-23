import { clientEntry, on, updateUrl } from 'remix/component'
import type { Handle } from 'remix/component'

import { AddWorkerDialog } from './add-worker-dialog.tsx'
import { api, mySandboxesPath, sharedSandboxesPath } from './api.ts'
import { formatMemory, since, sizeSummary, transitionalStates } from './format.ts'
import { Icon } from './icons.tsx'
import { subscribe, upsert } from './live.ts'
import { NewSandboxDialog } from './new-sandbox-dialog.tsx'
import { byNewest, canStart, canStop, deleteSandbox, powerSandbox, reachable, sandboxHref, settledSandbox, stillListed } from './sandbox-actions.ts'
import { listUsageSeconds, liveStatsOf, pollSandboxStats, type LiveStats } from './sandbox-stats.ts'
import { Sparkline } from './usage-chart.tsx'
import { quotaRoom } from './capacity.ts'
import { QuotaMeters, hasQuota } from './quota.tsx'
import type { Integrations, Sandbox, Size, User, Worker } from './types.ts'
import { ConfirmDialog, InstallCli, SandboxStatusPill } from './ui.tsx'
import { deletionNotice } from './auto-stop.ts'
import { whenQuietBacksSettle } from './quiet-back.ts'
import { replaceUrl } from './replace-url.ts'
import { every } from './poll.ts'

function ownedByMe(sandbox: Sandbox, user: User | undefined) {
  return !user || !sandbox.userId || sandbox.userId === user.id
}

function liveUsage(user: User, sandboxes: Sandbox[]) {
  let usage = { cpus: 0, memoryMB: 0, diskGB: 0, sandboxes: 0 }
  for (let sandbox of sandboxes) {
    if (!ownedByMe(sandbox, user)) continue
    if (sandbox.state === 'deleting') continue
    usage.sandboxes++
    usage.diskGB += sandbox.diskGB
    if (sandbox.state !== 'stopped' && sandbox.state !== 'error') {
      usage.cpus += sandbox.cpus
      usage.memoryMB += sandbox.memoryMB
    }
  }
  return usage
}

function fleetSummary(sandboxes: Sandbox[]) {
  if (sandboxes.length === 0) return 'Persistent Linux sandboxes for your coding agents.'
  let running = sandboxes.filter(reachable)
  let cpus = running.reduce((sum, sandbox) => sum + sandbox.cpus, 0)
  let memoryMB = running.reduce((sum, sandbox) => sum + sandbox.memoryMB, 0)
  let counts = `${running.length} of ${sandboxes.length} running`
  return running.length === 0 ? counts : `${counts} · ${cpus} vCPU and ${formatMemory(memoryMB)} memory in use`
}

type NewSandboxOpener = { open: (from?: string) => void }

type NewSandboxHostProps = Omit<Parameters<typeof NewSandboxDialog>[0]['props'], 'open' | 'onClose' | 'initialFrom'> & { opener: NewSandboxOpener }

function NewSandboxHost(handle: Handle<NewSandboxHostProps>) {
  let open = false
  let from: string | undefined
  handle.props.opener.open = (requested) => {
    open = true
    from = requested
    handle.update()
  }

  function close() {
    open = false
    from = undefined
    handle.update()
    setTimeout(() =>
      whenQuietBacksSettle(() => {
        if (new URL(location.href).searchParams.has('from')) replaceUrl('/sandboxes')
      }),
    )
  }

  return () => {
    let { opener, ...props } = handle.props
    return <NewSandboxDialog {...props} open={open} initialFrom={from} onClose={close} />
  }
}

function listedRowNamed(name: string) {
  return Array.from(document.querySelectorAll<HTMLElement>('.sandbox-row')).find((row) => row.querySelector('.sandbox-name')?.textContent === name) ?? null
}

function focusTargetAfter(row: HTMLElement) {
  let rows = Array.from(row.parentElement?.children ?? []) as HTMLElement[]
  let index = rows.indexOf(row)
  for (let other of [...rows.slice(index + 1), ...rows.slice(0, index).reverse()]) {
    let target = other.querySelector<HTMLElement>('button.danger:not(:disabled)') ?? other.querySelector<HTMLElement>('.sandbox-name')
    if (target) return target
  }
  return document.querySelector<HTMLElement>('.page-header .btn-primary')
}

export const SandboxesView = clientEntry(
  import.meta.url,
  function SandboxesView(
    handle: Handle<{ sandboxes: Sandbox[]; shared: Sandbox[]; workers: Worker[]; sizes: Size[]; customSizes?: boolean; integrations: Integrations; baseUrl: string; user?: User; now: number }>,
  ) {
    let sandboxes = [...handle.props.sandboxes].sort(byNewest)
    let shared = [...handle.props.shared].sort(byNewest)
    let workers = handle.props.workers
    let now = handle.props.now
    let newSandbox: NewSandboxOpener = { open: () => {} }
    let addWorkerOpen = false
    let deleting: Sandbox | null = null
    let stopping: Sandbox | null = null
    let busy = new Set<string>()
    let stats = new Map<string, LiveStats>()

    async function resync() {
      try {
        let [nextSandboxes, nextShared, nextWorkers] = await Promise.all([api<Sandbox[]>(mySandboxesPath), api<Sandbox[]>(sharedSandboxesPath).catch(() => shared), api<Worker[]>('/api/v1/nodes')])
        sandboxes = (nextSandboxes ?? []).sort(byNewest)
        shared = (nextShared ?? []).sort(byNewest)
        workers = nextWorkers ?? []
        handle.update()
      } catch {}
    }

    handle.queueTask(() => {
      let requested = new URL(location.href).searchParams.get('from')
      if (requested) {
        if (workers.length > 0) newSandbox.open(requested)
        let arriving = (window as { navigation?: { transition?: { finished: Promise<unknown> } | null } }).navigation?.transition?.finished
        Promise.resolve(arriving)
          .catch(() => {})
          .then(() => new Promise((resolve) => setTimeout(resolve)))
          .then(() => updateUrl('/sandboxes', { signal: handle.signal }))
          .catch(() => {})
      }
      now = Date.now()
      every(15_000, handle.signal, () => {
        now = Date.now()
        handle.update()
      })
      subscribe((event) => {
        if (event.type === 'sandbox') {
          if (event.sandbox.access) shared = upsert(shared, event.sandbox, byNewest)
          else if (shared.some((sandbox) => sandbox.id === event.sandbox.id)) shared = upsert(shared, { ...event.sandbox, access: shared.find((sandbox) => sandbox.id === event.sandbox.id)?.access }, byNewest)
          else if (!ownedByMe(event.sandbox, handle.props.user)) return
          else sandboxes = upsert(sandboxes, event.sandbox, byNewest)
        }
        else if (event.type === 'sandbox.deleted') {
          sandboxes = sandboxes.filter((sandbox) => sandbox.id !== event.deleted)
          shared = shared.filter((sandbox) => sandbox.id !== event.deleted)
        }
        else if (event.type === 'sandbox.revoked') shared = shared.filter((sandbox) => sandbox.id !== event.deleted)
        else if (event.type === 'node') workers = upsert(workers, event.node)
        else if (event.type === 'node.deleted') workers = workers.filter((worker) => worker.id !== event.deleted)
        else if (event.type === 'resync') return void resync()
        handle.update()
      }, handle.signal)
      if (sandboxes.some((sandbox) => transitionalStates.has(sandbox.state))) void resync()
      pollSandboxStats(
        () => [...sandboxes, ...shared],
        (next) => {
          stats = next
          handle.update()
        },
        handle.signal,
      )
      handle.update()
    })

    async function power(sandbox: Sandbox, action: 'start' | 'stop') {
      if (busy.has(sandbox.id)) return
      busy.add(sandbox.id)
      handle.update()
      let updated = await powerSandbox(sandbox, action)
      busy.delete(sandbox.id)
      if (sandbox.access) {
        let current = shared.find((existing) => existing.id === sandbox.id)
        if (updated) shared = upsert(shared, { ...settledSandbox(current, sandbox, updated), access: sandbox.access }, byNewest)
      } else {
        let current = sandboxes.find((existing) => existing.id === sandbox.id)
        if (updated) sandboxes = upsert(sandboxes, settledSandbox(current, sandbox, updated), byNewest)
      }
      handle.update()
    }

    return () => {
      let { integrations, sizes, user } = handle.props
      sandboxes = sandboxes.filter(stillListed)
      let admin = !user || user.admin
      function sandboxRow(sandbox: Sandbox) {
        let running = reachable(sandbox)
        let isBusy = busy.has(sandbox.id)
        let ports = sandbox.ports ?? []
        let repos = sandbox.repos ?? []
        let live = running ? liveStatsOf(stats, sandbox) : undefined
        let origin = repos.length > 0 ? repos.join(', ') : sandbox.template ? `from ${sandbox.template}` : ''
        let uptime = running ? since(sandbox.startedAt, now) : null
        let usageTo = Date.now() / 1000
        let canUse = sandbox.access !== 'view'
        return (
          <li key={sandbox.id} class="list-row sandbox-row">
            <span class={`pill tone-${sandbox.workerOffline && sandbox.state !== 'stopped' && sandbox.state !== 'error' ? 'offline' : sandbox.state}`} data-transitional={transitionalStates.has(sandbox.state) ? '' : undefined}>
              <span class="dot" />
            </span>
            <div class="list-row-main">
              <div class="list-row-title">
                <a class="list-row-link truncate sandbox-name" href={sandboxHref(sandbox)} title={sandbox.name}>
                  {sandbox.name}
                </a>
                {(sandbox.state !== 'running' || sandbox.workerOffline) && <SandboxStatusPill sandbox={sandbox} />}
                {sandbox.access && (
                  <span class="badge shared-badge" title={sandbox.access === 'use' ? 'You can use this sandbox' : 'You can watch this sandbox'}>
                    <Icon name="users" size={11} />
                    <span class="truncate shared-badge-owner">{`${sandbox.owner ?? 'shared'} ·`}</span>
                    <span class="shared-badge-access">{sandbox.access === 'use' ? 'can use' : 'can view'}</span>
                  </span>
                )}
              </div>
              {sandbox.state === 'error' && sandbox.error ? (
                <div class="list-row-note danger-text truncate">{sandbox.error}</div>
              ) : deletionNotice(sandbox) ? (
                <div class="list-row-note warn-text truncate">{deletionNotice(sandbox)}</div>
              ) : (
                <div class="list-row-meta">
                  <span class="list-row-size">{sandbox.size || 'custom'}</span>
                  <span class="num">{sizeSummary(sandbox)}</span>
                  {uptime && <span class="num list-row-optional">up {uptime}</span>}
                  {sandbox.nodeName && admin && (
                    <a class="worker-cell truncate" href={`/workers/${encodeURIComponent(sandbox.nodeName || sandbox.nodeId)}`}>
                      {sandbox.nodeName}
                    </a>
                  )}
                  {origin && <span class="truncate">{origin}</span>}
                </div>
              )}
            </div>
            <div class="sandbox-usage" title={live ? `Load ${live.latest.load1.toFixed(2)} on ${sandbox.cpus} vCPU` : undefined}>
              {live && (
                <>
                {live.latest.cpu !== undefined && live.usage.length > 1 && (
                  <Sparkline
                    points={live.usage.map((sample) => ({ t: sample.t, v: sample.cpu }))}
                    from={usageTo - listUsageSeconds}
                    to={usageTo}
                    max={100}
                    label={`CPU of ${sandbox.name} over the last hour`}
                  />
                )}
                <span class="sandbox-usage-text num">
                  {live.latest.cpu !== undefined && <span>CPU {Math.round(live.latest.cpu)}%</span>}
                  <span>
                    {formatMemory(live.latest.memUsedMB)} of {formatMemory(sandbox.memoryMB || live.latest.memTotalMB)}
                  </span>
                </span>
                </>
              )}
            </div>
            <div class="row sandbox-ports">
              {ports.length > 0 && (
                <>
                {ports.slice(0, 2).map((port) => (
                  <a key={port.port} class="chip" href={sandboxHref(sandbox, 'ports')} title={port.public ? 'Public' : 'Private'}>
                    <Icon name={port.public ? 'globe' : 'lock'} size={11} />
                    {port.port}
                  </a>
                ))}
                {ports.length > 2 && <span class="chip">+{ports.length - 2}</span>}
                </>
              )}
            </div>
            <div class="row-actions">
              {canUse && <a class="icon-btn hide-sm" href={sandboxHref(sandbox, 'terminal')} title="Open terminal" aria-label={`Open terminal for ${sandbox.name}`}>
                <Icon name="terminal" size={15} />
              </a>}
              <a class="icon-btn hide-sm" href={sandboxHref(sandbox, 'desktop')} title="Open desktop" aria-label={`Open desktop for ${sandbox.name}`}>
                <Icon name="monitor" size={15} />
              </a>
              {!sandbox.access && <button
                type="button"
                class="icon-btn danger hide-sm"
                title={sandbox.state === 'moving' ? 'It can be deleted once it has moved' : 'Delete'}
                aria-label={`Delete ${sandbox.name}`}
                disabled={sandbox.state === 'deleting' || sandbox.state === 'moving'}
                mix={on('click', () => {
                  deleting = sandbox
                  handle.update()
                })}
              >
                <Icon name="trash" size={15} />
              </button>}
              {!canUse ? null : canStart(sandbox) ? (
                <button
                  type="button"
                  class="btn btn-sm power-btn"
                  aria-label={`Start ${sandbox.name}`}
                  title={sandbox.workerOffline ? 'Its worker is offline' : undefined}
                  disabled={isBusy || sandbox.workerOffline}
                  mix={on('click', () => power(sandbox, 'start'))}
                >
                  Start
                </button>
              ) : (
                <button
                  type="button"
                  class="btn btn-sm btn-ghost power-btn"
                  aria-label={`Stop ${sandbox.name}`}
                  disabled={isBusy || !canStop(sandbox) || sandbox.workerOffline}
                  mix={on('click', () => {
                    stopping = sandbox
                    handle.update()
                  })}
                >
                  Stop
                </button>
              )}
            </div>
          </li>
        )
      }

      let steps = [
        {
          admin: true,
          done: workers.length > 0,
          icon: 'server' as const,
          title: 'Add a worker',
          text: 'Connect a Linux server with KVM. Sandboxes run as microVMs on it.',
          action: (
            <button
              type="button"
              class="btn btn-sm btn-primary"
              mix={on('click', () => {
                addWorkerOpen = true
                handle.update()
              })}
            >
              <Icon name="plus" size={13} />
              Add worker
            </button>
          ),
        },
        {
          admin: false,
          done: integrations.github.installed,
          icon: 'github' as const,
          title: 'Connect GitHub',
          text: admin ? 'One click creates a GitHub App so sandboxes can clone and push.' : 'Install the ent GitHub App on your account so sandboxes can clone and push.',
          action: (
            <a class="btn btn-sm" href="/settings#github">
              Connect
            </a>
          ),
        },
        {
          done: integrations.claude.configured,
          icon: 'asterisk' as const,
          admin: false,
          title: 'Sign in to Claude',
          text: 'Sign in with Claude once and every sandbox starts signed in.',
          action: (
            <a class="btn btn-sm" href="/settings#claude">
              Sign in
            </a>
          ),
        },
      ].filter((step) => admin || !step.admin)
      let doneCount = steps.filter((step) => step.done).length
      let canCreate = workers.some((worker) => worker.schedulable)

      return (
        <div class="page page-narrow">
          <div class="page-header">
            <div>
              <h1 class="page-title">Sandboxes</h1>
              <p class="page-subtitle">{fleetSummary(sandboxes)}</p>
            </div>
            <button
              type="button"
              class="btn btn-primary"
              disabled={workers.length === 0}
              title={workers.length === 0 ? 'Add a worker first' : undefined}
              mix={on('click', () => newSandbox.open())}
            >
              <Icon name="plus" size={15} />
              New sandbox
            </button>
          </div>

          {user && !user.admin && hasQuota(user.quota) && (
            <section class="card quota-card" aria-label="Your limits">
              <div class="card-body">
                <QuotaMeters quota={user.quota} usage={liveUsage(user, sandboxes)} />
              </div>
            </section>
          )}

          {doneCount < steps.length && (
            <section class="card checklist" aria-label="Getting started">
              <div class="checklist-head">
                <div>
                  <h2>Get set up</h2>
                  <p class="muted small">A few one-time steps, then Claude is ready to work in your sandboxes.</p>
                </div>
                <span class="progress-ring">
                  {doneCount} of {steps.length} done
                </span>
              </div>
              <div class="checklist-steps">
                {steps.map((step) => (
                  <div key={step.title} class={step.done ? 'step done' : 'step'}>
                    <div class="step-head">
                      <span class="step-check">
                        <Icon name={step.done ? 'circleCheck' : 'circle'} size={18} />
                      </span>
                      {step.title}
                    </div>
                    <p>{step.text}</p>
                    {!step.done && <div>{step.action}</div>}
                  </div>
                ))}
              </div>
            </section>
          )}

          {sandboxes.length === 0 ? (
            workers.length === 0 && !admin ? (
              <div class="card empty">
                <div class="empty-icon">
                  <Icon name="server" size={24} />
                </div>
                <h2>No room for sandboxes yet</h2>
                <p>This ent server has no machines to run sandboxes on yet. Ask its admin to add one.</p>
              </div>
            ) : workers.length === 0 ? (
              <div class="card empty">
                <div class="empty-icon">
                  <Icon name="server" size={24} />
                </div>
                <h2>Add your first worker</h2>
                <p>
                  ent runs sandboxes on servers you own. Run one command on any Linux machine with KVM, a Hetzner box or the workstation
                  under your desk, and it joins this control plane.
                </p>
                <button
                  type="button"
                  class="btn btn-primary"
                  mix={on('click', () => {
                    addWorkerOpen = true
                    handle.update()
                  })}
                >
                  <Icon name="plus" size={15} />
                  Add worker
                </button>
              </div>
            ) : (
              <div class="card empty">
                <div class="empty-icon">
                  <Icon name="sandbox" size={24} />
                </div>
                <h2>No sandboxes yet</h2>
                <p>Spin up a sandbox here, or from your terminal. Each sandbox is a full Linux system with Claude Code, git and a desktop.</p>
                <div class="row">
                  <button
                    type="button"
                    class="btn btn-primary"
                    disabled={!canCreate}
                    mix={on('click', () => newSandbox.open())}
                  >
                    <Icon name="plus" size={15} />
                    New sandbox
                  </button>
                </div>
                <InstallCli
                  next={
                    <>
                      It signs you in with GitHub, sets up Claude and starts your first sandbox. After that, <code>ent new</code> makes another and <code>ent claude</code> works in it.
                    </>
                  }
                />
                {!canCreate && (
                  <p class="hint">
                    {admin
                      ? 'Your workers are still getting ready. Sandboxes can start once a base image is built.'
                      : 'This server is still getting ready. You can start a sandbox once it is done, usually within a few minutes.'}
                  </p>
                )}
              </div>
            )
          ) : (
            <ul class="card row-list sandbox-list" aria-label="Sandboxes">
              {sandboxes.map(sandboxRow)}
            </ul>
          )}

          {shared.length > 0 && (
            <section class="stack-sm shared-sandboxes" aria-label="Shared with you">
              <h2 class="section-label">Shared with you</h2>
              <ul class="card row-list sandbox-list" aria-label="Sandboxes shared with you">
                {shared.map(sandboxRow)}
              </ul>
            </section>
          )}

          <NewSandboxHost
            opener={newSandbox}
            sizes={sizes}
            customSizes={handle.props.customSizes}
            workers={workers}
            githubInstalled={integrations.github.installed}
            room={user && !user.admin && hasQuota(user.quota) ? quotaRoom(user.quota, liveUsage(user, sandboxes)) : null}
            member={user && !user.admin ? { running: sandboxes.some((sandbox) => sandbox.state === 'running' || sandbox.state === 'starting') } : undefined}
            onCreated={(sandbox) => {
              if (sandboxes.some((existing) => existing.id === sandbox.id)) return
              sandboxes = upsert(sandboxes, sandbox, byNewest)
              handle.update()
            }}
          />
          <AddWorkerDialog
            open={addWorkerOpen}
            knownWorkerIds={workers.map((worker) => worker.id)}
            onClose={() => {
              addWorkerOpen = false
              handle.update()
            }}
          />
          <ConfirmDialog
            open={stopping !== null}
            title={`Stop ${stopping?.name ?? 'sandbox'}?`}
            body="This shuts down the sandbox and ends everything running in it, including terminals, dev servers and Claude sessions. Files on its disk are kept."
            confirmLabel="Stop sandbox"
            confirmIcon="stop"
            onClose={() => {
              stopping = null
              handle.update()
            }}
            onConfirm={async () => {
              if (!stopping) return
              let target = stopping
              stopping = null
              await power(target, 'stop')
            }}
          />
          <ConfirmDialog
            open={deleting !== null}
            title={`Delete ${deleting?.name ?? 'sandbox'}?`}
            body={
              <>
                This permanently deletes the sandbox and its disk, including any uncommitted work. Pushed branches on GitHub are not affected.
              </>
            }
            confirmLabel="Delete sandbox"
            onClose={() => {
              deleting = null
              handle.update()
            }}
            onConfirm={async () => {
              if (!deleting) return
              let target = deleting
              if (await deleteSandbox(target)) {
                let row = listedRowNamed(target.name)
                let next = row ? focusTargetAfter(row) : null
                sandboxes = sandboxes.map((sandbox) => (sandbox.id === target.id ? { ...sandbox, state: 'deleting' } : sandbox))
                deleting = null
                await handle.update()
                whenQuietBacksSettle(() => {
                  let active = document.activeElement
                  let lost = !active || active === document.body || (row !== null && row.contains(active))
                  if (lost && next?.isConnected) next.focus({ preventScroll: true })
                })
              }
            }}
          />
        </div>
      )
    }
  },
)
