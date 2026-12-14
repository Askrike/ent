const parts = new Map<string, string>()
let base = ''
let applied = ''

function render() {
  if (!base || document.title !== applied) base = document.title
  let prefix = [...parts.values()].filter(Boolean).join(' ')
  let next = prefix ? `${prefix} ${base}` : base
  if (document.title !== next) document.title = next
  applied = next
}

export function setTitlePart(key: 'count' | 'state', value: string) {
  if (typeof document === 'undefined') return
  if ((parts.get(key) ?? '') === value && document.title === applied) return
  parts.set(key, value)
  render()
}

export function clearTitlePart(key: 'count' | 'state') {
  setTitlePart(key, '')
}

export function replaceInTitle(from: string, to: string) {
  if (typeof document === 'undefined') return
  if (!base || document.title !== applied) base = document.title
  base = base.replace(from, to)
  render()
}
