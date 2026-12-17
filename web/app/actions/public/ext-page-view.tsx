import { clientEntry } from 'remix/component'
import type { Handle } from 'remix/component'

import { AdminTabs } from './admin-parts.tsx'
import { Icon } from './icons.tsx'
import { pageHref, withQuery } from './page-format.ts'
import { PageSections } from './page-sections.tsx'
import { SettingsTabs } from './settings-tabs.tsx'
import type { ExtensionPage, PageRef } from './types.ts'

export const ExtPageView = clientEntry(
  import.meta.url,
  function ExtPageView(
    handle: Handle<{ place: 'settings' | 'admin'; extension: string; id: string; title: string; page: ExtensionPage | null; error?: string; pages: PageRef[]; admin: boolean; search: string }>,
  ) {
    return () => {
      let { place, extension, id, title, page, error, pages, admin, search } = handle.props
      let current = pageHref({ extension, id, place, path: pages.find((ref) => ref.extension === extension && ref.id === id && ref.place === place)?.path })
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
          ) : (
            <div class="callout danger" role="alert">
              <Icon name="alert" />
              <span>
                {error || `${title} is unavailable right now. Try again in a minute.`}{' '}
                <a class="link" href={withQuery(current, search)}>
                  Reload
                </a>
              </span>
            </div>
          )}
        </div>
      )
    }
  },
)
