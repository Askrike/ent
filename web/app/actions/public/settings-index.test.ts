import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { generalSections, matchSettings, settingsIndex, textMatches } from './settings-index.ts'
import type { PageRef } from './types.ts'

const billing = { extension: 'billing', id: 'billing', title: 'Billing', place: 'settings' } as PageRef

function firstId(query: string, pages?: PageRef[]) {
  return matchSettings(settingsIndex(pages), query)[0]?.id
}

describe('settings index', () => {
  it('lists every General section with its anchor', () => {
    let general = settingsIndex().filter((entry) => entry.tab === 'general')
    assert.equal(general.length, generalSections.length)
    assert.equal(general.find((entry) => entry.id === 'notifications')?.href, '/settings#notifications')
  })

  it('finds notifications by name and by the words people use', () => {
    for (let query of ['notif', '  NOTIF ', 'push', 'turn off', 'alerts']) {
      assert.equal(firstId(query), 'notifications', query)
    }
  })

  it('finds settings by other names', () => {
    assert.equal(firstId('api key'), 'tokens')
    assert.equal(firstId('env'), 'env')
    assert.equal(firstId('secrets'), 'env')
    assert.equal(firstId('saved logins'), 'passwords')
    assert.equal(firstId('mcp'), 'apps')
    assert.equal(firstId('sign out everywhere'), 'tokens')
    assert.equal(firstId('sign out'), 'account')
    assert.equal(firstId('routine'), 'timezone')
    assert.equal(firstId('webhook'), 'github')
  })

  it('includes pages that extensions add to Settings', () => {
    let match = matchSettings(settingsIndex([billing]), 'billing')[0]
    assert.equal(match?.href, '/settings/x/billing/billing')
    assert.equal(match?.tab, 'page')
  })

  it('finds extension pages by the keywords their extension gives them', () => {
    let withKeywords = { ...billing, keywords: ['plan', 'credit', 'invoices'] }
    assert.equal(firstId('credit', [withKeywords]), '/settings/x/billing/billing')
    assert.equal(firstId('invoice', [withKeywords]), '/settings/x/billing/billing')
    assert.equal(firstId('credit', [billing]), undefined)
  })

  it('puts a label match before a keyword match', () => {
    let ids = matchSettings(settingsIndex(), 'git').map((entry) => entry.id)
    assert.equal(ids[0], 'git')
  })

  it('lists settings for the word settings, after any real match', () => {
    assert.equal(firstId('sett'), 'account')
    assert.equal(firstId('Settings'), 'account')
    assert.equal(matchSettings(settingsIndex(), 'settings').length, settingsIndex().length)
    assert.deepEqual(matchSettings(settingsIndex(), 'se').map((entry) => entry.id).includes('account'), false)
  })

  it('matches only from the start of a word', () => {
    assert.deepEqual(matchSettings(settingsIndex(), ''), [])
    assert.deepEqual(matchSettings(settingsIndex(), '   '), [])
    assert.deepEqual(matchSettings(settingsIndex(), 'zzz'), [])
    assert.deepEqual(matchSettings(settingsIndex(), 'ification'), [])
  })

  it('matches a card by the words in it', () => {
    let card = 'Session search  When a session search has no exact match, Haiku reads your session titles'
    assert.equal(textMatches(card, 'haiku'), true)
    assert.equal(textMatches(card, '  exact   MATCH '), true)
    assert.equal(textMatches(card, 'aiku'), false)
    assert.equal(textMatches(card, ''), false)
  })
})
