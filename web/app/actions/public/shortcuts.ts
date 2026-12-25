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

function editsText(target: EventTarget | null) {
  if (target instanceof HTMLTextAreaElement) return true
  if (target instanceof HTMLInputElement) return ['text', 'search', 'email', 'url', 'tel', 'password', 'number'].includes(target.type)
  return target instanceof HTMLElement && target.isContentEditable
}

export function optionWritesInto(target: EventTarget | null) {
  return applePlatform() && editsText(target)
}

export function optionKeyWrites(key: string, code: string) {
  if (key === 'Dead') return true
  if (!/^[^\p{Cc}\p{Cf}\s]$/u.test(key) || /^[a-z0-9]$/i.test(key)) return false
  let quickSwitchKey = [quickSwitchShortcut, quickSwitchUpShortcut, quickSearchShortcut].some((shortcut) => shortcut.code === code)
  return !(quickSwitchKey && /^\p{S}$/u.test(key))
}

export function optionTypesCharacter(event: KeyboardEvent) {
  return event.altKey && optionWritesInto(event.target) && optionKeyWrites(event.key, event.code)
}

export function matchesAltShortcut(event: KeyboardEvent, shortcut: Shortcut) {
  return event.altKey && !event.ctrlKey && !event.metaKey && !event.shiftKey && event.code === shortcut.code && !optionTypesCharacter(event)
}

export function composingText(event: KeyboardEvent) {
  return event.isComposing || event.keyCode === 229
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
