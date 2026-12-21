import { sameOriginPath } from './page-format.ts'
import { showToast } from './toast.ts'
import { leaveDocument } from './quiet-back.ts'

export const startRefusedCode = 'start_refused'

export type ServerLink = { label: string; href: string; description?: string }

export type SizeThatFits = { name: string; cpus: number; memoryMB: number; diskGB: number }

export class ApiError extends Error {
  status: number
  fits?: SizeThatFits
  code?: string
  link?: ServerLink

  constructor(status: number, message: string, fits?: SizeThatFits, code?: string, link?: ServerLink) {
    super(message)
    this.status = status
    this.fits = fits
    this.code = code
    this.link = link
  }
}

type Method = 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'

let leavingSignedOut = false

export function holdRequestsWhileLeaving() {
  leavingSignedOut = true
}

export function isLeavingSignedOut() {
  return leavingSignedOut
}

export async function api<T = unknown>(
  path: string,
  options: { method?: Method; body?: unknown; signal?: AbortSignal; keepalive?: boolean; refusalShownInline?: boolean } = {},
): Promise<T> {
  if (leavingSignedOut && !path.startsWith('/api/v1/auth/')) return new Promise<T>(() => {})
  let response: Response
  try {
    response = await fetch(path, {
      keepalive: options.keepalive,
      method: options.method ?? 'GET',
      credentials: 'same-origin',
      headers: options.body === undefined ? { Accept: 'application/json' } : { Accept: 'application/json', 'Content-Type': 'application/json' },
      body: options.body === undefined ? undefined : JSON.stringify(options.body),
      signal: options.signal,
    })
  } catch (error) {
    if (options.signal?.aborted) throw error
    throw new ApiError(0, 'Could not reach the ent server. Check your connection.')
  }
  if (response.status === 401 && !path.startsWith('/api/v1/auth/')) {
    leavingSignedOut = true
    leaveDocument(`/login?next=${encodeURIComponent(location.pathname + location.search)}`)
    throw new ApiError(401, 'Your session expired. Sign in again.')
  }
  let text = await response.text()
  let data: unknown = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = text
    }
  }
  if (!response.ok) {
    let message =
      data && typeof data === 'object' && 'error' in data && typeof data.error === 'string'
        ? data.error
        : typeof data === 'string' && isPlainMessage(data)
          ? data
          : response.status >= 500
            ? `The ent server had a problem (${response.status}). Try again in a moment.`
            : `Request failed (${response.status})`
    let fits = data && typeof data === 'object' && 'fits' in data && data.fits && typeof data.fits === 'object' ? (data.fits as SizeThatFits) : undefined
    let code = data && typeof data === 'object' && 'code' in data && typeof data.code === 'string' ? data.code : undefined
    let link = data && typeof data === 'object' && 'link' in data && isServerLink(data.link) ? data.link : undefined
    if (code === startRefusedCode && !options.refusalShownInline) {
      showToast('error', "This sandbox can't start", message, link && toastLink(link), refusalToastMs)
    }
    throw new ApiError(response.status, message, fits, code, link)
  }
  return data as T
}

function isPlainMessage(text: string) {
  let trimmed = text.trim()
  return trimmed !== '' && trimmed.length <= 300 && !trimmed.startsWith('<')
}

function isServerLink(value: unknown): value is ServerLink {
  return Boolean(value) && typeof value === 'object' && typeof (value as ServerLink).href === 'string' && typeof (value as ServerLink).label === 'string'
}

export const refusalToastMs = 15000

export function toastLink(link: ServerLink) {
  let local = typeof location === 'undefined' ? null : sameOriginPath(link.href, location.origin)
  return local ? { href: local, label: link.label } : { href: link.href, label: link.label, document: true }
}

export function errorLink(error: unknown): ServerLink | undefined {
  return error instanceof ApiError ? error.link : undefined
}

export function errorMessage(error: unknown) {
  return error instanceof Error ? error.message : String(error)
}

export function failureMessage(action: string, error: unknown) {
  let message = errorMessage(error).trim()
  if (error instanceof ApiError && error.status === 0) return message
  if (!message) return `${action}.`
  return /^[a-z]/.test(message) ? `${action}: ${message}` : message
}

export const mySandboxesPath = '/api/v1/sandboxes?scope=mine'
export const mySessionsPath = '/api/v1/sessions?scope=mine'
export const sharedSandboxesPath = '/api/v1/sandboxes?scope=shared'
export const othersSandboxesPath = '/api/v1/sandboxes?scope=others'
export const othersSessionsPath = '/api/v1/sessions?scope=others'

export function ignoreAlreadyGone(error: unknown) {
  if (!(error instanceof ApiError && error.status === 404)) throw error
}
