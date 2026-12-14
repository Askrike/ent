const quietTraversal = { quietTraversal: true }

export function installQuietTraversals() {
  window.navigation?.addEventListener(
    'navigate',
    (event) => {
      if (event.info === quietTraversal) event.stopImmediatePropagation()
    },
    { capture: true },
  )
}

export function quietBack() {
  if (window.navigation?.canGoBack) window.navigation.back({ info: quietTraversal })
  else history.back()
}
