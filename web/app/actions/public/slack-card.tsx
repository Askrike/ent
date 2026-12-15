import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage, mySandboxesPath } from './api.ts'
import { Icon } from './icons.tsx'
import { subscribe } from './live.ts'
import { replaceUrl } from './replace-url.ts'
import {
  defaultSandboxChoices,
  isInstalled,
  slackAppBody,
  slackConfigTokenUrl,
  slackLinkKey,
  slackInstallationPath,
  slackLinkPath,
  slackOAuthHref,
  slackOutcome,
  slackPopupHref,
  slackStage,
  slackWorkspaceUrl,
  unlinkedWorkspaces,
  withoutSlackOutcome,
  workspaceName,
} from './slack-format.ts'
import { toast } from './toast.ts'
import type { Sandbox, SlackInstallation, SlackLink, SlackStatus } from './types.ts'
import { ConfirmDialog, CopyButton, ErrorText, Spinner } from './ui.tsx'

type Pending = { kind: 'app' } | { kind: 'workspace'; installation: SlackInstallation } | { kind: 'unlink'; link: SlackLink }

function dateOf(value: string) {
  let date = new Date(value)
  return Number.isNaN(date.getTime()) ? '' : date.toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' })
}

export function SlackCard(handle: Handle<{ status: SlackStatus; sandboxes: Sandbox[]; inChat?: boolean }>) {
  let status = handle.props.status
  let sandboxes = handle.props.sandboxes
  let byHand = false
  let settingUp = false
  let saving = false
  let setupError: string | null = null
  let pastingToken = false
  let tokenSaving = false
  let tokenError: string | null = null
  let busy = new Set<string>()
  let linkErrors = new Map<string, string>()
  let pending: Pending | null = null

  async function reload() {
    try {
      let [nextStatus, nextSandboxes] = await Promise.all([api<SlackStatus>('/api/v1/slack'), api<Sandbox[]>(mySandboxesPath).catch(() => null)])
      status = nextStatus
      if (nextSandboxes) sandboxes = nextSandboxes
      handle.update()
    } catch {}
  }

  handle.queueTask(() => {
    subscribe((event) => {
      if (event.type === 'apps' || event.type === 'resync') reload()
    }, handle.signal)
    if (handle.props.inChat) {
      window.addEventListener(
        'message',
        (message) => {
          if (message.origin === location.origin && message.data?.type === 'ent-app-connected') reload()
        },
        { signal: handle.signal },
      )
      return
    }
    let outcome = slackOutcome(location.search)
    if (!outcome) return
    replaceUrl(withoutSlackOutcome(location.href))
    if (outcome === 'installed') toast.success(`@${status.botName} is in Slack`, `Invite it to a channel with /invite @${status.botName}, or send it a direct message.`)
    else toast.success('Slack is linked', `Mention @${status.botName} in Slack and Claude works on it in your sandbox.`)
    document.getElementById('slack')?.scrollIntoView({ block: 'start' })
  })

  async function createApp(form: HTMLFormElement) {
    saving = true
    setupError = null
    handle.update()
    try {
      status = await api<SlackStatus>('/api/v1/admin/slack/app', { method: 'POST', body: slackAppBody(new FormData(form), byHand) })
      byHand = false
      toast.success('Slack app is ready', `Now add @${status.botName} to your Slack workspace.`)
    } catch (caught) {
      setupError = errorMessage(caught)
    }
    saving = false
    handle.update()
  }

  async function addFromToken(form: HTMLFormElement) {
    tokenSaving = true
    tokenError = null
    handle.update()
    try {
      let botToken = String(new FormData(form).get('botToken') ?? '').trim()
      status = await api<SlackStatus>('/api/v1/admin/slack/installations', { method: 'POST', body: { botToken } })
      pastingToken = false
      toast.success(`@${status.botName} is in Slack`, 'Now link your own Slack account below.')
    } catch (caught) {
      tokenError = errorMessage(caught)
    }
    tokenSaving = false
    handle.update()
  }

  function TokenInstall() {
    if (!status.admin || !status.installUrl) return null
    if (!pastingToken) {
      return (
        <button
          type="button"
          class="btn btn-ghost btn-sm"
          mix={on('click', () => {
            pastingToken = true
            tokenError = null
            handle.update()
          })}
        >
          Already added from Slack?
        </button>
      )
    }
    return (
      <form
        class="stack slack-form"
        mix={on('submit', (event) => {
          event.preventDefault()
          addFromToken(event.currentTarget)
        })}
      >
        <label class="field">
          <span class="label">Bot User OAuth Token</span>
          <input class="input mono" name="botToken" type="password" required autocomplete="off" spellcheck={false} placeholder="xoxb-…" />
          <span class="hint">
            If you pressed Install to Workspace in Slack's own app settings, ent never got the bot's token. Copy it from the app's OAuth &amp; Permissions page in Slack
            {status.appId && (
              <>
                {' '}
                (
                <a class="link" href={`https://api.slack.com/apps/${encodeURIComponent(status.appId)}/oauth`} target="_blank" rel="noopener noreferrer">
                  open it
                  <Icon name="external" size={12} />
                </a>
                )
              </>
            )}
            .
          </span>
        </label>
        <ErrorText message={tokenError} />
        <div class="row slack-form-foot">
          <button type="submit" class="btn btn-primary" disabled={tokenSaving}>
            {tokenSaving && <Spinner />}
            Add the workspace
          </button>
          <button
            type="button"
            class="btn btn-ghost"
            mix={on('click', () => {
              pastingToken = false
              tokenError = null
              handle.update()
            })}
          >
            Cancel
          </button>
        </div>
      </form>
    )
  }

  async function setDefault(link: SlackLink, defaultSandbox: string) {
    let key = slackLinkKey(link)
    busy.add(key)
    linkErrors.delete(key)
    handle.update()
    try {
      let links = await api<SlackLink[]>(slackLinkPath(link), { method: 'PUT', body: { defaultSandbox } })
      status = { ...status, links: links ?? status.links }
      toast.success(defaultSandbox ? `Slack requests go to ${defaultSandbox}` : 'Slack requests go to your latest sandbox')
    } catch (caught) {
      linkErrors.set(key, errorMessage(caught))
    }
    busy.delete(key)
    handle.update()
  }

  async function confirm() {
    if (!pending) return
    let current = pending
    try {
      if (current.kind === 'app') {
        await api('/api/v1/admin/slack/app', { method: 'DELETE' })
        toast.success('Removed the Slack app', 'Delete it in Slack too if you no longer need it.')
      } else if (current.kind === 'workspace') {
        await api(slackInstallationPath(current.installation, status.admin), { method: 'DELETE' })
        toast.success(`Removed @${status.botName} from ${current.installation.teamName}`, 'Uninstall the app in Slack too to take it out of the workspace.')
      } else {
        await api(slackLinkPath(current.link), { method: 'DELETE' })
        toast.success('Unlinked your Slack account')
      }
      pending = null
      await reload()
    } catch (caught) {
      toast.error('Could not do that', errorMessage(caught))
    } finally {
      handle.update()
    }
  }

  function ask(next: Pending) {
    pending = next
    handle.update()
  }

  function TokenFields() {
    return (
      <label class="field">
        <span class="label">App configuration token</span>
        <input class="input mono" name="configToken" type="password" required autocomplete="off" spellcheck={false} placeholder="xoxe.xoxp-…" />
        <span class="hint">
          In Slack open{' '}
          <a class="link" href={slackConfigTokenUrl} target="_blank" rel="noopener noreferrer">
            Your Apps
            <Icon name="external" size={12} />
          </a>
          , scroll to Your App Configuration Tokens and press Generate Token for your workspace. ent uses it once to create the app and does not keep it.
        </span>
      </label>
    )
  }

  function HandFields() {
    return (
      <>
        <p class="hint">
          Slack opened in a new tab with ent's manifest filled in. Create the app there, then copy these from its Basic Information page.
        </p>
        <div class="app-panel-grid">
          <label class="field">
            <span class="label">App ID</span>
            <input class="input mono" name="appId" type="text" autocomplete="off" spellcheck={false} />
          </label>
          <label class="field">
            <span class="label">Client ID</span>
            <input class="input mono" name="clientId" type="text" required autocomplete="off" spellcheck={false} />
          </label>
          <label class="field">
            <span class="label">Client secret</span>
            <input class="input mono" name="clientSecret" type="password" required autocomplete="off" />
          </label>
          <label class="field">
            <span class="label">Signing secret</span>
            <input class="input mono" name="signingSecret" type="password" required autocomplete="off" />
          </label>
        </div>
      </>
    )
  }

  function CreateForm() {
    return (
      <form
        class="stack slack-form"
        mix={on('submit', (event) => {
          event.preventDefault()
          createApp(event.currentTarget)
        })}
      >
        {byHand ? HandFields() : TokenFields()}
        <label class="field">
          <span class="label">
            Bot name <span class="faint">(optional)</span>
          </span>
          <input class="input" name="botName" type="text" autocomplete="off" spellcheck={false} placeholder={status.botName || 'ent'} />
          <span class="hint">People mention it in Slack as @{status.botName || 'ent'}.</span>
        </label>
        <ErrorText message={setupError} />
        <div class="row slack-form-foot">
          <button type="submit" class="btn btn-primary" disabled={saving}>
            {saving && <Spinner />}
            {byHand ? 'Save the app' : 'Create the app'}
          </button>
          {byHand ? (
            <button
              type="button"
              class="btn btn-ghost"
              mix={on('click', () => {
                byHand = false
                setupError = null
                handle.update()
              })}
            >
              Use a configuration token instead
            </button>
          ) : (
            status.createAppUrl && (
              <a
                class="btn btn-ghost"
                href={status.createAppUrl}
                target="_blank"
                rel="noopener noreferrer"
                mix={on('click', () => {
                  byHand = true
                  setupError = null
                  handle.update()
                })}
              >
                or create it by hand
                <Icon name="external" size={12} />
              </a>
            )
          )}
        </div>
      </form>
    )
  }

  function oauthLink(base: string, outcome: 'installed' | 'linked', team?: string) {
    if (handle.props.inChat) return { href: slackPopupHref(base, team), target: '_blank', rel: 'opener' }
    return { href: slackOAuthHref(base, outcome, team) }
  }

  function InstallButton(label: string, primary: boolean) {
    if (!status.installUrl) return null
    return (
      <a class={primary ? 'btn btn-primary' : 'btn btn-sm'} {...oauthLink(status.installUrl, 'installed')}>
        <Icon name={primary ? 'slack' : 'plus'} size={14} />
        {label}
      </a>
    )
  }

  function MemberInstall() {
    return (
      <div class="stack slack-block">
        <h3 class="slack-block-title">Add @{status.botName} to your workspace</h3>
        <span class="hint">Slack asks you to allow it, and links your Slack account at the same time. If @{status.botName} is already in your workspace, link your account below instead.</span>
        <span>{InstallButton('Add to Slack', true)}</span>
      </div>
    )
  }

  function Setup() {
    let stage = slackStage(status)
    return (
      <ol class="steps slack-steps">
        <li class={stage === 'create' ? undefined : 'done'}>
          <span class="step-title">
            Create the Slack app
            {stage !== 'create' && <Icon name="check" size={14} class="slack-step-done" />}
          </span>
          {stage === 'create' ? CreateForm() : <span class="hint">The app {status.appId && <code>{status.appId}</code>} is saved on your ent server.</span>}
        </li>
        <li>
          <span class="step-title">Add @{status.botName} to a workspace</span>
          <span class="hint">Slack asks you to allow it. Your own Slack account gets linked at the same time.</span>
          {stage === 'create' ? (
            <span>
              <button type="button" class="btn" disabled>
                <Icon name="slack" size={14} />
                Add to Slack
              </button>
            </span>
          ) : (
            <>
              <span>{InstallButton('Add to Slack', true)}</span>
              {TokenInstall()}
            </>
          )}
        </li>
      </ol>
    )
  }

  function Workspaces() {
    return (
      <div class="stack slack-block">
        <div class="slack-block-head">
          <h3 class="slack-block-title">Workspaces</h3>
          {InstallButton('Add another workspace', false)}
        </div>
        <ul class="slack-list">
          {status.installations.map((installation) => {
            let url = slackWorkspaceUrl(installation)
            return (
              <li key={installation.teamId} class="slack-item">
                <div class="slack-item-text">
                  <span class="slack-item-name">
                    {url ? (
                      <a class="link" href={url} target="_blank" rel="noopener noreferrer">
                        {installation.teamName}
                      </a>
                    ) : (
                      installation.teamName
                    )}
                  </span>
                  <span class="slack-item-meta">
                    {[installation.teamDomain && `${installation.teamDomain}.slack.com`, installation.installedBy && `added by ${installation.installedBy}`, dateOf(installation.installedAt)]
                      .filter(Boolean)
                      .join(' · ')}
                  </span>
                </div>
                {installation.removable && (
                  <button
                    type="button"
                    class="icon-btn"
                    title={`Remove @${status.botName} from ${installation.teamName}`}
                    aria-label={`Remove @${status.botName} from ${installation.teamName}`}
                    mix={on('click', () => ask({ kind: 'workspace', installation }))}
                  >
                    <Icon name="trash" size={14} />
                  </button>
                )}
              </li>
            )
          })}
        </ul>
      </div>
    )
  }

  function LinkRow(link: SlackLink) {
    let key = slackLinkKey(link)
    let installed = isInstalled(status, link.teamId)
    let team = workspaceName(status, link.teamId, link.teamName)
    return (
      <li key={key} class="slack-item slack-link">
        <div class="slack-item-text">
          <span class="slack-item-name">
            {link.slackName || link.slackUserId} <span class="faint">in {team}</span>
          </span>
          {!installed && (
            <span class="app-row-note">
              @{status.botName} is not in {team} yet.{' '}
              {status.installUrl && (
                <a class="link" {...oauthLink(status.installUrl, 'installed', link.teamId)}>
                  Add it to {team}
                </a>
              )}
            </span>
          )}
          <ErrorText message={linkErrors.get(key)} />
        </div>
        <label class="slack-default">
          <span class="slack-default-label">Sandbox</span>
          <select
            class="select"
            aria-label={`Sandbox for Slack requests from ${team}`}
            disabled={busy.has(key)}
            mix={on('change', (event) => setDefault(link, event.currentTarget.value))}
          >
            <option value="" selected={!link.defaultSandbox}>
              Latest running sandbox
            </option>
            {defaultSandboxChoices(sandboxes, link.defaultSandbox).map((name) => (
              <option key={name} value={name} selected={name === link.defaultSandbox}>
                {name}
              </option>
            ))}
          </select>
        </label>
        <div class="slack-item-actions">
          {busy.has(key) && <Spinner />}
          <button type="button" class="btn btn-sm btn-ghost" mix={on('click', () => ask({ kind: 'unlink', link }))}>
            Unlink
          </button>
        </div>
      </li>
    )
  }

  function Account() {
    let missing = unlinkedWorkspaces(status)
    return (
      <div class="stack slack-block">
        <div class="slack-block-head">
          <h3 class="slack-block-title">Your Slack account</h3>
          {status.links.length > 0 && status.linkUrl && missing.length > 0 && (
            <a class="btn btn-sm" {...oauthLink(status.linkUrl, 'linked', missing.length === 1 ? missing[0].teamId : undefined)}>
              <Icon name="link" size={13} />
              Link {missing.length === 1 ? missing[0].teamName : 'another workspace'}
            </a>
          )}
        </div>
        {status.links.length === 0 ? (
          <div class="slack-empty">
            <p class="hint">Link your Slack account so @{status.botName} knows which ent account and sandboxes are yours.</p>
            {status.linkUrl && (
              <span>
                <a class="btn btn-primary" {...oauthLink(status.linkUrl, 'linked', missing.length === 1 ? missing[0].teamId : undefined)}>
                  <Icon name="slack" size={14} />
                  Link your Slack account
                </a>
              </span>
            )}
          </div>
        ) : (
          <ul class="slack-list">{status.links.map(LinkRow)}</ul>
        )}
      </div>
    )
  }

  function HowTo() {
    let bot = `@${status.botName}`
    return (
      <p class="hint slack-howto">
        Mention <code>{bot}</code> in a channel after <code>/invite {bot}</code>, or DM it. Start with <code>in &lt;sandbox&gt;:</code> to pick a sandbox. Replies in the thread
        go to the same Claude session, and Claude posts its answer back there.
      </p>
    )
  }

  function UrlField(label: string, value: string) {
    return (
      <div class="field">
        <span class="label">{label}</span>
        <div class="row app-panel-row">
          <input class="input mono" type="text" readonly value={value} aria-label={label} />
          <CopyButton value={value} name={`Copy the ${label.toLowerCase()}`} />
        </div>
      </div>
    )
  }

  function AdminDetails() {
    if (!status.admin) return null
    return (
      <details class="slack-admin">
        <summary>
          <Icon name="chevronRight" size={14} class="slack-admin-chevron" />
          Admin details
        </summary>
        <div class="stack slack-admin-body">
          {UrlField('Events URL', status.eventsUrl)}
          {UrlField('Redirect URL', status.redirectUrl)}
          {status.manifest && (
            <details class="slack-manifest">
              <summary>App manifest</summary>
              <div class="slack-manifest-body">
                <pre>{status.manifest}</pre>
                <CopyButton value={status.manifest} name="Copy the app manifest" class="slack-manifest-copy" />
              </div>
            </details>
          )}
          {(status.configured || status.appId) && (
            <div class="row slack-form-foot">
              <button type="button" class="btn btn-sm btn-danger" mix={on('click', () => ask({ kind: 'app' }))}>
                <Icon name="trash" size={13} />
                Remove Slack app
              </button>
            </div>
          )}
        </div>
      </details>
    )
  }

  function Body() {
    let stage = slackStage(status)
    if (!status.admin && stage === 'create') return <p class="hint slack-waiting">An admin must set up Slack first.</p>
    if (!status.admin && stage === 'install') {
      return (
        <>
          {MemberInstall()}
          {Account()}
        </>
      )
    }
    if (handle.props.inChat && stage === 'ready') return Account()
    return (
      <>
        {stage !== 'ready' && Setup()}
        {stage === 'ready' && Workspaces()}
        {stage === 'ready' && Account()}
        {stage === 'ready' && HowTo()}
      </>
    )
  }

  function badge() {
    let stage = slackStage(status)
    if (stage === 'create') return <span class="badge">Not set up</span>
    if (stage === 'install') return <span class="badge warn">Not in a workspace</span>
    if (status.links.length > 0) return <span class="badge success">Linked</span>
    return <span class="badge">Not linked</span>
  }

  function folded() {
    return status.admin && slackStage(status) === 'create' && !settingUp
  }

  return () =>
    handle.props.inChat ? (
      <div class="stack slack-card slack-in-chat">
        {Body()}
        <ConfirmDialog
          open={pending !== null}
          title={pending?.kind === 'unlink' ? 'Unlink your Slack account?' : 'Remove this?'}
          body={`@${status.botName} no longer knows who you are in ${pending?.kind === 'unlink' ? workspaceName(status, pending.link.teamId, pending.link.teamName) : 'Slack'}, and Claude loses its Slack tools.`}
          confirmLabel="Unlink"
          confirmIcon="x"
          onConfirm={confirm}
          onClose={() => {
            pending = null
            handle.update()
          }}
        />
      </div>
    ) : (
    <section id="slack" class="card settings-section slack-card" data-folded={folded() ? '' : undefined} aria-labelledby="slack-title">
      <div class="card-body stack">
        <div class="integration-head">
          <div class="integration-logo slack-logo">
            <img src="/app-logos/slack.svg" alt="" width={20} height={20} />
          </div>
          <div class="spacer">
            <h2 class="integration-title" id="slack-title">
              Slack
              {badge()}
            </h2>
            <p class="muted small" style={{ marginTop: '4px' }}>
              Ask Claude from Slack. It works in your sandbox and posts the answer in the thread. Linked members also give Claude tools to read and post in Slack.
            </p>
          </div>
          {folded() && (
            <button
              type="button"
              class="btn btn-sm btn-primary"
              mix={on('click', () => {
                settingUp = true
                handle.update()
              })}
            >
              Set up Slack
            </button>
          )}
        </div>
        {!folded() && Body()}
        {!folded() && AdminDetails()}
      </div>
      <ConfirmDialog
        open={pending !== null}
        title={
          pending?.kind === 'app'
            ? 'Remove the Slack app?'
            : pending?.kind === 'workspace'
              ? `Remove @${status.botName} from ${pending.installation.teamName}?`
              : 'Unlink your Slack account?'
        }
        body={
          pending?.kind === 'app'
            ? `@${status.botName} stops answering in every workspace and ent forgets the app's secrets. Members keep their links, but need a new app to use them.`
            : pending?.kind === 'workspace'
              ? `@${status.botName} stops answering in ${pending.installation.teamName}. Add it again any time.`
              : `@${status.botName} no longer knows who you are in ${pending ? workspaceName(status, pending.link.teamId, pending.link.teamName) : 'Slack'}, and Claude loses its Slack tools.`
        }
        confirmLabel={pending?.kind === 'unlink' ? 'Unlink' : 'Remove'}
        confirmIcon={pending?.kind === 'unlink' ? 'x' : 'trash'}
        onConfirm={confirm}
        onClose={() => {
          pending = null
          handle.update()
        }}
      />
    </section>
  )
}
