export function announcedTitle(title: string) {
  return title.replace(/^\(\d+\)\s*/, '')
}

function createRegion() {
  let region = document.createElement('div')
  region.className = 'sr-only'
  region.setAttribute('role', 'status')
  region.setAttribute('aria-live', 'polite')
  region.setAttribute('aria-atomic', 'true')
  region.dataset.routeAnnouncer = ''
  document.body.append(region)
  return region
}

export function installRouteAnnouncer() {
  let navigation = window.navigation
  if (!navigation) return
  let region = createRegion()
  let path = location.pathname
  let frame = 0
  navigation.addEventListener('navigatesuccess', () => {
    if (location.pathname === path) return
    path = location.pathname
    cancelAnimationFrame(frame)
    frame = requestAnimationFrame(() => {
      if (!region.isConnected) region = createRegion()
      region.textContent = announcedTitle(document.title)
    })
  })
}
