import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { errorMessage } from './api.ts'
import { Icon } from './icons.tsx'
import { currentSubscription, disablePush, enablePush, pushSupport, testPush } from './push-notifications.ts'
import { toast } from './toast.ts'
import { ErrorText, Spinner, Switch } from './ui.tsx'

export function NotificationsCard(handle: Handle<{ id: string }>) {
  let support = typeof window === 'undefined' ? null : pushSupport()
  let enabled = false
  let known = false
  let busy = false
  let error: string | null = null

  handle.queueTask(async () => {
    support = pushSupport()
    if (support.supported) enabled = Boolean(await currentSubscription().catch(() => null))
    known = true
    handle.update()
  })

  async function run(work: () => Promise<void>) {
    busy = true
    error = null
    handle.update()
    try {
      await work()
    } catch (caught) {
      error = errorMessage(caught)
    }
    busy = false
    handle.update()
  }

  function toggle(turnOn: boolean) {
    return run(async () => {
      if (turnOn) {
        await enablePush()
        enabled = true
        toast.success('Notifications on for this device')
      } else {
        await disablePush()
        enabled = false
        toast.success('Notifications off for this device')
      }
    })
  }

  function sendTest() {
    return run(async () => {
      await testPush()
      toast.success('Test notification sent', 'It should arrive within a few seconds.')
    })
  }

  return () => {
    let unsupported = support && !support.supported ? support.reason : null
    return (
      <section id={handle.props.id} class="card settings-section" aria-labelledby={`${handle.props.id}-title`}>
        <div class="card-body stack">
          <div class="integration-head">
            <div class="integration-logo">
              <Icon name="bell" size={20} />
            </div>
            <div class="spacer">
              <h2 class="integration-title" id={`${handle.props.id}-title`}>
                Notifications
                {known && (enabled ? <span class="badge success">On</span> : <span class="badge">Off</span>)}
              </h2>
              <p class="muted small" style={{ marginTop: '4px' }}>
                Get a notification on this device when a Claude session in one of your sandboxes needs you or finishes its turn, or a routine run fails, unless you are already
                looking at it. Each phone or computer is turned on separately.
              </p>
            </div>
            {busy && <Spinner />}
            <span class="notifications-switch" data-known={known ? '' : undefined}>
              <Switch checked={enabled} label="Notifications on this device" disabled={busy || Boolean(unsupported)} onChange={toggle} />
            </span>
          </div>
          {unsupported && <p class="muted small">{unsupported}</p>}
          {enabled && (
            <div>
              <button type="button" class="btn btn-sm" disabled={busy} mix={on('click', sendTest)}>
                Send a test
              </button>
            </div>
          )}
          <ErrorText message={error} />
        </div>
      </section>
    )
  }
}
