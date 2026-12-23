import type { Handle } from 'remix/component'

import { formatFreeMemory, freeDiskGB, freeMemoryMB, minimumSize, nearlyFullMemoryMB, overcommit } from './capacity.ts'
import { formatDisk, formatMemory } from './format.ts'
import { Icon } from './icons.tsx'
import type { Worker } from './types.ts'
import { ErrorText, Meter, StatusPill } from './ui.tsx'

export function workerHref(worker: Worker) {
  return `/workers/${encodeURIComponent(worker.name)}`
}

export function byCreated(a: Worker, b: Worker) {
  return Date.parse(a.createdAt) - Date.parse(b.createdAt)
}

export function WorkerCapacity(handle: Handle<{ worker: Worker }>) {
  return () => {
    let { worker } = handle.props
    let diskUsed = Math.max(0, worker.info.diskGB - worker.stats.diskFreeGB)
    let ratio = overcommit(worker.allocCPUs, worker.info.cpus)
    return (
      <>
        <Meter
          label="CPU allocated"
          icon="cpu"
          value={worker.allocCPUs}
          max={worker.info.cpus}
          calm
          display={
            ratio ? (
              <>
                {worker.allocCPUs} vCPU <span title="Sandboxes share CPU threads. Memory is what limits how many fit.">on {worker.info.cpus} threads ({ratio}× overcommit)</span>
              </>
            ) : (
              <>
                {worker.allocCPUs} <span>/ {worker.info.cpus} vCPU</span>
              </>
            )
          }
        />
        <Meter
          label="Memory allocated"
          icon="memory"
          value={worker.allocMemoryMB}
          max={worker.info.memoryMB}
          display={
            <>
              {formatMemory(worker.allocMemoryMB)} <span>/ {formatMemory(worker.info.memoryMB)}</span>
            </>
          }
        />
        <Meter
          label="Disk used"
          icon="disk"
          value={diskUsed}
          max={worker.info.diskGB}
          display={
            <>
              {formatDisk(diskUsed)} <span>/ {formatDisk(worker.info.diskGB)}</span>
            </>
          }
        />
      </>
    )
  }
}

export function ImageStatusPanel(handle: Handle<{ worker: Worker }>) {
  return () => {
    let { image } = handle.props.worker
    return (
      <div class="image-status">
        <div class="row">
          <Icon name="layers" size={14} class="faint" />
          <span class="muted">Base image</span>
          <span class="spacer" />
          <StatusPill
            state={image.state}
            label={image.state === 'ready' ? (image.version ? `Ready · ${image.version}` : 'Ready') : image.state === 'building' ? 'Building' : image.state === 'error' ? 'Failed' : 'Missing'}
          />
        </div>
        {image.state === 'building' && (
          <Meter label={image.step || 'Preparing'} value={image.progress} max={100} display={`${image.progress}%`} animated />
        )}
        {image.state === 'error' && <ErrorText message={image.error || 'The image build failed.'} />}
        {image.state === 'missing' && <span class="hint">The base image is built automatically when the worker connects.</span>}
      </div>
    )
  }
}

export function workerProblem(worker: Worker) {
  if (!worker.connected) return 'Offline: its ent agent is not connected, so its sandboxes cannot be reached and no new ones go here. They come back when it reconnects.'
  if (!worker.info.kvm) return 'KVM is not available on this server, so it cannot run sandboxes.'
  if (worker.state === 'draining') return 'Draining. No new sandboxes are scheduled here, and stopped ones move to another worker in the group when started.'
  if (worker.image.state !== 'ready') return 'Not ready until the base image is built.'
  return null
}


export function SchedulingBadge(handle: Handle<{ worker: Worker }>) {
  return () => {
    let { worker } = handle.props
    if (!worker.schedulable) return null
    if (freeDiskGB(worker) < minimumSize.diskGB) {
      return (
        <span class="badge warn" title="Running sandboxes may still grow into the free disk, so a new sandbox fits here only after one is stopped or deleted.">
          Full · no disk room
        </span>
      )
    }
    let free = freeMemoryMB(worker)
    if (free < nearlyFullMemoryMB) {
      return (
        <span class="badge warn" title="Smaller sandboxes may still fit.">
          Nearly full · {formatFreeMemory(free)} memory free
        </span>
      )
    }
    return <span class="badge success">Accepting sandboxes</span>
  }
}
