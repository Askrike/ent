export function guardUnsavedChanges(unsaved: () => boolean, question: string, signal: AbortSignal) {
  if (typeof window === 'undefined') return
  window.addEventListener(
    'beforeunload',
    (event) => {
      if (!unsaved()) return
      event.preventDefault()
      event.returnValue = ''
    },
    { signal },
  )
  window.navigation?.addEventListener(
    'navigate',
    (event) => {
      if (!event.cancelable || !event.userInitiated || event.hashChange || event.downloadRequest !== null || event.navigationType === 'reload') return
      if (new URL(event.destination.url).pathname === location.pathname || !unsaved()) return
      if (window.confirm(question)) return
      event.preventDefault()
      event.stopImmediatePropagation()
    },
    { capture: true, signal },
  )
}
