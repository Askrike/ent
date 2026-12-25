import { carryToastsToNextPage } from './toast.ts'

const quietTraversal = { quietTraversal: true }

let pendingQuietBacks = 0
let quietPopActive = false
let afterQuietBacks: (() => void)[] = []
let leavingDocument = false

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

function landedOnClosedDialogEntry(state: unknown) {
  return typeof (state as { dialog?: unknown } | null)?.dialog === 'string' && !document.querySelector('dialog[open]')
}

export function installQuietTraversals() {
  window.navigation?.addEventListener(
    'navigate',
    (event) => {
      if (event.info === quietTraversal) event.stopImmediatePropagation()
    },
    { capture: true },
  )
  window.addEventListener('pageshow', (event) => {
    if (event.persisted && leavingDocument) {
      location.reload()
      return
    }
    leavingDocument = false
  })
  window.addEventListener(
    'popstate',
    (event) => {
      if (pendingQuietBacks > 0) settleQuietBack()
      else if (landedOnClosedDialogEntry(event.state)) quietBack()
    },
    { capture: true },
  )
}

export function leaveDocument(href: string) {
  leavingDocument = true
  carryToastsToNextPage()
  location.assign(href)
}

export function quietBack() {
  if (leavingDocument) return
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
