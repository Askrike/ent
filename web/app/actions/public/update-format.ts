import type { ServerUpdate } from './types.ts'

export function updateCommand(update: ServerUpdate) {
  if (update.install === 'docker') return 'docker compose pull && docker compose up -d'
  return update.channel === 'stable' ? 'sudo ent server update' : `sudo ent server update --channel ${update.channel}`
}

export function updateHint(update: ServerUpdate) {
  if (update.install === 'timer') return 'This server updates itself within a few minutes, or right away with Install now. It restarts for a few seconds and rolls back if the new build does not come up.'
  if (update.install === 'docker') return 'In the folder with ent’s compose file, pull the new image and restart:'
  return 'On the server, install it now, or add --install-timer 5m to let the server update itself from now on:'
}
