import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { toast } from './toast.ts'
import type { SignupSettings } from './types.ts'
import { ErrorText, Spinner, slowAfterMs } from './ui.tsx'

export function signupSummary(signup: SignupSettings): string {
  let accounts = signup.accounts === 1 ? '1 account' : `${signup.accounts} accounts`
  if (signup.mode !== 'open') return `Invite only. ${accounts} so far.`
  if (signup.limit <= 0) return `Open for anyone who signs in. ${accounts} so far.`
  if (signup.accounts >= signup.limit) return `Full at ${signup.limit} accounts. New people are told the server isn't taking accounts right now.`
  return `Open until there are ${signup.limit} accounts. ${accounts} so far.`
}

export function SignupCard(handle: Handle<{ signup: SignupSettings; onSaved: (signup: SignupSettings) => void }>) {
  let busy = false
  let slow = false
  let dirty = false
  let error: string | null = null

  function changed(form: HTMLFormElement) {
    let data = new FormData(form)
    let signup = handle.props.signup
    let limit = String(data.get('limit') ?? '').trim()
    let next = String(data.get('mode') ?? 'invite') !== (signup.mode === 'open' ? 'open' : 'invite') || limit !== (signup.limit > 0 ? String(signup.limit) : '')
    if (next === dirty) return
    dirty = next
    handle.update()
  }

  async function save(form: HTMLFormElement) {
    if (busy || !dirty) return
    let data = new FormData(form)
    let limit = Number(String(data.get('limit') ?? '').trim() || '0')
    if (!Number.isInteger(limit) || limit < 0) {
      error = 'Max accounts must be a whole number, or empty for no limit.'
      handle.update()
      return
    }
    busy = true
    let slowTimer = setTimeout(() => {
      slow = true
      handle.update()
    }, slowAfterMs)
    try {
      let saved = await api<SignupSettings>('/api/v1/admin/signup', { method: 'PUT', body: { mode: String(data.get('mode') ?? 'invite'), limit } })
      error = null
      dirty = false
      toast.success('Sign-up saved', signupSummary(saved))
      handle.props.onSaved(saved)
    } catch (err) {
      error = errorMessage(err)
    } finally {
      clearTimeout(slowTimer)
      busy = false
      slow = false
      handle.update()
    }
  }

  return () => {
    let signup = handle.props.signup
    return (
      <section class="card" aria-labelledby="signup-title">
        <form
          mix={[
            on('submit', (event) => {
              event.preventDefault()
              save(event.currentTarget)
            }),
            on('input', (event) => changed(event.currentTarget)),
            on('change', (event) => changed(event.currentTarget)),
          ]}
        >
          <div class="card-header">
            <div>
              <h2 class="card-title" id="signup-title">
                Sign-up
              </h2>
              <p class="hint" style={{ marginTop: '4px' }}>
                {signupSummary(signup)}
              </p>
            </div>
          </div>
          <div class="card-body stack">
            <div class="grid-2">
              <label class="field">
                <span class="label">Who can create an account</span>
                <select class="select" name="mode">
                  <option value="invite" selected={signup.mode !== 'open'}>
                    Invite only
                  </option>
                  <option value="open" selected={signup.mode === 'open'}>
                    Open for anyone who signs in
                  </option>
                </select>
              </label>
              <label class="field">
                <span class="label">Max accounts</span>
                <input class="input" name="limit" type="number" min="0" step="1" inputmode="numeric" defaultValue={signup.limit > 0 ? String(signup.limit) : ''} placeholder="No limit" />
              </label>
            </div>
            <p class="hint">Counts every account, admins and people you add included. Adding people yourself still works when it is full.</p>
            <ErrorText message={error} />
          </div>
          <div class="card-footer">
            <button type="submit" class="btn btn-primary" disabled={slow || !dirty}>
              {slow && <Spinner />}
              Save
            </button>
          </div>
        </form>
      </section>
    )
  }
}
