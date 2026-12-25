import { clientEntry, on, updateUrl } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage, failureMessage, ignoreAlreadyGone } from './api.ts'
import type { ServerLink } from './api.ts'
import { formatDate, timeAgo, timeUntil } from './format.ts'
import { Avatar, Icon, type IconName } from './icons.tsx'
import { accountDefaultModel, modelChoice, modelOptions } from './session-models.ts'
import { toast } from './toast.ts'
import { setAISearchEnabled } from './session-search.ts'
import { altLabel, commandModifierLabel } from './shortcuts.ts'
import { createGitHubApp, githubSignInHref } from './github-app.ts'
import { generalSections } from './settings-index.ts'
import { settingsFilterEvent, settingsRevealEvent } from './settings-search.tsx'
import { SettingsTabs } from './settings-tabs.tsx'
import { NotificationsCard } from './notifications-card.tsx'
import { QuotaMeters, hasQuota } from './quota.tsx'
import { permissionRowsFor, permissionsFor, tokenAccessHint, tokenAccessLabel, tokenReachHint, tokenScopeBlocked, type TokenAccess, type TokenReach } from './token-scope.ts'
import type { ApiToken, ClaudeAccount, ClaudeAutoSwitch, ClaudeIntegration, ClaudeLoginStart, ClaudeUsageWindow, EnvVar, GitHubIntegration, Integrations, Repo, Sandbox, User, PageRef } from './types.ts'
import { TimezoneCard } from './timezone-card.tsx'
import { signOutBody, signOutThisDevice, stopTalkingToTheServer, tellOtherTabsSignedOut } from './signed-in-account.ts'
import { CodeBlock, ConfirmDialog, ErrorText, Meter, prefersAutofocus, Spinner, Switch, ToggleCard } from './ui.tsx'
import { every } from './poll.ts'
import { autoStopLabel, autoStopOptions, humanAutoStop, autoStopSeconds } from './auto-stop.ts'
import { leaveDocument } from './quiet-back.ts'
import { joinWords } from './routine-format.ts'
import { subscribe } from './live.ts'

const slowAfterMs = 300

const usagePlaceholderLabels = ['Current session (5h)', 'Weekly, all models']

function linkSectionId(link: ServerLink) {
  return `link-${link.label.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '')}`
}

const sections = generalSections

function appSettingsUrl(github: GitHubIntegration) {
  return github.settingsUrl || github.visibilityUrl?.replace(/\/advanced$/, '') || github.appUrl
}

type Confirm = { title: string; body: string; label: string; icon?: IconName; action: () => Promise<void> }

const taskFailures: Record<string, string> = {
  claude: 'Could not connect Claude',
  'claude-account': 'Could not change the Claude account',
  github: 'Could not connect GitHub',
  env: 'Could not save the variable',
  tokens: 'Could not create the token',
}

function failedConfirmTitle(question: string) {
  let asked = question.trim().replace(/\?$/, '')
  return `Could not ${asked.charAt(0).toLowerCase()}${asked.slice(1)}`
}

