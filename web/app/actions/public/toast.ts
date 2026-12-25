export type ToastTone = 'success' | 'error' | 'info'

export interface Toast {
  id: number
  tone: ToastTone
  title: string
  detail?: string
  link?: ToastLink
}

export interface ToastLink {
  href: string
  label: string
  document?: boolean
}

const listeners = new Set<(toasts: Toast[]) => void>()
let toasts: Toast[] = []
let nextId = 1
let dismissAt = new Map<number, number>()

function publish() {
  for (let listener of listeners) listener(toasts)
}

export function dismissToast(id: number) {
  dismissAt.delete(id)
  toasts = toasts.filter((toast) => toast.id !== id)
  publish()
}

export function dismissErrorToasts(...titles: string[]) {
  let remaining = toasts.filter((toast) => toast.tone !== 'error' || !titles.includes(toast.title))
  if (remaining.length === toasts.length) return
  toasts = remaining
  publish()
}

export function showToast(tone: ToastTone, title: string, detail?: string, link?: ToastLink, durationMs?: number) {
  let toast = { id: nextId++, tone, title, detail, link }
  let earlier = tone === 'success' ? toasts.filter((shown) => shown.tone !== 'error') : toasts
  toasts = [...earlier.slice(-3), toast]
  publish()
  let shownForMs = durationMs ?? (tone === 'error' ? 7000 : 4000)
  dismissAt.set(toast.id, Date.now() + shownForMs)
  setTimeout(() => dismissToast(toast.id), shownForMs)
  return toast.id
}

const carriedKey = 'ent-carried-toasts'
const carriedForMs = 10_000
const shortestCarriedMs = 2000

export function carryToastsToNextPage() {
  let now = Date.now()
  let kept = toasts
    .map((shown) => ({ shown, remainingMs: (dismissAt.get(shown.id) ?? now) - now }))
    .filter(({ shown, remainingMs }) => !shown.link && remainingMs >= shortestCarriedMs)
    .map(({ shown: { tone, title, detail }, remainingMs }) => ({ tone, title, detail, remainingMs }))
  if (kept.length === 0) return
  try {
    sessionStorage.setItem(carriedKey, JSON.stringify({ at: Date.now(), toasts: kept }))
  } catch {}
}

export function showCarriedToasts() {
  try {
    let raw = sessionStorage.getItem(carriedKey)
    if (!raw) return
    sessionStorage.removeItem(carriedKey)
    let carried = JSON.parse(raw) as { at: number; toasts: { tone: ToastTone; title: string; detail?: string; remainingMs?: number }[] }
    if (Date.now() - carried.at > carriedForMs) return
    for (let kept of carried.toasts) showToast(kept.tone, kept.title, kept.detail, undefined, kept.remainingMs)
  } catch {}
}

export const toast = {
  success: (title: string, detail?: string, link?: ToastLink) => showToast('success', title, detail, link),
  error: (title: string, detail?: string, link?: ToastLink) => showToast('error', title, detail, link),
  info: (title: string, detail?: string, link?: ToastLink) => showToast('info', title, detail, link),
}

export function watchToasts(listener: (toasts: Toast[]) => void, signal: AbortSignal) {
  listeners.add(listener)
  listener(toasts)
  signal.addEventListener('abort', () => listeners.delete(listener))
}
