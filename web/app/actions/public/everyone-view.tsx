import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, othersSandboxesPath, othersSessionsPath } from './api.ts'
import { timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { pollWhileVisible } from './poll.ts'
import { byNewest, sandboxHref } from './sandbox-actions.ts'
import { byUpdated } from './session-format.ts'
import { SessionList, applySessionAction } from './session-parts.tsx'
import { SettingsTabs } from './settings-tabs.tsx'
import type { ClaudeSession, Sandbox } from './types.ts'
import { SandboxStatusPill } from './ui.tsx'

const refreshMs = 10_000
const firstSessions = 5

interface Person {
  key: string
  login: string
  sandboxes: Sandbox[]
  sessions: ClaudeSession[]
  latest: string
}

function people(sandboxes: Sandbox[], sessions: ClaudeSession[]): Person[] {
  let byKey = new Map<string, Person>()
  let ownerOf = new Map<string, string>()
  for (let sandbox of [...sandboxes].sort(byNewest)) {
    let key = sandbox.userId || sandbox.owner || 'unknown'
    ownerOf.set(sandbox.id, key)
    let person = byKey.get(key)
    if (!person) {
      person = { key, login: sandbox.owner || 'Unknown owner', sandboxes: [], sessions: [], latest: '' }
      byKey.set(key, person)
    }
    person.sandboxes.push(sandbox)
  }
  for (let session of [...sessions].sort(byUpdated)) {
    let person = byKey.get(ownerOf.get(session.sandboxId) ?? '')
    if (!person || session.archived) continue
    person.sessions.push(session)
    if (session.updatedAt > person.latest) person.latest = session.updatedAt
  }
  let running = (person: Person) => person.sandboxes.filter((sandbox) => sandbox.state === 'running').length
  return [...byKey.values()].sort((a, b) => b.latest.localeCompare(a.latest) || running(b) - running(a) || a.login.localeCompare(b.login))
}

export const EveryoneView = clientEntry(
  import.meta.url,
  function EveryoneView(handle: Handle<{ sandboxes: Sandbox[]; sessions?: ClaudeSession[]; now: number }>) {
    let sandboxes = handle.props.sandboxes
    let sessions = handle.props.sessions ?? []
    let sessionsLoaded = handle.props.sessions !== undefined
    let now = handle.props.now
    let expanded = new Set<string>()

    handle.queueTask(() => {
      pollWhileVisible(
        refreshMs,
        async (signal) => {
          let [nextSandboxes, nextSessions] = await Promise.all([
            api<Sandbox[]>(othersSandboxesPath, { signal }),
            api<ClaudeSession[]>(othersSessionsPath, { signal }).catch(() => null),
          ])
          sandboxes = nextSandboxes ?? []
          if (nextSessions) {
            sessions = nextSessions
            sessionsLoaded = true
          }
          now = Date.now()
          handle.update()
        },
        handle.signal,
        { immediate: false },
      )
    })

    return () => {
      let everyone = people(sandboxes, sessions)
      return (
        <div class="page">
          <div class="page-header settings-header">
            <h1 class="page-title">Settings</h1>
          </div>
          <SettingsTabs current="everyone" />
          <div class="page-header settings-intro">
            <p class="page-subtitle">
              Sandboxes and Claude sessions that belong to other people on this ent server. Only admins see this page; your own work stays on Sandboxes
              and Sessions.
            </p>
          </div>

          {everyone.length === 0 ? (
            <div class="card empty">
              <div class="empty-icon">
                <Icon name="users" size={24} />
              </div>
              <h2>Nobody else has sandboxes</h2>
              <p>When people you add under Users create sandboxes, they show up here, grouped by person.</p>
            </div>
          ) : (
            everyone.map((person) => {
              let running = person.sandboxes.filter((sandbox) => sandbox.state === 'running').length
              let showAll = expanded.has(person.key)
              let shown = showAll ? person.sessions : person.sessions.slice(0, firstSessions)
              return (
                <section key={person.key} class="card everyone-person" aria-label={person.login}>
                  <header class="everyone-person-head">
                    <Icon name="user" size={15} />
                    <h2 class="everyone-person-name">{person.login}</h2>
                    <span class="muted small">
                      {person.sandboxes.length} {person.sandboxes.length === 1 ? 'sandbox' : 'sandboxes'}, {running} running
                      {person.latest && <> · last session {timeAgo(person.latest, now)}</>}
                    </span>
                  </header>
                  <table class="table everyone-sandboxes">
                    <tbody>
                      {person.sandboxes.map((sandbox) => (
                        <tr key={sandbox.id}>
                          <td>
                            <a class="name truncate sandbox-name" href={sandboxHref(sandbox)} title={sandbox.name}>
                              {sandbox.name}
                            </a>
                          </td>
                          <td>
                            <SandboxStatusPill sandbox={sandbox} />
                          </td>
                          <td class="hide-sm muted truncate">{sandbox.nodeName || '—'}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                  {person.sessions.length > 0 && (
                    <div class="everyone-sessions">
                      <SessionList
                        sessions={shown}
                        now={now}
                        onAction={(session, action) => {
                          sessions = applySessionAction(sessions, session, action)
                          handle.update()
                        }}
                      />
                      {person.sessions.length > firstSessions && (
                        <button
                          type="button"
                          class="btn btn-sm btn-ghost"
                          mix={on('click', () => {
                            if (showAll) expanded.delete(person.key)
                            else expanded.add(person.key)
                            handle.update()
                          })}
                        >
                          {showAll ? 'Show fewer' : `All ${person.sessions.length} sessions`}
                        </button>
                      )}
                    </div>
                  )}
                  {!sessionsLoaded && running > 0 && <p class="hint everyone-sessions">Sessions could not be loaded.</p>}
                </section>
              )
            })
          )}
        </div>
      )
    }
  },
)
