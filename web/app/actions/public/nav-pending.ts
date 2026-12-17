function mainNav() {
  return document.querySelector<HTMLElement>('.sidebar .nav')
}

function clearPendingNavLink() {
  let nav = mainNav()
  if (!nav) return
  nav.removeAttribute('data-pending')
  for (let pending of nav.querySelectorAll('[data-pending]')) pending.removeAttribute('data-pending')
}

function pendingTarget(link: HTMLAnchorElement) {
  let more = link.closest('.nav-more')
  return more ? more.querySelector<HTMLElement>(':scope > summary') : link
}

function markPendingNavLink(destination: string) {
  clearPendingNavLink()
  let nav = mainNav()
  if (!nav) return
  let url = new URL(destination)
  if (url.origin !== location.origin || url.search || url.hash) return
  let links = Array.from(nav.querySelectorAll<HTMLAnchorElement>('a.nav-link, a.nav-more-link')).filter((candidate) => candidate.getAttribute('href') === url.pathname)
  if (links.length === 0 || links.some((link) => link.getAttribute('aria-current') === 'page')) return
  for (let link of links) pendingTarget(link)?.setAttribute('data-pending', '')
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
