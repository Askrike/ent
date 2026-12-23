import { clientEntry, navigate, on, updateUrl } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { freeDiskGB, minimumSize } from './capacity.ts'
import { formatDate, formatDisk, formatMemory, since, sizeSummary, timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { subscribe, upsert } from './live.ts'
import { byNewest, sandboxHref } from './sandbox-actions.ts'
import { toast } from './toast.ts'
import type { NodeState, Sandbox, Worker } from './types.ts'
import { ConfirmDialog, ErrorText, RenameDialog, Spinner, StatTile, StatusPill } from './ui.tsx'
import { ImageStatusPanel, SchedulingBadge, WorkerCapacity, workerHref, workerProblem } from './worker-parts.tsx'
import { every } from './poll.ts'

export const WorkerView = clientEntry(import.meta.url, function WorkerView(handle: Handle<{ worker: Worker; sandboxes: Sandbox[]; now: number; zone: string }>) {
  let worker = handle.props.worker
  let sandboxes = [...handle.props.sandboxes].sort(byNewest)
  let now = handle.props.now
  let busy: string | null = null
  let confirmDelete = false
  let renameOpen = false
  let groupOpen = false
  let reserveOpen = false

  handle.queueTask(() => {
    now = Date.now()
    every(15_000, handle.signal, () => {
      now = Date.now()
      handle.update()
    })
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
    if (busy !== null) return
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
      toast.success(state === 'draining' ? `Draining ${worker.name}` : `${worker.name} is accepting sandboxes`, state === 'draining' ? 'Running sandboxes keep running. New ones go elsewhere, and stopped ones move to another worker in the group when started.' : undefined)
    })
  }

  return () => {
    let problem = workerProblem(worker)
    let { info, stats } = worker
    return (
      <div class="page">
        <nav class="breadcrumb" aria-label="Breadcrumb">
          <a href="/admin">Admin</a>
          <Icon name="chevronRight" size={13} />
          <a href="/workers">Workers</a>
          <Icon name="chevronRight" size={13} />
          <span class="truncate">{worker.name}</span>
        </nav>
        <div class="detail-header">
          <div class="detail-title">
            <div style={{ minWidth: 0 }}>
              <div class="row">
                <div class="row title-row">
                  <h1 class="truncate" title={worker.name}>{worker.name}</h1>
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
                </div>
                <SchedulingBadge worker={worker} />
              </div>
              <div class="sub">
                group {worker.group} · {info.hostname} · {worker.address || 'no address'} · joined {timeAgo(worker.createdAt, now)}
              </div>
            </div>
          </div>
          <div class="row">
            {worker.state === 'draining' ? (
              <button type="button" class="btn" aria-busy={busy === 'resume' ? 'true' : undefined} mix={on('click', () => setState('online'))}>
                {busy === 'resume' ? <Spinner /> : <Icon name="play" size={14} />}
                Resume
              </button>
            ) : (
              <button type="button" class="btn" disabled={!worker.connected} aria-busy={busy === 'drain' ? 'true' : undefined} mix={on('click', () => setState('draining'))}>
                {busy === 'drain' ? <Spinner /> : <Icon name="pause" size={14} />}
                Drain
              </button>
            )}
            <button
              type="button"
              class="btn"
              disabled={!worker.connected}
              aria-disabled={worker.image.state === 'building' ? 'true' : undefined}
              aria-busy={busy === 'rebuild the image' ? 'true' : undefined}
              mix={on('click', () => {
                if (worker.image.state === 'building') return
                return run('rebuild the image', async () => {
                  await api(`/api/v1/nodes/${worker.id}/image/rebuild`, { method: 'POST' })
                  toast.success('Rebuilding the base image', 'Progress shows up here live.')
                })
              })}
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
          <StatTile label="CPU usage">{worker.connected ? `${stats.cpuPercent.toFixed(0)}%` : '—'}</StatTile>
          <StatTile label="Load (1 min)">{worker.connected ? stats.load1.toFixed(2) : '—'}</StatTile>
          <StatTile label="Host memory used">
            {worker.connected ? formatMemory(stats.memUsedMB) : '—'}
            <span>/ {formatMemory(info.memoryMB)}</span>
          </StatTile>
          <StatTile label="Disk free">
            {formatDisk(stats.diskFreeGB)}
            <span>/ {formatDisk(info.diskGB)}</span>
          </StatTile>
        </div>

        <div class="grid-2">
          <section class="card">
            <div class="card-header">
              <h2 class="card-title">
                Capacity
              </h2>
              <span class="hint">
                {worker.connected ? `${worker.running} running · ${worker.sandboxes} total` : `${worker.sandboxes} total, unreachable while offline`}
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
                System
              </h2>
            </div>
            <div class="card-body">
              <dl class="kv">
                <dt>Group</dt>
                <dd>
                  <div class="row-wrap">
                    <span class="mono">{worker.group}</span>
                    <button
                      type="button"
                      class="icon-btn"
                      title="Change group"
                      aria-label="Change group"
                      mix={on('click', () => {
                        groupOpen = true
                        handle.update()
                      })}
                    >
                      <Icon name="pencil" size={13} />
                    </button>
                  </div>
                </dd>
                <dt>CPU</dt>
                <dd>
                  {info.cpuModel || '—'} <span class="faint">({info.cpus} threads)</span>
                </dd>
                <dt>Memory</dt>
                <dd>{formatMemory(info.memoryMB)}</dd>
                <dt>Kept for host</dt>
                <dd>
                  <div class="row-wrap">
                    <span>
                      {formatMemory(worker.reservedMemoryMB)} memory · {formatDisk(info.reservedDiskGB ?? 5)} disk{' '}
                      <span class="faint">{worker.reservedMemoryOverrideMB ? '(set here)' : "(worker’s own)"}</span>
                    </span>
                    <button
                      type="button"
                      class="icon-btn"
                      title="Change memory kept for host"
                      aria-label="Change memory kept for host"
                      mix={on('click', () => {
                        reserveOpen = true
                        handle.update()
                      })}
                    >
                      <Icon name="pencil" size={13} />
                    </button>
                  </div>
                </dd>
                <dt>Disk</dt>
                <dd>
                  {formatDisk(info.diskGB)}
                  {worker.diskGrowthMB > 0 && <span class="faint"> · running sandboxes may still write {formatDisk(Math.ceil(worker.diskGrowthMB / 1024))}, {freeDiskGB(worker) >= minimumSize.diskGB ? `so a new disk can be up to ${formatDisk(freeDiskGB(worker))}` : 'so no new disk fits'}</span>}
                </dd>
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
                <dd>{formatDate(worker.createdAt, handle.props.zone)}</dd>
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
                        <a class="name" href={sandboxHref(sandbox)}>
                          {sandbox.name}
                        </a>
                      </div>
                    </td>
                    <td>
                      <StatusPill state={sandbox.state} />
                    </td>
                    <td class="hide-sm muted num">
                      {sizeSummary(sandbox)}
                    </td>
                    <td class="hide-sm muted num">{sandbox.state === 'running' ? (since(sandbox.startedAt, now) ?? '—') : '—'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}

        <RenameDialog
          open={renameOpen}
          title="Rename worker"
          name={worker.name}
          hint={
            <>
              Lowercase letters, digits and dashes. Used by <code>ent new --worker</code>.
            </>
          }
          onClose={() => {
            renameOpen = false
            handle.update()
          }}
          onRename={async (name) => {
            worker = await api<Worker>(`/api/v1/nodes/${worker.id}`, { method: 'PATCH', body: { name } })
            renameOpen = false
            toast.success(`Renamed to ${worker.name}`)
            handle.update()
            updateUrl(workerHref(worker), { signal: handle.signal }).catch(() => {})
          }}
        />

        <RenameDialog
          open={groupOpen}
          title="Change group"
          description="New sandboxes go to a worker in the group they ask for, the default group unless they name another. Sandboxes already on this worker stay here and join the new group."
          name={worker.group}
          label="Group"
          submitLabel="Save"
          hint={
            <>
              Lowercase letters, digits and dashes. Used by <code>ent new --group</code>.
            </>
          }
          onClose={() => {
            groupOpen = false
            handle.update()
          }}
          onRename={async (group) => {
            worker = await api<Worker>(`/api/v1/nodes/${worker.id}`, { method: 'PATCH', body: { group } })
            groupOpen = false
            toast.success(`${worker.name} is in group ${worker.group}`)
            handle.update()
          }}
        />

        <RenameDialog
          open={reserveOpen}
          title="Memory kept for host"
          description="Sandboxes on this worker never get this memory, so the operating system and other services on the server keep room. Leave it empty to use the worker’s own setting, ENT_RESERVED_MEMORY_MB or 15% of its memory and at least 2 GB."
          name={worker.reservedMemoryOverrideMB ? String(worker.reservedMemoryOverrideMB / 1024) : ''}
          label="Memory in GB"
          submitLabel="Save"
          pattern="[0-9]+([.][0-9]+)?"
          patternTitle="A number of gigabytes, such as 4 or 6.5"
          optional
          hint={
            <>
              For example 4 or 6.5. Used by <code>ent worker reserve</code>.
            </>
          }
          onClose={() => {
            reserveOpen = false
            handle.update()
          }}
          onRename={async (value) => {
            let gigabytes = value.trim() === '' ? 0 : Number(value)
            if (!Number.isFinite(gigabytes) || gigabytes < 0) throw new Error('Enter a number of gigabytes, or leave it empty')
            worker = await api<Worker>(`/api/v1/nodes/${worker.id}`, { method: 'PATCH', body: { reservedMemoryMB: Math.round(gigabytes * 1024) } })
            reserveOpen = false
            toast.success(`${worker.name} keeps ${formatMemory(worker.reservedMemoryMB)} for its host`)
            handle.update()
          }}
        />

        <ConfirmDialog
          open={confirmDelete}
          title={`Remove ${worker.name}?`}
          body={
            sandboxes.length > 0 ? (
              <div class="stack-sm">
                <span>
                  {worker.name} still has {sandboxes.length} sandbox{sandboxes.length === 1 ? '' : 'es'}. Removing it forgets them too; the sandboxes themselves stay on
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
