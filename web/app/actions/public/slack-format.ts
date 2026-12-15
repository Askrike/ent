import type { Origin, Sandbox, SlackAppRequest, SlackInstallation, SlackLink, SlackStatus } from './types.ts'

export const slackSettingsPath = '/settings/apps'

export type SlackOutcome = 'installed' | 'linked'

export type SlackStage = 'create' | 'install' | 'ready'

export const slackConfigTokenUrl = 'https://api.slack.com/apps'

export function slackStage(status: SlackStatus): SlackStage {
  if (!status.configured) return 'create'
  if (status.installations.length === 0) return 'install'
  return 'ready'
}

export function slackCardShown(status: SlackStatus) {
  return status.admin || status.configured
}

export function slackOAuthHref(base: string, outcome: SlackOutcome, team?: string) {
  let params = new URLSearchParams({ return: `${slackSettingsPath}?slack=${outcome}` })
  if (team) params.set('team', team)
  return `${base}${base.includes('?') ? '&' : '?'}${params}`
}

export function slackPopupHref(base: string, team?: string) {
  if (!team) return base
  return `${base}${base.includes('?') ? '&' : '?'}${new URLSearchParams({ team })}`
}

export function slackOutcome(search: string): SlackOutcome | null {
  let value = new URLSearchParams(search).get('slack')
  return value === 'installed' || value === 'linked' ? value : null
}

export function withoutSlackOutcome(href: string) {
  let url = new URL(href)
  url.searchParams.delete('slack')
  return `${url.pathname}${url.search}${url.hash}`
}

export function slackAppBody(form: FormData, byHand: boolean): SlackAppRequest {
  let field = (name: string) => String(form.get(name) ?? '').trim()
  let body: SlackAppRequest = byHand
    ? { appId: field('appId'), clientId: field('clientId'), clientSecret: field('clientSecret'), signingSecret: field('signingSecret') }
    : { configToken: field('configToken') }
  let botName = field('botName').replace(/^@+/, '')
  if (botName) body.botName = botName
  return body
}

export function slackLinkPath(link: Pick<SlackLink, 'teamId' | 'slackUserId'>) {
  return `/api/v1/slack/links/${encodeURIComponent(link.teamId)}/${encodeURIComponent(link.slackUserId)}`
}

export function slackLinkKey(link: Pick<SlackLink, 'teamId' | 'slackUserId'>) {
  return `${link.teamId}:${link.slackUserId}`
}

export function slackInstallationPath(installation: Pick<SlackInstallation, 'teamId'>, admin: boolean) {
  return `/api/v1/${admin ? 'admin/' : ''}slack/installations/${encodeURIComponent(installation.teamId)}`
}

export function slackWorkspaceUrl(installation: Pick<SlackInstallation, 'teamDomain'>) {
  return installation.teamDomain ? `https://${installation.teamDomain}.slack.com` : null
}

export function unlinkedWorkspaces(status: SlackStatus) {
  let linked = new Set(status.links.map((link) => link.teamId))
  return status.installations.filter((installation) => !linked.has(installation.teamId))
}

export function workspaceName(status: SlackStatus, teamId: string, fallback?: string) {
  return status.installations.find((installation) => installation.teamId === teamId)?.teamName || fallback || teamId
}

export function isInstalled(status: SlackStatus, teamId: string) {
  return status.installations.some((installation) => installation.teamId === teamId)
}

export function defaultSandboxChoices(sandboxes: Pick<Sandbox, 'name'>[], current?: string) {
  let names = [...new Set(sandboxes.map((sandbox) => sandbox.name))].sort((a, b) => a.localeCompare(b))
  if (current && !names.includes(current)) names.unshift(current)
  return names
}

export function slackMatches(query: string) {
  let needle = query.trim().toLowerCase()
  return !needle || 'slack'.includes(needle) || needle.includes('slack')
}

export function slackOriginHref(origin: Origin | undefined) {
  if (origin?.kind !== 'slack' || !origin.id) return null
  let [team, channel] = origin.id.split(':')
  if (!team || !channel) return null
  return `https://slack.com/app_redirect?${new URLSearchParams({ team, channel })}`
}

export function slackOriginLabel(origin: Origin) {
  return origin.name || 'Slack'
}
