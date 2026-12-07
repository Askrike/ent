import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { AddWorkerDialog } from './add-worker-dialog.tsx'
import { api } from './api.ts'
import { formatMemory, timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { subscribe, upsert } from './live.ts'
import type { Worker } from './types.ts'
import { StatusPill } from './ui.tsx'
import { ImageStatusPanel, WorkerCapacity, byCreated, workerHref, workerProblem } from './worker-parts.tsx'

export const WorkersView = clientEntry(import.meta.url, function WorkersView(handle: Handle<{ workers: Worker[]; now: number }>) {
  let workers = [...handle.props.workers].sort(byCreated)
  let now = handle.props.now
  let addOpen = false

  handle.queueTask(() => {
    now = Date.now()
    let timer = setInterval(() => {
      now = Date.now()
      handle.update()
    }, 15_000)
    handle.signal.addEventListener('abort', () => clearInterval(timer))
    subscribe((event) => {
      if (event.type === 'node') workers = upsert(workers, event.node, byCreated)
      else if (event.type === 'node.deleted') workers = workers.filter((worker) => worker.id !== event.deleted)
      else if (event.type === 'resync') {
        api<Worker[]>('/api/v1/nodes')
          .then((fresh) => {
            workers = (fresh ?? []).sort(byCreated)
            handle.update()
          })
          .catch(() => {})
        return
      } else return
      handle.update()
    }, handle.signal)
    handle.update()
  })

  return () => {
    let totalCpus = workers.reduce((sum, worker) => sum + worker.info.cpus, 0)
    let allocCpus = workers.reduce((sum, worker) => sum + worker.allocCPUs, 0)
    let totalMemory = workers.reduce((sum, worker) => sum + worker.info.memoryMB, 0)
    let running = workers.reduce((sum, worker) => sum + worker.running, 0)
    let online = workers.filter((worker) => worker.connected).length

    return (
      <div class="page">
        <div class="page-header">
          <div>
            <h1 class="page-title">Workers</h1>
            <p class="page-subtitle">Servers that run your sandboxes. Add as many as you like; båt schedules across them.</p>
          </div>
          <button
            type="button"
            class="btn btn-primary"
            mix={on('click', () => {
              addOpen = true
              handle.update()
            })}
          >
            <Icon name="plus" size={15} />
            Add worker
          </button>
        </div>

        {workers.length > 0 && (
          <div class="stat-tiles" style={{ marginBottom: '20px' }}>
            <div class="stat-tile">
              <span class="stat-label">
                <Icon name="server" size={13} />
                Workers online
              </span>
              <span class="stat-value">
                {online}
                <span>/ {workers.length}</span>
              </span>
            </div>
            <div class="stat-tile">
              <span class="stat-label">
                <Icon name="cpu" size={13} />
                vCPUs allocated
              </span>
              <span class="stat-value">
                {allocCpus}
                <span>/ {totalCpus}</span>
              </span>
            </div>
            <div class="stat-tile">
              <span class="stat-label">
                <Icon name="memory" size={13} />
                Total memory
              </span>
              <span class="stat-value">{formatMemory(totalMemory)}</span>
            </div>
            <div class="stat-tile">
              <span class="stat-label">
                <Icon name="sandbox" size={13} />
                Sandboxes running
              </span>
              <span class="stat-value">{running}</span>
            </div>
          </div>
        )}

        {workers.length === 0 ? (
          <div class="card empty">
            <div class="empty-icon">
              <Icon name="server" size={24} />
            </div>
            <h2>No workers yet</h2>
            <p>Any Linux server with KVM can be a worker: a dedicated box at Hetzner or OVH, a cloud VM with nested virtualization, or a spare machine at home.</p>
            <button
              type="button"
              class="btn btn-primary"
              mix={on('click', () => {
                addOpen = true
                handle.update()
              })}
            >
              <Icon name="plus" size={15} />
              Add your first worker
            </button>
          </div>
        ) : (
          <div class="workers-grid">
            {workers.map((worker) => {
              let problem = workerProblem(worker)
              return (
                <article key={worker.id} class="card worker-card">
                  <div class="worker-card-head">
                    <div class={worker.connected ? 'avatar' : 'avatar muted-avatar'}>
                      <Icon name="server" size={16} />
                    </div>
                    <div class="spacer" style={{ minWidth: 0 }}>
                      <div class="row">
                        <a class="title" href={workerHref(worker)}>
                          {worker.name}
                        </a>
                        <StatusPill state={worker.state} />
                      </div>
                      <div class="sub truncate">
                        {worker.info.cpuModel || worker.info.hostname} · {worker.info.cpus} CPUs · {formatMemory(worker.info.memoryMB)}
                      </div>
                    </div>
                    <a class="icon-btn" href={workerHref(worker)} aria-label={`Open ${worker.name}`}>
                      <Icon name="chevronRight" size={16} />
                    </a>
                  </div>
                  <div class="worker-meters">
                    <WorkerCapacity worker={worker} />
                    {worker.image.state !== 'ready' && <ImageStatusPanel worker={worker} />}
                    {problem && worker.image.state === 'ready' && (
                      <div class="callout warn">
                        <Icon name="alert" />
                        <span>{problem}</span>
                      </div>
                    )}
                  </div>
                  <div class="worker-card-foot">
                    <span class="stat">
                      <Icon name="sandbox" size={13} />
                      {worker.running}/{worker.sandboxes} running
                    </span>
                    {worker.connected ? (
                      <>
                        <span class="stat">
                          <Icon name="activity" size={13} />
                          {worker.stats.cpuPercent.toFixed(0)}% CPU
                        </span>
                        <span class="stat hide-sm">load {worker.stats.load1.toFixed(2)}</span>
                      </>
                    ) : (
                      <span class="stat">Last seen {timeAgo(worker.lastSeenAt, now)}</span>
                    )}
                    <span class="spacer" />
                    <span class="faint mono small">{worker.info.version}</span>
                  </div>
                </article>
              )
            })}
          </div>
        )}

        <AddWorkerDialog
          open={addOpen}
          knownWorkerIds={workers.map((worker) => worker.id)}
          onClose={() => {
            addOpen = false
            handle.update()
          }}
        />
      </div>
    )
  }
})
