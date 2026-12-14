import type { ClaudeSession } from './types.ts'

type Related = Pick<ClaudeSession, 'id' | 'sandboxId' | 'parentId' | 'parentSandboxId'>

export interface Family<T> {
  root: T
  members: T[]
}

export function sessionKey(session: Pick<ClaudeSession, 'id' | 'sandboxId'>) {
  return `${session.sandboxId}/${session.id}`
}

export function parentKey(session: Related) {
  return session.parentId ? `${session.parentSandboxId || session.sandboxId}/${session.parentId}` : undefined
}

export function sessionFamilies<T extends Related>(sessions: T[]) {
  let byKey = new Map(sessions.map((session) => [sessionKey(session), session]))

  function rootOf(session: T) {
    let root = session
    let seen = new Set([sessionKey(session)])
    for (let key = parentKey(root); key && byKey.has(key); key = parentKey(root)) {
      if (seen.has(key)) return session
      seen.add(key)
      root = byKey.get(key)!
    }
    return root
  }

  let families = new Map<string, Family<T>>()
  for (let session of sessions) {
    let root = rootOf(session)
    let key = sessionKey(root)
    let family = families.get(key)
    if (!family) {
      family = { root, members: [] }
      families.set(key, family)
    }
    if (root !== session) family.members.push(session)
  }
  return { rootOf, families: [...families.values()] }
}

export function parentOf<T extends Related>(session: Related, sessions: T[]) {
  let key = parentKey(session)
  return key ? sessions.find((candidate) => sessionKey(candidate) === key) : undefined
}

export function childrenOf<T extends Related>(session: Related, sessions: T[]) {
  let key = sessionKey(session)
  return sessions.filter((candidate) => parentKey(candidate) === key)
}
