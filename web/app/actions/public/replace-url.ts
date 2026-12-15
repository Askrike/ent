export function stateForUrl(previous: unknown, href: string): unknown {
  if (previous === null || typeof previous !== 'object' || !('$rmx' in previous)) return previous
  return { ...previous, src: href }
}

export function replaceUrl(url: string) {
  let previous = typeof navigation === 'undefined' ? undefined : navigation.currentEntry?.getState()
  history.replaceState(history.state, '', url)
  if (typeof navigation === 'undefined' || previous === undefined) return
  navigation.updateCurrentEntry({ state: stateForUrl(previous, location.href) })
}
