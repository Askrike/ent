import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { AddWorkerDialog } from './add-worker-dialog.tsx'
import { api } from './api.ts'
import { since, sizeSummary, transitionalStates } from './format.ts'
import { Icon } from './icons.tsx'
import { subscribe, upsert } from './live.ts'
import { NewSandboxDialog } from './new-sandbox-dialog.tsx'
import { byNewest, canStart, canStop, deleteSandbox, powerSandbox, sandboxHref, settledSandbox } from './sandbox-actions.ts'
import { quotaRoom } from './capacity.ts'
import { QuotaMeters, hasQuota } from './quota.tsx'
import type { Integrations, Sandbox, Size, User, Worker } from './types.ts'
import { CodeBlock, ConfirmDialog, SandboxStatusPill } from './ui.tsx'

function liveUsage(user: User, sandboxes: Sandbox[]) {
  let usage = { cpus: 0, memoryMB: 0, diskGB: 0, sandboxes: 0 }
  for (let sandbox of sandboxes) {
    if (sandbox.userId && sandbox.userId !== user.id) continue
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

export const SandboxesView = clientEntry(
  import.meta.url,
  function SandboxesView(
    handle: Handle<{ sandboxes: Sandbox[]; workers: Worker[]; sizes: Size[]; integrations: Integrations; baseUrl: string; user?: User; now: number }>,
  ) {
    let sandboxes = [...handle.props.sandboxes].sort(byNewest)
    let workers = handle.props.workers
    let now = handle.props.now
    let newOpen = false
    let addWorkerOpen = false
    let deleting: Sandbox | null = null
    let stopping: Sandbox | null = null
    let busy = new Set<string>()

    async function resync() {
      try {
        let [nextSandboxes, nextWorkers] = await Promise.all([api<Sandbox[]>('/api/v1/sandboxes'), api<Worker[]>('/api/v1/nodes')])
        sandboxes = (nextSandboxes ?? []).sort(byNewest)
        workers = nextWorkers ?? []
        handle.update()
      } catch {}
    }

    handle.queueTask(() => {
      now = Date.now()
      let timer = setInterval(() => {
        now = Date.now()
        handle.update()
      }, 15_000)
      handle.signal.addEventListener('abort', () => clearInterval(timer))
      subscribe((event) => {
        if (event.type === 'sandbox') sandboxes = upsert(sandboxes, event.sandbox, byNewest)
        else if (event.type === 'sandbox.deleted') sandboxes = sandboxes.filter((sandbox) => sandbox.id !== event.deleted)
        else if (event.type === 'node') workers = upsert(workers, event.node)
        else if (event.type === 'node.deleted') workers = workers.filter((worker) => worker.id !== event.deleted)
        else if (event.type === 'resync') return void resync()
        handle.update()
      }, handle.signal)
      if (sandboxes.some((sandbox) => transitionalStates.has(sandbox.state))) void resync()
      handle.update()
    })

    async function power(sandbox: Sandbox, action: 'start' | 'stop') {
      busy.add(sandbox.id)
      handle.update()
      let updated = await powerSandbox(sandbox, action)
      busy.delete(sandbox.id)
      let current = sandboxes.find((existing) => existing.id === sandbox.id)
      if (updated) sandboxes = upsert(sandboxes, settledSandbox(current, sandbox, updated), byNewest)
      handle.update()
    }

    return () => {
      let { integrations, sizes, user } = handle.props
      let admin = !user || user.admin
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
          text: admin ? 'One click creates a GitHub App so sandboxes can clone and push.' : 'Install the båt GitHub App on your account so sandboxes can clone and push.',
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
        <div class="page">
          <div class="page-header">
            <div>
              <h1 class="page-title">Sandboxes</h1>
              <p class="page-subtitle">Persistent microVMs for your coding agents, on your own hardware.</p>
            </div>
            <button
              type="button"
              class="btn btn-primary"
              disabled={workers.length === 0}
              title={workers.length === 0 ? 'Add a worker first' : undefined}
              mix={on('click', () => {
                newOpen = true
                handle.update()
              })}
            >
              <Icon name="plus" size={15} />
              New sandbox
            </button>
          </div>

          {user && !user.admin && hasQuota(user.quota) && (
            <section class="card quota-card" aria-label="Your quota">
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
                  <p class="muted small">A few one-time steps and your agents are ready to sail.</p>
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
                <h2>No workers yet</h2>
                <p>Sandboxes run on servers the admin of this båt server adds. Ask them to add a worker.</p>
              </div>
            ) : workers.length === 0 ? (
              <div class="card empty">
                <div class="empty-icon">
                  <Icon name="server" size={24} />
                </div>
                <h2>Add your first worker</h2>
                <p>
                  båt runs sandboxes on servers you own. Run one command on any Linux machine with KVM, a Hetzner box or the workstation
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
                <p>Spin up a sandbox here, or from your terminal. Each one is a full Linux VM with Claude Code, git and a desktop.</p>
                <div class="row">
                  <button
                    type="button"
                    class="btn btn-primary"
                    disabled={!canCreate}
                    mix={on('click', () => {
                      newOpen = true
                      handle.update()
                    })}
                  >
                    <Icon name="plus" size={15} />
                    New sandbox
                  </button>
                </div>
                <CodeBlock code={'bat new\nbat use salty-sloop\nbat claude'} />
                {!canCreate && <p class="hint">Your workers are still getting ready. Sandboxes can start once a base image is built.</p>}
              </div>
            )
          ) : (
            <div class="card table-card">
              <table class="table">
                <thead>
                  <tr>
                    <th>Name</th>
                    <th>Status</th>
                    <th class="worker-col">Worker</th>
                    <th class="hide-md">Size</th>
                    <th class="hide-sm">Uptime</th>
                    <th class="hide-md">Ports</th>
                    <th class="actions">
                      <span class="faint">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {sandboxes.map((sandbox) => {
                    let running = sandbox.state === 'running'
                    let isBusy = busy.has(sandbox.id)
                    let ports = sandbox.ports ?? []
                    let repos = sandbox.repos ?? []
                    return (
                      <tr key={sandbox.id}>
                        <td>
                          <div class="name-cell">
                            <div style={{ minWidth: 0 }}>
                              <a class="name truncate sandbox-name" href={sandboxHref(sandbox)} title={sandbox.name}>
                                {sandbox.name}
                              </a>
                              {admin && user && sandbox.owner && sandbox.userId !== user.id && (
                                <span class="owner-label" title={`Owned by ${sandbox.owner}`} style={{ marginLeft: '8px' }}>
                                  <Icon name="user" size={11} />
                                  {sandbox.owner}
                                </span>
                              )}
                              {sandbox.state === 'error' && sandbox.error ? (
                                <div class="sub truncate" style={{ maxWidth: '240px', color: 'var(--danger)' }}>
                                  {sandbox.error}
                                </div>
                              ) : repos.length > 0 ? (
                                <div class="sub truncate" style={{ maxWidth: '240px' }}>
                                  {repos.join(', ')}
                                </div>
                              ) : (
                                sandbox.template && (
                                  <div class="sub truncate" style={{ maxWidth: '240px' }}>
                                    from {sandbox.template}
                                  </div>
                                )
                              )}
                            </div>
                          </div>
                        </td>
                        <td>
                          <SandboxStatusPill sandbox={sandbox} />
                        </td>
                        <td class="worker-col">
                          {admin ? (
                            <a
                              class="muted truncate worker-cell"
                              href={`/workers/${encodeURIComponent(sandbox.nodeName || sandbox.nodeId)}`}
                              title={sandbox.nodeName || undefined}
                            >
                              {sandbox.nodeName || '—'}
                            </a>
                          ) : (
                            <span class="muted truncate worker-cell" title={sandbox.nodeName || undefined}>
                              {sandbox.nodeName || '—'}
                            </span>
                          )}
                        </td>
                        <td class="hide-md">
                          <div class="nowrap num">
                            <span style={{ textTransform: 'capitalize' }}>{sandbox.size || 'custom'}</span>
                          </div>
                          <div class="sub num nowrap">
                            {sizeSummary(sandbox)}
                          </div>
                        </td>
                        <td class="hide-sm num muted nowrap">{running && !sandbox.workerOffline ? since(sandbox.startedAt, now) ?? '—' : '—'}</td>
                        <td class="hide-md">
                          <div class="row">
                            {ports.length === 0 && <span class="faint">—</span>}
                            {ports.slice(0, 2).map((port) => (
                              <a key={port.port} class="chip" href={sandboxHref(sandbox, 'ports')} title={port.public ? 'Public' : 'Private'}>
                                <Icon name={port.public ? 'globe' : 'lock'} size={11} />
                                {port.port}
                              </a>
                            ))}
                            {ports.length > 2 && <span class="chip">+{ports.length - 2}</span>}
                          </div>
                        </td>
                        <td class="actions">
                          <div class="row-actions">
                            <a
                              class="icon-btn hide-sm"
                              href={sandboxHref(sandbox, 'terminal')}
                              title="Open terminal"
                              aria-label={`Open terminal for ${sandbox.name}`}
                            >
                              <Icon name="terminal" size={15} />
                            </a>
                            <a class="icon-btn hide-sm" href={sandboxHref(sandbox, 'desktop')} title="Open desktop" aria-label={`Open desktop for ${sandbox.name}`}>
                              <Icon name="monitor" size={15} />
                            </a>
                            {canStart(sandbox) ? (
                              <button
                                type="button"
                                class="icon-btn"
                                title="Start"
                                aria-label={`Start ${sandbox.name}`}
                                disabled={isBusy || sandbox.workerOffline}
                                mix={on('click', () => power(sandbox, 'start'))}
                              >
                                <Icon name="play" size={15} />
                              </button>
                            ) : (
                              <button
                                type="button"
                                class="icon-btn"
                                title="Stop"
                                aria-label={`Stop ${sandbox.name}`}
                                disabled={isBusy || !canStop(sandbox) || sandbox.workerOffline}
                                mix={on('click', () => {
                                  stopping = sandbox
                                  handle.update()
                                })}
                              >
                                <Icon name="stop" size={15} />
                              </button>
                            )}
                            <button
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
                            </button>
                          </div>
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          )}

          <NewSandboxDialog
            open={newOpen}
            onClose={() => {
              newOpen = false
              handle.update()
            }}
            sizes={sizes}
            workers={workers}
            githubInstalled={integrations.github.installed}
            room={user && !user.admin && hasQuota(user.quota) ? quotaRoom(user.quota, liveUsage(user, sandboxes)) : null}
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
            body="This shuts down the VM and ends everything running in it, including terminals, dev servers and Claude sessions. Files on its disk are kept."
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
                This permanently destroys the VM and its disk, including any uncommitted work. Pushed branches on GitHub are not affected.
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
                sandboxes = sandboxes.map((sandbox) => (sandbox.id === target.id ? { ...sandbox, state: 'deleting' } : sandbox))
                deleting = null
                handle.update()
              }
            }}
          />
        </div>
      )
    }
  },
)
