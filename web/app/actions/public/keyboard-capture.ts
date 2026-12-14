interface Closest {
  closest(selector: string): unknown
}

interface CaptureRoot {
  activeElement: unknown
  addEventListener(type: string, listener: (event: Event) => void, options: AddEventListenerOptions): void
}

export function insideKeyboardCapture(node: unknown) {
  return typeof (node as Closest | null)?.closest === 'function' && Boolean((node as Closest).closest('[data-keyboard-capture]'))
}

export function trackKeyboardCapture(signal: AbortSignal, root: CaptureRoot = document) {
  let held = false
  let follow = (event: Event) => {
    held = insideKeyboardCapture(event.target)
  }
  root.addEventListener('pointerdown', follow, { capture: true, signal })
  root.addEventListener('focusin', follow, { capture: true, signal })
  return () => held || insideKeyboardCapture(root.activeElement)
}
