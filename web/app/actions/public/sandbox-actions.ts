import { api, errorLink, errorMessage, refusalToastMs, toastLink } from './api.ts'
import { withRoomAdvice } from './capacity.ts'
import { asSentence } from './format.ts'
import { subscribe } from './live.ts'
import { dismissToast, showToast, toast } from './toast.ts'
import type { Sandbox, SandboxState } from './types.ts'

export type PowerAction = 'start' | 'stop' | 'restart'

const actionLabels: Record<PowerAction, string> = {
  start: 'Starting',
  stop: 'Stopping',
  restart: 'Restarting',
}

const settledStates: Record<PowerAction, SandboxState[]> = {
  start: ['running', 'error'],
  stop: ['stopped', 'error'],
  restart: ['running', 'error'],
}

const powerToastLifeMs = 4000
const powerToastLeastMs = 1000

const powerToasts = new Map<string, number>()

function replacePowerToast(sandboxId: string, show: () => number) {
  let previous = powerToasts.get(sandboxId)
  if (previous !== undefined) dismissToast(previous)
  let id = show()
  powerToasts.set(sandboxId, id)
  return id
}

function dismissPowerToastWhenSettled(sandbox: Sandbox, action: PowerAction, toastId: number) {
  let shownAt = Date.now()
  let left = action !== 'restart'
  let watching = new AbortController()
  let finish = () => {
    watching.abort()
    if (powerToasts.get(sandbox.id) !== toastId) return
    powerToasts.delete(sandbox.id)
    dismissToast(toastId)
  }
  setTimeout(() => watching.abort(), powerToastLifeMs)
  subscribe((event) => {
    if (event.type !== 'sandbox' || event.sandbox.id !== sandbox.id) return
    if (!settledStates[action].includes(event.sandbox.state)) {
      left = true
      return
    }
    if (!left) return
    watching.abort()
    setTimeout(finish, Math.max(0, shownAt + powerToastLeastMs - Date.now()))
  }, watching.signal)
}

export async function powerSandbox(sandbox: Sandbox, action: PowerAction) {
  try {
    let updated = await api<Sandbox>(`/api/v1/sandboxes/${sandbox.id}/${action}`, { method: 'POST', refusalShownInline: true })
    let toastId = replacePowerToast(sandbox.id, () => toast.info(`${actionLabels[action]} ${sandbox.name}…`))
    dismissPowerToastWhenSettled(sandbox, action, toastId)
    return updated
  } catch (error) {
    let link = errorLink(error)
    replacePowerToast(sandbox.id, () =>
      showToast('error', `Could not ${action} ${sandbox.name}`, asSentence(withRoomAdvice(errorMessage(error))), link && toastLink(link), link && refusalToastMs),
    )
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
