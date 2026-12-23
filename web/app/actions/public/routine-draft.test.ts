import assert from 'node:assert/strict'
import { describe, it } from 'node:test'

import { advancedSummary, cronProblem, customTime, draftFromRoutine, draftTriggers, emptyDraft, githubProblem, intervalProblem, pastOnceProblem, setEachRun } from './routine-draft.ts'
import { describeGitHub } from './routine-format.ts'
import type { Routine } from './types.ts'

describe('cronProblem', () => {
  it('accepts ordinary schedules', () => {
    for (let cron of ['0 9 * * 1-5', '*/15 * * * *', '30 6 1,15 * *', '0 0 * 12 0', '5 */2 * * *']) assert.equal(cronProblem(cron), null, cron)
  })
  it('names the field that is out of range', () => {
    assert.equal(cronProblem('61 25 * * *'), 'Minute must be 0–59 in a cron schedule, not 61.')
    assert.equal(cronProblem('0 24 * * *'), 'Hour must be 0–23 in a cron schedule, not 24.')
    assert.equal(cronProblem('0 9 0 * *'), 'Day of month must be 1–31 in a cron schedule, not 0.')
    assert.equal(cronProblem('0 9 * 13 *'), 'Month must be 1–12 in a cron schedule, not 13.')
  })
  it('refuses a day that none of its months has', () => {
    assert.equal(cronProblem('0 9 31 2 *'), 'No month in this schedule has day 31, so it would never run.')
    assert.equal(cronProblem('0 9 30,31 2 *'), 'No month in this schedule has day 30, so it would never run.')
    assert.equal(cronProblem('0 9 31 4,6,9,11 *'), 'No month in this schedule has day 31, so it would never run.')
    for (let cron of ['0 9 29 2 *', '0 9 31 1-12 *', '0 9 31 2 1', '0 9 31 */2 *', '0 9 L 2 *']) assert.equal(cronProblem(cron), null, cron)
  })
  it('refuses schedules more often than every five minutes', () => {
    assert.equal(cronProblem('* * * * *'), 'Runs must be at least 5 minutes apart.')
    assert.equal(cronProblem('*/2 * * * *'), 'Runs must be at least 5 minutes apart.')
  })
  it('wants five fields', () => {
    assert.equal(cronProblem('hello'), 'A custom schedule needs five cron fields, like 0 9 * * 1-5.')
  })
})

describe('intervalProblem', () => {
  it('accepts intervals of five minutes or more', () => {
    for (let every of ['5m', '30m', '2h', '1d', '1h30m']) assert.equal(intervalProblem(every), null, every)
  })
  it('refuses zero, too short and unreadable intervals', () => {
    assert.equal(intervalProblem('0m'), 'Runs must be at least 5 minutes apart.')
    assert.equal(intervalProblem('1m'), 'Runs must be at least 5 minutes apart.')
    assert.equal(intervalProblem('1s'), 'Write the interval like 30m, 2h or 1d.')
  })
})

describe('customTime', () => {
  it('shows no clock for an impossible time', () => {
    assert.equal(customTime('61 25 * * *'), null)
  })
})

describe('GitHub triggers', () => {
  it('sends the repository as owner/name with events in order and the branch only when it applies', () => {
    let draft = { ...emptyDraft(0, 'UTC'), repeat: 'github' as const, githubRepo: 'https://github.com/acme/web.git', githubEvents: ['tag' as const, 'push' as const], githubBranch: ' main ' }
    assert.deepEqual(draftTriggers(draft, 'UTC'), [{ kind: 'github', repo: 'acme/web', events: ['push', 'tag'], branch: 'main' }])
    assert.deepEqual(draftTriggers({ ...draft, githubEvents: ['tag'] }, 'UTC'), [{ kind: 'github', repo: 'acme/web', events: ['tag'] }])
  })
  it('keeps the trigger id when a saved routine is edited', () => {
    let routine = { name: 'ci', prompt: 'p', action: 'start', status: 'active', policy: {}, triggers: [{ id: 'tr1', kind: 'github', repo: 'acme/web', events: ['pull_request'], branch: 'main', enabled: true }] } as unknown as Routine
    let draft = draftFromRoutine(routine, 'UTC')
    assert.equal(draft.repeat, 'github')
    assert.deepEqual(draftTriggers(draft, 'UTC'), [{ id: 'tr1', kind: 'github', repo: 'acme/web', events: ['pull_request'], branch: 'main' }])
  })
  it('explains what is missing', () => {
    assert.equal(githubProblem('acme', ['push']), 'Write the repository as owner/name, like acme/web.')
    assert.equal(githubProblem('acme/web', []), 'Pick at least one GitHub event.')
    assert.equal(githubProblem('acme/web', ['push']), null)
  })
  it('describes them like the server does', () => {
    assert.equal(describeGitHub('acme/web', ['push', 'pull_request', 'tag'], 'main'), 'On a push to main, a pull request into main or a new tag in acme/web')
    assert.equal(describeGitHub('acme/web', ['push'], ''), 'On a push in acme/web')
  })
})

describe('pastOnceProblem', () => {
  let now = Date.parse('2026-12-18T02:00:00Z')

  it('rejects a one-time run at a passed wall time in the zone', () => {
    let draft = { ...emptyDraft(now, 'Europe/Stockholm'), repeat: 'once' as const, onceAt: '2026-12-18T02:59' }
    assert.match(pastOnceProblem(draft, 'Europe/Stockholm', now) ?? '', /already passed/)
  })

  it('accepts a one-time run later in the zone', () => {
    let draft = { ...emptyDraft(now, 'Europe/Stockholm'), repeat: 'once' as const, onceAt: '2026-12-18T03:01' }
    assert.equal(pastOnceProblem(draft, 'Europe/Stockholm', now), null)
  })

  it('ignores schedules that are not one-time', () => {
    let draft = { ...emptyDraft(now, 'Europe/Stockholm'), repeat: 'daily' as const, onceAt: '2020-01-01T00:00' }
    assert.equal(pastOnceProblem(draft, 'Europe/Stockholm', now), null)
  })
})

describe('setEachRun', () => {
  it('gives back the overlap policy it changed when the user only looked at messaging a session', () => {
    let draft = emptyDraft(Date.parse('2026-12-23T01:00:00Z'), 'Europe/Stockholm')
    draft.placeSandbox = 'web'
    let before = advancedSummary(draft, 'Europe/Stockholm')
    setEachRun(draft, 'message')
    assert.equal(draft.policy.overlap, 'queue')
    setEachRun(draft, 'session')
    assert.equal(draft.policy.overlap, 'skip')
    assert.equal(advancedSummary(draft, 'Europe/Stockholm'), before)
  })
  it('keeps an overlap the user chose while messaging a session', () => {
    let draft = emptyDraft(Date.parse('2026-12-23T01:00:00Z'), 'Europe/Stockholm')
    setEachRun(draft, 'message')
    draft.policy.overlap = 'parallel'
    setEachRun(draft, 'fork')
    assert.equal(draft.policy.overlap, 'parallel')
  })
})
