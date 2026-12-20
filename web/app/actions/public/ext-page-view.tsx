import { clientEntry } from 'remix/component'
import type { Handle } from 'remix/component'

import { AdminTabs } from './admin-parts.tsx'
import { api, errorMessage } from './api.ts'
import { Icon } from './icons.tsx'
import { pageApiPath, pageHref, withoutQuery, withQuery } from './page-format.ts'
import { PageSections } from './page-sections.tsx'
import { replaceUrl } from './replace-url.ts'
import { SettingsTabs } from './settings-tabs.tsx'
import type { ExtensionPage, PageRef } from './types.ts'

export const ExtPageView = clientEntry(
  import.meta.url,
  function ExtPageView(
    handle: Handle<{ place: 'settings' | 'admin'; extension: string; id: string; title: string; page: ExtensionPage | null; error?: string; deferred?: boolean; pages: PageRef[]; admin: boolean; search: string }>,
  ) {
    let requested = ''
    let fetched: ExtensionPage | null = null
    let fetchError: string | undefined

    async function load(key: string) {
      let { place, extension, id, search } = handle.props
      let page: ExtensionPage | null = null
      let failed: string | undefined
      try {
        page = await api<ExtensionPage>(withQuery(pageApiPath({ extension, id, place }), search), { signal: handle.signal })
      } catch (caught) {
        if (handle.signal.aborted) return
        failed = errorMessage(caught)
      }
      if (requested !== key) return
      fetched = page
      fetchError = failed
      handle.update()
    }

    return () => {
      let { place, extension, id, title, deferred, pages, admin } = handle.props
      let key = `${place} ${extension} ${id} ${handle.props.search}`
      if (deferred && !handle.props.page && requested !== key) {
        requested = key
        fetched = null
        fetchError = undefined
        handle.queueTask(() => load(key))
      }
      let page = handle.props.page ?? (deferred && requested === key ? fetched : null)
      let error = handle.props.error ?? fetchError
      let loading = !page && !error && !!deferred
      let search = withoutQuery(handle.props.search, page?.clearQuery)
      let current = pageHref({ extension, id, place, path: pages.find((ref) => ref.extension === extension && ref.id === id && ref.place === place)?.path })
      if (search !== handle.props.search) {
        handle.queueTask(() => {
          if (location.search !== search) replaceUrl(location.pathname + search + location.hash)
        })
      }
      return (
        <div class={place === 'admin' ? 'page admin-page ext-page-view' : 'page ext-page-view'}>
          {place === 'admin' ? (
            <AdminTabs current={current} pages={pages} />
          ) : (
            <>
              <div class="page-header settings-header">
                <h1 class="page-title">Settings</h1>
              </div>
              <SettingsTabs current={current} admin={admin} pages={pages} />
            </>
          )}
          {page ? (
            <PageSections page={page} target={{ extension, id, place }} search={search} />
          ) : loading ? (
            <div class="ext-page">
              <section class="card" aria-busy="true" aria-label={`Loading ${title}`}>
                <div class="card-body stack-sm">
                  <span class="skeleton" style={{ height: '18px', width: '38%' }} />
                  <span class="skeleton" style={{ height: '14px', width: '72%' }} />
                  <span class="skeleton" style={{ height: '14px', width: '56%' }} />
                </div>
              </section>
            </div>
          ) : (
            <div class="ext-page">
              <div class="callout danger" role="alert">
                <Icon name="alert" />
                <span>
                  {error || `${title} is unavailable right now. Try again in a minute.`}{' '}
                  <a class="link" href={withQuery(current, search)}>
                    Reload
                  </a>
                </span>
              </div>
            </div>
          )}
        </div>
      )
    }
  },
)
