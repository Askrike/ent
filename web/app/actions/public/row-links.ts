const interactiveSelector = 'a, button, input, select, textarea, label, summary, [role="button"], [contenteditable]'

export function rowLinkFor(target: Element | null): HTMLAnchorElement | null {
  if (!target || target.closest(interactiveSelector)) return null
  return target.closest('tr.clickable-row')?.querySelector<HTMLAnchorElement>('a.row-link') ?? null
}

export function installRowLinks() {
  document.addEventListener('click', (event) => {
    if (event.defaultPrevented || event.button !== 0) return
    let link = rowLinkFor(event.target instanceof Element ? event.target : null)
    if (!link || window.getSelection()?.toString()) return
    event.preventDefault()
    if (event.metaKey || event.ctrlKey || event.shiftKey) window.open(link.href, '_blank', 'noopener')
    else link.click()
  })
}
