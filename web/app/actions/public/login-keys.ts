import type { ScreenRect } from './types.ts'

export const specialKeys: Record<string, number> = {
  Backspace: 0xff08,
  Tab: 0xff09,
  Enter: 0xff0d,
  Escape: 0xff1b,
  Delete: 0xffff,
  ArrowLeft: 0xff51,
  ArrowUp: 0xff52,
  ArrowRight: 0xff53,
  ArrowDown: 0xff54,
}

export function keysymFor(character: string) {
  let codepoint = character.codePointAt(0) ?? 0
  if (character === '\n') return specialKeys.Enter
  return codepoint < 0x100 ? codepoint : 0x01000000 | codepoint
}

export function windowScale(rect: ScreenRect, available: number) {
  if (available <= 0) return 1
  return Math.min(1, available / rect.width)
}
