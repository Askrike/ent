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

export function commandModifierLabel() {
  return applePlatform() ? '⌘' : 'Ctrl+'
}

export function altLabel() {
  return applePlatform() ? '⌥' : 'Alt+'
}

export function matchesCommandShortcut(event: KeyboardEvent, shortcut: Shortcut) {
  let command = applePlatform() ? event.metaKey && !event.ctrlKey : event.ctrlKey && !event.metaKey
  return command && !event.altKey && !event.shiftKey && event.code === shortcut.code
}

export const sessionSwitcherShortcut: Shortcut = { key: 'K', code: 'KeyK' }

export const quickSwitchShortcut: Shortcut = { key: 'J', code: 'KeyJ' }
export const quickSwitchUpShortcut: Shortcut = { key: 'K', code: 'KeyK' }
export const quickSearchShortcut: Shortcut = { key: '/', code: 'Slash' }

export const newSessionShortcut: Shortcut = { key: 'C', code: 'KeyC' }

export function usesTouchKeyboard() {
  return typeof matchMedia === 'function' && matchMedia('(pointer: coarse)').matches
}
