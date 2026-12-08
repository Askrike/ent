import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { subscribe } from './live.ts'
import { toast } from './toast.ts'
import { HookUrlDialog, NewTriggerDialog, OutcomeBadge, RunStatus, targetLabel, triggerHref } from './trigger-parts.tsx'
import type { Trigger } from './types.ts'
import { CodeBlock, Switch } from './ui.tsx'

export async function setTriggerEnabled(trigger: Trigger, enabled: boolean) {
  return api<Trigger>(`/api/v1/triggers/${encodeURIComponent(trigger.id)}`, { method: 'PATCH', body: { enabled } })
}

function LastRun(handle: Handle<{ trigger: Trigger; now: number }>) {
  return () => {
    let { trigger, now } = handle.props
    let last = trigger.lastRun
    if (!last) return <span class="faint">Never run</span>
    return (
      <a class="trigger-last" href={triggerHref(trigger)}>
        <RunStatus status={last.status} />
        <OutcomeBadge outcome={last.outcome} status={last.status} />
        <span class="sub">{timeAgo(last.createdAt, now)}</span>
      </a>
    )
  }
}

export const TriggersView = clientEntry(
  import.meta.url,
  function TriggersView(handle: Handle<{ triggers: Trigger[]; currentUserId: string; now: number }>) {
    let triggers = handle.props.triggers
    let now = handle.props.now
    let newOpen = false
    let created: Trigger | null = null
    let busy = new Set<string>()

    handle.queueTask(() => {
      now = Date.now()
      subscribe((event) => {
        if (event.type === 'trigger.run') {
          let run = event.triggerRun
          triggers = triggers.map((trigger) =>
            trigger.id === run.triggerId && run.status !== 'skipped' && (!trigger.lastRun || trigger.lastRun.id === run.id || Date.parse(run.createdAt) >= Date.parse(trigger.lastRun.createdAt))
              ? { ...trigger, lastRun: run, lastRunAt: run.createdAt }
              : trigger,
          )
          now = Date.now()
          handle.update()
        }
        if (event.type === 'resync') reload()
      }, handle.signal)
      let timer = setInterval(() => {
        now = Date.now()
        handle.update()
      }, 30_000)
      handle.signal.addEventListener('abort', () => clearInterval(timer))
    })

    async function reload() {
      try {
        triggers = (await api<Trigger[]>('/api/v1/triggers')) ?? []
        handle.update()
      } catch {}
    }

    async function toggle(trigger: Trigger, enabled: boolean) {
      busy.add(trigger.id)
      handle.update()
      try {
        let updated = await setTriggerEnabled(trigger, enabled)
        triggers = triggers.map((existing) => (existing.id === trigger.id ? { ...existing, ...updated } : existing))
      } catch (caught) {
        toast.error(`Could not ${enabled ? 'enable' : 'disable'} ${trigger.name}`, errorMessage(caught))
      }
      busy.delete(trigger.id)
      handle.update()
    }

    function openNew() {
      newOpen = true
      handle.update()
    }

    return () => {
      let { currentUserId } = handle.props
      return (
        <div class="page triggers-page">
          <div class="page-header">
            <div>
              <h1 class="page-title">Triggers</h1>
              <p class="page-subtitle">Run Claude in a sandbox when something happens, like a push to GitHub.</p>
            </div>
            <button type="button" class="btn btn-primary" mix={on('click', openNew)}>
              <Icon name="plus" size={15} />
              New trigger
            </button>
          </div>

          {triggers.length === 0 ? (
            <div class="card empty">
              <div class="empty-icon">
                <Icon name="zap" size={24} />
              </div>
              <h2>No triggers yet</h2>
              <p>
                A trigger gives you a webhook URL. A GitHub Action posts the push to it, båt starts a sandbox from your template, runs Claude with your prompt, and the check turns green or red with Claude’s verdict.
              </p>
              <button type="button" class="btn btn-primary" mix={on('click', openNew)}>
                <Icon name="plus" size={15} />
                New trigger
              </button>
              <CodeBlock code={'bat trigger create qa --template web-stack --prompt "Test {{sha}} and report"'} />
            </div>
          ) : (
            <div class="card table-card">
              <table class="table trigger-table">
                <thead>
                  <tr>
                    <th>Name</th>
                    <th class="hide-sm">Runs</th>
                    <th class="hide-sm">Last run</th>
                    <th class="actions">
                      <span class="faint">Enabled</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {triggers.map((trigger) => {
                    return (
                      <tr key={trigger.id} data-disabled={trigger.enabled ? undefined : ''}>
                        <td>
                          <div class="name-cell">
                            <div class="trigger-icon">
                              <Icon name={trigger.target === 'fork' ? 'fork' : trigger.target === 'template' ? 'template' : 'sandbox'} size={15} />
                            </div>
                            <div style={{ minWidth: 0 }}>
                              <a class="name mono" href={triggerHref(trigger)}>
                                {trigger.name}
                              </a>
                              {trigger.owner && trigger.userId !== currentUserId && (
                                <span class="owner-label" style={{ marginLeft: '8px' }}>
                                  <Icon name="user" size={11} />
                                  {trigger.owner}
                                </span>
                              )}
                              <div class="sub truncate trigger-prompt-preview" title={trigger.prompt}>
                                {trigger.prompt}
                              </div>
                              <div class="trigger-last-compact">
                                <LastRun trigger={trigger} now={now} />
                              </div>
                            </div>
                          </div>
                        </td>
                        <td class="hide-sm nowrap muted">{targetLabel(trigger)}</td>
                        <td class="hide-sm nowrap">
                          <LastRun trigger={trigger} now={now} />
                        </td>
                        <td class="actions">
                          <Switch
                            checked={trigger.enabled}
                            label={`${trigger.enabled ? 'Disable' : 'Enable'} ${trigger.name}`}
                            disabled={busy.has(trigger.id)}
                            onChange={(enabled) => toggle(trigger, enabled)}
                          />
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          )}

          <NewTriggerDialog
            open={newOpen}
            onClose={() => {
              newOpen = false
              handle.update()
            }}
            onCreated={(trigger) => {
              newOpen = false
              created = trigger
              triggers = [...triggers.filter((existing) => existing.id !== trigger.id), { ...trigger, url: undefined }].sort((a, b) => a.name.localeCompare(b.name))
              handle.update()
            }}
          />
          <HookUrlDialog
            trigger={created}
            onClose={() => {
              created = null
              handle.update()
            }}
          />
        </div>
      )
    }
  },
)
