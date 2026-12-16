export type DesktopKey = 'backspace' | 'enter' | 'tab' | 'escape'

export const desktopKeysyms: Record<DesktopKey, number> = { backspace: 0xff08, enter: 0xff0d, tab: 0xff09, escape: 0xff1b }

export function keysymFor(char: string) {
  let code = char.codePointAt(0) ?? 0
  if (char === '\n') return desktopKeysyms.enter
  if (code >= 0x20 && code <= 0xff) return code
  return 0x01000000 + code
}

export const modifierKeysyms = { control: 0xffe3, shift: 0xffe1, superLeft: 0xffeb }

export function isPasteShortcut(event: { key: string; ctrlKey: boolean; metaKey: boolean; altKey: boolean }) {
  return event.key.toLowerCase() === 'v' && (event.ctrlKey || event.metaKey) && !event.altKey
}

type ShortcutEvent = { key: string; code: string; ctrlKey: boolean; metaKey: boolean; altKey: boolean }

export function isCopyShortcut(event: ShortcutEvent) {
  let key = event.key.toLowerCase()
  return (key === 'c' || key === 'x') && (event.ctrlKey || event.metaKey) && !event.altKey
}

// Linux apps in the desktop copy, cut, undo and select with Ctrl, which a Mac keyboard puts
// on Cmd: Cmd plus a letter or digit is sent to the desktop as Ctrl plus that key.
export function isMacCommandShortcut(event: ShortcutEvent, mac: boolean) {
  return mac && event.metaKey && !event.ctrlKey && !event.altKey && /^(Key[A-Z]|Digit\d)$/.test(event.code)
}
