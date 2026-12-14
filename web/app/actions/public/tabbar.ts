const shortLandscape = '(orientation: landscape) and (max-height: 500px) and (max-width: 860px)'
const scrollSlack = 8

export function hideTabbarOnScroll(signal: AbortSignal) {
  let root = document.documentElement
  let query = window.matchMedia(shortLandscape)
  let lastY = window.scrollY
  let setHidden = (hidden: boolean) => root.toggleAttribute('data-tabbar-hidden', hidden)
  let menuOpen = () => document.querySelector('.nav-more[open]') !== null
  let onScroll = () => {
    let y = Math.max(0, window.scrollY)
    let delta = y - lastY
    if (Math.abs(delta) < scrollSlack) return
    lastY = y
    setHidden(query.matches && delta > 0 && y > scrollSlack && !menuOpen())
  }
  let onQueryChange = () => {
    lastY = window.scrollY
    if (!query.matches) setHidden(false)
  }
  window.addEventListener('scroll', onScroll, { passive: true, signal })
  query.addEventListener('change', onQueryChange, { signal })
  signal.addEventListener('abort', () => setHidden(false))
}
