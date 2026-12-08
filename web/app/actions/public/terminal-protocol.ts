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
