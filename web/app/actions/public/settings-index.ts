import type { IconName } from './icons.tsx'
import { pageHref, pagesAt } from './page-format.ts'
import type { PageRef } from './types.ts'

export type SettingTab = 'general' | 'passwords' | 'apps' | 'page'

export type SettingEntry = { id: string; label: string; tab: SettingTab; href: string; icon: IconName; keywords: string[] }

export const generalSections: { id: string; label: string; icon: IconName; keywords: string[] }[] = [
  { id: 'account', label: 'Account', icon: 'user', keywords: ['profile', 'sign out', 'log out', 'username'] },
  { id: 'github', label: 'GitHub', icon: 'github', keywords: ['repositories', 'repos', 'clone', 'organization', 'github app', 'pull requests', 'webhook'] },
  { id: 'claude', label: 'Claude Code', icon: 'asterisk', keywords: ['claude accounts', 'subscription', 'usage limits', 'switch accounts', 'anthropic', 'login'] },
  { id: 'timezone', label: 'Time zone', icon: 'clock', keywords: ['timezone', 'clock', 'region', 'schedule times', 'routines'] },
  { id: 'notifications', label: 'Notifications', icon: 'bell', keywords: ['push', 'alerts', 'browser notifications', 'turn off', 'mute', 'desktop notifications'] },
  { id: 'session-model', label: 'Session model', icon: 'sparkles', keywords: ['default model', 'opus', 'sonnet', 'haiku', 'model'] },
  { id: 'auto-stop', label: 'Auto-stop', icon: 'stop', keywords: ['idle', 'sleep', 'shut down', 'cost', 'stop sandboxes'] },
  { id: 'sandbox-access', label: 'ent in sandboxes', icon: 'sandbox', keywords: ['ent cli', 'fan out', 'sandbox tokens', 'skills'] },
  { id: 'ai-search', label: 'Session search', icon: 'search', keywords: ['claude search', 'search sessions', 'ai search'] },
  { id: 'git', label: 'Git identity', icon: 'branch', keywords: ['commit author', 'name', 'email', 'git config'] },
  { id: 'env', label: 'Environment', icon: 'braces', keywords: ['env', 'environment variables', 'variables', 'secrets', 'keys'] },
  { id: 'tokens', label: 'API tokens', icon: 'key', keywords: ['api key', 'access token', 'revoke', 'cli', 'scripts', 'sign out everywhere', 'log out everywhere'] },
]

const otherTabs: SettingEntry[] = [
  { id: 'passwords', label: 'Password manager', tab: 'passwords', href: '/settings/passwords', icon: 'key', keywords: ['passwords', 'saved logins', 'logins', 'credentials', 'sign in to websites'] },
  { id: 'apps', label: 'Apps', tab: 'apps', href: '/settings/apps', icon: 'plug', keywords: ['connected apps', 'integrations', 'mcp', 'slack', 'connectors'] },
]

export function settingsIndex(pages?: PageRef[]): SettingEntry[] {
  return [
    ...generalSections.map((section) => ({ ...section, tab: 'general' as const, href: `/settings#${section.id}` })),
    ...otherTabs,
    ...pagesAt(pages, 'settings').map((page) => ({ id: pageHref(page), label: page.title, tab: 'page' as const, href: pageHref(page), icon: 'fileText' as IconName, keywords: page.keywords ?? [] })),
  ]
}

export function normalizeQuery(query: string) {
  return query.trim().toLowerCase().replace(/\s+/g, ' ')
}

function startsAWord(text: string, query: string) {
  let haystack = text.toLowerCase()
  return haystack.startsWith(query) || haystack.includes(` ${query}`) || haystack.includes(`-${query}`)
}

export function textMatches(text: string, query: string) {
  let wanted = normalizeQuery(query)
  if (!wanted) return false
  return startsAWord(text.replace(/\s+/g, ' '), wanted)
}

const settingsWord = 'settings'

function rank(entry: SettingEntry, query: string) {
  let labelWords = entry.label.toLowerCase().split(/[\s-]+/)
  if (labelWords.includes(query) || entry.label.toLowerCase() === query) return 0
  if (startsAWord(entry.label, query)) return 1
  if (entry.keywords.some((keyword) => startsAWord(keyword, query))) return 2
  if (query.length >= 3 && settingsWord.startsWith(query)) return 3
  return -1
}

export function matchSettings(entries: SettingEntry[], query: string): SettingEntry[] {
  let wanted = normalizeQuery(query)
  if (!wanted) return []
  return entries
    .map((entry, order) => ({ entry, order, rank: rank(entry, wanted) }))
    .filter((match) => match.rank >= 0)
    .sort((a, b) => a.rank - b.rank || a.order - b.order)
    .map((match) => match.entry)
}
