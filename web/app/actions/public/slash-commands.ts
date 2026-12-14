import type { SlashCommand } from './types.ts'

const commandQuery = /^\/([\w:.-]*)$/

export function slashQuery(text: string) {
  let match = commandQuery.exec(text)
  return match ? match[1].toLowerCase() : null
}

export function matchCommands(commands: SlashCommand[], query: string, limit = 50) {
  let starts: SlashCommand[] = []
  let contains: SlashCommand[] = []
  let described: SlashCommand[] = []
  for (let command of commands) {
    let name = command.name.toLowerCase()
    if (name.startsWith(query)) starts.push(command)
    else if (name.includes(query)) contains.push(command)
    else if (query.length > 2 && command.description?.toLowerCase().includes(query)) described.push(command)
  }
  return [...starts, ...contains, ...described].slice(0, limit)
}

export function sessionMoved(
  current: { id: string; tmux?: string; running: boolean; archived?: boolean; startedAt?: string },
  sessions: { id: string; tmux?: string; running: boolean; updatedAt: string; startedAt?: string }[],
) {
  if (current.running || current.archived || !current.tmux) return null
  let since = current.startedAt ? Date.parse(current.startedAt) : NaN
  let successor = sessions
    .filter((candidate) => candidate.id !== current.id && candidate.running && candidate.tmux === current.tmux)
    .filter((candidate) => Number.isNaN(since) || !candidate.startedAt || Date.parse(candidate.startedAt) > since)
    .sort((a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt))[0]
  return successor?.id ?? null
}
