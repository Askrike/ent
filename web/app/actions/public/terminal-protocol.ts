export function terminalPath(sandboxId: string, rows: number, cols: number, fresh: boolean) {
  let query = new URLSearchParams({ rows: String(rows), cols: String(cols) })
  if (fresh) query.set('fresh', '1')
  return `/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/terminal?${query}`
}

export function clipboardText(osc52: string) {
  let encoded = osc52.slice(osc52.indexOf(';') + 1)
  if (!encoded || encoded === '?') return null
  try {
    return new TextDecoder().decode(Uint8Array.from(atob(encoded), (char) => char.charCodeAt(0)))
  } catch {
    return null
  }
}

export type ExtraKey = 'escape' | 'tab' | 'up' | 'down' | 'left' | 'right' | 'pipe' | 'tilde' | 'slash' | 'dash'

const extraKeyInput: Record<ExtraKey, string | ((applicationCursor: boolean) => string)> = {
  escape: '\x1b',
  tab: '\t',
  up: (app) => (app ? '\x1bOA' : '\x1b[A'),
  down: (app) => (app ? '\x1bOB' : '\x1b[B'),
  right: (app) => (app ? '\x1bOC' : '\x1b[C'),
  left: (app) => (app ? '\x1bOD' : '\x1b[D'),
  pipe: '|',
  tilde: '~',
  slash: '/',
  dash: '-',
}

export function extraKeyData(key: ExtraKey, applicationCursor: boolean) {
  let input = extraKeyInput[key]
  return typeof input === 'string' ? input : input(applicationCursor)
}

export function controlCharacter(data: string) {
  if (data.length !== 1) return data
  if (data === ' ') return '\x00'
  if (data === '?') return '\x7f'
  let code = data.toUpperCase().charCodeAt(0)
  return code >= 64 && code <= 95 ? String.fromCharCode(code - 64) : data
}