export const SettingsView = clientEntry(
  import.meta.url,
  function SettingsView(
    handle: Handle<{
      integrations: Integrations
      env: EnvVar[] | null
      tokens: ApiToken[] | null
      baseUrl: string
      user?: User
      repos?: Pick<Repo, 'fullName' | 'private'>[] | null
      claudeAccounts?: ClaudeAccount[] | null
      passwordLogin: boolean
      links?: ServerLink[]
      pages?: PageRef[]
      now: number
    }>,
  ) {
    let integrations = handle.props.integrations
    let envFailed = handle.props.env === null
    let tokensFailed = handle.props.tokens === null
    let env = handle.props.env ?? []
    let tokens = handle.props.tokens ?? []
    let now = handle.props.now
    let confirm: Confirm | null = null
    let busy = new Set<string>()
    let slow = new Set<string>()
    let gitDirty = false
    let errors: Record<string, string | null> = {}
    let repos: Pick<Repo, 'fullName' | 'private'>[] | null = handle.props.repos ?? null
    let reposError: string | null = null
    let githubOrg = ''
    let claudeEditing = false
    let claudePasteToken = false
    let claudeLogin: ClaudeLoginStart | null = null
    let claudeAccounts: ClaudeAccount[] | null = handle.props.claudeAccounts ?? null
    let claudeAccountsError: string | null = null
    let claudeRenaming: string | null = null
    let newToken: ApiToken | null = null
    let tokenAccess: TokenAccess = 'full'
    let tokenChoices: Record<string, string> = {}
    let tokenReach: TokenReach = 'all'
    let tokenSandboxes: Sandbox[] | null = null
    let tokenSandboxesError: string | null = null

    async function loadTokenSandboxes() {
      if (tokenSandboxes) return
      try {
        let mine = await api<Sandbox[]>('/api/v1/sandboxes?scope=mine')
        tokenSandboxes = mine.filter((sandbox) => !sandbox.admin)
        tokenSandboxesError = null
      } catch (error) {
        tokenSandboxesError = errorMessage(error)
      }
      handle.update()
    }
    let envSecret = true
    let envMatch: EnvVar | undefined
    let currentSection: string | null = null
    let pinnedSection = false

    function followVisibleSection() {
      let frame = 0
      let pick = () => {
        frame = 0
        if (pinnedSection) return
        let sections = Array.from(document.querySelectorAll<HTMLElement>('.settings-section[id]:not([hidden])'))
        let scroller = sections[0] && scrollParent(sections[0])
        let atEnd = scroller ? scroller.scrollTop > 0 && scroller.scrollTop + scroller.clientHeight >= scroller.scrollHeight - 2 : false
        let top = scroller && scroller !== document.scrollingElement ? scroller.getBoundingClientRect().top : 0
        let line = top + Math.min(160, window.innerHeight * 0.3)
        let next = atEnd ? sections.at(-1) : sections.filter((section) => section.getBoundingClientRect().top <= line).at(-1) ?? sections[0]
        if (!next || next.id === currentSection) return
        currentSection = next.id
        handle.update()
      }
      let schedule = () => {
        if (!frame) frame = requestAnimationFrame(pick)
      }
      let unpin = () => {
        pinnedSection = false
      }
      document.addEventListener('scroll', schedule, { capture: true, passive: true, signal: handle.signal })
      for (let type of ['wheel', 'touchstart', 'keydown', 'pointerdown']) document.addEventListener(type, unpin, { capture: true, passive: true, signal: handle.signal })
      window.addEventListener('resize', schedule, { signal: handle.signal })
      window.addEventListener(
        settingsFilterEvent,
        () => {
          pinnedSection = false
          pick()
        },
        { signal: handle.signal },
      )
      window.addEventListener(
        settingsRevealEvent,
        (event) => {
          pinnedSection = true
          currentSection = (event as CustomEvent<string>).detail
          handle.update()
        },
        { signal: handle.signal },
      )
      handle.signal.addEventListener('abort', () => cancelAnimationFrame(frame))
      let linked = location.hash ? document.getElementById(decodeURIComponent(location.hash.slice(1))) : null
      if (linked?.matches('.settings-section[id]:not([hidden])')) {
        pinnedSection = true
        currentSection = linked.id
        handle.update()
      } else pick()
    }

    function scrollParent(element: HTMLElement) {
      for (let parent = element.parentElement; parent; parent = parent.parentElement) {
        let overflow = getComputedStyle(parent).overflowY
        if ((overflow === 'auto' || overflow === 'scroll') && parent.scrollHeight > parent.clientHeight) return parent
      }
      return document.scrollingElement as HTMLElement | null
    }

    handle.queueTask(() => {
      now = Date.now()
      followVisibleSection()
      if (location.search.includes('github=')) updateUrl('/settings' + location.hash, { signal: handle.signal }).catch(() => {})
      if (integrations.github.installed) loadRepos()
      if (integrations.claude.configured) loadClaudeAccounts(false)
      every(60_000, handle.signal, () => {
        now = Date.now()
        if (integrations.claude.configured && document.visibilityState === 'visible') loadClaudeAccounts(false)
      })
      document.addEventListener('visibilitychange', () => {
        if (document.visibilityState === 'visible') reloadAfterReturn()
      }, { signal: handle.signal })
      window.addEventListener('focus', reloadAfterReturn, { signal: handle.signal })
      subscribe((event) => {
        if (event.type === 'settings' || event.type === 'resync') reloadEnvAndTokens()
      }, handle.signal)
      handle.update()
    })

    let reloadingEnvAndTokens = false
    let envAndTokensChangedMeanwhile = false

    function reloadAfterReturn() {
      reloadEnvAndTokens()
      if (reposError && integrations.github.installed) loadRepos()
    }

    async function reloadEnvAndTokens() {
      if (busy.has('env') || busy.has('tokens')) return
      if (reloadingEnvAndTokens) {
        envAndTokensChangedMeanwhile = true
        return
      }
      reloadingEnvAndTokens = true
      envAndTokensChangedMeanwhile = false
      try {
        let [nextEnv, nextTokens] = await Promise.all([api<EnvVar[]>('/api/v1/env', { signal: handle.signal }), api<ApiToken[]>('/api/v1/tokens', { signal: handle.signal })])
        if (busy.has('env') || busy.has('tokens')) return
        env = nextEnv ?? env
        tokens = nextTokens ?? tokens
        handle.update()
      } catch {
      } finally {
        reloadingEnvAndTokens = false
        if (envAndTokensChangedMeanwhile && !handle.signal.aborted) void reloadEnvAndTokens()
      }
    }

    function startBusy(key: string) {
      busy.add(key)
      setTimeout(() => {
        if (!busy.has(key) || slow.has(key)) return
        slow.add(key)
        handle.update()
      }, slowAfterMs)
    }

    function endBusy(key: string) {
      busy.delete(key)
      slow.delete(key)
    }

    let claudeRefreshOpener: HTMLElement | null = null

    async function loadClaudeAccounts(refresh: boolean) {
      let opener = refresh ? focusedElement() : null
      if (refresh) startBusy('claude-usage')
      else busy.add('claude-usage')
      handle.update()
      try {
        let previousActive = claudeAccounts?.find((account) => account.active)?.id
        claudeAccounts = (await api<ClaudeAccount[]>(`/api/v1/integrations/claude/accounts${refresh ? '?refresh=1' : ''}`, { signal: handle.signal })) ?? []
        claudeAccountsError = null
        let active = claudeAccounts.find((account) => account.active)?.id
        if (previousActive && active !== previousActive && claudeAutoSwitch().enabled) await refreshIntegrations()
        now = Date.now()
      } catch (error) {
        if (handle.signal.aborted) return
        claudeAccountsError = errorMessage(error)
      }
      endBusy('claude-usage')
      handle.update()
      let refocus = opener ?? claudeRefreshOpener
      claudeRefreshOpener = null
      if (refocus) refocusIfLost(refocus)
    }

    function mergeClaudeAccounts(next: ClaudeAccount[]) {
      let usage = new Map((claudeAccounts ?? []).map((account) => [account.id, account.usage]))
      claudeAccounts = next.map((account) => ({ ...account, usage: account.usage ?? usage.get(account.id) }))
    }

    function claudeSignedOut() {
      return Boolean(claudeAccounts?.length) && (claudeAccounts ?? []).every((account) => account.usage?.status === 'unauthorized')
    }

    function claudeAccountCount() {
      return claudeAccounts?.length ?? (integrations.claude.configured ? 1 : 0)
    }

    function claudeCheckedAt() {
      let times = (claudeAccounts ?? []).map((account) => account.usage?.checkedAt).filter((value): value is string => Boolean(value))
      return times.sort()[0]
    }

    function claudeAccountName(account: { label?: string; account?: string; hint?: string }) {
      return account.label || account.account || account.hint || 'Claude account'
    }

    function announceClaudeAccount(result: ClaudeIntegration) {
      let name = claudeAccountName(result)
      if (result.id && result.id === integrations.claude.id) {
        toast.success('Claude Code signed in', `As ${name}. Running sandboxes are being updated.`)
      } else {
        toast.success('Claude account added', `${name} is ready. Press Use on it to switch sandboxes over.`)
      }
      loadClaudeAccounts(false)
    }

    function changeClaudeAccount(work: () => Promise<ClaudeAccount[]>, message?: string) {
      return task('claude-account', async () => {
        mergeClaudeAccounts(await work())
        await refreshIntegrations()
        if (message) toast.success(message, 'Running Claude sessions switch on their next message.')
      }, false)
    }

    function moveClaudeAccount(from: number, to: number) {
      if (!claudeAccounts || from === to || to < 0 || to >= claudeAccounts.length) return
      let next = [...claudeAccounts]
      let [account] = next.splice(from, 1)
      next.splice(to, 0, account)
      claudeAccounts = next
      handle.update()
      changeClaudeAccount(() => api<ClaudeAccount[]>(`/api/v1/integrations/claude/accounts/${account.id}`, { method: 'PATCH', body: { position: to + 1 } })).then(() => {
        if (errors['claude-account']) loadClaudeAccounts(false)
      })
      return account.id
    }

    function moveClaudeByKey(event: KeyboardEvent, index: number) {
      if (event.currentTarget instanceof HTMLElement) delete event.currentTarget.dataset.pointerFocus
      let to = event.key === 'ArrowUp' ? index - 1 : event.key === 'ArrowDown' ? index + 1 : -1
      if (to < 0) return
      event.preventDefault()
      let id = moveClaudeAccount(index, to)
      if (id) handle.queueTask(() => document.querySelector<HTMLElement>(`.claude-account-grip[data-account="${id}"]`)?.focus())
    }

    function startClaudeDrag(event: PointerEvent, index: number) {
      if (event.button !== 0) return
      let cards = [...document.querySelectorAll<HTMLElement>('.claude-account')]
      let card = cards[index]
      if (!card || cards.length < 2) return
      event.preventDefault()
      if (event.currentTarget instanceof HTMLElement) {
        event.currentTarget.dataset.pointerFocus = ''
        event.currentTarget.focus({ preventScroll: true })
      }
      let rects = cards.map((element) => element.getBoundingClientRect())
      let step = rects[1].top - rects[0].top - rects[0].height + rects[index].height
      let startY = event.clientY
      let target = index
      let list = card.parentElement
      let drag = new AbortController()
      list?.setAttribute('data-sorting', '')
      card.setAttribute('data-dragging', '')
      let move = (moveEvent: PointerEvent) => {
        let minY = rects[0].top - rects[index].top
        let maxY = rects[rects.length - 1].bottom - rects[index].bottom
        let dy = Math.max(minY, Math.min(maxY, moveEvent.clientY - startY))
        let middle = (rect: DOMRect) => rect.top + rect.height / 2
        let passedBelow = rects.filter((rect, i) => i > index && middle(rect) < rects[index].bottom + dy).length
        let passedAbove = rects.filter((rect, i) => i < index && middle(rect) > rects[index].top + dy).length
        target = index + passedBelow - passedAbove
        card.style.transform = `translateY(${dy}px)`
        cards.forEach((other, i) => {
          if (i === index) return
          let shift = i > index && i <= target ? -step : i < index && i >= target ? step : 0
          other.style.transform = shift ? `translateY(${shift}px)` : ''
        })
      }
      let end = () => {
        drag.abort()
        card.removeAttribute('data-dragging')
        if (target === index) {
          cards.forEach((element) => (element.style.transform = ''))
          setTimeout(() => list?.removeAttribute('data-sorting'), 160)
          return
        }
        moveClaudeAccount(index, target)
        handle.queueTask(() => {
          list?.removeAttribute('data-sorting')
          cards.forEach((element) => (element.style.transform = ''))
        })
      }
      window.addEventListener('pointermove', move, { signal: drag.signal })
      window.addEventListener('pointerup', end, { signal: drag.signal })
      window.addEventListener('pointercancel', end, { signal: drag.signal })
      handle.signal.addEventListener('abort', () => drag.abort(), { signal: drag.signal })
    }

    function claudeAutoSwitch(): ClaudeAutoSwitch {
      return integrations.claudeAutoSwitch ?? { enabled: false }
    }

    function setClaudeAutoSwitch(enabled: boolean) {
      return task('claude-auto-switch', async () => {
        integrations = { ...integrations, claudeAutoSwitch: await api<ClaudeAutoSwitch>('/api/v1/integrations/claude/auto-switch', { method: 'PUT', body: { enabled } }) }
        toast.success(enabled ? 'Auto-switch is on' : 'Auto-switch is off', enabled ? 'Sandboxes move to another account before the one in use runs out.' : 'Sandboxes stay on the account you choose.')
      })
    }

    function renderClaudeAutoSwitch() {
      let { enabled, lastSwitch } = claudeAutoSwitch()
      let accountName = (id: string) => {
        let account = claudeAccounts?.find((candidate) => candidate.id === id)
        return account ? claudeAccountName(account) : 'another account'
      }
      return (
        <div class="claude-auto-switch">
          <label class="check">
            <Switch checked={enabled} label="Switch accounts automatically" disabled={slow.has('claude-auto-switch')} onChange={setClaudeAutoSwitch} />
            <span class="claude-auto-switch-text">
              <span>Switch accounts automatically</span>
              <span class="hint">
                {claudeAccountCount() < 2 ? 'Needs a second account.' : 'At 90% of a limit, sandboxes move to the next account in the list. Drag to reorder.'}
              </span>
            </span>
          </label>
          {lastSwitch && (
            <p class="hint">
              Switched from {accountName(lastSwitch.from)} to {accountName(lastSwitch.to)} {timeAgo(lastSwitch.at, now)}, because {lastSwitch.reason}.
            </p>
          )}
          <ErrorText message={errors['claude-auto-switch']} />
        </div>
      )
    }

    function claudeTone(account: ClaudeAccount) {
      let windows = account.usage?.windows ?? []
      if (account.usage?.status === 'unauthorized') return 'signedOut'
      if (account.usage?.status === 'rejected' || windows.some((window) => window.utilization >= 100)) return 'limit'
      if (account.usage?.status === 'allowed_warning' || windows.some((window) => window.utilization >= 80)) return 'low'
      return 'ok'
    }

    function renderUsageWindow(window: ClaudeUsageWindow) {
      let resets = timeUntil(window.resetsAt, now)
      return (
        <Meter
          label={window.label}
          value={window.utilization}
          max={100}
          display={
            <>
              {Math.round(window.utilization)}%{resets && <span> · resets {resets}</span>}
            </>
          }
        />
      )
    }

    function renderClaudeAccount(account: ClaudeAccount, index: number) {
      let name = claudeAccountName(account)
      let tone = claudeTone(account)
      let windows = account.usage?.windows ?? []
      return (
        <div class="claude-account" data-active={account.active ? '' : undefined} key={account.id}>
          <div class="claude-account-head">
            {(claudeAccounts?.length ?? 0) > 1 ? (
              <button
                type="button"
                class="claude-account-grip"
                aria-label={`Reorder ${name}, number ${index + 1} of ${claudeAccounts?.length}`}
                aria-keyshortcuts="ArrowUp ArrowDown"
                title="Drag to reorder"
                data-account={account.id}
                mix={[
                  on('pointerdown', (event) => startClaudeDrag(event, index)),
                  on('keydown', (event) => moveClaudeByKey(event, index)),
                  on('blur', (event) => {
                    if (event.currentTarget instanceof HTMLElement) delete event.currentTarget.dataset.pointerFocus
                  }),
                ]}
              >
                <span class="claude-account-index">{index + 1}</span>
                <Icon name="grip" size={14} />
              </button>
            ) : (
              <span class="claude-account-index">{index + 1}</span>
            )}
            <div class="spacer claude-account-name">
              {claudeRenaming === account.id ? (
                <form
                  class="input-group"
                  mix={on('submit', (event) => {
                    event.preventDefault()
                    let label = String(new FormData(event.currentTarget).get('label') ?? '').trim()
                    claudeRenaming = null
                    changeClaudeAccount(() => api<ClaudeAccount[]>(`/api/v1/integrations/claude/accounts/${account.id}`, { method: 'PATCH', body: { label } }))
                  })}
                >
                  <input class="input" name="label" placeholder="Work, personal…" aria-label="Account label" />
                  <button type="submit" class="btn btn-sm btn-primary">
                    Save
                  </button>
                  <button
                    type="button"
                    class="btn btn-sm btn-ghost"
                    mix={on('click', () => {
                      claudeRenaming = null
                      handle.update()
                    })}
                  >
                    Cancel
                  </button>
                </form>
              ) : (
                <>
                  <strong>{name}</strong>
                  {account.label && account.account && <span class="muted small">{account.account}</span>}
                  {account.active && <span class="badge success">In use</span>}
                  {tone === 'signedOut' && <span class="badge warn">Signed out</span>}
                  {tone === 'limit' && <span class="badge warn">Limit reached</span>}
                  {tone === 'low' && <span class="badge warn">Running low</span>}
                </>
              )}
            </div>
            {claudeRenaming !== account.id && (
              <div class="row claude-account-actions">
                {!account.active && (
                  <button
                    type="button"
                    class="btn btn-sm"
                    disabled={slow.has('claude-account')}
                    mix={on('click', () => changeClaudeAccount(() => api<ClaudeAccount[]>(`/api/v1/integrations/claude/accounts/${account.id}/activate`, { method: 'POST' }), `Sandboxes now use ${name}`))}
                  >
                    Use
                  </button>
                )}
                <button
                  type="button"
                  class="btn btn-sm btn-ghost"
                  aria-label={`Rename ${name}`}
                  title="Rename"
                  mix={on('click', () => {
                    claudeRenaming = account.id
                    handle.queueTask(() => {
                      let input = document.querySelector<HTMLInputElement>('.claude-account-name input[name=label]')
                      if (!input) return
                      if (!input.value) input.value = account.label ?? ''
                      input.focus()
                      input.select()
                    })
                    handle.update()
                  })}
                >
                  <Icon name="pencil" size={13} />
                </button>
                <button
                  type="button"
                  class="btn btn-sm btn-ghost btn-danger"
                  aria-label={`Remove ${name}`}
                  title="Remove"
                  mix={on('click', () => {
                    let last = (claudeAccounts?.length ?? 1) <= 1
                    confirm = {
                      title: `Remove ${name}?`,
                      body: last
                        ? 'This is the only Claude account. New and restarted sandboxes will not be signed in to Claude Code until you add one.'
                        : account.active
                          ? 'Sandboxes will switch to the next account.'
                          : 'The server forgets this account’s token.',
                      label: 'Remove',
                      action: async () => {
                        mergeClaudeAccounts(await api<ClaudeAccount[]>(`/api/v1/integrations/claude/accounts/${account.id}`, { method: 'DELETE' }))
                        await refreshIntegrations()
                        toast.success(`Removed ${name}`)
                      },
                    }
                    handle.update()
                  })}
                >
                  <Icon name="trash" size={13} />
                </button>
              </div>
            )}
          </div>
          {windows.length > 0 && <div class="claude-usage">{windows.map((window) => renderUsageWindow(window))}</div>}
          {account.usage?.error && <p class="hint claude-usage-error">{account.usage.error}</p>}
          {!account.usage && (
            <div class="claude-usage" aria-busy={claudeAccountsError ? undefined : 'true'}>
              {usagePlaceholderLabels.map((label) => (
                <Meter label={label} value={0} max={100} display={<span>{claudeAccountsError ? 'Not loaded' : 'Checking…'}</span>} />
              ))}
            </div>
          )}
        </div>
      )
    }

    function reposCacheKey() {
      return `ent:github-repos:${handle.props.user?.id ?? ''}`
    }

    function cachedRepos(): Pick<Repo, 'fullName' | 'private'>[] | null {
      try {
        let cached = JSON.parse(localStorage.getItem(reposCacheKey()) ?? 'null')
        return Array.isArray(cached) ? cached : null
      } catch {
        return null
      }
    }

    async function loadRepos() {
      reposError = null
      repos ??= cachedRepos()
      try {
        repos = (await api<Repo[]>('/api/v1/github/repos', { signal: handle.signal })) ?? []
        try {
          localStorage.setItem(reposCacheKey(), JSON.stringify(repos.map(({ fullName, private: isPrivate }) => ({ fullName, private: isPrivate }))))
        } catch {}
      } catch (error) {
        if (handle.signal.aborted) return
        if (repos === null) reposError = `${failureMessage('Could not load your repositories', error).replace(/\.?$/, '.')} Press Refresh to try again.`
      }
      handle.update()
    }

    function focusedElement() {
      let active = document.activeElement
      return active instanceof HTMLElement && active !== document.body ? active : null
    }

    function refocusIfLost(opener: HTMLElement | null) {
      handle.queueTask(() => {
        let active = document.activeElement
        let lost = !active || active === document.body || !active.isConnected || active.matches(':disabled')
        if (lost && opener?.isConnected && !opener.matches(':disabled')) opener.focus({ preventScroll: true })
      })
    }

    async function task(key: string, work: () => Promise<void>, exclusive = true) {
      if (exclusive && busy.has(key)) return
      let opener = focusedElement()
      startBusy(key)
      errors[key] = null
      handle.update()
      try {
        await work()
      } catch (error) {
        errors[key] = failureMessage(taskFailures[key] ?? 'Could not save the setting', error)
      }
      endBusy(key)
      handle.update()
      refocusIfLost(opener)
    }

    async function refreshIntegrations() {
      integrations = await api<Integrations>('/api/v1/integrations')
      setAISearchEnabled(Boolean(integrations.aiSearch?.enabled))
    }

    function connectGitHub() {
      return task('github', () => createGitHubApp(githubOrg))
    }

    function signInClaude() {
      let tab = window.open('', '_blank')
      return task('claude', async () => {
        try {
          claudeLogin = await api<ClaudeLoginStart>('/api/v1/integrations/claude/login', { method: 'POST' })
        } catch (error) {
          tab?.close()
          throw error
        }
        if (tab) {
          tab.opener = null
          tab.location.href = claudeLogin.url
        }
      })
    }

    function syncGitHub() {
      return task('github', async () => {
        let github = await api<GitHubIntegration>('/api/v1/integrations/github/sync', { method: 'POST' })
        integrations = { ...integrations, github }
        let installedOn = github.accounts?.length ? github.accounts : github.account ? [github.account] : []
        toast.success('GitHub refreshed', installedOn.length ? `Installed on ${joinWords(installedOn)}.` : undefined)
        if (github.installed) loadRepos()
      })
    }

    return () => {
      let { github, claude, git } = integrations
      let { user, passwordLogin } = handle.props
      let links = handle.props.links ?? []
      let admin = !user || user.admin
      let shownSections = [sections[0], ...links.map((link) => ({ id: linkSectionId(link), label: link.label, icon: 'external' as IconName })), ...sections.slice(1)]
      return (
        <div class="page">
          <div class="page-header settings-header">
            <h1 class="page-title">Settings</h1>
          </div>
          <SettingsTabs current="general" admin={admin} pages={handle.props.pages} />
          <div class="page-header settings-intro">
            <p class="page-subtitle">Your integrations and defaults, applied to every sandbox you create.</p>
          </div>
          <div class="settings-layout">
            <nav class="settings-nav" aria-label="Settings sections">
              {shownSections.map((section) => (
                <a
                  key={section.id}
                  href={`#${section.id}`}
                  data-rmx-document=""
                  aria-current={section.id === currentSection ? 'location' : undefined}
                  mix={on('click', () => {
                    pinnedSection = true
                    currentSection = section.id
                    handle.update()
                  })}
                >
                  <Icon name={section.icon} size={14} />
                  {section.label}
                </a>
              ))}
            </nav>
            <div class="stack" style={{ gap: '20px' }}>
              <section id="account" class="card settings-section" aria-labelledby="account-title">
                <div class="card-body stack">
                  <div class="integration-head">
                    <Avatar login={user?.login ?? ''} avatarUrl={user?.avatarUrl} size={40} />
                    <div class="spacer">
                      <h2 class="integration-title" id="account-title">
                        {user?.login || 'Admin'}
                        {admin ? <span class="badge success">Admin</span> : <span class="badge">Member</span>}
                      </h2>
                      <p class="muted small" style={{ marginTop: '4px' }}>
                        {admin
                          ? 'You manage this server: its workers, the GitHub App and who may sign in. Your own sandboxes have no quota.'
                          : user && hasQuota(user.quota)
                            ? 'You sign in with GitHub. Your sandboxes may use at most this much CPU, memory and disk together.'
                            : 'You sign in with GitHub.'}
                      </p>
                    </div>
                    <button
                      type="button"
                      class="btn btn-sm btn-ghost"
                      mix={on('click', () => {
                        confirm = { title: 'Sign out?', body: signOutBody, label: 'Sign out', icon: 'logout', action: signOutThisDevice }
                        handle.update()
                      })}
                    >
                      Sign out
                    </button>
                  </div>
                  {user && !admin && hasQuota(user.quota) && <QuotaMeters quota={user.quota} usage={user.usage} />}
                  {admin && passwordLogin && (
                    <div class="callout warn">
                      <Icon name="alert" />
                      <div class="stack-sm">
                        <span>
                          <strong>Link your GitHub account.</strong> This server still signs you in with a password. Linking makes your GitHub account the
                          admin and turns password sign-in off.
                        </span>
                        {github.configured ? (
                          <>
                            <span>
                              First add this as a Callback URL in{' '}
                              {github.appUrl ? (
                                <a class="link" href={appSettingsUrl(github)} target="_blank" rel="noopener">
                                  the GitHub App settings
                                </a>
                              ) : (
                                'the GitHub App settings'
                              )}
                              , then save:
                            </span>
                            {github.callbackUrl && <CodeBlock code={github.callbackUrl} prompt={false} />}
                            <div>
                              <a class="btn btn-primary btn-sm" href={githubSignInHref('/settings')} data-rmx-document="">
                                <Icon name="github" size={14} />
                                Link GitHub
                              </a>
                            </div>
                          </>
                        ) : (
                          <span>Create the GitHub App below first, then sign in with GitHub to link it.</span>
                        )}
                      </div>
                    </div>
                  )}
                </div>
              </section>

              {links.map((link) => (
                <section id={linkSectionId(link)} key={link.href} class="card settings-section" aria-labelledby={`${linkSectionId(link)}-title`}>
                  <div class="card-body stack">
                    <div class="integration-head">
                      <div class="integration-logo">
                        <Icon name="external" size={20} />
                      </div>
                      <div class="spacer">
                        <h2 class="integration-title" id={`${linkSectionId(link)}-title`}>
                          {link.label}
                        </h2>
                        {link.description && (
                          <p class="muted small" style={{ marginTop: '4px' }}>
                            {link.description}
                          </p>
                        )}
                      </div>
                      <a class="btn btn-primary" href={link.href} data-rmx-document="">
                        <Icon name="external" size={14} />
                        Open {link.label.toLowerCase()}
                      </a>
                    </div>
                  </div>
                </section>
              ))}

              <section id="github" class="card settings-section" aria-labelledby="github-title">
                <div class="card-body stack">
                  <div class="integration-head">
                    <div class="integration-logo">
                      <Icon name="github" size={20} />
                    </div>
                    <div class="spacer">
                      <h2 class="integration-title" id="github-title">
                        GitHub
                        {github.installed ? (
                          <span class="badge success">Connected</span>
                        ) : github.configured ? (
                          <span class="badge warn">{admin ? 'App created, not installed' : 'Not installed'}</span>
                        ) : (
                          <span class="badge">Not connected</span>
                        )}
                      </h2>
                      <p class="muted small" style={{ marginTop: '4px' }}>
                        {admin
                          ? 'This server has one GitHub App, used for sign-in and for repository access. Install it on your account or your organizations, and your sandboxes get short-lived tokens to clone, push and open pull requests on repositories you can push to, and nothing else.'
                          : 'Install the ent GitHub App on your account or organizations and your sandboxes can clone, push and open pull requests on the repositories you pick, and nothing else.'}
                      </p>
                    </div>
                  </div>

                  {!github.configured && !admin && (
                    <div class="callout">
                      <Icon name="info" />
                      <span>The admin of this server has not set up the GitHub App yet.</span>
                    </div>
                  )}

                  {github.configured && github.signInNeeded && (
                    <div class="callout warn">
                      <Icon name="alert" />
                      <div class="stack-sm">
                        <span>Sign in with GitHub again so ent can see which repositories your sandboxes may use.</span>
                        <div>
                          <a class="btn btn-sm" href={githubSignInHref('/settings#github')} data-rmx-document="">
                            <Icon name="github" size={14} />
                            Sign in with GitHub
                          </a>
                        </div>
                      </div>
                    </div>
                  )}

                  {!github.configured && admin && (
                    <div class="stack-sm">
                      <div class="input-group" style={{ maxWidth: '560px' }}>
                        <input
                          class="input"
                          placeholder="Organization (optional, defaults to your personal account)"
                          aria-label="GitHub organization"
                          value={githubOrg}
                          mix={on('input', (event) => {
                            githubOrg = event.currentTarget.value
                            handle.update()
                          })}
                        />
                        <button type="button" class="btn btn-primary" disabled={slow.has('github')} mix={on('click', connectGitHub)}>
                          {slow.has('github') ? <Spinner /> : <Icon name="github" size={15} />}
                          Connect GitHub
                        </button>
                      </div>
                      <span class="hint">You’ll confirm the app on GitHub, pick repositories, and land back here.</span>
                    </div>
                  )}

                  {github.configured && !github.installed && (
                    <div class="row-wrap">
                      <a class="btn btn-primary" href={github.installUrl} data-rmx-document="">
                        <Icon name="plug" size={14} />
                        Install on your account
                      </a>
                      <button type="button" class="btn" disabled={slow.has('github')} mix={on('click', syncGitHub)}>
                        {slow.has('github') ? <Spinner /> : <Icon name="restart" size={14} />}
                        I installed it, refresh
                      </button>
                    </div>
                  )}

                  {github.installed && (
                    <>
                      <dl class="kv">
                        <dt>{(github.accounts?.length ?? 0) > 1 ? 'Accounts' : 'Account'}</dt>
                        <dd>
                          <div class="row-wrap">
                            {(github.accounts?.length ? github.accounts : [github.account]).map((account) => (
                              <a key={account} class="link" href={`https://github.com/${account}`} target="_blank" rel="noopener">
                                {account}
                              </a>
                            ))}
                          </div>
                        </dd>
                        <dt>App</dt>
                        <dd>
                          {github.appUrl ? (
                            <a class="link mono small" href={github.appUrl} target="_blank" rel="noopener">
                              {github.appSlug}
                            </a>
                          ) : (
                            <span class="mono small">{github.appSlug}</span>
                          )}
                        </dd>
                        <dt class="kv-stack">Repositories</dt>
                        <dd class="kv-stack">
                          {reposError ? (
                            <span class="faint">{reposError}</span>
                          ) : repos === null ? (
                            <span class="skeleton" style={{ height: '16px', width: '220px' }} />
                          ) : repos.length === 0 ? (
                            <span class="faint">None granted yet</span>
                          ) : (
                            <div class="row-wrap">
                              {repos.slice(0, 12).map((repo) => (
                                <a key={repo.fullName} class="chip" href={`https://github.com/${repo.fullName}`} target="_blank" rel="noopener">
                                  <Icon name={repo.private ? 'lock' : 'github'} size={11} />
                                  <span class="truncate">{repo.fullName}</span>
                                </a>
                              ))}
                              {repos.length > 12 && <span class="chip">+{repos.length - 12} more</span>}
                            </div>
                          )}
                        </dd>
                        {admin && github.events?.ready && (github.events.missing?.length ?? 0) === 0 && (
                          <>
                            <dt class="kv-stack">Events</dt>
                            <dd class="kv-stack">
                              Pushes and pull requests can run routines
                              <span class="faint"> · {github.events.lastEventAt ? `last one ${timeAgo(github.events.lastEventAt, Date.now())}` : 'none received yet'}</span>
                            </dd>
                          </>
                        )}
                      </dl>
                      {admin && github.events && (!github.events.ready || (github.events.missing?.length ?? 0) > 0) && (
                        <div class="callout">
                          <Icon name="github" />
                          <div class="stack-sm">
                            <span>
                              {github.events.ready
                                ? 'Routines can run on pushes and pull requests once the GitHub App sends them. In the app settings, tick Active under Webhook on the General page, then under Permissions & events tick Push and Pull request in Subscribe to events and save. ent has already set the webhook address and secret.'
                                : 'ent could not set the GitHub App’s webhook yet, so routines cannot run on pushes and pull requests. Restart the server or press Refresh to try again.'}
                            </span>
                            {github.events.ready && (
                              <div class="row-wrap">
                                {github.events.settingsUrl && (
                                  <a class="btn btn-sm" href={github.events.settingsUrl} target="_blank" rel="noopener">
                                    <Icon name="external" size={14} />
                                    Open webhook settings
                                  </a>
                                )}
                                {github.events.eventsUrl && (
                                  <a class="btn btn-sm" href={github.events.eventsUrl} target="_blank" rel="noopener">
                                    <Icon name="external" size={14} />
                                    Choose events
                                  </a>
                                )}
                              </div>
                            )}
                          </div>
                        </div>
                      )}
                      {github.private && (
                        <div class="callout warn">
                          <Icon name="alert" />
                          <span>
                            {admin
                              ? `The GitHub App is private, so GitHub only lets ${github.owner || 'its owner'} install it, and other people cannot sign in or add their accounts. Make it public under Advanced in the app settings, then press Refresh.`
                              : `The GitHub App is private, so only ${github.owner || 'its owner'} can install it. Ask the admin to make it public.`}
                          </span>
                        </div>
                      )}
                      {admin && (github.appMissingPermissions?.length ?? 0) > 0 && (
                        <div class="callout warn">
                          <Icon name="alert" />
                          <div class="stack-sm">
                            <span>
                              The GitHub App lacks permissions ent uses: {github.appMissingPermissions?.join(', ')}. Without repository administration, Claude cannot create repositories with gh repo create. Add them under Permissions in the app settings and save; everyone who installed the app then accepts them on GitHub.
                            </span>
                            {github.permissionsUrl && (
                              <div>
                                <a class="btn btn-sm" href={github.permissionsUrl} target="_blank" rel="noopener">
                                  <Icon name="external" size={14} />
                                  Edit app permissions
                                </a>
                              </div>
                            )}
                          </div>
                        </div>
                      )}
                      {!admin && (github.appMissingPermissions?.length ?? 0) > 0 && (
                        <div class="callout warn">
                          <Icon name="alert" />
                          <span>
                            {github.appMissingPermissions?.some((permission) => permission.startsWith('administration'))
                              ? 'Claude cannot create new GitHub repositories from your sandboxes yet: the GitHub App of this server lacks repository administration. Ask the admin of this server to add it. Existing repositories work as usual.'
                              : `The GitHub App of this server lacks permissions ent uses (${github.appMissingPermissions?.join(', ')}), so some GitHub actions fail in your sandboxes. Ask the admin of this server to add them.`}
                          </span>
                        </div>
                      )}
                      {github.pendingPermissions?.map((pending) => (
                        <div key={pending.account} class="callout warn">
                          <Icon name="alert" />
                          <div class="stack-sm">
                            <span>
                              The GitHub App asks for new permissions on {pending.account}: {pending.permissions.join(', ')}. Until {pending.account === github.account ? 'you accept' : 'an owner of ' + pending.account + ' accepts'} them, sandboxes cannot use them, for example to create repositories. Open the installation, press Review request, then Accept new permissions.
                            </span>
                            <div>
                              <a class="btn btn-sm" href={pending.url} target="_blank" rel="noopener">
                                <Icon name="external" size={14} />
                                Review permissions on GitHub
                              </a>
                            </div>
                          </div>
                        </div>
                      ))}
                      <div class="row-wrap">
                        {admin && github.private && github.visibilityUrl && (
                          <a class="btn btn-primary" href={github.visibilityUrl} target="_blank" rel="noopener">
                            <Icon name="external" size={14} />
                            Make the app public
                          </a>
                        )}
                        <a class="btn" href={github.installUrl} target="_blank" rel="noopener">
                          <Icon name="external" size={14} />
                          Manage repositories
                        </a>
                        {!github.private && (
                          <a class="btn" href={github.installUrl} target="_blank" rel="noopener" title="Install the app on an organization so sandboxes can clone its repositories">
                            <Icon name="plus" size={14} />
                            Add organization
                          </a>
                        )}
                        <button type="button" class="btn" disabled={slow.has('github')} mix={on('click', syncGitHub)}>
                          {slow.has('github') ? <Spinner /> : <Icon name="restart" size={14} />}
                          Refresh
                        </button>
                        <span class="spacer" />
                        {admin && <button
                          type="button"
                          class="btn btn-ghost btn-danger"
                          mix={on('click', () => {
                            confirm = {
                              title: 'Remove the GitHub App from ent?',
                              body: 'Nobody can sign in with GitHub any more, and every sandbox loses repository access, until you create a new app. The app stays on GitHub; delete it there if you no longer need it.',
                              label: 'Remove app',
                              action: async () => {
                                await api('/api/v1/integrations/github', { method: 'DELETE' })
                                await refreshIntegrations()
                                repos = null
                                localStorage.removeItem(reposCacheKey())
                                toast.success('GitHub disconnected')
                              },
                            }
                            handle.update()
                          })}
                        >
                          Remove app
                        </button>}
                      </div>
                    </>
                  )}
                  <ErrorText message={errors.github} />
                </div>
              </section>

              <section id="claude" class="card settings-section" aria-labelledby="claude-title">
                <div class="card-body stack">
                  <div class="integration-head">
                    <div class="integration-logo claude">
                      <Icon name="asterisk" size={20} />
                    </div>
                    <div class="spacer">
                      <h2 class="integration-title" id="claude-title">
                        Claude Code
                        {claude.configured && claudeSignedOut() ? (
                          <span class="badge warn">Sign in again</span>
                        ) : claude.configured ? (
                          <span class="badge success">{claudeAccountCount() > 1 ? `${claudeAccountCount()} accounts` : 'Signed in'}</span>
                        ) : (
                          <span class="badge">Not signed in</span>
                        )}
                      </h2>
                      <p class="muted small" style={{ marginTop: '4px' }}>
                        Sandboxes use one subscription at a time. Add more to switch when one runs low.
                      </p>
                    </div>
                  </div>
                  {claude.configured && (
                    <div class="claude-accounts">
                      {claudeAccounts === null ? (
                        claudeAccountsError ? (
                          <ErrorText message={claudeAccountsError} />
                        ) : (
                          <div class="row muted small">
                            <Spinner /> Checking usage…
                          </div>
                        )
                      ) : (
                        claudeAccounts.map((account, index) => renderClaudeAccount(account, index))
                      )}
                      {claudeAccounts !== null && (
                        <div class="row-wrap claude-accounts-foot">
                          <span class="hint">
                            {claudeCheckedAt() ? `Usage checked ${timeAgo(claudeCheckedAt(), now)}` : 'Usage not checked yet'}
                          </span>
                          <button type="button" class="btn btn-sm btn-ghost" disabled={slow.has('claude-usage')} mix={on('click', () => {
                              if (!busy.has('claude-usage')) loadClaudeAccounts(true)
                              else if (!slow.has('claude-usage')) {
                                claudeRefreshOpener = focusedElement()
                                slow.add('claude-usage')
                                handle.update()
                              }
                            })}>
                            {slow.has('claude-usage') ? <Spinner /> : <Icon name="restart" size={13} />}
                            Refresh
                          </button>
                        </div>
                      )}
                      <ErrorText message={errors['claude-account']} />
                      {claudeAccounts !== null && renderClaudeAutoSwitch()}
                    </div>
                  )}
                  {claude.configured && !claudeEditing ? (
                    <div class="row-wrap">
                      <button
                        type="button"
                        class="btn btn-sm"
                        mix={on('click', () => {
                          claudeEditing = true
                          claudeLogin = null
                          handle.update()
                        })}
                      >
                        <Icon name="plus" size={13} />
                        Add another account
                      </button>
                    </div>
                  ) : claudePasteToken ? (
                    <form
                      class="stack-sm"
                      mix={on('submit', (event) => {
                        event.preventDefault()
                        let form = event.currentTarget
                        let token = String(new FormData(form).get('token') ?? '').trim()
                        task('claude', async () => {
                          let result = await api<ClaudeIntegration>('/api/v1/integrations/claude', { method: 'PUT', body: { token } })
                          await refreshIntegrations()
                          claudeEditing = false
                          claudePasteToken = false
                          announceClaudeAccount(result)
                        })
                      })}
                    >
                      <span class="label">Paste a token from <code>claude setup-token</code></span>
                      <div class="input-group" style={{ maxWidth: '640px' }}>
                        <input class="input mono" name="token" type="password" placeholder="sk-ant-oat01-…" required autocomplete="off" aria-label="Claude token" />
                        <button type="submit" class="btn btn-primary" disabled={slow.has('claude')}>
                          {slow.has('claude') && <Spinner />}
                          Save token
                        </button>
                        <button
                          type="button"
                          class="btn btn-ghost"
                          mix={on('click', () => {
                            claudePasteToken = false
                            handle.update()
                          })}
                        >
                          Back
                        </button>
                      </div>
                      <ErrorText message={errors.claude} />
                    </form>
                  ) : claudeLogin ? (
                    <form
                      class="stack-sm"
                      mix={on('submit', (event) => {
                        event.preventDefault()
                        let form = event.currentTarget
                        let code = String(new FormData(form).get('code') ?? '').trim()
                        let state = claudeLogin?.state
                        task('claude', async () => {
                          let result = await api<ClaudeIntegration>('/api/v1/integrations/claude/login/complete', { method: 'POST', body: { code, state } })
                          await refreshIntegrations()
                          claudeLogin = null
                          claudeEditing = false
                          announceClaudeAccount(result)
                        })
                      })}
                    >
                      <span class="label">Approve access in the Claude tab, then paste the code it shows</span>
                      <div class="input-group" style={{ maxWidth: '640px' }}>
                        <input class="input mono" name="code" type="text" placeholder="Authentication code" required autocomplete="off" spellcheck={false} aria-label="Claude authentication code" />
                        <button type="submit" class="btn btn-primary" disabled={slow.has('claude')}>
                          {slow.has('claude') && <Spinner />}
                          Finish sign-in
                        </button>
                        <button
                          type="button"
                          class="btn btn-ghost"
                          mix={on('click', () => {
                            claudeLogin = null
                            handle.update()
                          })}
                        >
                          Cancel
                        </button>
                      </div>
                      <span class="hint">
                        Tab didn’t open?{' '}
                        <a href={claudeLogin.url} target="_blank" rel="noopener noreferrer">
                          Open the Claude sign-in page
                        </a>
                      </span>
                      <ErrorText message={errors.claude} />
                    </form>
                  ) : (
                    <div class="stack-sm">
                      <div class="row-wrap">
                        <button type="button" class="btn btn-primary" disabled={slow.has('claude')} mix={on('click', () => signInClaude())}>
                          {slow.has('claude') ? <Spinner /> : <Icon name="asterisk" size={14} />}
                          Sign in with Claude
                        </button>
                        <button
                          type="button"
                          class="btn btn-ghost"
                          mix={on('click', () => {
                            claudePasteToken = true
                            handle.update()
                          })}
                        >
                          Paste a token instead
                        </button>
                        {claudeEditing && (
                          <button
                            type="button"
                            class="btn btn-ghost"
                            mix={on('click', () => {
                              claudeEditing = false
                              handle.update()
                            })}
                          >
                            Cancel
                          </button>
                        )}
                      </div>
                      <span class="hint">
                        {claude.configured
                          ? 'Sign in with the other account in the Claude tab. If claude.ai opens signed in to the current account, switch accounts there first.'
                          : 'Uses your Pro or Max subscription.'}{' '}
                        You can also run <code>ent config claude</code>.
                      </span>
                      <ErrorText message={errors.claude} />
                    </div>
                  )}
                </div>
              </section>

              <TimezoneCard id="timezone" timezone={user?.timezone} />

              <NotificationsCard id="notifications" />

              <section id="session-model" class="card settings-section" aria-labelledby="session-model-title">
                <div class="card-body stack">
                  <div class="integration-head">
                    <div class="integration-logo">
                      <Icon name="sparkles" size={20} />
                    </div>
                    <div class="spacer">
                      <h2 class="integration-title" id="session-model-title">Session model</h2>
                      <p class="muted small" style={{ marginTop: '4px' }}>
                        The model new Claude sessions start with. You can pick another when starting a session, and change the session’s model from inside it.
                      </p>
                    </div>
                    {slow.has('session-model') && <Spinner />}
                    <select
                      class="select"
                      style={{ width: 'auto', flex: 'none' }}
                      aria-label="Session model"
                      value={modelChoice(integrations.sessionModel.model)}
                      disabled={slow.has('session-model')}
                      mix={on('change', (event) => {
                        let select = event.currentTarget
                        let model = select.value
                        task('session-model', async () => {
                          await api('/api/v1/integrations/session-model', { method: 'PUT', body: { model, subagentModel: '' } })
                          integrations = { ...integrations, sessionModel: { ...integrations.sessionModel, model, subagentModel: '' } }
                          toast.success('Session model saved', 'New sessions will start with it.')
                        }).then(() => {
                          select.value = modelChoice(integrations.sessionModel.model)
                        })
                      })}
                    >
                      {[...modelOptions, accountDefaultModel].map((option) => (
                        <option key={option.value} value={option.value} selected={option.value === modelChoice(integrations.sessionModel.model)}>
                          {option.label}
                        </option>
                      ))}
                    </select>
                  </div>
                  <ErrorText message={errors['session-model']} />
                </div>
              </section>

              <section id="auto-stop" class="card settings-section" aria-labelledby="auto-stop-title">
                <div class="card-body stack">
                  <div class="integration-head">
                    <div class="integration-logo">
                      <Icon name="stop" size={20} />
                    </div>
                    <div class="spacer">
                      <h2 class="integration-title" id="auto-stop-title">Auto-stop</h2>
                      <p class="muted small" style={{ marginTop: '4px' }}>
                        Stops your sandboxes cleanly after they sit idle this long: no Claude session working or waiting on a timer, no typing in a terminal or
                        input on the desktop, no API calls, preview traffic or routine runs, and CPU under 10%. Their disks are kept and they start again as usual. A sandbox
                        can override this on its page.
                      </p>
                      {integrations.autoStop?.stoppedRetention && (
                        <p class="muted small" style={{ marginTop: '4px' }}>
                          {`This server deletes sandboxes that stay stopped for ${humanAutoStop(autoStopSeconds(integrations.autoStop.stoppedRetention))}, with a warning 3 days before. Templates are kept.`}
                        </p>
                      )}
                      {integrations.autoStop?.autoStop === 'never' && (
                        <p class="muted small" style={{ marginTop: '4px' }}>
                          With Never, your sandboxes run until you stop them, even when nothing uses them.
                        </p>
                      )}
                    </div>
                    {slow.has('auto-stop') && <Spinner />}
                    <select
                      class="select"
                      style={{ width: 'auto', flex: 'none' }}
                      aria-label="Auto-stop"
                      disabled={slow.has('auto-stop')}
                      mix={on('change', (event) => {
                        let select = event.currentTarget
                        let autoStop = select.value
                        task('auto-stop', async () => {
                          let saved = await api<NonNullable<Integrations['autoStop']>>('/api/v1/integrations/auto-stop', { method: 'PUT', body: { autoStop } })
                          integrations = { ...integrations, autoStop: saved }
                          toast.success('Auto-stop saved', 'Sandboxes without their own setting follow it.')
                        }).then(() => {
                          select.value = integrations.autoStop?.autoStop || 'default'
                        })
                      })}
                    >
                      <option value="default" selected={!integrations.autoStop?.autoStop}>
                        {`Server default (${autoStopLabel(integrations.autoStop?.serverDefault || 'never').toLowerCase()})`}
                      </option>
                      {autoStopOptions(integrations.autoStop?.autoStop ?? '').map((option) => (
                        <option key={option.value} value={option.value} selected={option.value === integrations.autoStop?.autoStop}>
                          {option.label}
                        </option>
                      ))}
                    </select>
                  </div>
                  <ErrorText message={errors['auto-stop']} />
                </div>
              </section>

              <ToggleCard
                id="sandbox-access"
                icon="sandbox"
                title="ent in sandboxes"
                enabled={Boolean(integrations.sandboxAccess?.enabled)}
                busy={busy.has('sandbox-access')}
                error={errors['sandbox-access']}
                onChange={(enabled) =>
                  task('sandbox-access', async () => {
                    await api('/api/v1/integrations/sandbox-access', { method: 'PUT', body: { enabled } })
                    integrations = { ...integrations, sandboxAccess: { enabled } }
                    toast.success(enabled ? 'Sandboxes can use ent' : 'Sandbox access turned off', enabled ? 'Running sandboxes are being updated.' : 'Every sandbox token was revoked.')
                  })
                }
              >
                Sandboxes get the ent CLI, the ent MCP server and the ent skills, so Claude Code can spin up more sandboxes and fan out work.
                Each sandbox has its own token that only reaches the sandboxes it created, never your other sandboxes or these settings.
                Turning this off revokes every sandbox token.
              </ToggleCard>

              <ToggleCard
                id="ai-search"
                icon="search"
                title="Search sessions with Claude"
                enabled={Boolean(integrations.aiSearch?.enabled)}
                busy={busy.has('ai-search')}
                error={errors['ai-search']}
                onChange={(enabled) =>
                  task('ai-search', async () => {
                    await api('/api/v1/integrations/ai-search', { method: 'PUT', body: { enabled } })
                    integrations = { ...integrations, aiSearch: { enabled } }
                    setAISearchEnabled(enabled)
                    toast.success(enabled ? 'Claude searches your sessions' : 'Claude search turned off')
                  })
                }
              >
                When a session search ({`${commandModifierLabel()}K`}, or typing after {`${altLabel()}J`}) has no exact match, Haiku reads your session titles and prompts and
                suggests the ones you probably mean. It runs on your active Claude account.
              </ToggleCard>

              <section id="git" class="card settings-section" aria-labelledby="git-title">
                <form
                  mix={[
                    on('input', (event) => {
                      let data = new FormData(event.currentTarget)
                      let dirty = String(data.get('name') ?? '') !== (git.name ?? '') || String(data.get('email') ?? '') !== (git.email ?? '')
                      if (dirty === gitDirty) return
                      gitDirty = dirty
                      handle.update()
                    }),
                    on('submit', (event) => {
                      event.preventDefault()
                      if (!gitDirty) return
                      let data = new FormData(event.currentTarget)
                      task('git', async () => {
                        let saved = await api<Integrations['git']>('/api/v1/integrations/git', {
                          method: 'PUT',
                          body: { name: String(data.get('name') ?? ''), email: String(data.get('email') ?? '') },
                        })
                        integrations = { ...integrations, git: saved }
                        gitDirty = false
                        toast.success('Git identity saved')
                      })
                    }),
                  ]}
                >
                  <div class="card-header">
                    <div class="integration-head spacer">
                      <div class="integration-logo">
                        <Icon name="branch" size={20} />
                      </div>
                      <div class="spacer">
                        <h2 class="integration-title" id="git-title">
                          Git identity
                        </h2>
                        <p class="muted small" style={{ marginTop: '4px' }}>
                          The author name and email for commits made inside sandboxes. Empty fields use your GitHub login and its noreply address.
                        </p>
                      </div>
                    </div>
                  </div>
                  <div class="card-body stack">
                    <div class="grid-2">
                      <label class="field">
                        <span class="label">Name</span>
                        <input class="input" name="name" defaultValue={git.name} placeholder={user?.login || 'Ada Lovelace'} autocomplete="name" />
                      </label>
                      <label class="field">
                        <span class="label">Email</span>
                        <input class="input" name="email" type="email" defaultValue={git.email} placeholder={user?.githubId ? `${user.githubId}+${user.login}@users.noreply.github.com` : 'ada@example.com'} autocomplete="email" />
                      </label>
                    </div>
                    <ErrorText message={errors.git} />
                  </div>
                  <div class="card-footer">
                    <button type="submit" class="btn btn-primary" disabled={!gitDirty || slow.has('git')}>
                      {slow.has('git') && <Spinner />}
                      Save
                    </button>
                  </div>
                </form>
              </section>

              <section id="env" class="card settings-section" aria-labelledby="env-title">
                <div class="card-header">
                  <div class="integration-head spacer">
                    <div class="integration-logo">
                      <Icon name="braces" size={20} />
                    </div>
                    <div class="spacer">
                      <h2 class="integration-title" id="env-title">
                        Environment variables
                      </h2>
                      <p class="muted small" style={{ marginTop: '4px' }}>
                        Set in every sandbox, running ones too: new terminals and Claude sessions get a change within seconds. Secret values are never shown again.
                      </p>
                    </div>
                  </div>
                </div>
                {envFailed && (
                  <div class="card-body">
                    <p class="hint settings-load-failed" role="status">
                      <Icon name="alert" size={14} /> Could not load your environment variables.
                      <button type="button" class="btn btn-sm btn-ghost" mix={on('click', () => location.reload())}>
                        Try again
                      </button>
                    </p>
                  </div>
                )}
                {env.length > 0 && (
                  <table class="table env-table">
                    <thead>
                      <tr>
                        <th>Key</th>
                        <th>Value</th>
                        <th class="actions">
                          <span class="sr-only">Actions</span>
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {env.map((variable) => (
                        <tr key={variable.key}>
                          <td class="mono small">
                            {variable.key.split(/(?<=_)/).flatMap((part, index) => (index > 0 ? [<wbr key={index} />, part] : [part]))}
                          </td>
                          <td class="mono small muted truncate">
                            {variable.secret ? (
                              <span class="row">
                                <Icon name="lock" size={12} />
                                ••••••••••••
                              </span>
                            ) : (
                              variable.value
                            )}
                          </td>
                          <td class="actions">
                            <button
                              type="button"
                              class="icon-btn danger"
                              aria-label={`Delete ${variable.key}`}
                              mix={on('click', () => {
                                confirm = {
                                  title: `Delete ${variable.key}?`,
                                  body: 'Running sandboxes drop it within seconds, in new terminals and Claude sessions. Programs that are already running keep it until they restart.',
                                  label: 'Delete variable',
                                  action: async () => {
                                    await api(`/api/v1/env/${encodeURIComponent(variable.key)}`, { method: 'DELETE' })
                                    env = env.filter((other) => other.key !== variable.key)
                                    toast.success(`Deleted ${variable.key}`)
                                  },
                                }
                                handle.update()
                              })}
                            >
                              <Icon name="trash" size={14} />
                            </button>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                )}
                <form
                  class="card-footer"
                  style={{ justifyContent: 'flex-start', flexWrap: 'wrap' }}
                  mix={on('submit', (event) => {
                    event.preventDefault()
                    let form = event.currentTarget
                    let data = new FormData(form)
                    let key = String(data.get('key') ?? '').trim()
                    let value = String(data.get('value') ?? '')
                    task('env', async () => {
                      let replaced = env.some((variable) => variable.key === key)
                      env = (await api<EnvVar[]>('/api/v1/env', { method: 'PUT', body: { vars: { [key]: value }, secret: envSecret } })) ?? []
                      form.reset()
                      envMatch = undefined
                      if (prefersAutofocus() && (form.contains(document.activeElement) || document.activeElement === document.body)) form.querySelector<HTMLInputElement>('input[name=key]')?.focus()
                      toast.success(replaced ? `Replaced the value of ${key}` : `Saved ${key}`)
                    })
                  })}
                >
                  <input
                    class="input mono env-key-input"
                    name="key"
                    placeholder="KEY"
                    required
                    pattern="[A-Za-z_][A-Za-z0-9_]*"
                    title="Letters, digits and _, not starting with a digit"
                    aria-label="Key"
                    mix={on('input', (event) => {
                      let match = env.find((variable) => variable.key === event.currentTarget.value.trim())
                      if (match === envMatch) return
                      if (match) envSecret = match.secret
                      envMatch = match
                      handle.update()
                    })}
                  />
                  <input class="input mono" name="value" placeholder="value" style={{ flex: '1', minWidth: '200px' }} aria-label="Value" />
                  <label class="check">
                    <Switch
                      checked={envSecret}
                      label="Secret"
                      onChange={(checked) => {
                        envSecret = checked
                        handle.update()
                      }}
                    />
                    Secret
                  </label>
                  <button type="submit" class="btn btn-primary" disabled={slow.has('env')}>
                    {slow.has('env') ? <Spinner /> : envMatch ? null : <Icon name="plus" size={14} />}
                    {envMatch ? 'Replace' : 'Add'}
                  </button>
                  {errors.env && (
                    <div style={{ width: '100%' }}>
                      <ErrorText message={errors.env} />
                    </div>
                  )}
                </form>
              </section>

              <section id="tokens" class="card settings-section" aria-labelledby="tokens-title">
                <div class="card-header">
                  <div class="integration-head spacer">
                    <div class="integration-logo">
                      <Icon name="key" size={20} />
                    </div>
                    <div class="spacer">
                      <h2 class="integration-title" id="tokens-title">
                        API tokens
                      </h2>
                      <p class="muted small" style={{ marginTop: '4px' }}>
                        For the CLI, MCP server and scripts. <code>ent login</code> creates one for you.
                      </p>
                    </div>
                    <button
                      type="button"
                      class="btn btn-sm btn-ghost"
                      disabled={busy.has('signout')}
                      mix={on('click', () => {
                        confirm = {
                          title: 'Sign out everywhere?',
                          body: 'Signs you out of every browser and app, this one included, turns off notifications on every device, and disconnects the CLI, scripts and connected apps such as Claude until you sign in again. Your sandboxes and Claude sessions keep running.',
                          label: 'Sign out everywhere',
                          icon: 'logout',
                          action: async () => {
                            stopTalkingToTheServer()
                            await api('/api/v1/auth/sign-out-everywhere', { method: 'POST', body: { keepCurrent: false } })
                            tellOtherTabsSignedOut()
                            leaveDocument('/login')
                          },
                        }
                        handle.update()
                      })}
                    >
                      Sign out everywhere
                    </button>
                  </div>
                </div>
                {newToken?.token && (
                  <div class="card-body" style={{ paddingBottom: 0 }}>
                    <div class="token-reveal">
                      <div class="row">
                        <Icon name="circleCheck" size={16} class="tone-success" />
                        <strong>Token “{newToken.name}” created.</strong>
                        <span class="muted small">Copy it now. You won’t see it again.</span>
                      </div>
                      <CodeBlock code={newToken.token} prompt={false} copyName="Copy token" />
                      <p class="hint">
                        Scripts send it as <code>Authorization: Bearer &lt;token&gt;</code>. The CLI uses it from <code>ENT_TOKEN</code> with <code>ENT_URL={location.origin}</code>.
                      </p>
                    </div>
                  </div>
                )}
                {tokensFailed && (
                  <div class="card-body">
                    <p class="hint settings-load-failed" role="status">
                      <Icon name="alert" size={14} /> Could not load your API tokens.
                      <button type="button" class="btn btn-sm btn-ghost" mix={on('click', () => location.reload())}>
                        Try again
                      </button>
                    </p>
                  </div>
                )}
                {tokens.length > 0 && (
                  <div class="table-scroll" style={{ marginTop: newToken ? '16px' : 0 }}>
                    <table class="table">
                      <thead>
                        <tr>
                          <th>Name</th>
                          <th>Token</th>
                          <th class="hide-sm">Created</th>
                          <th class="hide-sm">Last used</th>
                          <th class="hide-sm">Expires</th>
                          <th class="actions">
                            <span class="sr-only">Actions</span>
                          </th>
                        </tr>
                      </thead>
                      <tbody>
                        {tokens.map((token) => (
                          <tr key={token.id}>
                            <td class="token-name-cell">
                              {token.name}
                              {!token.connector && <div class="small muted">{tokenAccessLabel(token)}</div>}
                            </td>
                            <td class={token.connector ? 'small muted' : 'mono small muted'}>{token.connector ? 'Connected app' : `${token.prefix}…`}</td>
                            <td class="hide-sm muted small">{formatDate(token.createdAt, handle.props.user?.timezone || 'UTC')}</td>
                            <td class="hide-sm muted small">{timeAgo(token.lastUsedAt, now)}</td>
                            <td class="hide-sm muted small">
                              {token.connector ? 'After 90 days unused' : token.expiresAt ? formatDate(token.expiresAt, handle.props.user?.timezone || 'UTC') : 'Never'}
                            </td>
                            <td class="actions">
                              <button
                                type="button"
                                class="icon-btn danger"
                                aria-label={`Revoke ${token.name}`}
                                title="Revoke"
                                mix={on('click', () => {
                                  confirm = {
                                    title: token.connector ? `Disconnect “${token.name}”?` : `Revoke “${token.name}”?`,
                                    body: token.connector
                                      ? `${token.name} can no longer use your ent account. To use it again, connect it again from ${token.name}.`
                                      : 'Anything using this token stops working immediately.',
                                    label: token.connector ? 'Disconnect' : 'Revoke token',
                                    icon: token.connector ? 'x' : 'trash',
                                    action: async () => {
                                      await api(`/api/v1/tokens/${token.id}`, { method: 'DELETE' }).catch(ignoreAlreadyGone)
                                      tokens = tokens.filter((other) => other.id !== token.id)
                                      if (newToken?.id === token.id) newToken = null
                                      toast.success(`Revoked ${token.name}`)
                                    },
                                  }
                                  handle.update()
                                })}
                              >
                                <Icon name="trash" size={14} />
                              </button>
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
                <form
                  class="card-footer"
                  style={{ justifyContent: 'flex-start', flexWrap: 'wrap' }}
                  mix={on('submit', (event) => {
                    event.preventDefault()
                    let form = event.currentTarget
                    let data = new FormData(form)
                    let name = String(data.get('name') ?? '').trim()
                    let expiresIn = String(data.get('expiresIn') ?? '')
                    let sandboxes = tokenReach === 'chosen' ? data.getAll('tokenSandboxes').map(String) : []
                    if (tokenReach === 'chosen' && sandboxes.length === 0) {
                      errors.tokens = 'Pick at least one sandbox, or choose “Only sandboxes it creates”.'
                      handle.update()
                      return
                    }
                    let body = { name, expiresIn, permissions: permissionsFor(tokenAccess, tokenChoices, tokenReach), limited: tokenReach !== 'all', sandboxes }
                    task('tokens', async () => {
                      let created = await api<ApiToken>('/api/v1/tokens', { method: 'POST', body })
                      newToken = created
                      tokens = [{ ...created, token: undefined }, ...tokens]
                      form.reset()
                      tokenAccess = 'full'
                      tokenChoices = {}
                      tokenReach = 'all'
                    })
                  })}
                >
                  <input class="input token-name-input" name="name" placeholder="Token name, e.g. laptop or ci" required maxLength={100} aria-label="Token name" />
                  <select class="select token-select" name="expiresIn" aria-label="Expires">
                    <option value="">Never expires</option>
                    <option value="7d">Expires in 7 days</option>
                    <option value="30d">Expires in 30 days</option>
                    <option value="90d">Expires in 90 days</option>
                    <option value="365d">Expires in 1 year</option>
                  </select>
                  <select
                    class="select token-select"
                    name="access"
                    aria-label="Access"
                    mix={on('change', (event) => {
                      tokenAccess = event.currentTarget.value as TokenAccess
                      errors.tokens = null
                      handle.update()
                    })}
                  >
                    <option value="full">Full access</option>
                    <option value="read">Read-only</option>
                    <option value="custom">Custom permissions…</option>
                  </select>
                  <select
                    class="select token-select"
                    name="reach"
                    aria-label="Sandboxes it reaches"
                    mix={on('change', (event) => {
                      tokenReach = event.currentTarget.value as TokenReach
                      errors.tokens = null
                      if (tokenReach === 'chosen') void loadTokenSandboxes()
                      handle.update()
                    })}
                  >
                    <option value="all">All sandboxes</option>
                    <option value="own">Only sandboxes it creates</option>
                    <option value="chosen">Chosen sandboxes…</option>
                  </select>
                  {tokenAccess === 'custom' && (
                    <div class="token-permissions" role="group" aria-label="Permissions">
                      {permissionRowsFor(tokenReach).map((row) => (
                        <label key={row.id} class="token-permission">
                          <span>{row.label}</span>
                          <select
                            class="select"
                            aria-label={row.label}
                            mix={on('change', (event) => {
                              tokenChoices = { ...tokenChoices, [row.id]: event.currentTarget.value }
                              errors.tokens = null
                              handle.update()
                            })}
                          >
                            <option value="">{row.choices.length > 1 ? 'No access' : 'Not allowed'}</option>
                            {row.choices.map((choice) => (
                              <option key={choice.value} value={choice.value} selected={tokenChoices[row.id] === choice.value}>
                                {choice.label}
                              </option>
                            ))}
                          </select>
                        </label>
                      ))}
                    </div>
                  )}
                  {tokenReach === 'chosen' && (
                    <div class="token-sandbox-picks" role="group" aria-label="Sandboxes the token reaches">
                      {tokenSandboxesError ? (
                        <ErrorText message={tokenSandboxesError} />
                      ) : !tokenSandboxes ? (
                        <Spinner />
                      ) : tokenSandboxes.length === 0 ? (
                        <span class="hint">You have no sandboxes to pick. Choose “Only sandboxes it creates” instead.</span>
                      ) : (
                        tokenSandboxes.map((sandbox) => (
                          <label key={sandbox.id} class="check">
                            <input type="checkbox" name="tokenSandboxes" value={sandbox.id} />
                            <span>{sandbox.name}</span>
                          </label>
                        ))
                      )}
                    </div>
                  )}
                  <p class="hint" style={{ width: '100%', margin: 0 }}>
                    {[tokenAccessHint(tokenAccess, permissionsFor(tokenAccess, tokenChoices, tokenReach), tokenReach), tokenReachHint(tokenReach, permissionsFor(tokenAccess, tokenChoices, tokenReach))].filter(Boolean).join(' ')}
                    {(tokenAccess !== 'full' || tokenReach !== 'all') && !tokenScopeBlocked(tokenAccess, tokenReach, permissionsFor(tokenAccess, tokenChoices, tokenReach)) && ' Admin sandboxes and admin rights stay out of its reach.'}
                  </p>
                  <button type="submit" class="btn btn-primary" disabled={slow.has('tokens') || tokenScopeBlocked(tokenAccess, tokenReach, permissionsFor(tokenAccess, tokenChoices, tokenReach))}>
                    {slow.has('tokens') ? <Spinner /> : <Icon name="plus" size={14} />}
                    Create token
                  </button>
                  {errors.tokens && (
                    <div style={{ width: '100%' }}>
                      <ErrorText message={errors.tokens} />
                    </div>
                  )}
                </form>
              </section>
            </div>
          </div>

          <ConfirmDialog
            open={confirm !== null}
            title={confirm?.title ?? ''}
            body={confirm?.body ?? ''}
            confirmLabel={confirm?.label ?? 'Confirm'}
            confirmIcon={confirm?.icon}
            onClose={() => {
              confirm = null
              handle.update()
            }}
            onConfirm={async () => {
              if (!confirm) return
              let asked = confirm.title
              try {
                await confirm.action()
                confirm = null
              } catch (error) {
                toast.error(failedConfirmTitle(asked), errorMessage(error))
              }
              handle.update()
            }}
          />
        </div>
      )
    }
  },
)
