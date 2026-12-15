const quietTraversal = { quietTraversal: true }

let pendingQuietBacks = 0
let quietPopActive = false
let afterQuietBacks: (() => void)[] = []

function settleQuietBack() {
  pendingQuietBacks = Math.max(0, pendingQuietBacks - 1)
  quietPopActive = true
  setTimeout(() => {
    quietPopActive = false
    if (pendingQuietBacks > 0) return
    let waiting = afterQuietBacks
    afterQuietBacks = []
    for (let run of waiting) run()
  })
}

export function installQuietTraversals() {
  window.navigation?.addEventListener(
    'navigate',
    (event) => {
      if (event.info === quietTraversal) event.stopImmediatePropagation()
    },
    { capture: true },
  )
  window.addEventListener(
    'popstate',
    () => {
      if (pendingQuietBacks > 0) settleQuietBack()
    },
    { capture: true },
  )
}

export function quietBack() {
  pendingQuietBacks++
  if (window.navigation?.canGoBack) window.navigation.back({ info: quietTraversal })
  else history.back()
}

export function isQuietPop() {
  return quietPopActive || pendingQuietBacks > 0
}

export function whenQuietBacksSettle(run: () => void) {
  if (pendingQuietBacks === 0) run()
  else afterQuietBacks.push(run)
}
