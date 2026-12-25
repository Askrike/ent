import { carryToastsToNextPage } from './toast.ts'

const quietTraversal = { quietTraversal: true }

let pendingQuietTraversals = 0
let quietPopActive = false
let lastTraversalWentForward = false
let afterQuietBacks: (() => void)[] = []
let leavingDocument = false

function settleQuietBack() {
  pendingQuietTraversals = Math.max(0, pendingQuietTraversals - 1)
  quietPopActive = true
  setTimeout(() => {
    quietPopActive = false
    if (pendingQuietTraversals > 0) return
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
      if (event.navigationType === 'traverse') lastTraversalWentForward = event.destination.index > (window.navigation?.currentEntry?.index ?? -1)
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
      if (pendingQuietTraversals > 0) settleQuietBack()
      else if (landedOnClosedDialogEntry(event.state)) stepPastClosedDialogEntry(lastTraversalWentForward)
    },
    { capture: true },
  )
  if (arrivedByTraversal() && landedOnClosedDialogEntry(history.state)) stepPastClosedDialogEntry(false)
}

function arrivedByTraversal() {
  let type = window.navigation?.activation?.navigationType
  return type === 'traverse' || type === 'reload'
}

function stepPastClosedDialogEntry(forward: boolean) {
  if (forward && window.navigation?.canGoForward) quietForward()
  else quietBack()
}

function quietForward() {
  pendingQuietTraversals++
  window.navigation?.forward({ info: quietTraversal })
}

export function leaveDocument(href: string) {
  leavingDocument = true
  carryToastsToNextPage()
  location.assign(href)
}

export function quietBack() {
  if (leavingDocument) return
  pendingQuietTraversals++
  if (window.navigation?.canGoBack) window.navigation.back({ info: quietTraversal })
  else history.back()
}

export function isQuietPop() {
  return quietPopActive || pendingQuietTraversals > 0
}

export function whenQuietBacksSettle(run: () => void) {
  if (pendingQuietTraversals === 0) run()
  else afterQuietBacks.push(run)
}
