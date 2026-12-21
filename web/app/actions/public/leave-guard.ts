const answeredLeaveMs = 30_000

export function guardUnsavedChanges(unsaved: () => boolean, question: string, signal: AbortSignal) {
  if (typeof window === 'undefined') return
  let unloadAskedAt = 0
  let leaveConfirmedAt = 0
  let answeredRecently = (at: number) => at > 0 && performance.now() - at < answeredLeaveMs
  let forgetAnswers = () => {
    unloadAskedAt = 0
    leaveConfirmedAt = 0
  }
  window.addEventListener('pointerdown', forgetAnswers, { capture: true, signal })
  window.addEventListener('keydown', forgetAnswers, { capture: true, signal })
  window.addEventListener(
    'beforeunload',
    (event) => {
      if (!unsaved() || answeredRecently(leaveConfirmedAt)) return
      unloadAskedAt = performance.now()
      event.preventDefault()
      event.returnValue = ''
    },
    { signal },
  )
  window.navigation?.addEventListener(
    'navigate',
    (event) => {
      if (!event.cancelable || event.hashChange || event.downloadRequest || event.navigationType === 'reload') return
      if (new URL(event.destination.url).pathname === location.pathname || !unsaved()) return
      if (answeredRecently(unloadAskedAt)) {
        unloadAskedAt = 0
        return
      }
      if (window.confirm(question)) {
        leaveConfirmedAt = performance.now()
        return
      }
      event.preventDefault()
      event.stopImmediatePropagation()
    },
    { capture: true, signal },
  )
}
