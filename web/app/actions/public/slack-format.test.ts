import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import {
  defaultSandboxChoices,
  isInstalled,
  slackAppBody,
  slackLinkPath,
  slackMatches,
  slackOAuthHref,
  slackOriginHref,
  slackOriginLabel,
  slackOutcome,
  slackCardShown,
  slackInstallationPath,
  slackStage,
  slackWorkspaceUrl,
  unlinkedWorkspaces,
  withoutSlackOutcome,
  workspaceName,
} from './slack-format.ts'
import type { SlackInstallation, SlackStatus } from './types.ts'

function status(overrides: Partial<SlackStatus> = {}): SlackStatus {
  return {
    configured: true,
    botName: 'ent',
    installations: [],
    links: [],
    admin: false,
    eventsUrl: 'https://ent.example.com/hooks/slack/events',
    redirectUrl: 'https://ent.example.com/api/v1/slack/oauth/callback',
    ...overrides,
  }
}

const acme: SlackInstallation = { teamId: 'T1', teamName: 'Acme', teamDomain: 'acme', botUserId: 'U0', installedAt: '2026-12-01T00:00:00Z' }
const beta: SlackInstallation = { teamId: 'T2', teamName: 'Beta', botUserId: 'U9', installedAt: '2026-12-02T00:00:00Z' }

function form(fields: Record<string, string>) {
  let data = new FormData()
  for (let [name, value] of Object.entries(fields)) data.set(name, value)
  return data
}

describe('slackStage', () => {
  it('walks from creating the app to installing it to ready', () => {
    assert.equal(slackStage(status({ configured: false })), 'create')
    assert.equal(slackStage(status()), 'install')
    assert.equal(slackStage(status({ installations: [acme] })), 'ready')
  })
})

describe('slackCardShown', () => {
  it('shows Slack to members once an admin has created the app', () => {
    assert.equal(slackCardShown(status({ configured: false, admin: false })), false)
    assert.equal(slackCardShown(status({ admin: false })), true)
    assert.equal(slackCardShown(status({ installations: [acme], admin: false })), true)
    assert.equal(slackCardShown(status({ configured: false, admin: true })), true)
  })
})

describe('slackOAuthHref', () => {
  it('returns to the apps settings with the outcome and an optional workspace', () => {
    assert.equal(slackOAuthHref('https://ent.example.com/api/v1/slack/link', 'linked'), 'https://ent.example.com/api/v1/slack/link?return=%2Fsettings%2Fapps%3Fslack%3Dlinked')
    assert.equal(
      slackOAuthHref('https://ent.example.com/api/v1/slack/install', 'installed', 'T1'),
      'https://ent.example.com/api/v1/slack/install?return=%2Fsettings%2Fapps%3Fslack%3Dinstalled&team=T1',
    )
    assert.equal(slackOAuthHref('/api/v1/slack/link?x=1', 'linked'), '/api/v1/slack/link?x=1&return=%2Fsettings%2Fapps%3Fslack%3Dlinked')
  })
})

describe('slackOutcome', () => {
  it('reads only the known outcomes and strips them from the address', () => {
    assert.equal(slackOutcome('?slack=installed'), 'installed')
    assert.equal(slackOutcome('?slack=linked&x=1'), 'linked')
    assert.equal(slackOutcome('?slack=nope'), null)
    assert.equal(slackOutcome(''), null)
    assert.equal(withoutSlackOutcome('https://ent.example.com/settings/apps?slack=linked'), '/settings/apps')
    assert.equal(withoutSlackOutcome('https://ent.example.com/settings/apps?connect=a&slack=linked#slack'), '/settings/apps?connect=a#slack')
  })
})

describe('slackAppBody', () => {
  it('sends the configuration token with an optional bot name', () => {
    assert.deepEqual(slackAppBody(form({ configToken: ' xoxe-1 ', botName: '' }), false), { configToken: 'xoxe-1' })
    assert.deepEqual(slackAppBody(form({ configToken: 'xoxe-1', botName: ' @@helper ' }), false), { configToken: 'xoxe-1', botName: 'helper' })
  })

  it('sends the hand-made app credentials', () => {
    assert.deepEqual(slackAppBody(form({ appId: 'A1', clientId: ' 1.2 ', clientSecret: 's', signingSecret: 'g', configToken: 'ignored' }), true), {
      appId: 'A1',
      clientId: '1.2',
      clientSecret: 's',
      signingSecret: 'g',
    })
  })
})

describe('workspaces and links', () => {
  it('builds link paths and workspace addresses', () => {
    assert.equal(slackLinkPath({ teamId: 'T 1', slackUserId: 'U/2' }), '/api/v1/slack/links/T%201/U%2F2')
    assert.equal(slackWorkspaceUrl(acme), 'https://acme.slack.com')
    assert.equal(slackWorkspaceUrl(beta), null)
  })

  it('finds workspaces the member has not linked yet', () => {
    let current = status({ installations: [acme, beta], links: [{ teamId: 'T1', slackUserId: 'U5', linkedAt: '2026-12-03T00:00:00Z' }] })
    assert.deepEqual(
      unlinkedWorkspaces(current).map((installation) => installation.teamId),
      ['T2'],
    )
    assert.equal(isInstalled(current, 'T2'), true)
    assert.equal(isInstalled(current, 'T3'), false)
    assert.equal(workspaceName(current, 'T2'), 'Beta')
    assert.equal(workspaceName(current, 'T3', 'Gamma'), 'Gamma')
    assert.equal(workspaceName(current, 'T3'), 'T3')
  })

  it('lists sandboxes once in order and keeps a default that is gone', () => {
    assert.deepEqual(defaultSandboxChoices([{ name: 'web' }, { name: 'api' }, { name: 'web' }]), ['api', 'web'])
    assert.deepEqual(defaultSandboxChoices([{ name: 'web' }], 'old'), ['old', 'web'])
    assert.deepEqual(defaultSandboxChoices([{ name: 'web' }], 'web'), ['web'])
  })
})

describe('slackMatches', () => {
  it('shows the Slack card for an empty search or one about Slack', () => {
    assert.equal(slackMatches(''), true)
    assert.equal(slackMatches(' Sla'), true)
    assert.equal(slackMatches('slack bot'), true)
    assert.equal(slackMatches('github'), false)
  })
})

describe('slack origins', () => {
  it('links a Slack session to its channel', () => {
    assert.equal(slackOriginHref({ kind: 'slack', id: 'T1:C2:1700000000.000100', name: '#general' }), 'https://slack.com/app_redirect?team=T1&channel=C2')
    assert.equal(slackOriginHref({ kind: 'slack', id: 'T1' }), null)
    assert.equal(slackOriginHref({ kind: 'routine', id: 'T1:C2:1' }), null)
    assert.equal(slackOriginHref(undefined), null)
    assert.equal(slackOriginLabel({ kind: 'slack', name: '#general' }), '#general')
    assert.equal(slackOriginLabel({ kind: 'slack' }), 'Slack')
  })
})

describe('slackInstallationPath', () => {
  it('uses the admin route only for admins', () => {
    assert.equal(slackInstallationPath({ teamId: 'T 1' }, true), '/api/v1/admin/slack/installations/T%201')
    assert.equal(slackInstallationPath({ teamId: 'T1' }, false), '/api/v1/slack/installations/T1')
  })
})
