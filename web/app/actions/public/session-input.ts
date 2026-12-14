import { api } from './api.ts'
import type { InputStep } from './session-format.ts'
import type { Message, MessageMode, SendResult, SessionPrompt } from './types.ts'

export interface SessionTarget {
  sandboxId: string
  sessionId: string
}

function sessionPath(target: SessionTarget) {
  return `/api/v1/sandboxes/${encodeURIComponent(target.sandboxId)}/sessions/${encodeURIComponent(target.sessionId)}`
}

function endpoint(target: SessionTarget, action: 'messages' | 'input' | 'keys' | 'prompt' | 'archive' | 'restore' | 'read' | 'interrupt' | 'stop') {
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

export function newIdempotencyKey() {
  return typeof crypto !== 'undefined' && 'randomUUID' in crypto ? crypto.randomUUID() : `${Date.now()}-${Math.random().toString(36).slice(2)}`
}

const keepaliveTextLimit = 16 << 10

export async function sendMessage(target: SessionTarget, text: string, mode: MessageMode = 'queue', idempotencyKey = newIdempotencyKey()) {
  let result = await api<SendResult>(endpoint(target, 'messages'), { method: 'POST', body: { text, mode, idempotencyKey }, keepalive: text.length < keepaliveTextLimit })
  return result?.message
}

export async function sendText(target: SessionTarget, text: string, expect?: PromptOnScreen) {
  await api(endpoint(target, 'input'), { method: 'POST', body: expect ? { text, expect } : { text } })
}

export async function listMessages(target: SessionTarget, signal?: AbortSignal) {
  return (await api<Message[]>(endpoint(target, 'messages'), { signal })) ?? []
}

export async function cancelMessage(target: SessionTarget, messageId: string) {
  await api(`${endpoint(target, 'messages')}/${encodeURIComponent(messageId)}`, { method: 'DELETE' })
}

export async function sendMessageNow(target: SessionTarget, messageId: string) {
  let result = await api<SendResult>(`${endpoint(target, 'messages')}/${encodeURIComponent(messageId)}/now`, { method: 'POST' })
  return result?.message
}

export async function resendMessage(target: SessionTarget, messageId: string) {
  let result = await api<SendResult>(`${endpoint(target, 'messages')}/${encodeURIComponent(messageId)}/resend`, { method: 'POST' })
  return result?.message
}

export async function interruptSession(target: SessionTarget) {
  await api(endpoint(target, 'interrupt'), { method: 'POST' })
}

export async function stopSession(target: SessionTarget) {
  await api(endpoint(target, 'stop'), { method: 'POST' })
}

export interface PromptOnScreen {
  title: string
  question: string
  options: string[]
}

export async function sendKeys(target: SessionTarget, keys: string[], expect?: PromptOnScreen) {
  await api(endpoint(target, 'keys'), { method: 'POST', body: expect ? { keys, expect } : { keys } })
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
