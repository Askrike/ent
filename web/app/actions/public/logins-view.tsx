import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage, ignoreAlreadyGone } from './api.ts'
import { formatDate, timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { AddFieldLink, LoginFieldInput } from './login-fields.tsx'
import {
  claudeCreator,
  collapsedByDefault,
  defaultLoginFields,
  displayField,
  forgetsText,
  grantableSandboxes,
  isFilled,
  lowerLabel,
  loginAccount,
  loginChanges,
  matchesLoginSearch,
  newField,
  newLoginBody,
  otherSitesText,
  ownSandboxes,
  revealPath,
  savedFields,
  signInProvider,
  signInProviders,
  siteInitial,
  sortLogins,
  viaAccountField,
  viaLoginBody,
} from './saved-logins.ts'
import { siteName } from './session-format.ts'
import { SettingsTabs } from './settings-tabs.tsx'
import { whenQuietBacksSettle } from './quiet-back.ts'
import { toast } from './toast.ts'
import type { LoginField, Sandbox, SavedLogin, SavedLoginSecret, PageRef } from './types.ts'
import { ConfirmDialog, CopyButton, Dialog, ErrorText, Spinner, moveRovingFocus, prefersAutofocus } from './ui.tsx'

type Pending = { kind: 'delete'; login: SavedLogin } | { kind: 'revoke'; login: SavedLogin; sandboxId: string }

type Editing = { mode: 'add' } | { mode: 'edit'; login: SavedLogin } | { mode: 'grant'; login: SavedLogin }

function loginPath(login: SavedLogin) {
  return `/api/v1/logins/${encodeURIComponent(login.id)}`
}

function SandboxPicks(handle: Handle<{ sandboxes: Sandbox[] }>) {
  return () =>
    handle.props.sandboxes.length === 0 ? (
      <span class="hint">You have no sandboxes yet. Save it now and let a sandbox use it later from this page.</span>
    ) : (
      <div class="login-sandbox-picks">
        {handle.props.sandboxes.map((sandbox) => (
          <label key={sandbox.id} class="check">
            <input type="checkbox" name="sandboxes" value={sandbox.id} />
            <span>{sandbox.name}</span>
          </label>
        ))}
      </div>
    )
}

export const LoginsView = clientEntry(
  import.meta.url,
  function LoginsView(handle: Handle<{ logins: SavedLogin[]; sandboxes: Sandbox[]; currentUserId: string; admin: boolean; now: number; pages?: PageRef[] }>) {
    let logins = sortLogins(handle.props.logins)
    let own = ownSandboxes(handle.props.sandboxes, handle.props.currentUserId)
    let now = handle.props.now
    let pending: Pending | null = null
    let editing: Editing | null = null
    let opened = new Set<string>()
    let revealed = new Map<string, string>()
    let revealing: string | null = null
    let draft: LoginField[] = defaultLoginFields
    let via = ''
    let composing = false
    let composeHidden = true
    let saving = false
    let error: string | null = null
    let query = ''

    handle.queueTask(() => {
      now = Date.now()
      handle.update()
    })

    function sandboxName(id: string) {
      return handle.props.sandboxes.find((sandbox) => sandbox.id === id)?.name ?? id
    }

    function replace(next: SavedLogin) {
      logins = sortLogins(logins.map((login) => (login.id === next.id ? next : login)))
    }

    function open(next: Editing) {
      editing = next
      opened = new Set()
      revealed = new Map()
      revealing = null
      draft = defaultLoginFields
      via = ''
      composing = false
      composeHidden = true
      error = null
      handle.update()
    }

    function close() {
      if (saving) return
      editing = null
      revealed = new Map()
      handle.update()
    }

    async function reveal(login: SavedLogin, entry: LoginField) {
      if (revealed.has(entry.name)) {
        revealed.delete(entry.name)
        handle.update()
        return
      }
      revealing = entry.name
      error = null
      handle.update()
      try {
        let secret = await api<SavedLoginSecret>(revealPath(login), { method: 'POST', body: { field: entry.name } })
        revealed.set(entry.name, secret.value)
      } catch (caught) {
        error = errorMessage(caught)
      }
      revealing = null
      handle.update()
    }

    function RevealRow(login: SavedLogin, entry: LoginField) {
      let value = revealed.get(entry.name)
      return (
        <div key={`reveal:${entry.name}`} class="login-reveal">
          <button
            type="button"
            class="link login-reveal-toggle"
            aria-label={`${value === undefined ? 'Show' : 'Hide'} the ${lowerLabel(entry.label)}`}
            disabled={revealing === entry.name}
            mix={on('click', () => reveal(login, entry))}
          >
            <Icon name={value === undefined ? 'eye' : 'x'} size={12} />
            {value === undefined ? `Show the ${lowerLabel(entry.label)}` : `Hide the ${lowerLabel(entry.label)}`}
          </button>
          {value !== undefined && (
            <div class="login-revealed">
              <code class="mono">{value}</code>
              <CopyButton value={value} name={`Copy the ${lowerLabel(entry.label)}`} />
            </div>
          )}
        </div>
      )
    }

    function ViaBadge(login: SavedLogin) {
      if (!login.via) return null
      let provider = signInProvider(login.via)
      return (
        <span class="badge login-badge login-via" title={`Signs in with ${provider?.name ?? login.via}; no password of its own`}>
          {provider && <img src={provider.logo} alt="" width={11} height={11} />}
          {provider?.name ?? login.via}
        </span>
      )
    }

    function CreatedByClaude(login: SavedLogin) {
      let creator = claudeCreator(login, handle.props.sandboxes)
      if (!creator) return null
      return (
        <div class="sub login-created-by" title={`${creator.text} on ${formatDate(creator.at)}`}>
          <Icon name="sparkles" size={11} />
          <span class="truncate">
            {creator.text} · {timeAgo(creator.at, now)}
          </span>
        </div>
      )
    }

    async function save(form: HTMLFormElement) {
      let target = editing
      if (!target || saving) return
      let data = new FormData(form)
      error = null
      saving = true
      handle.update()
      try {
        if (target.mode === 'add') {
          let created = await api<SavedLogin>('/api/v1/logins', { method: 'POST', body: via ? viaLoginBody(via, data) : newLoginBody(draft, data) })
          logins = sortLogins([...logins, created])
          toast.success(`Saved the ${siteName(created.site)} login`, created.sandboxes.length > 0 ? undefined : 'Let a sandbox use it from Used by.')
        } else if (target.mode === 'edit') {
          let changes = loginChanges(target.login, data)
          if (Object.keys(changes).length > 0) {
            replace(await api<SavedLogin>(loginPath(target.login), { method: 'PATCH', body: changes }))
            toast.success(`Updated the ${siteName(target.login.site)} login`)
          }
        } else {
          let sandboxId = String(data.get('sandbox') ?? '')
          await api(`${loginPath(target.login)}/sandboxes/${encodeURIComponent(sandboxId)}`, { method: 'PUT' })
          let login = logins.find((entry) => entry.id === target.login.id) ?? target.login
          replace({ ...login, sandboxes: [...login.sandboxes, sandboxId] })
          toast.success(`${sandboxName(sandboxId)} can use it now`, 'Claude there can have ent type this login when a site asks it to sign in.')
        }
        editing = null
      } catch (caught) {
        error = errorMessage(caught)
      }
      saving = false
      handle.update()
    }

    function focusTargetAfterDeleting(login: SavedLogin) {
      let label = `Delete the ${siteName(login.site)} login`
      let row = Array.from(document.querySelectorAll<HTMLElement>('button.danger')).find((button) => button.getAttribute('aria-label') === label)?.closest('tr')
      let rows = Array.from(row?.parentElement?.querySelectorAll<HTMLElement>(':scope > tr') ?? [])
      let index = row ? rows.indexOf(row) : -1
      for (let other of [...rows.slice(index + 1), ...rows.slice(0, Math.max(index, 0)).reverse()]) {
        let target = other.querySelector<HTMLElement>('button.danger')
        if (target) return target
      }
      return document.querySelector<HTMLElement>('.settings-intro .btn-primary')
    }

    async function confirm() {
      if (!pending) return
      let current = pending
      try {
        if (current.kind === 'delete') {
          await api(loginPath(current.login), { method: 'DELETE' }).catch(ignoreAlreadyGone)
          let next = focusTargetAfterDeleting(current.login)
          logins = logins.filter((login) => login.id !== current.login.id)
          toast.success(`Deleted the ${siteName(current.login.site)} login`, 'No sandbox can use it any more.')
          pending = null
          await handle.update()
          whenQuietBacksSettle(() => {
            if (next?.isConnected && !document.querySelector('dialog[open]')) next.focus({ preventScroll: true })
          })
          return
        } else {
          await api(`${loginPath(current.login)}/sandboxes/${encodeURIComponent(current.sandboxId)}`, { method: 'DELETE' }).catch(ignoreAlreadyGone)
          logins = logins.map((login) => (login.id === current.login.id ? { ...login, sandboxes: login.sandboxes.filter((id) => id !== current.sandboxId) } : login))
          toast.success(`${sandboxName(current.sandboxId)} can no longer use it`, 'Cookies already in that sandbox’s Chrome stay until they expire or you sign out there.')
        }
        pending = null
      } catch (error) {
        toast.error('Could not change the login', errorMessage(error))
      } finally {
        handle.update()
      }
    }

    function GrantButton(login: SavedLogin) {
      if (grantableSandboxes(login, own).length === 0) return null
      return (
        <button
          type="button"
          class="login-grant-add"
          title="Let another sandbox use it"
          aria-label={`Let another sandbox use the ${siteName(login.site)} login`}
          mix={on('click', () => open({ mode: 'grant', login }))}
        >
          <Icon name="plus" size={12} />
        </button>
      )
    }

    function dialogTitle(target: Editing | null) {
      if (target?.mode === 'edit') return `Edit the ${siteName(target.login.site)} login`
      if (target?.mode === 'grant') return `Use ${siteName(target.login.site)} in another sandbox`
      return 'Add login'
    }

    function dialogDescription(target: Editing | null) {
      if (target?.mode === 'edit' && target.login.via)
        return `This account has no password of its own. Claude signs in with ${signInProvider(target.login.via)?.name ?? target.login.via} and picks this account.`
      if (target?.mode === 'add' && via)
        return `For an account you sign in to with ${signInProvider(via)?.name ?? via}. Claude presses its button and picks this account; ent keeps no password for it.`
      if (target?.mode === 'edit' && target.login.createdBy?.generated)
        return 'Claude created this account, and ent made its password. Show it to sign in yourself. Leave a field empty to keep its current value.'
      if (target?.mode === 'edit') return 'Leave a field empty to keep its current value. Sandboxes that are signed in stay signed in.'
      if (target?.mode === 'grant') return `Claude in that sandbox can then have ent type ${loginAccount(target.login)} when the site asks it to sign in.`
      return 'Add the fields the site asks for. ent types them into a sandbox’s Chrome when Claude there has to sign in. Claude never sees them.'
    }

    function submitLabel(target: Editing | null) {
      if (target?.mode === 'edit') return 'Save'
      if (target?.mode === 'grant') return 'Allow'
      return 'Add login'
    }

    function open_(name: string) {
      opened.add(name)
      handle.update()
    }

    function addField(input: HTMLInputElement | null) {
      if (!input) return
      try {
        draft = [...draft, newField(input.value, composeHidden ? 'secret' : 'text', draft)]
        composing = false
        composeHidden = true
        error = null
      } catch (caught) {
        error = errorMessage(caught)
      }
      handle.update()
    }

    function FieldComposer() {
      if (!composing) {
        return AddFieldLink('Add a field', () => {
          composing = true
          error = null
          handle.update()
        })
      }
      return (
        <div class="field login-field-composer">
          <span class="label">New field</span>
          <div class="row" style={{ gap: '8px' }}>
            <input
              class="input"
              name="newField"
              type="text"
              autofocus
              autocomplete="off"
              spellcheck={false}
              placeholder="PIN, Customer number, Security answer…"
              mix={on('keydown', (event) => {
                if (event.key !== 'Enter') return
                event.preventDefault()
                addField(event.currentTarget)
              })}
            />
            <button
              type="button"
              class="btn btn-sm"
              mix={on('click', (event) => addField(event.currentTarget.closest('.login-field-composer')?.querySelector('input[name="newField"]') ?? null))}
            >
              Add
            </button>
          </div>
          <label class="check">
            <input
              type="checkbox"
              checked={composeHidden}
              mix={on('change', (event) => {
                composeHidden = event.currentTarget.checked
              })}
            />
            Hide what I type, like a password
          </label>
        </div>
      )
    }

    function OtherSitesInput(login?: SavedLogin) {
      return (
        <label class="field">
          <span class="label">
            Also signs in on <span class="faint">optional</span>
          </span>
          <input
            class="input"
            name="otherSites"
            type="text"
            autocomplete="off"
            autocapitalize="off"
            spellcheck={false}
            inputMode="url"
            defaultValue={login ? otherSitesText(login) : ''}
            placeholder="outlook.live.com, login.live.com"
          />
          <span class="hint">Other addresses of the same account. Claude gets this login there too without asking you.</span>
        </label>
      )
    }

    function FormFields(target: Editing) {
      if (target.mode === 'grant') {
        let choices = grantableSandboxes(target.login, own)
        return (
          <label class="field">
            <span class="label">Sandbox</span>
            <select class="select" name="sandbox" required>
              {choices.map((sandbox) => (
                <option key={sandbox.id} value={sandbox.id}>
                  {sandbox.name}
                </option>
              ))}
            </select>
          </label>
        )
      }
      if (target.mode === 'edit') {
        let { login } = target
        let shown = login.username ? displayField(savedFields(login)) : undefined
        return (
          <>
            {savedFields(login).map((entry) => {
              if (entry.name === shown?.name) return LoginFieldInput(entry, { defaultValue: login.username, required: true })
              if (isFilled(login, entry)) {
                return (
                  <>
                    {LoginFieldInput(entry, { placeholder: 'Unchanged' })}
                    {RevealRow(login, entry)}
                    {entry.optional && (
                      <label key={`remove:${entry.name}`} class="check">
                        <input type="checkbox" name={`remove:${entry.name}`} />
                        Remove the {entry.label}
                      </label>
                    )}
                  </>
                )
              }
              if (collapsedByDefault(entry) && !opened.has(entry.name)) return AddFieldLink(`Add a ${entry.label}`, () => open_(entry.name))
              return LoginFieldInput(entry, { optionalNote: entry.optional })
            })}
            {OtherSitesInput(login)}
          </>
        )
      }
      return (
        <>
          <div class="field">
            <span class="label">Signs in with</span>
            <div
              class="login-via-picks"
              role="radiogroup"
              aria-label="Signs in with"
              mix={on('keydown', (event) => moveRovingFocus(event, '[role="radio"]')?.click())}
            >
              {[{ host: '', name: 'Password', logo: '' }, ...signInProviders].map((provider) => (
                <button
                  key={provider.host || 'password'}
                  type="button"
                  role="radio"
                  class="login-via-pick"
                  aria-checked={via === provider.host ? 'true' : 'false'}
                  tabIndex={via === provider.host ? 0 : -1}
                  mix={on('click', () => {
                    via = provider.host
                    error = null
                    handle.update()
                  })}
                >
                  {provider.logo ? <img src={provider.logo} alt="" width={14} height={14} /> : <Icon name="key" size={13} />}
                  {provider.name}
                </button>
              ))}
            </div>
          </div>
          <label class="field">
            <span class="label">Site</span>
            <input
              class="input"
              name="site"
              type="text"
              required
              autofocus={prefersAutofocus()}
              autocomplete="off"
              autocapitalize="off"
              spellcheck={false}
              inputMode="url"
              placeholder={via ? 'linear.app' : 'github.com'}
            />
          </label>
          {via && LoginFieldInput({ ...viaAccountField, hint: `The ${signInProvider(via)?.name} account this site signs in with, such as ${signInProvider(via)?.example}.` }, { required: true })}
          {!via && draft.map((entry) =>
            collapsedByDefault(entry) && !opened.has(entry.name)
              ? AddFieldLink(`Add a ${entry.label}`, () => open_(entry.name))
              : LoginFieldInput(entry, {
                  required: !entry.optional,
                  optionalNote: entry.optional,
                  onRemove:
                    draft.length > 1
                      ? () => {
                          draft = draft.filter((other) => other.name !== entry.name)
                          handle.update()
                        }
                      : undefined,
                }),
          )}
          {!via && FieldComposer()}
          {OtherSitesInput()}
          <div class="field">
            <span class="label">Sandboxes that may use it</span>
            <SandboxPicks sandboxes={own} />
          </div>
        </>
      )
    }

    return () => {
      let shown = logins.filter((login) => matchesLoginSearch(login, query, sandboxName))
      return (
        <div class="page">
          <div class="page-header settings-header">
            <h1 class="page-title">Settings</h1>
          </div>
          <SettingsTabs current="passwords" admin={handle.props.admin} pages={handle.props.pages} />
          <div class="page-header settings-intro">
            <p class="page-subtitle">Your ent password manager keeps the logins ent types into your sandboxes’ Chrome when Claude has to sign in. They stay encrypted on your ent server and Claude never sees them.</p>
            <button type="button" class="btn btn-primary" mix={on('click', () => open({ mode: 'add' }))}>
              <Icon name="plus" size={15} />
              Add login
            </button>
          </div>

          {logins.length === 0 ? (
            <div class="card empty">
              <div class="empty-icon">
                <Icon name="key" size={24} />
              </div>
              <h2>Your password manager is empty</h2>
              <p>Add a login here and pick the sandboxes that may use it. Logins you save when Claude asks you to sign in show up here too.</p>
            </div>
          ) : (
            <>
              <div class="filter-bar" role="search">
                <label class="filter-search">
                  <Icon name="search" size={14} />
                  <input
                    class="input"
                    type="search"
                    name="q"
                    aria-label="Search logins"
                    placeholder="Search site, account or sandbox"
                    autocomplete="off"
                    autocapitalize="off"
                    spellcheck={false}
                    mix={on('input', (event) => {
                      query = event.currentTarget.value
                      handle.update()
                    })}
                  />
                </label>
                <span class="muted small nowrap">{query.trim() ? `${shown.length} of ${logins.length}` : `${logins.length} ${logins.length === 1 ? 'login' : 'logins'}`}</span>
              </div>
              <div class="card table-card">
                <table class="table logins-table">
                  <thead>
                    <tr>
                      <th class="login-site-col">Site</th>
                      <th>Used by</th>
                      <th class="hide-sm">Last refreshed</th>
                      <th class="actions">
                        <span class="faint">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {shown.length === 0 && (
                      <tr>
                        <td colSpan={4} class="muted logins-no-match">
                          No login matches “{query.trim()}”
                        </td>
                      </tr>
                    )}
                    {shown.map((login) => (
                      <tr key={login.id}>
                        <td class="login-site-col">
                          <div class="login-row-site">
                            <span class="login-site-mark small login-site-initial" aria-hidden="true">
                              {siteInitial(login.site)}
                            </span>
                            <div style={{ minWidth: 0 }}>
                              <div class="name truncate">{siteName(login.site)}</div>
                              <div class="sub truncate">
                                {loginAccount(login)}
                                {login.hasTotp && <span class="badge login-badge">2FA</span>}
                                {ViaBadge(login)}
                              </div>
                              {login.otherSites && login.otherSites.length > 0 && (
                                <div class="sub truncate" title={`Also signs in on ${otherSitesText(login)}`}>
                                  Also {otherSitesText(login)}
                                </div>
                              )}
                              {login.label && <div class="sub truncate">{login.label}</div>}
                              {CreatedByClaude(login)}
                            </div>
                          </div>
                        </td>
                        <td>
                          <div class="login-grants">
                            {login.sandboxes.length === 0 && <span class="muted small">No sandbox</span>}
                            {login.sandboxes.map((sandboxId) => (
                              <span key={sandboxId} class="login-grant">
                                <a href={`/sandboxes/${encodeURIComponent(sandboxName(sandboxId))}`}>
                                  {sandboxName(sandboxId)}
                                </a>
                                <button
                                  type="button"
                                  class="login-grant-revoke"
                                  title={`Revoke ${sandboxName(sandboxId)}’s access`}
                                  aria-label={`Revoke ${sandboxName(sandboxId)}’s access to ${siteName(login.site)}`}
                                  mix={on('click', () => {
                                    pending = { kind: 'revoke', login, sandboxId }
                                    handle.update()
                                  })}
                                >
                                  <Icon name="x" size={11} />
                                </button>
                              </span>
                            ))}
                            {GrantButton(login)}
                          </div>
                        </td>
                        <td class="hide-sm muted small nowrap">{login.refreshedAt ? timeAgo(login.refreshedAt, now) : `Saved ${timeAgo(login.createdAt, now)}`}</td>
                        <td class="actions">
                          <div class="row" style={{ justifyContent: 'flex-end', gap: '2px' }}>
                            <button
                              type="button"
                              class="icon-btn"
                              title="Edit login"
                              aria-label={`Edit the ${siteName(login.site)} login`}
                              mix={on('click', () => open({ mode: 'edit', login }))}
                            >
                              <Icon name="pencil" size={14} />
                            </button>
                            <button
                              type="button"
                              class="icon-btn danger"
                              title="Delete login"
                              aria-label={`Delete the ${siteName(login.site)} login`}
                              mix={on('click', () => {
                                pending = { kind: 'delete', login }
                                handle.update()
                              })}
                            >
                              <Icon name="trash" size={14} />
                            </button>
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </>
          )}
          <p class="hint" style={{ marginTop: '14px' }}>
            A login only works in the sandboxes listed next to it. Revoking stops Claude there from typing it again; to sign the sandbox’s Chrome out too, sign out in its desktop.
          </p>

          <Dialog
            open={editing !== null}
            onClose={close}
            icon={editing?.mode === 'edit' ? 'pencil' : 'key'}
            title={dialogTitle(editing)}
            description={dialogDescription(editing)}
            footer={
              <>
                <button type="button" class="btn btn-ghost" disabled={saving} mix={on('click', close)}>
                  Cancel
                </button>
                <button type="submit" form="login-form" class="btn btn-primary" disabled={saving}>
                  {saving ? <Spinner /> : editing?.mode === 'add' && <Icon name="plus" size={14} />}
                  {submitLabel(editing)}
                </button>
              </>
            }
          >
            {editing && (
              <form
                id="login-form"
                class="stack"
                mix={on('submit', (event) => {
                  event.preventDefault()
                  save(event.currentTarget)
                })}
              >
                {FormFields(editing)}
                <ErrorText message={error} />
              </form>
            )}
          </Dialog>

          <ConfirmDialog
            open={pending !== null}
            title={pending?.kind === 'delete' ? `Delete the ${siteName(pending.login.site)} login?` : `Stop ${pending?.kind === 'revoke' ? sandboxName(pending.sandboxId) : ''} using the ${pending?.kind === 'revoke' ? siteName(pending.login.site) : ''} login?`}
            body={
              pending?.kind === 'delete'
                ? `${forgetsText(pending.login)} Sandboxes that are signed in stay signed in until the site signs them out.`
                : 'Claude in that sandbox can no longer have ent type it. The sandbox itself is not touched, its Chrome stays signed in until you sign out in its desktop, and the login stays saved for your other sandboxes.'
            }
            confirmLabel={pending?.kind === 'delete' ? 'Delete login' : 'Revoke access'}
            confirmIcon={pending?.kind === 'delete' ? 'trash' : 'x'}
            onConfirm={confirm}
            onClose={() => {
              pending = null
              handle.update()
            }}
          />
        </div>
      )
    }
  },
)
