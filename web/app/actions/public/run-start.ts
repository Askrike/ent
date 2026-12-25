import { upperFirst } from './routine-format.ts'
import { dismissToast, toast, type ToastLink } from './toast.ts'
import type { Run } from './types.ts'

const startFailureWindowMs = 30_000

interface StartedRun {
  label: string
  toastId: number
  link?: ToastLink
  at: number
}

const started = new Map<string, StartedRun>()

function stillStarting(run: Run) {
  return run.status === 'queued' || run.status === 'starting' || run.status === 'delivering'
}

function failedToStart(run: Run) {
  return run.status === 'failed' && !run.retryAt
}

export function announceRunStart(run: Run, label: string, detail?: string, link?: ToastLink, now = Date.now()) {
  if (failedToStart(run)) {
    toast.error(`Could not run ${label}`, upperFirst(run.reason ?? ''), link)
    return
  }
  let toastId = toast.success(`Started ${label}`, detail, link)
  if (stillStarting(run)) started.set(run.id, { label, toastId, link, at: now })
}

export function noticeRunUpdate(run: Run, now = Date.now()) {
  let entry = started.get(run.id)
  if (!entry) return
  if (now - entry.at > startFailureWindowMs) {
    started.delete(run.id)
    return
  }
  if (stillStarting(run)) return
  started.delete(run.id)
  if (!failedToStart(run)) return
  dismissToast(entry.toastId)
  toast.error(`Could not run ${entry.label}`, upperFirst(run.reason ?? ''), entry.link)
}
