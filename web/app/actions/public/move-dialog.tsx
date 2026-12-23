import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, failureMessage } from './api.ts'
import { defaultGroup, formatFreeMemory, freeMemoryMB, mostFreeMemoryMB } from './capacity.ts'
import { formatMemory } from './format.ts'
import { toast } from './toast.ts'
import type { Sandbox, Worker } from './types.ts'
import { Dialog, ErrorText, Spinner } from './ui.tsx'

export function canMove(sandbox: Sandbox) {
  return !sandbox.workerOffline && (sandbox.state === 'stopped' || sandbox.state === 'error')
}

export function MoveDialog(handle: Handle<{ open: boolean; sandbox: Sandbox; onClose: () => void; onMoved: (sandbox: Sandbox) => void }>) {
  let workers: Worker[] | null = null
  let target = ''
  let error: string | null = null
  let pending = false
  let wasOpen = false
  let workersUnknown = false

  async function load() {
    workers = null
    workersUnknown = false
    try {
      workers = (await api<Worker[]>('/api/v1/nodes', { signal: handle.signal })) ?? []
    } catch (caught) {
      if (handle.signal.aborted) return
      error = failureMessage('Could not load the workers', caught)
      workers = []
      workersUnknown = true
    }
    handle.update()
  }

  function candidates() {
    let { sandbox } = handle.props
    let group = sandbox.group || defaultGroup
    let others = (workers ?? []).filter((worker) => worker.id !== sandbox.nodeId && worker.schedulable)
    let inGroup = others.filter((worker) => worker.group === group)
    let oneGroup = new Set((workers ?? []).map((worker) => worker.group)).size <= 1
    return { group, inGroup, oneGroup, ordered: [...inGroup, ...others.filter((worker) => worker.group !== group)] }
  }

  function chosen() {
    let { inGroup, ordered } = candidates()
    return target || (inGroup.length > 0 ? '' : (ordered[0]?.name ?? ''))
  }

  function roomProblem() {
    let { sandbox } = handle.props
    if (workers === null) return null
    let { inGroup, ordered } = candidates()
    let target = chosen()
    let pool = target ? ordered.filter((worker) => worker.name === target) : inGroup
    if (pool.length === 0 || mostFreeMemoryMB(pool) >= sandbox.memoryMB) return null
    let most = formatFreeMemory(mostFreeMemoryMB(pool))
    return target
      ? `${target} has ${most} of memory free and ${sandbox.name} needs ${formatMemory(sandbox.memoryMB)}. Stop a sandbox there to make room.`
      : `No other worker has ${formatMemory(sandbox.memoryMB)} of memory free right now (${most} at most). Stop a sandbox you are not using to make room.`
  }

  function close() {
    if (!pending) handle.props.onClose()
  }

  async function submit() {
    error = null
    pending = true
    handle.update()
    try {
      let moved = await api<Sandbox>(`/api/v1/sandboxes/${handle.props.sandbox.id}/move`, { method: 'POST', body: chosen() ? { node: chosen() } : {} })
      toast.success(`Moving ${moved.name}`, 'Its disk is copied to the new worker. Large disks take a few minutes.')
      handle.props.onMoved(moved)
      handle.props.onClose()
    } catch (caught) {
      error = failureMessage('Could not move the sandbox', caught)
    }
    pending = false
    handle.update()
  }

  return () => {
    let { open, sandbox } = handle.props
    if (open && !wasOpen) {
      target = ''
      error = null
      handle.queueTask(load)
    }
    wasOpen = open
    let { group, inGroup, oneGroup, ordered } = candidates()
    let noRoom = roomProblem()
    return (
      <Dialog
        open={open}
        onClose={close}
        icon="server"
        title={`Move ${sandbox.name}`}
        description={`Copies the stopped sandbox’s disk to another worker and removes it from ${sandbox.nodeName || 'this one'}. Files, packages and Claude history come along.`}
        footer={
          <>
            <button type="button" class="btn btn-ghost" disabled={pending} mix={on('click', close)}>
              Cancel
            </button>
            <button type="submit" form="move-form" class="btn btn-primary" disabled={pending || workers === null || ordered.length === 0 || noRoom !== null}>
              {pending && <Spinner />}
              Move sandbox
            </button>
          </>
        }
      >
        <form
          id="move-form"
          class="stack"
          mix={on('submit', (event) => {
            event.preventDefault()
            submit()
          })}
        >
          <label class="field">
            <span class="label">Worker</span>
            {workers === null ? (
              <span class="hint loading-late">
                <Spinner /> Loading workers…
              </span>
            ) : ordered.length === 0 ? (
              workersUnknown ? null : <span class="hint">There is no other worker that can take sandboxes right now.</span>
            ) : (
              <select
                class="select"
                value={chosen()}
                mix={on('change', (event) => {
                  target = event.currentTarget.value
                  handle.update()
                })}
              >
                {inGroup.length > 0 && <option value="">{oneGroup ? 'Automatic (best fit)' : `Automatic in ${group}`}</option>}
                {ordered.map((worker) => (
                  <option key={worker.id} value={worker.name}>
                    {worker.name} · {oneGroup ? '' : `${worker.group} · `}
                    {formatFreeMemory(freeMemoryMB(worker))} memory free
                  </option>
                ))}
              </select>
            )}
            {noRoom && <span class="hint warn-text">{noRoom}</span>}
          </label>
          <ErrorText message={error} />
        </form>
      </Dialog>
    )
  }
}
