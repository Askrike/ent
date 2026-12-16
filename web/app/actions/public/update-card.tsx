import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { toast } from './toast.ts'
import type { ServerUpdate, WorkerBuild } from './types.ts'
import { CodeBlock, Spinner } from './ui.tsx'
import { commitUrl, compareUrl, needsUpdate, outdatedWorkers, releaseUrl, shortCommit, updateHint, updateTitle, workerState } from './update-format.ts'

function CommitLink(handle: Handle<{ repo: string; commit?: string; fallback?: string }>) {
  return () => {
    let { repo, commit, fallback } = handle.props
    if (!commit) return <span class="mono">{fallback || '—'}</span>
    return (
      <a class="mono" href={commitUrl(repo, commit)} target="_blank" rel="noopener" title={commit}>
        {shortCommit(commit)}
      </a>
    )
  }
}

function CommitStep(handle: Handle<{ repo: string; from?: string; fromLabel?: string; to?: string; toLabel?: string; behind?: number }>) {
  return () => {
    let { repo, from, fromLabel, to, toLabel, behind } = handle.props
    return (
      <span class="update-step">
        <CommitLink repo={repo} commit={from} fallback={fromLabel} />
        <Icon name="arrowRight" size={13} />
        <CommitLink repo={repo} commit={to} fallback={toLabel} />
        {from && to && (
          <a class="faint small" href={compareUrl(repo, from, to)} target="_blank" rel="noopener">
            {behind ? `${behind} ${behind === 1 ? 'commit' : 'commits'}` : 'what changed'}
          </a>
        )}
      </span>
    )
  }
}

