import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, failureMessage } from './api.ts'
import { Avatar, Icon } from './icons.tsx'
import { toast } from './toast.ts'
import type { Sandbox, SandboxMember, SandboxRole } from './types.ts'
import { Dialog, ErrorText, Spinner, prefersAutofocus } from './ui.tsx'

export const roleLabels: Record<SandboxRole, string> = { view: 'Can view', use: 'Can use' }

export const roleDescriptions: Record<SandboxRole, string> = {
  view: 'Watches the desktop and Claude sessions as they happen. Cannot type, click, open the terminal or run anything.',
  use: 'Also uses the terminal and the desktop, runs commands, opens ports, starts, stops and restarts the sandbox, and starts and messages Claude sessions, on their own Claude account when they have one, or on yours.',
}

export function ShareDialog(handle: Handle<{ open: boolean; sandbox: Sandbox; onClose: () => void; onMembers?: (members: SandboxMember[]) => void }>) {
  let members: SandboxMember[] | null = null
  let membersUnknown = false
  let error: string | null = null
  let pending = false
  let role: SandboxRole = 'view'
  let busy = new Set<string>()
  let wasOpen = false

  async function load() {
    members = null
    error = null
    handle.update()
    try {
      members = (await api<SandboxMember[]>(`/api/v1/sandboxes/${handle.props.sandbox.id}/members`, { signal: handle.signal })) ?? []
      membersUnknown = false
      handle.props.onMembers?.(members)
    } catch (caught) {
      members = []
      membersUnknown = true
      error = failureMessage('Could not load who can use this sandbox', caught)
    }
    handle.update()
  }

  async function share(login: string, next: SandboxRole) {
    error = null
    handle.update()
    try {
      members = (await api<SandboxMember[]>(`/api/v1/sandboxes/${handle.props.sandbox.id}/members`, { method: 'PUT', body: { login, role: next } })) ?? []
      membersUnknown = false
      handle.props.onMembers?.(members)
      return true
    } catch (caught) {
      error = failureMessage('Could not share the sandbox', caught)
      return false
    } finally {
      handle.update()
    }
  }

  async function changeRole(member: SandboxMember, next: SandboxRole) {
    busy.add(member.userId)
    handle.update()
    if (await share(member.login, next)) toast.success(`${member.login} ${roleLabels[next].toLowerCase()} ${handle.props.sandbox.name}`)
    busy.delete(member.userId)
    handle.update()
  }

  async function remove(member: SandboxMember) {
    busy.add(member.userId)
    error = null
    handle.update()
    try {
      await api(`/api/v1/sandboxes/${handle.props.sandbox.id}/members/${encodeURIComponent(member.userId)}`, { method: 'DELETE' })
      members = (members ?? []).filter((existing) => existing.userId !== member.userId)
      handle.props.onMembers?.(members)
      toast.success(`${member.login} no longer has access`)
    } catch (caught) {
      error = failureMessage('Could not remove access', caught)
    }
    busy.delete(member.userId)
    handle.update()
  }

  function close() {
    if (!pending) handle.props.onClose()
  }

  return () => {
    let { open, sandbox } = handle.props
    if (open && !wasOpen) handle.queueTask(load)
    wasOpen = open
    return (
      <Dialog
        open={open}
        onClose={close}
        icon="users"
        wide
        title={`Share ${sandbox.name}`}
        description="People you add open it from their own Sandboxes page. They need an account on this ent server already."
        footer={
          <button type="button" class="btn" mix={on('click', close)}>
            Done
          </button>
        }
      >
        <div class="stack">
          <form
            class="share-form"
            mix={on('submit', async (event) => {
              event.preventDefault()
              let form = event.currentTarget
              let login = String(new FormData(form).get('login') ?? '').trim()
              if (!login) return
              pending = true
              handle.update()
              if (await share(login, role)) {
                toast.success(`Shared ${sandbox.name} with ${login}`)
                form.reset()
                role = 'view'
              }
              pending = false
              handle.update()
            })}
          >
            <label class="field share-login">
              <span class="label">GitHub login</span>
              <input class="input" name="login" placeholder="octocat" autocomplete="off" autocapitalize="off" spellcheck={false} autofocus={prefersAutofocus()} required maxLength={100} />
            </label>
            <label class="field share-role">
              <span class="label">Access</span>
              <select class="select" name="role" mix={on('change', (event) => {
                role = event.currentTarget.value as SandboxRole
                handle.update()
              })}>
                <option value="view" selected={role === 'view'}>{roleLabels.view}</option>
                <option value="use" selected={role === 'use'}>{roleLabels.use}</option>
              </select>
            </label>
            <button type="submit" class="btn btn-primary share-submit" disabled={pending}>
              {pending ? <Spinner /> : <Icon name="plus" size={14} />}
              Share
            </button>
          </form>
          <p class="hint">{roleDescriptions[role]}</p>
          <div class={`callout${role === 'use' ? ' warn' : ''}`} role="note">
            <Icon name={role === 'use' ? 'alert' : 'lock'} size={14} />
            <span>
              {role === 'use' ? (
                <>
                  <strong>Can use means they can read your secrets.</strong> A terminal in this sandbox reaches everything in it: your Settings → Environment
                  values, your GitHub access, your Claude sign-in (so they can always run Claude on your account) and every file on its disk. Only give it to people you would hand those to.
                </>
              ) : (
                <>Viewers see whatever is on the screen and in sessions, so close anything secret before they watch.</>
              )}{' '}
              Nobody you share with can delete, rename, fork, move or share this sandbox, change its settings, or use your saved logins.
            </span>
          </div>
          <ErrorText message={error} />
          <section class="stack-sm" aria-label="People with access">
            <h3 class="section-label">People with access</h3>
            {members === null ? (
              <Spinner />
            ) : members.length === 0 && membersUnknown ? null : members.length === 0 ? (
              <p class="faint">Not shared with anyone yet: only {sandbox.owner ?? 'its owner'} and the server’s admins can open it.</p>
            ) : (
              <ul class="row-list share-members">
                {members.map((member) => (
                  <li key={member.userId} class="list-row share-member">
                    <Avatar login={member.login} avatarUrl={member.avatarUrl} size={24} />
                    <div class="list-row-main">
                      <div class="list-row-title truncate">{member.login}</div>
                      {member.name && <div class="list-row-meta truncate">{member.name}</div>}
                    </div>
                    <select
                      class="select select-compact"
                      aria-label={`Access for ${member.login}`}
                      disabled={busy.has(member.userId)}
                      mix={on('change', (event) => void changeRole(member, event.currentTarget.value as SandboxRole))}
                    >
                      <option value="view" selected={member.role === 'view'}>{roleLabels.view}</option>
                      <option value="use" selected={member.role === 'use'}>{roleLabels.use}</option>
                    </select>
                    <button
                      type="button"
                      class="btn btn-sm btn-ghost"
                      aria-label={`Remove ${member.login}`}
                      disabled={busy.has(member.userId)}
                      mix={on('click', () => void remove(member))}
                    >
                      Remove
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </section>
        </div>
      </Dialog>
    )
  }
}
