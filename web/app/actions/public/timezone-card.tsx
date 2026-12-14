import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { Icon } from './icons.tsx'
import { browserZone, clockTime, zoneName } from './routine-format.ts'
import { toast } from './toast.ts'
import { ErrorText, Spinner } from './ui.tsx'

function supportedZones() {
  try {
    return Intl.supportedValuesOf('timeZone')
  } catch {
    return ['UTC']
  }
}

function ZoneClock(handle: Handle<{ zone: string }>) {
  let now = new Date().toISOString()

  handle.queueTask(() => {
    let timer = setInterval(() => {
      now = new Date().toISOString()
      handle.update()
    }, 15_000)
    handle.signal.addEventListener('abort', () => clearInterval(timer))
  })

  return () => (
    <strong title={now}>
      {clockTime(now, handle.props.zone)} {zoneName(handle.props.zone, now)}
    </strong>
  )
}

export function TimezoneCard(handle: Handle<{ id: string; timezone?: string }>) {
  let zone = handle.props.timezone || 'UTC'
  let zones: string[] = []
  let busy = false
  let error: string | null = null

  handle.queueTask(() => {
    zones = supportedZones()
    if (!handle.props.timezone) zone = browserZone()
    handle.update()
  })

  async function save(next: string, select: HTMLSelectElement) {
    let previous = zone
    zone = next
    busy = true
    error = null
    handle.update()
    try {
      await api('/api/v1/me/timezone', { method: 'PUT', body: { timezone: next } })
      let app = document.querySelector<HTMLElement>('.app[data-timezone]')
      if (app) app.dataset.timezone = next
      toast.success('Time zone saved', `Routines and times now use ${next}.`)
    } catch (caught) {
      zone = previous
      select.value = previous
      error = errorMessage(caught)
    }
    busy = false
    handle.update()
  }

  return () => {
    let { id } = handle.props
    let choices = zones.includes(zone) ? zones : [zone, ...zones]
    let browser = typeof window === 'undefined' ? null : browserZone()
    return (
      <section id={id} class="card settings-section" aria-labelledby={`${id}-title`}>
        <div class="card-body stack">
          <div class="integration-head">
            <div class="integration-logo">
              <Icon name="clock" size={20} />
            </div>
            <div class="spacer">
              <h2 class="integration-title" id={`${id}-title`}>
                Time zone
              </h2>
              <p class="muted small" style={{ marginTop: '4px' }}>
                Routines run on this clock, and the dashboard shows their times in it. It is now{' '}
                <ZoneClock zone={zone} />{' '}
                there.
              </p>
            </div>
          </div>
          <div class="row timezone-row">
            <select
              class="select"
              aria-label="Time zone"
              value={zone}
              disabled={busy}
              mix={on('change', (event) => save(event.currentTarget.value, event.currentTarget))}
            >
              {choices.map((candidate) => (
                <option key={candidate} value={candidate} selected={candidate === zone}>
                  {candidate.replaceAll('_', ' ')}
                </option>
              ))}
            </select>
            {busy && <Spinner />}
            {browser && browser !== zone && (
              <button type="button" class="btn btn-sm btn-ghost" disabled={busy} mix={on('click', (event) => {
                let select = (event.currentTarget as HTMLElement).parentElement?.querySelector('select')
                if (select) save(browser, select)
              })}>
                Use this device’s zone ({browser.replaceAll('_', ' ')})
              </button>
            )}
          </div>
          <ErrorText message={error} />
        </div>
      </section>
    )
  }
}
