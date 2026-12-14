import { showToast } from './toast.ts'

export const billingRequiredCode = 'billing_required'

export type SizeThatFits = { name: string; cpus: number; memoryMB: number; diskGB: number }

export class ApiError extends Error {
  status: number
  fits?: SizeThatFits
  code?: string

  constructor(status: number, message: string, fits?: SizeThatFits, code?: string) {
    super(message)
    this.status = status
    this.fits = fits
    this.code = code
  }
}

export function billingReason(message: string) {
  return message.replace(/\s*Manage billing at \S+$/, '')
}

type Method = 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'

export async function api<T = unknown>(
  path: string,
  options: { method?: Method; body?: unknown; signal?: AbortSignal; keepalive?: boolean } = {},
): Promise<T> {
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
    location.href = `/login?next=${encodeURIComponent(location.pathname + location.search)}`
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
        : typeof data === 'string' && data
          ? data
          : `Request failed (${response.status})`
    let fits = data && typeof data === 'object' && 'fits' in data && data.fits && typeof data.fits === 'object' ? (data.fits as SizeThatFits) : undefined
    let code = data && typeof data === 'object' && 'code' in data && typeof data.code === 'string' ? data.code : undefined
    if (code === billingRequiredCode) {
      showToast('error', 'Billing stopped this', billingReason(message), { href: '/billing', label: 'Open billing', document: true }, 15000)
    }
    throw new ApiError(response.status, message, fits, code)
  }
  return data as T
}

export function errorMessage(error: unknown) {
  return error instanceof Error ? error.message : String(error)
}

export const mySandboxesPath = '/api/v1/sandboxes?scope=mine'
export const mySessionsPath = '/api/v1/sessions?scope=mine'
export const othersSandboxesPath = '/api/v1/sandboxes?scope=others'
export const othersSessionsPath = '/api/v1/sessions?scope=others'
