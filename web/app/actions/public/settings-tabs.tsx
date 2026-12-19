import { ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { Icon, type IconName } from './icons.tsx'
import { pageHref, pagesAt } from './page-format.ts'
import { SettingsSearch } from './settings-search.tsx'
import type { PageRef } from './types.ts'
import { revealSelectedTab } from './ui.tsx'

export type SettingsTab = 'general' | 'passwords' | 'apps'

const settingsTabs: { key: SettingsTab; href: string; label: string; icon: IconName; admin?: boolean }[] = [
  { key: 'general', href: '/settings', label: 'General', icon: 'settings' },
  { key: 'passwords', href: '/settings/passwords', label: 'Password manager', icon: 'key' },
  { key: 'apps', href: '/settings/apps', label: 'Apps', icon: 'plug' },
]

export function SettingsTabs(handle: Handle<{ current: SettingsTab | string; admin?: boolean; pages?: PageRef[] }>) {
  let nav: HTMLElement | null = null
  handle.queueTask(() => revealSelectedTab(nav))
  return () => {
    let tabs = [
      ...settingsTabs.filter((tab) => !tab.admin || handle.props.admin !== false),
      ...pagesAt(handle.props.pages, 'settings').map((page) => ({ key: pageHref(page), href: pageHref(page), label: page.title, icon: 'fileText' as IconName })),
    ]
    return [
      <nav class="tabs" aria-label="Settings pages" mix={ref((node) => (nav = node))}>
        {tabs.map((tab) => (
          <a key={tab.key} class="tab" href={tab.href} aria-current={tab.key === handle.props.current ? 'page' : undefined} data-rmx-prefetch="intent">
            <Icon name={tab.icon} size={15} />
            {tab.label}
          </a>
        ))}
      </nav>,
      <SettingsSearch current={handle.props.current} pages={handle.props.pages} />,
    ]
  }
}
