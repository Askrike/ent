import { clientEntry, navigate, on, updateUrl } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { formatDate, formatDisk, formatMemory, since, timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { subscribe, upsert } from './live.ts'
import { byNewest, sandboxHref } from './sandbox-actions.ts'
import { toast } from './toast.ts'
import type { NodeState, Sandbox, Worker } from './types.ts'
import { ConfirmDialog, Dialog, ErrorText, Spinner, StatusPill } from './ui.tsx'
import { ImageStatusPanel, WorkerCapacity, workerHref, workerProblem } from './worker-parts.tsx'

export const WorkerView = clientEntry(import.meta.url, function WorkerView(handle: Handle<{ worker: Worker; sandboxes: Sandbox[]; now: number }>) {
  let worker = handle.props.worker
  let sandboxes = [...handle.props.sandboxes].sort(byNewest)
  let now = handle.props.now
  let busy: string | null = null
  let confirmDelete = false
  let renameOpen = false

  handle.queueTask(() => {
    now = Date.now()
    let timer = setInterval(() => {
      now = Date.now()
      handle.update()
    }, 15_000)
    handle.signal.addEventListener('abort', () => clearInterval(timer))
    subscribe((event) => {
      if (event.type === 'node' && event.node.id === worker.id) worker = event.node
      else if (event.type === 'node.deleted' && event.deleted === worker.id) {
        toast.info(`${worker.name} was removed`)
        navigate('/workers')
        return
      } else if (event.type === 'sandbox') {
        if (event.sandbox.nodeId === worker.id) sandboxes = upsert(sandboxes, event.sandbox, byNewest)
        else sandboxes = sandboxes.filter((sandbox) => sandbox.id !== event.sandbox.id)
      } else if (event.type === 'sandbox.deleted') sandboxes = sandboxes.filter((sandbox) => sandbox.id !== event.deleted)
      else return
      handle.update()
    }, handle.signal)
    handle.update()
  })

  async function run(label: string, task: () => Promise<void>) {
    busy = label
    handle.update()
    try {
      await task()
    } catch (error) {
      toast.error(`Could not ${label}`, errorMessage(error))
    }
    busy = null
    handle.update()
  }

  function setState(state: NodeState) {
    return run(state === 'draining' ? 'drain' : 'resume', async () => {
      worker = await api<Worker>(`/api/v1/nodes/${worker.id}`, { method: 'PATCH', body: { state } })
      toast.success(state === 'draining' ? `Draining ${worker.name}` : `${worker.name} is accepting sandboxes`, state === 'draining' ? 'Running sandboxes keep running. New ones go elsewhere.' : undefined)
    })
  }

  return () => {
    let problem = workerProblem(worker)
    let { info, stats } = worker
    return (
      <div class="page">
        <nav class="breadcrumb" aria-label="Breadcrumb">
          <a href="/workers">Workers</a>
          <Icon name="chevronRight" size={13} />
          <span class="mono">{worker.name}</span>
        </nav>
        <div class="detail-header">
          <div class="detail-title">
            <div class={worker.connected ? 'avatar' : 'avatar muted-avatar'}>
              <Icon name="server" size={20} />
            </div>
            <div style={{ minWidth: 0 }}>
              <div class="row">
                <h1 class="truncate">{worker.name}</h1>
                <button
                  type="button"
                  class="icon-btn"
                  title="Rename"
                  aria-label="Rename worker"
                  mix={on('click', () => {
                    renameOpen = true
                    handle.update()
                  })}
                >
                  <Icon name="pencil" size={14} />
                </button>
                <StatusPill state={worker.state} />
                {worker.schedulable && <span class="badge success">Accepting sandboxes</span>}
              </div>
              <div class="sub">
                {info.hostname} · {worker.address || 'no address'} · joined {timeAgo(worker.createdAt, now)}
              </div>
            </div>
          </div>
          <div class="row">
            {worker.state === 'draining' ? (
              <button type="button" class="btn" disabled={busy !== null} mix={on('click', () => setState('online'))}>
                {busy === 'resume' ? <Spinner /> : <Icon name="play" size={14} />}
                Resume
              </button>
            ) : (
              <button type="button" class="btn" disabled={busy !== null || !worker.connected} mix={on('click', () => setState('draining'))}>
                {busy === 'drain' ? <Spinner /> : <Icon name="pause" size={14} />}
                Drain
              </button>
            )}
            <button
              type="button"
              class="btn"
              disabled={busy !== null || !worker.connected || worker.image.state === 'building'}
              mix={on('click', () =>
                run('rebuild the image', async () => {
                  await api(`/api/v1/nodes/${worker.id}/image/rebuild`, { method: 'POST' })
                  toast.success('Rebuilding the base image', 'Progress shows up here live.')
                }),
              )}
            >
              {busy === 'rebuild the image' ? <Spinner /> : <Icon name="layers" size={14} />}
              Rebuild image
            </button>
            <button
              type="button"
              class="btn btn-danger"
              mix={on('click', () => {
                confirmDelete = true
                handle.update()
              })}
            >
              <Icon name="trash" size={14} />
              Remove
            </button>
          </div>
        </div>

        {problem && (
          <div class="callout warn" style={{ marginBottom: '20px' }}>
            <Icon name="alert" />
            <span>{problem}</span>
          </div>
        )}

        <div class="stat-tiles" style={{ marginBottom: '16px' }}>
          <div class="stat-tile">
            <span class="stat-label">
              <Icon name="activity" size={13} />
              CPU usage
            </span>
            <span class="stat-value">{worker.connected ? `${stats.cpuPercent.toFixed(0)}%` : '—'}</span>
          </div>
          <div class="stat-tile">
            <span class="stat-label">
              <Icon name="cpu" size={13} />
              Load (1 min)
            </span>
            <span class="stat-value">{worker.connected ? stats.load1.toFixed(2) : '—'}</span>
          </div>
          <div class="stat-tile">
            <span class="stat-label">
              <Icon name="memory" size={13} />
              Host memory used
            </span>
            <span class="stat-value">
              {worker.connected ? formatMemory(stats.memUsedMB) : '—'}
              <span>/ {formatMemory(info.memoryMB)}</span>
            </span>
          </div>
          <div class="stat-tile">
            <span class="stat-label">
              <Icon name="disk" size={13} />
              Disk free
            </span>
            <span class="stat-value">
              {formatDisk(stats.diskFreeGB)}
              <span>/ {formatDisk(info.diskGB)}</span>
            </span>
          </div>
        </div>

        <div class="grid-2">
          <section class="card">
            <div class="card-header">
              <h2 class="card-title">
                <Icon name="activity" />
                Capacity
              </h2>
              <span class="hint">
                {worker.running} running · {worker.sandboxes} total
              </span>
            </div>
            <div class="card-body stack">
              <WorkerCapacity worker={worker} />
              <ImageStatusPanel worker={worker} />
            </div>
          </section>
          <section class="card">
            <div class="card-header">
              <h2 class="card-title">
                <Icon name="info" />
                System
              </h2>
            </div>
            <div class="card-body">
              <dl class="kv">
                <dt>CPU</dt>
                <dd>
                  {info.cpuModel || '—'} <span class="faint">({info.cpus} threads)</span>
                </dd>
                <dt>Memory</dt>
                <dd>{formatMemory(info.memoryMB)}</dd>
                <dt>Disk</dt>
                <dd>{formatDisk(info.diskGB)}</dd>
                <dt>OS</dt>
                <dd>
                  {info.os || '—'} · {info.arch}
                </dd>
                <dt>Kernel</dt>
                <dd class="mono small">{info.kernel || '—'}</dd>
                <dt>Virtualization</dt>
                <dd>
                  {info.kvm ? <span class="badge success">KVM</span> : <span class="badge warn">No KVM</span>} {info.hypervisor && <span class="faint">{info.hypervisor}</span>}
                </dd>
                <dt>Agent</dt>
                <dd class="mono small">{info.version || '—'}</dd>
                <dt>Last seen</dt>
                <dd>{worker.connected ? 'Connected now' : timeAgo(worker.lastSeenAt, now)}</dd>
                <dt>Joined</dt>
                <dd>{formatDate(worker.createdAt)}</dd>
              </dl>
            </div>
          </section>
        </div>

        <div class="section-title">
          <h2>Sandboxes on this worker</h2>
        </div>
        {sandboxes.length === 0 ? (
          <div class="card card-body muted">No sandboxes are scheduled on {worker.name}.</div>
        ) : (
          <div class="card table-card">
            <table class="table">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Status</th>
                  <th class="hide-sm">Size</th>
                  <th class="hide-sm">Uptime</th>
                </tr>
              </thead>
              <tbody>
                {sandboxes.map((sandbox) => (
                  <tr key={sandbox.id}>
                    <td>
                      <div class="name-cell">
                        <div class={sandbox.state === 'running' ? 'avatar' : 'avatar muted-avatar'}>
                          <Icon name="sandbox" size={15} />
                        </div>
                        <a class="name" href={sandboxHref(sandbox)}>
                          {sandbox.name}
                        </a>
                      </div>
                    </td>
                    <td>
                      <StatusPill state={sandbox.state} />
                    </td>
                    <td class="hide-sm muted num">
                      {sandbox.cpus} vCPU · {formatMemory(sandbox.memoryMB)} · {sandbox.diskGB} GB
                    </td>
                    <td class="hide-sm muted num">{sandbox.state === 'running' ? (since(sandbox.startedAt, now) ?? '—') : '—'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}

        <Dialog
          open={renameOpen}
          onClose={() => {
            renameOpen = false
            handle.update()
          }}
          icon="pencil"
          title="Rename worker"
          footer={
            <>
              <button
                type="button"
                class="btn btn-ghost"
                mix={on('click', () => {
                  renameOpen = false
                  handle.update()
                })}
              >
                Cancel
              </button>
              <button type="submit" form="rename-worker-form" class="btn btn-primary" disabled={busy !== null}>
                {busy === 'rename' && <Spinner />}
                Rename
              </button>
            </>
          }
        >
          <form
            id="rename-worker-form"
            mix={on('submit', (event) => {
              event.preventDefault()
              let name = String(new FormData(event.currentTarget).get('name') ?? '').trim()
              run('rename', async () => {
                worker = await api<Worker>(`/api/v1/nodes/${worker.id}`, { method: 'PATCH', body: { name } })
                renameOpen = false
                toast.success(`Renamed to ${worker.name}`)
                updateUrl(workerHref(worker), { signal: handle.signal }).catch(() => {})
              })
            })}
          >
            <label class="field">
              <span class="label">Name</span>
              <input class="input mono" name="name" defaultValue={worker.name} required autofocus pattern="[a-z0-9]([a-z0-9\-]{0,38}[a-z0-9])?" />
              <span class="hint">Lowercase letters, digits and dashes. Used by <code>bat new --node</code>.</span>
            </label>
          </form>
        </Dialog>

        <ConfirmDialog
          open={confirmDelete}
          title={`Remove ${worker.name}?`}
          body={
            sandboxes.length > 0 ? (
              <div class="stack-sm">
                <span>
                  {worker.name} still has {sandboxes.length} sandbox{sandboxes.length === 1 ? '' : 'es'}. Removing it forgets them too; their VMs stay on
                  the server until you clean them up there.
                </span>
                <ErrorText message="This cannot be undone." />
              </div>
            ) : (
              `The server is disconnected and forgotten. To add it back later, run the install command again.`
            )
          }
          confirmLabel="Remove worker"
          onClose={() => {
            confirmDelete = false
            handle.update()
          }}
          onConfirm={async () => {
            try {
              await api(`/api/v1/nodes/${worker.id}${sandboxes.length > 0 ? '?force=true' : ''}`, { method: 'DELETE' })
              toast.success(`Removed ${worker.name}`)
              confirmDelete = false
              navigate('/workers')
            } catch (error) {
              toast.error('Could not remove worker', errorMessage(error))
            }
          }}
        />
      </div>
    )
  }
})
