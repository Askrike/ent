import type { Terminal } from '@xterm/xterm'

const tapSlop = 10
const tapDuration = 600
const longPressDelay = 550
const momentumFriction = 0.94
const momentumStop = 0.03
const tmuxLinesPerWheel = 5

export interface TouchActions {
  linkAt(clientX: number, clientY: number): string | null
  openLink(url: string): void
  fontSize(): number
  setFontSize(size: number): void
  longPress(): void
}

type Gesture =
  | { kind: 'idle' }
  | { kind: 'pending'; x: number; y: number; at: number }
  | { kind: 'scroll'; lastY: number; lastAt: number; velocity: number; x: number }
  | { kind: 'pinch'; distance: number; fontSize: number }
  | { kind: 'held' }
  | { kind: 'ignored' }

function distanceBetween(touches: TouchList) {
  let [a, b] = [touches[0]!, touches[1]!]
  return Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY)
}

export function attachTouch(terminal: Terminal, container: HTMLElement, actions: TouchActions) {
  let gesture: Gesture = { kind: 'idle' }
  let pressTimer = 0
  let momentumFrame = 0
  let carried = 0

  function screen() {
    return terminal.element?.querySelector<HTMLElement>('.xterm-screen') ?? null
  }

  function rowHeight() {
    let element = screen()
    return element ? element.getBoundingClientRect().height / terminal.rows : 16
  }

  function linesPerStep() {
    return terminal.modes.mouseTrackingMode === 'none' ? 1 : tmuxLinesPerWheel
  }

  function wheel(direction: number, x: number, y: number) {
    screen()?.dispatchEvent(new WheelEvent('wheel', { deltaY: direction, deltaMode: WheelEvent.DOM_DELTA_LINE, clientX: x, clientY: y, bubbles: true, cancelable: true }))
  }

  function scrollBy(pixels: number, x: number, y: number) {
    carried += pixels
    let step = rowHeight() * linesPerStep()
    while (Math.abs(carried) >= step) {
      let direction = carried > 0 ? -1 : 1
      wheel(direction, x, y)
      carried += direction * step
    }
  }

  function stopMomentum() {
    cancelAnimationFrame(momentumFrame)
    momentumFrame = 0
  }

  function glide(velocity: number, x: number, y: number) {
    let last = performance.now()
    let frame = (now: number) => {
      let elapsed = now - last
      last = now
      scrollBy(velocity * elapsed, x, y)
      velocity *= Math.pow(momentumFriction, elapsed / 16)
      momentumFrame = Math.abs(velocity) > momentumStop ? requestAnimationFrame(frame) : 0
    }
    momentumFrame = requestAnimationFrame(frame)
  }

  function clearPress() {
    clearTimeout(pressTimer)
    pressTimer = 0
  }

  function claim(event: TouchEvent) {
    if (event.cancelable) event.preventDefault()
    event.stopPropagation()
  }

  let onStart = (event: TouchEvent) => {
    stopMomentum()
    clearPress()
    if (event.touches.length === 2) {
      gesture = { kind: 'pinch', distance: distanceBetween(event.touches), fontSize: actions.fontSize() }
      claim(event)
      return
    }
    let touch = event.touches[0]
    if (event.touches.length !== 1 || !touch) {
      gesture = { kind: 'ignored' }
      return
    }
    carried = 0
    gesture = { kind: 'pending', x: touch.clientX, y: touch.clientY, at: event.timeStamp }
    pressTimer = window.setTimeout(() => {
      if (gesture.kind !== 'pending') return
      gesture = { kind: 'held' }
      navigator.vibrate?.(12)
      actions.longPress()
    }, longPressDelay)
  }

  let onMove = (event: TouchEvent) => {
    if (gesture.kind === 'pinch') {
      if (event.touches.length === 2) actions.setFontSize(gesture.fontSize * (distanceBetween(event.touches) / gesture.distance))
      claim(event)
      return
    }
    let touch = event.touches[0]
    if (!touch) return
    if (gesture.kind === 'pending') {
      let dx = touch.clientX - gesture.x
      let dy = touch.clientY - gesture.y
      if (Math.hypot(dx, dy) <= tapSlop) return
      clearPress()
      gesture = Math.abs(dy) >= Math.abs(dx) ? { kind: 'scroll', lastY: gesture.y, lastAt: event.timeStamp, velocity: 0, x: touch.clientX } : { kind: 'ignored' }
    }
    if (gesture.kind === 'held') {
      claim(event)
      return
    }
    if (gesture.kind !== 'scroll') return
    claim(event)
    let dy = touch.clientY - gesture.lastY
    let elapsed = Math.max(1, event.timeStamp - gesture.lastAt)
    gesture.velocity = 0.7 * (dy / elapsed) + 0.3 * gesture.velocity
    gesture.lastY = touch.clientY
    gesture.lastAt = event.timeStamp
    gesture.x = touch.clientX
    scrollBy(dy, touch.clientX, touch.clientY)
  }

  let onEnd = (event: TouchEvent) => {
    clearPress()
    let ended = gesture
    if (ended.kind === 'pinch') {
      if (event.touches.length === 0) gesture = { kind: 'idle' }
      claim(event)
      return
    }
    if (event.touches.length > 0) return
    gesture = { kind: 'idle' }
    if (ended.kind === 'held') {
      claim(event)
      return
    }
    if (ended.kind === 'scroll') {
      claim(event)
      if (event.timeStamp - ended.lastAt < 80 && Math.abs(ended.velocity) > 0.2) glide(ended.velocity, ended.x, ended.lastY)
      return
    }
    let touch = event.changedTouches[0]
    if (ended.kind !== 'pending' || !touch || event.timeStamp - ended.at > tapDuration) return
    if (terminal.hasSelection()) return
    let url = actions.linkAt(touch.clientX, touch.clientY)
    if (!url) return
    claim(event)
    actions.openLink(url)
  }

  let onCancel = () => {
    clearPress()
    gesture = { kind: 'idle' }
  }

  container.addEventListener('touchstart', onStart, { capture: true, passive: false })
  container.addEventListener('touchmove', onMove, { capture: true, passive: false })
  container.addEventListener('touchend', onEnd, { capture: true, passive: false })
  container.addEventListener('touchcancel', onCancel, { capture: true })
  return () => {
    stopMomentum()
    clearPress()
    container.removeEventListener('touchstart', onStart, { capture: true })
    container.removeEventListener('touchmove', onMove, { capture: true })
    container.removeEventListener('touchend', onEnd, { capture: true })
    container.removeEventListener('touchcancel', onCancel, { capture: true })
  }
}
