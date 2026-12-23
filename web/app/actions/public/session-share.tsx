import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { ApiError, api, errorMessage } from './api.ts'
import { Icon } from './icons.tsx'
import type { SessionTarget } from './session-input.ts'
import { toast } from './toast.ts'
import type { SessionShare, SessionShareAccess } from './types.ts'
import { CopyButton, Dialog, Spinner } from './ui.tsx'

function sharePath(target: SessionTarget) {
  return `/api/v1/sandboxes/${encodeURIComponent(target.sandboxId)}/sessions/${encodeURIComponent(target.sessionId)}/share`
}

const accessChoices: { access: SessionShareAccess; label: string; detail: string }[] = [
  { access: 'members', label: 'Signed-in members', detail: 'Anyone who can sign in to this ent can read the session.' },
  { access: 'public', label: 'Anyone with the link', detail: 'No sign-in needed. Treat the link like a password.' },
]

export function ShareDialog(handle: Handle<{ open: boolean; target: SessionTarget; onClose: () => void }>) {
  let share: SessionShare | null = null
  let loadedFor = ''
  let loading = false
  let busy: SessionShareAccess | 'stop' | null = null

  async function load(target: SessionTarget) {
    try {
      share = (await api<SessionShare | null>(sharePath(target))) ?? null
    } catch (error) {
      share = null
      if (!(error instanceof ApiError && error.status === 404)) toast.error('Could not load sharing', errorMessage(error))
    }
    loading = false
    handle.update()
  }

  async function setAccess(access: SessionShareAccess) {
    if (busy) return
    busy = access
    handle.update()
    try {
      share = await api<SessionShare>(sharePath(handle.props.target), { method: 'PUT', body: { access } })
    } catch (error) {
      toast.error('Could not share the session', errorMessage(error))
    }
    busy = null
    handle.update()
  }

  async function stopSharing() {
    if (busy) return
    busy = 'stop'
    handle.update()
    try {
      await api(sharePath(handle.props.target), { method: 'DELETE' })
      share = null
      toast.success('Link turned off', 'Anyone who opens it now sees that it is no longer shared.')
    } catch (error) {
      toast.error('Could not stop sharing', errorMessage(error))
    }
    busy = null
    handle.update()
  }

  return () => {
    let { open, target, onClose } = handle.props
    let key = `${target.sandboxId}/${target.sessionId}`
    if (open && loadedFor !== key) {
      loadedFor = key
      loading = true
      handle.queueTask(() => load(target))
    }
    if (!open) loadedFor = ''
    return (
      <Dialog
        open={open}
        onClose={onClose}
        title="Share session"
        description="Give others a live, read-only view of this transcript. They can’t send messages or change anything."
        icon="link"
      >
        {loading ? (
          <div class="share-loading">
            <Spinner />
          </div>
        ) : share ? (
          <div class="share-body">
            <div class="share-link">
              <input class="input mono" readOnly value={share.url} aria-label="Share link" mix={on('focus', (event) => event.currentTarget.select())} />
              <CopyButton value={share.url} label="Copy link" />
            </div>
            <div class="share-choices" role="radiogroup" aria-label="Who can view">
              {accessChoices.map((choice) => (
                <button
                  key={choice.access}
                  type="button"
                  role="radio"
                  class="share-choice"
                  aria-checked={share?.access === choice.access ? 'true' : 'false'}
                  disabled={busy !== null}
                  mix={on('click', () => setAccess(choice.access))}
                >
                  <Icon name={choice.access === 'public' ? 'globe' : 'users'} size={16} />
                  <span class="share-choice-text">
                    <span class="share-choice-label">{choice.label}</span>
                    <span class="share-choice-detail">{choice.detail}</span>
                  </span>
                </button>
              ))}
            </div>
            <p class="share-note">The transcript is read live from the sandbox, so viewers see new messages as they arrive and nothing while the sandbox is stopped.</p>
            <div class="share-actions">
              <button type="button" class="btn btn-sm btn-ghost btn-danger" disabled={busy !== null} mix={on('click', stopSharing)}>
                {busy === 'stop' ? <Spinner size={13} /> : <Icon name="x" size={14} />}
                Stop sharing
              </button>
              <a class="btn btn-sm btn-ghost" href={share.url} target="_blank" rel="noopener">
                <Icon name="external" size={13} />
                Open
              </a>
            </div>
          </div>
        ) : (
          <div class="share-body">
            <div class="share-choices">
              {accessChoices.map((choice) => (
                <button key={choice.access} type="button" class="share-choice" disabled={busy !== null} mix={on('click', () => setAccess(choice.access))}>
                  <Icon name={choice.access === 'public' ? 'globe' : 'users'} size={16} />
                  <span class="share-choice-text">
                    <span class="share-choice-label">{choice.label}</span>
                    <span class="share-choice-detail">{choice.detail}</span>
                  </span>
                  <span class="share-choice-go">{busy === choice.access ? <Spinner size={13} /> : 'Create link'}</span>
                </button>
              ))}
            </div>
          </div>
        )}
      </Dialog>
    )
  }
}
