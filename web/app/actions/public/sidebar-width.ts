export const sidebarWidthCookie = 'bat_sidebar_width'
export const defaultSidebarWidth = 228
export const minSidebarWidth = 180
export const maxSidebarWidth = 480

export function clampSidebarWidth(width: number) {
  return Math.round(Math.min(Math.max(width, minSidebarWidth), maxSidebarWidth))
}

export function sidebarWidthFromCookies(cookieHeader: string | null) {
  let match = cookieHeader?.match(new RegExp(`(?:^|;\\s*)${sidebarWidthCookie}=(\\d+)`))
  return match ? clampSidebarWidth(Number(match[1])) : defaultSidebarWidth
}

export function saveSidebarWidth(width: number) {
  let maxAge = width === defaultSidebarWidth ? 0 : 60 * 60 * 24 * 365
  document.cookie = `${sidebarWidthCookie}=${width}; path=/; max-age=${maxAge}; samesite=lax`
}
