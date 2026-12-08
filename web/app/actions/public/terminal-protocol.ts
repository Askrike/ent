export function clipboardText(osc52: string) {
  let encoded = osc52.slice(osc52.indexOf(';') + 1)
  if (!encoded || encoded === '?') return null
  try {
    return new TextDecoder().decode(Uint8Array.from(atob(encoded), (char) => char.charCodeAt(0)))
  } catch {
    return null
  }
}
