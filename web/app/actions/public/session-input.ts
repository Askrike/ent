import { api } from './api.ts'
import type { InputStep } from './session-format.ts'
import type { SessionPrompt } from './types.ts'

export interface SessionTarget {
  sandboxId: string
  sessionId: string
}

function sessionPath(target: SessionTarget) {
  return `/api/v1/sandboxes/${encodeURIComponent(target.sandboxId)}/sessions/${encodeURIComponent(target.sessionId)}`
}

function endpoint(target: SessionTarget, action: 'input' | 'keys' | 'prompt' | 'archive' | 'restore' | 'read') {
  return `${sessionPath(target)}/${action}`
}

export async function markRead(target: SessionTarget, through?: string) {
  await api(endpoint(target, 'read'), { method: 'POST', body: through ? { through } : {} })
}

export async function markOpened(target: SessionTarget) {
  await api(endpoint(target, 'read'), { method: 'POST', body: { opened: true } })
}

export async function archiveSession(target: SessionTarget) {
  await api(endpoint(target, 'archive'), { method: 'POST' })
}

export async function restoreSession(target: SessionTarget) {
  await api(endpoint(target, 'restore'), { method: 'POST' })
}

export async function deleteSession(target: SessionTarget) {
  await api(sessionPath(target), { method: 'DELETE' })
}

export async function sendText(target: SessionTarget, text: string) {
  await api(endpoint(target, 'input'), { method: 'POST', body: { text } })
}

export async function sendKeys(target: SessionTarget, keys: string[]) {
  await api(endpoint(target, 'keys'), { method: 'POST', body: { keys } })
}

export async function fetchPrompt(target: SessionTarget) {
  return (await api<SessionPrompt>(endpoint(target, 'prompt'))) ?? { options: [] }
}

export async function runSteps(target: SessionTarget, steps: InputStep[]) {
  for (let step of steps) {
    if ('keys' in step) await sendKeys(target, step.keys)
    else await sendText(target, step.text)
  }
}

export async function changeModel(target: SessionTarget, model: string) {
  await api(`${sessionPath(target)}/model`, { method: 'POST', body: { model } })
}
