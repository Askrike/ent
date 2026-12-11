export interface Shortcut {
  key: string
  code: string
}

export function applePlatform() {
  let platform = typeof navigator === 'undefined' ? '' : navigator.platform
  return /Mac|iPhone|iPad/.test(platform)
}

export function altShortcutLabel(shortcut: Shortcut) {
  return applePlatform() ? `⌥${shortcut.key}` : `Alt+${shortcut.key}`
}

export function matchesAltShortcut(event: KeyboardEvent, shortcut: Shortcut) {
  return event.altKey && !event.ctrlKey && !event.metaKey && !event.shiftKey && event.code === shortcut.code
}

export const newSessionShortcut: Shortcut = { key: 'C', code: 'KeyC' }
