import type { ServerUpdate } from './types.ts'

export function updateHint(update: ServerUpdate) {
  if (update.install === 'timer') return 'This server updates itself within a few minutes, or right away with Install now. It restarts for a few seconds and rolls back if the new build does not come up.'
  if (update.install === 'docker') return 'On the machine you installed ent on, run the install command again. It updates the server and that machine’s worker; other workers follow by themselves.'
  return 'On the server, install it now, or add --install-timer 5m to let the server update itself from now on. Workers follow by themselves.'
}
