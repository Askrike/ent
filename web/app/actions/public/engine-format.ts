import type { ClaudeSession } from './types.ts'

export type SessionEngine = 'terminal' | 'acp'

const optInKey = 'ent.acp-engine'

export function engineOptIn(search: string, stored: string | null): { enabled: boolean; store?: string | null } {
  let flag = new URLSearchParams(search).get('acp')
  if (flag === '1') return { enabled: true, store: '1' }
  if (flag === '0') return { enabled: false, store: null }
  return { enabled: stored === '1' }
}

export function acpEnabled() {
  if (typeof window === 'undefined') return false
  let stored: string | null = null
  try {
    stored = localStorage.getItem(optInKey)
  } catch {}
  let choice = engineOptIn(location.search, stored)
  if (choice.store !== undefined) {
    try {
      if (choice.store) localStorage.setItem(optInKey, choice.store)
      else localStorage.removeItem(optInKey)
    } catch {}
  }
  return choice.enabled
}

export function engineOf(session: Pick<ClaudeSession, 'engine'>): SessionEngine {
  return session.engine === 'acp' ? 'acp' : 'terminal'
}

export function switchTarget(session: Pick<ClaudeSession, 'engine' | 'running'>, optedIn: boolean): SessionEngine | null {
  if (engineOf(session) === 'acp') return 'terminal'
  if (optedIn && session.running) return 'acp'
  return null
}
