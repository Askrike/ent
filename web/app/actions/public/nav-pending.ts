function mainNav() {
  return document.querySelector<HTMLElement>('.sidebar .nav')
}

function clearPendingNavLink() {
  let nav = mainNav()
  if (!nav) return
  nav.removeAttribute('data-pending')
  nav.querySelector('.nav-link[data-pending]')?.removeAttribute('data-pending')
}

function markPendingNavLink(destination: string) {
  clearPendingNavLink()
  let nav = mainNav()
  if (!nav) return
  let url = new URL(destination)
  if (url.origin !== location.origin || url.search || url.hash) return
  let link = Array.from(nav.querySelectorAll<HTMLAnchorElement>('a.nav-link')).find((candidate) => candidate.getAttribute('href') === url.pathname)
  if (!link || link.getAttribute('aria-current') === 'page') return
  link.setAttribute('data-pending', '')
  nav.setAttribute('data-pending', '')
}

export function installPendingNavLinks() {
  let navigation = window.navigation
  if (!navigation) return
  navigation.addEventListener('navigate', (event) => {
    if (event.navigationType === 'reload' || event.hashChange || event.downloadRequest !== null) clearPendingNavLink()
    else markPendingNavLink(event.destination.url)
  })
  navigation.addEventListener('navigatesuccess', clearPendingNavLink)
  navigation.addEventListener('navigateerror', clearPendingNavLink)
  window.addEventListener('pageshow', clearPendingNavLink)
}
