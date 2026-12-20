import { api, errorMessage } from './api.ts'
import { withRoomAdvice } from './capacity.ts'
import { asSentence } from './format.ts'
import { dismissToast, toast } from './toast.ts'
import type { Sandbox } from './types.ts'

export type PowerAction = 'start' | 'stop' | 'restart'

const actionLabels: Record<PowerAction, string> = {
  start: 'Starting',
  stop: 'Stopping',
  restart: 'Restarting',
}

const powerToasts = new Map<string, number>()

function replacePowerToast(sandboxId: string, show: () => number) {
  let previous = powerToasts.get(sandboxId)
  if (previous !== undefined) dismissToast(previous)
  powerToasts.set(sandboxId, show())
}

export async function powerSandbox(sandbox: Sandbox, action: PowerAction) {
  try {
    let updated = await api<Sandbox>(`/api/v1/sandboxes/${sandbox.id}/${action}`, { method: 'POST' })
    replacePowerToast(sandbox.id, () => toast.info(`${actionLabels[action]} ${sandbox.name}…`))
    return updated
  } catch (error) {
    replacePowerToast(sandbox.id, () => toast.error(`Could not ${action} ${sandbox.name}`, asSentence(withRoomAdvice(errorMessage(error)))))
    return null
  }
}

const deletedFromItsPage = new Set<string>()

export function leaveWhileDeleting(sandbox: Sandbox) {
  if (!sandbox.workerOffline) deletedFromItsPage.add(sandbox.id)
}

export function stillListed(sandbox: Sandbox) {
  return sandbox.state !== 'deleting' || !deletedFromItsPage.has(sandbox.id) || Boolean(sandbox.workerOffline)
}

export async function deleteSandbox(sandbox: Sandbox) {
  try {
    await api(`/api/v1/sandboxes/${sandbox.id}`, { method: 'DELETE' })
    toast.success(`Deleting ${sandbox.name}`, 'The sandbox and its disk are being removed.')
    return true
  } catch (error) {
    toast.error(`Could not delete ${sandbox.name}`, asSentence(errorMessage(error)))
    return false
  }
}

export function canStart(sandbox: Sandbox) {
  return sandbox.state === 'stopped' || sandbox.state === 'error'
}

export function canStop(sandbox: Sandbox) {
  return sandbox.state === 'running' || sandbox.state === 'starting'
}

export function sandboxHref(sandbox: Sandbox, tab?: string) {
  return `/sandboxes/${encodeURIComponent(sandbox.name)}${tab ? `?tab=${tab}` : ''}`
}

export function byNewest(a: { createdAt: string }, b: { createdAt: string }) {
  return Date.parse(b.createdAt) - Date.parse(a.createdAt)
}

export function settledSandbox(current: Sandbox | undefined, before: Sandbox, response: Sandbox) {
  if (current && (current.state !== before.state || current.updatedAt !== before.updatedAt)) return current
  return response
}

export function reachable(sandbox: Sandbox) {
  return sandbox.state === 'running' && !sandbox.workerOffline
}
