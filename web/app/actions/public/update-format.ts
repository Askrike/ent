import type { ServerUpdate, WorkerBuild } from './types.ts'

export function updateHint(update: ServerUpdate) {
  if (update.install === 'timer') return 'This server updates itself within a few minutes, or right away with Install now. It restarts for a few seconds and rolls back if the new build does not come up.'
  if (update.install === 'docker') return 'On the machine you installed ent on, run the install command again. It updates the server and that machine’s worker; other workers follow by themselves.'
  if (update.install === 'source') return 'This server was built from source. Deploy the new commit the way you deployed this one; workers then follow it by themselves.'
  return 'On the server, install it now, or add --install-timer 5m to let the server update itself from now on. Workers follow by themselves.'
}

export function shortCommit(commit?: string) {
  return commit ? commit.slice(0, 7) : ''
}

export function commitUrl(repo: string, commit: string) {
  return `${repo}/commit/${commit}`
}

export function compareUrl(repo: string, from: string, to: string) {
  return `${repo}/compare/${from}...${to}`
}

export function releaseUrl(update: ServerUpdate) {
  if (update.source === 'main') return `${update.repo}/commits/main`
  return `${update.repo}/releases/${update.channel === 'stable' ? 'latest' : 'tag/' + update.channel}`
}

export function outdatedWorkers(update: ServerUpdate) {
  return (update.workers ?? []).filter((worker) => worker.outdated && worker.online)
}

export function needsUpdate(update: ServerUpdate) {
  return update.available || outdatedWorkers(update).length > 0
}

export function updateTitle(update: ServerUpdate) {
  let workers = outdatedWorkers(update).length
  let parts: string[] = []
  if (update.available) parts.push(update.source === 'main' ? 'The control plane is behind main' : `ent ${update.latest} is available`)
  if (workers > 0) parts.push(`${workers} ${workers === 1 ? 'worker runs' : 'workers run'} an older build`)
  return parts.join(' · ')
}

export function workerState(worker: WorkerBuild): { label: string; tone: '' | 'warn' | 'success' } {
  if (!worker.online) return { label: 'Offline', tone: '' }
  if (worker.updating) return { label: 'Updating', tone: '' }
  if (!worker.version) return { label: 'Unknown build', tone: '' }
  if (worker.outdated) return { label: 'Needs update', tone: 'warn' }
  return { label: 'Up to date', tone: 'success' }
}
