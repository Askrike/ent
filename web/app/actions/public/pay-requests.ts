import type { AppRequest } from './types.ts'

export const settledPayShownFor = 2 * 60_000

export function payRequestsFor(requests: AppRequest[], sandboxId: string, sessionId: string, now: number) {
  return requests
    .filter((request) => request.kind === 'pay' && request.sandboxId === sandboxId && (!request.claudeId || request.claudeId === sessionId))
    .filter((request) => request.state === 'asking' || now - Date.parse(request.updatedAt) < settledPayShownFor)
    .sort((a, b) => a.createdAt.localeCompare(b.createdAt))
}

export function payHost(request: Pick<AppRequest, 'connectUrl' | 'appName'>) {
  try {
    return new URL(request.connectUrl).hostname.replace(/^www\./, '')
  } catch {
    return request.appName
  }
}

export function payTitle(request: Pick<AppRequest, 'state' | 'appName'>) {
  if (request.state === 'paid') return `You paid ${request.appName}; Claude runs the step again`
  if (request.state === 'declined') return `You declined to pay ${request.appName}`
  if (request.state === 'expired') return `The payment for ${request.appName} was not made in time; Claude was told`
  return `Pay for ${request.appName}`
}
