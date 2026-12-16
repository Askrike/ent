import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { toast } from './toast.ts'
import type { ServerUpdate } from './types.ts'
import { CodeBlock, Spinner } from './ui.tsx'
import { updateCommand, updateHint } from './update-format.ts'

export function UpdateCard(handle: Handle<{ update: ServerUpdate; now: number; onChange: (update: ServerUpdate) => void }>) {
  let busy: 'check' | 'install' | null = null

  async function check() {
    busy = 'check'
    handle.update()
    try {
      let next = await api<ServerUpdate>('/api/v1/admin/update?check=1')
      handle.props.onChange(next)
      if (next.error) toast.error('Could not check for updates', next.error)
      else if (!next.available) toast.success('ent is up to date', next.current)
    } catch (caught) {
      toast.error('Could not check for updates', errorMessage(caught))
    }
    busy = null
    handle.update()
  }

  async function install() {
    busy = 'install'
    handle.update()
    try {
      await api('/api/v1/admin/update/install', { method: 'POST' })
      handle.props.onChange({ ...handle.props.update, installing: true })
      toast.success('Updating ent', 'The server restarts in a minute or two; this page reconnects by itself.')
    } catch (caught) {
      toast.error('Could not start the update', errorMessage(caught))
    }
    busy = null
    handle.update()
  }

  return () => {
    let { update, now } = handle.props
    let checked = update.checkedAt ? `checked ${timeAgo(update.checkedAt, now)}` : 'not checked yet'
    let checkButton = (
      <button type="button" class="btn btn-sm btn-ghost" disabled={busy !== null} mix={on('click', check)}>
        {busy === 'check' ? <Spinner /> : <Icon name="restart" size={14} />}
        Check now
      </button>
    )
    if (!update.available) {
      return (
        <div class="admin-update-line faint small">
          <span>
            ent {update.current} · {update.channel} channel · {update.error ? `last check failed: ${update.error}` : `up to date, ${checked}`}
          </span>
          {checkButton}
        </div>
      )
    }
    return (
      <section class="card card-body stack-sm admin-update" aria-label="Update available">
        <div class="admin-update-head">
          <Icon name="download" />
          <strong>ent {update.latest} is available</strong>
          <span class="faint small">
            this server runs {update.current} · {update.channel} channel · {checked}
          </span>
        </div>
        {update.installing ? (
          <p class="hint">Installing. The server restarts in a minute or two.</p>
        ) : (
          <>
            <p class="hint">{updateHint(update)}</p>
            {update.install !== 'timer' && <CodeBlock code={updateCommand(update)} />}
          </>
        )}
        <div class="row-wrap">
          {update.install === 'timer' && !update.installing && (
            <button type="button" class="btn btn-primary btn-sm" disabled={busy !== null} mix={on('click', install)}>
              {busy === 'install' ? <Spinner /> : <Icon name="download" size={14} />}
              Install now
            </button>
          )}
          <a class="btn btn-sm" href={`https://github.com/Askrike/ent/releases/${update.channel === 'stable' ? 'latest' : 'tag/' + update.channel}`} target="_blank" rel="noopener">
            <Icon name="external" size={14} />
            What’s new
          </a>
          {checkButton}
        </div>
      </section>
    )
  }
}
