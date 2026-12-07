import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { AddWorkerDialog } from './add-worker-dialog.tsx'
import { api } from './api.ts'
import { formatMemory, since } from './format.ts'
import { Icon } from './icons.tsx'
import { subscribe, upsert } from './live.ts'
import { NewSandboxDialog } from './new-sandbox-dialog.tsx'
import { byNewest, canStart, canStop, deleteSandbox, powerSandbox, sandboxHref } from './sandbox-actions.ts'
import type { Integrations, Sandbox, Size, Worker } from './types.ts'
import { CodeBlock, ConfirmDialog, StatusPill } from './ui.tsx'

export const SandboxesView = clientEntry(
  import.meta.url,
  function SandboxesView(
    handle: Handle<{ sandboxes: Sandbox[]; workers: Worker[]; sizes: Size[]; integrations: Integrations; baseUrl: string; now: number }>,
  ) {
    let sandboxes = [...handle.props.sandboxes].sort(byNewest)
    let workers = handle.props.workers
    let now = handle.props.now
    let newOpen = false
    let addWorkerOpen = false
    let deleting: Sandbox | null = null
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
      handle.update()
    })

    async function power(sandbox: Sandbox, action: 'start' | 'stop') {
      busy.add(sandbox.id)
      handle.update()
      let updated = await powerSandbox(sandbox, action)
      busy.delete(sandbox.id)
      if (updated) sandboxes = upsert(sandboxes, updated, byNewest)
      handle.update()
    }

    return () => {
      let { integrations, sizes } = handle.props
      let steps = [
        {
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
          done: integrations.github.installed,
          icon: 'github' as const,
          title: 'Connect GitHub',
          text: 'One click creates a private GitHub App so sandboxes can clone and push.',
          action: (
            <a class="btn btn-sm" href="/settings#github">
              Connect
            </a>
          ),
        },
        {
          done: integrations.claude.configured,
          icon: 'sparkles' as const,
          title: 'Add Claude Code',
          text: 'Paste a token from claude setup-token to sign every sandbox in.',
          action: (
            <a class="btn btn-sm" href="/settings#claude">
              Add token
            </a>
          ),
        },
      ]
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
            workers.length === 0 ? (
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
                <CodeBlock code={'bat new\nbat claude salty-sloop'} />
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
                    <th class="hide-sm">Worker</th>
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
                            <div class={running ? 'avatar' : 'avatar muted-avatar'}>
                              <Icon name="sandbox" size={16} />
                            </div>
                            <div style={{ minWidth: 0 }}>
                              <a class="name" href={sandboxHref(sandbox)}>
                                {sandbox.name}
                              </a>
                              <div class="sub truncate" style={{ maxWidth: '240px' }}>
                                {sandbox.state === 'error' && sandbox.error ? (
                                  <span style={{ color: 'var(--danger)' }}>{sandbox.error}</span>
                                ) : repos.length ? (
                                  repos.join(', ')
                                ) : (
                                  <span class="mono">{sandbox.id}</span>
                                )}
                              </div>
                            </div>
                          </div>
                        </td>
                        <td>
                          <StatusPill state={sandbox.state} />
                        </td>
                        <td class="hide-sm nowrap">
                          <a class="muted" href={`/workers/${encodeURIComponent(sandbox.nodeName || sandbox.nodeId)}`}>
                            {sandbox.nodeName || '—'}
                          </a>
                        </td>
                        <td class="hide-md">
                          <div class="nowrap num">
                            <span style={{ textTransform: 'capitalize' }}>{sandbox.size || 'custom'}</span>
                          </div>
                          <div class="sub num nowrap">
                            {sandbox.cpus} vCPU · {formatMemory(sandbox.memoryMB)} · {sandbox.diskGB} GB
                          </div>
                        </td>
                        <td class="hide-sm num muted nowrap">{running ? since(sandbox.startedAt, now) ?? '—' : '—'}</td>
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
                              class="icon-btn"
                              href={sandboxHref(sandbox, 'terminal')}
                              title="Open terminal"
                              aria-label={`Open terminal for ${sandbox.name}`}
                              aria-disabled={running ? undefined : 'true'}
                            >
                              <Icon name="terminal" size={15} />
                            </a>
                            <a class="icon-btn" href={sandboxHref(sandbox, 'desktop')} title="Open desktop" aria-label={`Open desktop for ${sandbox.name}`}>
                              <Icon name="monitor" size={15} />
                            </a>
                            {canStart(sandbox) ? (
                              <button
                                type="button"
                                class="icon-btn"
                                title="Start"
                                aria-label={`Start ${sandbox.name}`}
                                disabled={isBusy}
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
                                disabled={isBusy || !canStop(sandbox)}
                                mix={on('click', () => power(sandbox, 'stop'))}
                              >
                                <Icon name="stop" size={15} />
                              </button>
                            )}
                            <button
                              type="button"
                              class="icon-btn danger"
                              title="Delete"
                              aria-label={`Delete ${sandbox.name}`}
                              disabled={sandbox.state === 'deleting'}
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
            onCreated={(sandbox) => {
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