export function UpdateCard(handle: Handle<{ update: ServerUpdate; now: number; onChange: (update: ServerUpdate) => void }>) {
  let busy: string | null = null

  async function reload() {
    try {
      handle.props.onChange(await api<ServerUpdate>('/api/v1/admin/update'))
    } catch {}
  }

  async function check() {
    busy = 'check'
    handle.update()
    try {
      let next = await api<ServerUpdate>('/api/v1/admin/update?check=1')
      handle.props.onChange(next)
      if (next.error) toast.error('Could not check for updates', next.error)
      else if (!needsUpdate(next)) toast.success('ent is up to date', next.current)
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

  async function updateWorker(worker: WorkerBuild) {
    let result = await api<{ started: boolean }>(`/api/v1/admin/workers/${encodeURIComponent(worker.id)}/update`, { method: 'POST' })
    return result.started
  }

  async function updateOne(worker: WorkerBuild) {
    busy = worker.id
    handle.update()
    try {
      if (await updateWorker(worker)) toast.success(`Updating ${worker.name}`, 'It restarts in a minute or two. Its sandboxes keep running.')
      else toast.success(`${worker.name} already runs the control plane’s build`)
      await reload()
    } catch (caught) {
      toast.error(`Could not update ${worker.name}`, errorMessage(caught))
    }
    busy = null
    handle.update()
  }

  async function updateAll() {
    busy = 'workers'
    handle.update()
    let workers = outdatedWorkers(handle.props.update).filter((worker) => !worker.updating)
    let results = await Promise.allSettled(workers.map(updateWorker))
    let failed = results.flatMap((result, index) => (result.status === 'rejected' ? [`${workers[index].name}: ${errorMessage(result.reason)}`] : []))
    if (failed.length) toast.error(`Could not update ${failed.length} of ${workers.length} workers`, failed.join('\n'))
    else toast.success(`Updating ${workers.length} workers`, 'They restart in a minute or two. Their sandboxes keep running.')
    await reload()
    busy = null
    handle.update()
  }

  return () => {
    let { update, now } = handle.props
    let checked = update.checkedAt ? `checked ${timeAgo(update.checkedAt, now)}` : 'not checked yet'
    let checking = update.source !== ''
    let checkButton = checking && (
      <button type="button" class="btn btn-sm btn-ghost" disabled={busy !== null} mix={on('click', check)}>
        {busy === 'check' ? <Spinner /> : <Icon name="restart" size={14} />}
        Check now
      </button>
    )
    let current = <CommitLink repo={update.repo} commit={update.currentCommit} fallback={update.current} />

    if (!needsUpdate(update)) {
      let workers = update.workers?.length ?? 0
      return (
        <div class="admin-update-line faint small">
          <span>
            ent {update.current} · commit {current}
            {checking && ` · ${update.channel} channel`}
            {workers > 0 && ` · ${workers === 1 ? 'the worker runs' : `all ${workers} workers run`} this build`}
            {checking && ` · ${update.error ? `last check failed: ${update.error}` : `up to date, ${checked}`}`}
          </span>
          {checkButton}
        </div>
      )
    }

    let outdated = outdatedWorkers(update)
    let workers = update.workers ?? []
    return (
      <section class="card card-body stack admin-update" aria-label="Updates needed">
        <div class="admin-update-head">
          <Icon name="alert" />
          <strong>{updateTitle(update)}</strong>
          {checking && <span class="faint small">{checked}</span>}
        </div>

        <div class="admin-update-part">
          <div class="admin-update-row">
            <span class="admin-update-label">
              <Icon name="server" size={15} />
              Control plane
            </span>
            {update.available ? (
              <CommitStep repo={update.repo} from={update.currentCommit} fromLabel={update.current} to={update.latestCommit} toLabel={update.latest} behind={update.behind} />
            ) : (
              <span class="update-step">
                {current}
                <span class="badge success">Up to date</span>
              </span>
            )}
          </div>
          {update.available &&
            (update.installing ? (
              <p class="hint">Installing. The server restarts in a minute or two.</p>
            ) : (
              <>
                <p class="hint">{updateHint(update)}</p>
                {update.command && <CodeBlock code={update.command} />}
                <div class="row-wrap">
                  {update.install === 'timer' && (
                    <button type="button" class="btn btn-primary btn-sm" disabled={busy !== null} mix={on('click', install)}>
                      {busy === 'install' ? <Spinner /> : <Icon name="download" size={14} />}
                      Install now
                    </button>
                  )}
                  <a class="btn btn-sm" href={releaseUrl(update)} target="_blank" rel="noopener">
                    <Icon name="external" size={14} />
                    What’s new
                  </a>
                </div>
              </>
            ))}
        </div>

        {workers.length > 0 && (
          <div class="admin-update-part">
            <div class="admin-update-row">
              <span class="admin-update-label">
                <Icon name="server" size={15} />
                Workers
              </span>
              <span class="faint small">
                {outdated.length > 0 ? 'Workers update themselves to the control plane’s build every 30 minutes; Update now does it right away.' : 'Every online worker runs the control plane’s build.'}
              </span>
            </div>
            <ul class="admin-update-workers">
              {workers.map((worker) => {
                let state = workerState(worker)
                let needs = worker.online && worker.outdated
                return (
                  <li key={worker.id}>
                    <a class="admin-update-worker" href={`/workers/${encodeURIComponent(worker.name)}`}>
                      {worker.name}
                    </a>
                    {needs ? (
                      <CommitStep repo={update.repo} from={worker.commit} fromLabel={worker.version} to={update.currentCommit} toLabel={update.current} />
                    ) : (
                      <CommitLink repo={update.repo} commit={worker.commit} fallback={worker.version} />
                    )}
                    <span class={`badge ${state.tone}`}>
                      {worker.updating && <Spinner size={11} />}
                      {state.label}
                    </span>
                    {needs && !worker.updating && (
                      <button type="button" class="btn btn-sm" disabled={busy !== null} mix={on('click', () => updateOne(worker))}>
                        {busy === worker.id ? <Spinner /> : <Icon name="download" size={14} />}
                        Update now
                      </button>
                    )}
                  </li>
                )
              })}
            </ul>
            {outdated.filter((worker) => !worker.updating).length > 1 && (
              <div class="row-wrap">
                <button type="button" class="btn btn-primary btn-sm" disabled={busy !== null} mix={on('click', updateAll)}>
                  {busy === 'workers' ? <Spinner /> : <Icon name="download" size={14} />}
                  Update all workers
                </button>
              </div>
            )}
          </div>
        )}

        {checkButton && <div class="row-wrap">{checkButton}</div>}
      </section>
    )
  }
}
