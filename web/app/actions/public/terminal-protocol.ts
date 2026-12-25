export function terminalPath(sandboxId: string, rows: number, cols: number, fresh: boolean) {
  let query = new URLSearchParams({ rows: String(rows), cols: String(cols) })
  if (fresh) query.set('fresh', '1')
  return `/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/terminal?${query}`
}

export const claimWindowSize = '\x1b[I'

export function clipboardText(osc52: string) {
  let encoded = osc52.slice(osc52.indexOf(';') + 1)
  if (!encoded || encoded === '?') return null
  try {
    return new TextDecoder().decode(Uint8Array.from(atob(encoded), (char) => char.charCodeAt(0)))
  } catch {
    return null
  }
}

export type ExtraKey = 'escape' | 'tab' | 'interrupt' | 'up' | 'down' | 'left' | 'right' | 'pipe' | 'tilde' | 'slash' | 'dash' | 'backtick' | 'backslash'

const extraKeyInput: Record<ExtraKey, string | ((applicationCursor: boolean) => string)> = {
  escape: '\x1b',
  tab: '\t',
  interrupt: '\x03',
  up: (app) => (app ? '\x1bOA' : '\x1b[A'),
  down: (app) => (app ? '\x1bOB' : '\x1b[B'),
  right: (app) => (app ? '\x1bOC' : '\x1b[C'),
  left: (app) => (app ? '\x1bOD' : '\x1b[D'),
  pipe: '|',
  tilde: '~',
  slash: '/',
  dash: '-',
  backtick: '`',
  backslash: '\\',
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

export interface TextLink {
  start: number
  end: number
  url: string
}

const linkPattern = /https?:\/\/[^\s"'<>`]+/g
const trailingPunctuation = /[.,;:!?*]+$/
const closingBrackets: Record<string, string> = { ')': '(', ']': '[', '}': '{' }

function trimLinkEnd(candidate: string) {
  let url = candidate
  while (true) {
    let trimmed = url.replace(trailingPunctuation, '')
    let last = trimmed.at(-1)
    let opening = last ? closingBrackets[last] : undefined
    if (opening && trimmed.split(opening).length < trimmed.split(last!).length) trimmed = trimmed.slice(0, -1)
    if (trimmed === url) return url
    url = trimmed
  }
}

export function textLinks(text: string): TextLink[] {
  let links: TextLink[] = []
  for (let match of text.matchAll(linkPattern)) {
    let url = trimLinkEnd(match[0])
    if (!URL.canParse(url) || url.length <= url.indexOf('//') + 2) continue
    links.push({ start: match.index, end: match.index + url.length, url })
  }
  return links
}

export function linkAt(text: string, index: number) {
  return textLinks(text).find((link) => index >= link.start && index < link.end)?.url ?? null
}

export function openableUrl(uri: string) {
  try {
    let url = new URL(uri)
    return url.protocol === 'http:' || url.protocol === 'https:' ? url.href : null
  } catch {
    return null
  }
}

const smartPunctuation: Record<string, string> = {
  '\u201c': '"',
  '\u201d': '"',
  '\u201e': '"',
  '\u2018': "'",
  '\u2019': "'",
  '\u2014': '-',
  '\u2013': '-',
}

export function plainPunctuation(data: string) {
  return data.length === 1 ? (smartPunctuation[data] ?? data) : data
}

export function isTerminalReport(data: string) {
  return data.startsWith('\x1b[<') || data.startsWith('\x1b[M') || data === '\x1b[I' || data === '\x1b[O'
}

const scrollPosition = /\[\d+\/\d+\]$/

export function showsScrollPosition(topRow: string, markerHighlighted: boolean) {
  return markerHighlighted && scrollPosition.test(topRow.trimEnd())
}

export const fontSizes = { min: 9, max: 24, phone: 12, desktop: 13 }

export function clampFontSize(size: number) {
  return Math.min(fontSizes.max, Math.max(fontSizes.min, Math.round(size)))
}

export const silentReconnectDelays = [250, 500, 1000, 2000, 4000, 8000]

export function silentReconnectDelay(attempt: number) {
  return attempt < silentReconnectDelays.length ? silentReconnectDelays[attempt] : null
}
