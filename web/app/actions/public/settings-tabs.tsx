import type { Handle } from 'remix/component'

import { Icon, type IconName } from './icons.tsx'

export type SettingsTab = 'general' | 'logins' | 'apps' | 'workers' | 'users' | 'everyone'

const settingsTabs: { key: SettingsTab; href: string; label: string; icon: IconName; admin?: boolean }[] = [
  { key: 'general', href: '/settings', label: 'General', icon: 'settings' },
  { key: 'logins', href: '/settings/logins', label: 'Logins', icon: 'key' },
  { key: 'apps', href: '/settings/apps', label: 'Apps', icon: 'plug' },
  { key: 'workers', href: '/workers', label: 'Workers', icon: 'server', admin: true },
  { key: 'users', href: '/users', label: 'Users', icon: 'users', admin: true },
  { key: 'everyone', href: '/everyone', label: 'Everyone else', icon: 'eye', admin: true },
]

export function SettingsTabs(handle: Handle<{ current: SettingsTab; admin?: boolean }>) {
  return () => (
    <nav class="tabs" aria-label="Settings pages">
      {settingsTabs.filter((tab) => !tab.admin || handle.props.admin !== false).map((tab) => (
        <a key={tab.key} class="tab" href={tab.href} aria-current={tab.key === handle.props.current ? 'page' : undefined} data-rmx-prefetch="intent">
          <Icon name={tab.icon} size={15} />
          {tab.label}
        </a>
      ))}
    </nav>
  )
}
