import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { auditDetails, chartMax, filtersSearch, formatBytes, formatHours, githubAge, parseUserFilters, userAgentLabel, usersApiPath } from './admin-format.ts'

describe('user filters', () => {
  it('reads filters from the page URL and ignores what it does not know', () => {
    let filters = parseUserFilters(new URLSearchParams('q=%20octo%20&status=suspended&sort=hours&page=3&seen=bogus&signedUp=7d'))
    assert.deepEqual(filters, { q: 'octo', status: 'suspended', signedUp: '7d', seen: '', sort: 'hours', order: 'desc', page: 3 })
    assert.equal(parseUserFilters(new URLSearchParams('status=banned&page=-2')).status, '')
    assert.equal(parseUserFilters(new URLSearchParams('page=-2')).page, 1)
    assert.equal(parseUserFilters(new URLSearchParams('sort=login')).order, 'asc')
  })

  it('writes only what differs from the defaults back into the URL', () => {
    assert.equal(filtersSearch(parseUserFilters(new URLSearchParams())), '')
    assert.equal(filtersSearch(parseUserFilters(new URLSearchParams('sort=login&order=asc&page=2'))), '?sort=login&page=2')
  })

  it('turns filters into a paged API query', () => {
    let path = usersApiPath(parseUserFilters(new URLSearchParams('q=a&status=active&seen=idle30d&signedUp=30d&page=2')))
    let params = new URL(path, 'https://x').searchParams
    assert.equal(params.get('offset'), '50')
    assert.equal(params.get('limit'), '50')
    assert.equal(params.get('seen_before'), '30d')
    assert.equal(params.get('created_after'), '30d')
    assert.equal(params.get('status'), 'active')
    assert.equal(params.get('seen_after'), null)
  })
})

describe('admin formatting', () => {
  it('formats bytes, hours and chart ceilings', () => {
    assert.equal(formatBytes(512), '512 B')
    assert.equal(formatBytes(5 * 1024 ** 3), '5.0 GB')
    assert.equal(formatBytes(56 * 1024 ** 3), '56 GB')
    assert.equal(formatHours(0), '0 h')
    assert.equal(formatHours(0.01), '<0.1 h')
    assert.equal(formatHours(3.25), '3.3 h')
    assert.equal(chartMax([0, 0]), 1)
    assert.equal(chartMax([3, 7]), 10)
    assert.equal(chartMax([130]), 200)
  })

  it('says how long someone has been on GitHub and marks young accounts', () => {
    let now = Date.parse('2026-12-14T00:00:00Z')
    assert.deepEqual(githubAge('2026-12-10T00:00:00Z', now), { text: 'On GitHub for 4 days', young: true })
    assert.equal(githubAge('2016-01-01T00:00:00Z', now)?.text, 'On GitHub for 10 years')
    assert.equal(githubAge(undefined, now), null)
  })

  it('names devices from user agents', () => {
    assert.equal(userAgentLabel('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36'), 'Chrome on macOS')
    assert.equal(userAgentLabel('Go-http-client/2.0'), 'ent CLI')
    assert.equal(userAgentLabel(''), 'Unknown device')
  })

  it('shows audit details in one line', () => {
    assert.equal(auditDetails({ reason: 'spam', to: { cpus: 4, memoryMB: 8192 } }), 'reason: spam · to: cpus 4, memoryMB 8192')
  })
})
