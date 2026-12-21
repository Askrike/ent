export type Inline =
  | { kind: 'text'; text: string }
  | { kind: 'code'; text: string }
  | { kind: 'strong'; children: Inline[] }
  | { kind: 'em'; children: Inline[] }
  | { kind: 'link'; href: string; children: Inline[] }

export interface ListItem {
  text: string
  depth: number
}

export type Block =
  | { kind: 'paragraph'; text: string }
  | { kind: 'heading'; level: number; text: string }
  | { kind: 'code'; lang: string; code: string }
  | { kind: 'list'; ordered: boolean; start: number; items: ListItem[] }
  | { kind: 'quote'; text: string }
  | { kind: 'table'; header: string[]; rows: string[][]; align: ('left' | 'right' | 'center')[] }
  | { kind: 'pre'; text: string }
  | { kind: 'rule' }

const fencePattern = /^\s*(`{3,}|~{3,})\s*([\w+#.-]*)/
const headingPattern = /^(#{1,6})\s+(.*?)\s*#*\s*$/
const rulePattern = /^\s*([-*_])(\s*\1){2,}\s*$/
const listPattern = /^(\s*)([-*+]|\d{1,9}[.)])\s+(.*)$/
const quotePattern = /^\s*>\s?(.*)$/

function startsBlock(line: string) {
  return fencePattern.test(line) || headingPattern.test(line) || rulePattern.test(line) || listPattern.test(line) || quotePattern.test(line) || line.trimStart().startsWith('|')
}

function splitRow(line: string) {
  let trimmed = line.trim().replace(/^\|/, '').replace(/\|$/, '')
  let cells: string[] = []
  let current = ''
  for (let index = 0; index < trimmed.length; index++) {
    let char = trimmed[index]
    if (char === '\\' && trimmed[index + 1] === '|') {
      current += '|'
      index++
    } else if (char === '|') {
      cells.push(current.trim())
      current = ''
    } else current += char
  }
  cells.push(current.trim())
  return cells
}

const separatorCell = /^:?-{1,}:?$/

export function parseTable(lines: string[]): Block {
  let separator = lines.length >= 2 ? splitRow(lines[1]) : []
  if (separator.length === 0 || !separator.every((cell) => separatorCell.test(cell))) return { kind: 'pre', text: lines.join('\n') }
  let header = splitRow(lines[0])
  let align = separator.map((cell) => (cell.startsWith(':') && cell.endsWith(':') ? 'center' : cell.endsWith(':') ? 'right' : 'left')) as ('left' | 'right' | 'center')[]
  let rows = lines.slice(2).map((line) => {
    let cells = splitRow(line)
    while (cells.length < header.length) cells.push('')
    return cells.slice(0, header.length)
  })
  return { kind: 'table', header, rows, align }
}

export function parseMarkdown(source: string): Block[] {
  let lines = source.replace(/\r\n?/g, '\n').split('\n')
  let blocks: Block[] = []
  let index = 0

  while (index < lines.length) {
    let line = lines[index]

    if (!line.trim()) {
      index++
      continue
    }

    let fence = fencePattern.exec(line)
    if (fence) {
      let marker = fence[1]
      let body: string[] = []
      index++
      while (index < lines.length && !lines[index].trimStart().startsWith(marker)) body.push(lines[index++])
      index++
      blocks.push({ kind: 'code', lang: fence[2], code: body.join('\n') })
      continue
    }

    let heading = headingPattern.exec(line)
    if (heading) {
      blocks.push({ kind: 'heading', level: heading[1].length, text: heading[2] })
      index++
      continue
    }

    if (rulePattern.test(line)) {
      blocks.push({ kind: 'rule' })
      index++
      continue
    }

    let item = listPattern.exec(line)
    if (item) {
      let ordered = /\d/.test(item[2])
      let baseIndent = item[1].length
      let items: ListItem[] = []
      while (index < lines.length) {
        let current = lines[index]
        let match = listPattern.exec(current)
        if (match && match[1].length <= baseIndent && /\d/.test(match[2]) !== ordered) break
        if (match) {
          items.push({ text: match[3], depth: Math.min(3, Math.floor(Math.max(0, match[1].length - baseIndent) / 2)) })
          index++
          continue
        }
        if (current.trim() && /^\s+/.test(current) && items.length) {
          items[items.length - 1].text += `\n${current.trim()}`
          index++
          continue
        }
        if (!current.trim() && index + 1 < lines.length && listPattern.test(lines[index + 1])) {
          index++
          continue
        }
        break
      }
      blocks.push({ kind: 'list', ordered, start: ordered ? Number.parseInt(item[2], 10) : 1, items })
      continue
    }

    if (quotePattern.test(line)) {
      let body: string[] = []
      let match: RegExpExecArray | null
      while (index < lines.length && (match = quotePattern.exec(lines[index]))) {
        body.push(match[1])
        index++
      }
      blocks.push({ kind: 'quote', text: body.join('\n') })
      continue
    }

    if (line.trimStart().startsWith('|')) {
      let body: string[] = []
      while (index < lines.length && lines[index].trimStart().startsWith('|')) body.push(lines[index++].trim())
      blocks.push(parseTable(body))
      continue
    }

    let body = [line]
    index++
    while (index < lines.length && lines[index].trim() && !startsBlock(lines[index])) body.push(lines[index++])
    blocks.push({ kind: 'paragraph', text: body.join('\n') })
  }

  return blocks
}

const inlinePattern =
  /`([^`\n]+)`|\*\*(?=\S)([\s\S]+?)\*\*|__(?=\S)([\s\S]+?)__|\*(?=[^\s*])([^*\n]+?)\*|(?<![\w])_(?=[^\s_])([^_\n]+?)_(?![\w])|\[([^\]\n]+)\]\((https?:\/\/[^\s)]+|mailto:[^\s)@]+@[^\s)]+|\/sandboxes\/[^\s)]+|\/(?:pages|settings)(?:[\/?#][^\s)]*)?|#memory-[\w-]+)\)|(https?:\/\/[^\s<>()]*[^\s<>().,;:!?'"`*_])/g

function withoutLinks(nodes: Inline[]): Inline[] {
  return nodes.flatMap((node): Inline[] => {
    if (node.kind === 'link') return withoutLinks(node.children)
    if (node.kind === 'strong' || node.kind === 'em') return [{ ...node, children: withoutLinks(node.children) }]
    return [node]
  })
}

export function parseInline(source: string): Inline[] {
  let result: Inline[] = []
  let last = 0
  for (let match of source.matchAll(inlinePattern)) {
    let at = match.index ?? 0
    if (at > last) result.push({ kind: 'text', text: source.slice(last, at) })
    let [whole, code, strong, strongAlt, em, emAlt, label, href, bare] = match
    if (code !== undefined) result.push({ kind: 'code', text: code })
    else if (strong !== undefined || strongAlt !== undefined) result.push({ kind: 'strong', children: parseInline(strong ?? strongAlt) })
    else if (em !== undefined || emAlt !== undefined) result.push({ kind: 'em', children: parseInline(em ?? emAlt) })
    else if (label !== undefined) result.push({ kind: 'link', href, children: withoutLinks(parseInline(label)) })
    else if (bare !== undefined) result.push({ kind: 'link', href: bare, children: [{ kind: 'text', text: bare }] })
    last = at + whole.length
  }
  if (last < source.length) result.push({ kind: 'text', text: source.slice(last) })
  return result
}

function inlineText(nodes: Inline[]): string {
  return nodes.map((node) => (node.kind === 'text' || node.kind === 'code' ? node.text : inlineText(node.children))).join('')
}

const tableSeparator = /^\s*\|?(\s*:?-+:?\s*\|)+\s*(:?-+:?\s*)?$/

export function plainText(source: string) {
  return source
    .replace(/\r\n?/g, '\n')
    .split('\n')
    .filter((line, index, lines) => !fencePattern.test(line) && !rulePattern.test(line) && !tableSeparator.test(line) && !tableSeparator.test(lines[index + 1] ?? ''))
    .map((line) => line.replace(/^\s*(#{1,6}\s+|>\s?|[-*+]\s+(\[[ xX]\]\s+)?|\d{1,9}[.)]\s+)/, '').replace(/^\s*\|(.*)\|\s*$/, '$1').replace(/\s*\|\s*/g, ' · '))
    .map((line) => inlineText(parseInline(line)).replace(/\*\*|__|`/g, '').trim())
    .filter(Boolean)
    .join(' ')
}
