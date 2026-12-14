const textEntrySelector = [
  'textarea',
  '[contenteditable=""]',
  '[contenteditable="true"]',
  'input:not([type="checkbox"], [type="radio"], [type="range"], [type="color"], [type="file"], [type="button"], [type="submit"], [type="reset"], [type="image"], [type="hidden"])',
].join(',')

function editingText() {
  let active = document.activeElement
  return active instanceof HTMLElement && active.matches(textEntrySelector) && !active.matches(':disabled, [readonly]')
}

function viewportShrunk() {
  let viewport = window.visualViewport
  if (!viewport) return true
  let landscape = screen.orientation ? screen.orientation.type.startsWith('landscape') : screen.width > screen.height
  let screenHeight = landscape ? Math.min(screen.width, screen.height) : Math.max(screen.width, screen.height)
  return viewport.height < screenHeight * 0.75
}

export function trackSoftKeyboard(signal: AbortSignal) {
  if (!window.matchMedia('(pointer: coarse)').matches) return
  let root = document.documentElement
  let frame = 0
  let sync = () => {
    cancelAnimationFrame(frame)
    frame = requestAnimationFrame(() => root.toggleAttribute('data-keyboard', editingText() && viewportShrunk()))
  }
  document.addEventListener('focusin', sync, { signal })
  document.addEventListener('focusout', sync, { signal })
  window.visualViewport?.addEventListener('resize', sync, { signal })
  screen.orientation?.addEventListener('change', sync, { signal })
  signal.addEventListener('abort', () => {
    cancelAnimationFrame(frame)
    root.removeAttribute('data-keyboard')
  })
  sync()
}
