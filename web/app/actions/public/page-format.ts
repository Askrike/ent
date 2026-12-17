import type { PageAction, PagePlace, PageRef, PageSection, PageTone } from './types.ts'
import type { ToastTone } from './toast.ts'
import type { IconName } from './icons.tsx'

export interface PageTarget {
  extension: string
  id: string
  place: PagePlace
  subject?: string
}

export function pagesAt(pages: PageRef[] | undefined, place: PagePlace) {
  return (pages ?? []).filter((page) => page.place === place)
}

export function pageHref(page: Pick<PageRef, 'extension' | 'id' | 'place' | 'path'>) {
  if (page.path) return page.path
  if (page.place === 'public') return `/pages/${encodeURIComponent(page.id)}`
  let base = page.place === 'admin' ? '/admin/x' : '/settings/x'
  return `${base}/${encodeURIComponent(page.extension)}/${encodeURIComponent(page.id)}`
}

export function pageApiPath(target: PageTarget) {
  let tail = `pages/${encodeURIComponent(target.extension)}/${encodeURIComponent(target.id)}`
  if (target.place === 'public') return `/api/v1/public/pages/${encodeURIComponent(target.id)}`
  if (target.place === 'admin') return `/api/v1/admin/${tail}`
  if (target.place === 'admin-user') return `/api/v1/admin/users/${encodeURIComponent(target.subject ?? '')}/${tail}`
  return `/api/v1/${tail}`
}

export function pageActionPath(target: PageTarget, action: string) {
  return `${pageApiPath(target)}/actions/${encodeURIComponent(action)}`
}

export function withoutQuery(search: string, keys: string[] | undefined) {
  if (!keys?.length) return search
  let params = new URLSearchParams(search)
  for (let key of keys) params.delete(key)
  let rest = params.toString()
  return rest ? `?${rest}` : ''
}

export function withQuery(path: string, search: string) {
  let query = search.startsWith('?') ? search.slice(1) : search
  return query ? `${path}?${query}` : path
}

export function actionValues(action: PageAction, fields: Record<string, string>) {
  return { ...(action.values ?? {}), ...fields }
}

export function pendingActionKey(section: number, action: PageAction) {
  return `${section}:${action.id}:${JSON.stringify(action.values ?? {})}`
}

export function sameOriginPath(href: string, origin: string) {
  try {
    let url = new URL(href, origin)
    if (url.origin !== origin) return null
    return url.pathname + url.search + url.hash
  } catch {
    return null
  }
}

export function isNotice(section: PageSection) {
  return Boolean(
    section.tone &&
      section.text &&
      !section.stats?.length &&
      !section.table &&
      !section.choices?.length &&
      !section.fields?.length &&
      !section.actions?.length &&
      !section.footnote,
  )
}

export function toneClass(tone: PageTone | undefined) {
  if (tone === 'success') return 'success'
  if (tone === 'warning') return 'warn'
  if (tone === 'error') return 'danger'
  if (tone === 'info') return 'info'
  return ''
}

export function toneIcon(tone: PageTone | undefined): IconName {
  if (tone === 'success') return 'circleCheck'
  if (tone === 'warning' || tone === 'error') return 'alert'
  return 'info'
}

export function toastTone(tone: PageTone | undefined): ToastTone {
  if (tone === 'error') return 'error'
  if (tone === 'success' || !tone) return 'success'
  return 'info'
}

export function fieldKey(section: number, name: string) {
  return `${section}:${name}`
}

export function sectionFieldValues(section: PageSection, index: number, edited: Map<string, string>) {
  let out: Record<string, string> = {}
  for (let field of section.fields ?? []) out[field.name] = edited.get(fieldKey(index, field.name)) ?? field.value ?? ''
  return out
}
