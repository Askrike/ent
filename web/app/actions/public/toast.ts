export type ToastTone = 'success' | 'error' | 'info'

export interface Toast {
  id: number
  tone: ToastTone
  title: string
  detail?: string
}

const listeners = new Set<(toasts: Toast[]) => void>()
let toasts: Toast[] = []
let nextId = 1

function publish() {
  for (let listener of listeners) listener(toasts)
}

export function dismissToast(id: number) {
  toasts = toasts.filter((toast) => toast.id !== id)
  publish()
}

export function showToast(tone: ToastTone, title: string, detail?: string) {
  let toast = { id: nextId++, tone, title, detail }
  toasts = [...toasts.slice(-3), toast]
  publish()
  setTimeout(() => dismissToast(toast.id), tone === 'error' ? 7000 : 4000)
}

export const toast = {
  success: (title: string, detail?: string) => showToast('success', title, detail),
  error: (title: string, detail?: string) => showToast('error', title, detail),
  info: (title: string, detail?: string) => showToast('info', title, detail),
}

export function watchToasts(listener: (toasts: Toast[]) => void, signal: AbortSignal) {
  listeners.add(listener)
  listener(toasts)
  signal.addEventListener('abort', () => listeners.delete(listener))
}
