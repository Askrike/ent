export function guardUnsavedChanges(unsaved: () => boolean, question: string, signal: AbortSignal) {
  if (typeof window === 'undefined') return
  let answered = false
  let rememberAnswerForThisNavigation = () => {
    answered = true
    setTimeout(() => {
      answered = false
    }, 0)
  }
  window.addEventListener(
    'beforeunload',
    (event) => {
      if (answered || !unsaved()) return
      event.preventDefault()
      event.returnValue = ''
      rememberAnswerForThisNavigation()
    },
    { signal },
  )
  window.navigation?.addEventListener(
    'navigate',
    (event) => {
      if (answered || !event.cancelable || event.hashChange || event.downloadRequest !== null || event.navigationType === 'reload') return
      if (new URL(event.destination.url).pathname === location.pathname || !unsaved()) return
      if (window.confirm(question)) {
        rememberAnswerForThisNavigation()
        return
      }
      event.preventDefault()
      event.stopImmediatePropagation()
    },
    { capture: true, signal },
  )
}
