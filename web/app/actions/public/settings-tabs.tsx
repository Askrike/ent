import type { Handle } from 'remix/component'

import { Icon, type IconName } from './icons.tsx'

export type SettingsTab = 'general' | 'workers' | 'users'

const settingsTabs: { key: SettingsTab; href: string; label: string; icon: IconName }[] = [
  { key: 'general', href: '/settings', label: 'General', icon: 'settings' },
  { key: 'workers', href: '/workers', label: 'Workers', icon: 'server' },
  { key: 'users', href: '/users', label: 'Users', icon: 'users' },
]

export function SettingsTabs(handle: Handle<{ current: SettingsTab }>) {
  return () => (
    <nav class="tabs" aria-label="Settings pages">
      {settingsTabs.map((tab) => (
        <a key={tab.key} class="tab" href={tab.href} aria-current={tab.key === handle.props.current ? 'page' : undefined} data-rmx-prefetch="intent">
          <Icon name={tab.icon} size={15} />
          {tab.label}
        </a>
      ))}
    </nav>
  )
}
