import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import {
  describeCron,
  describeTrigger,
  describeWhere,
  durationWords,
  formatWhen,
  fromLabel,
  githubWorkflow,
  messageStateText,
  parseDuration,
  parseRoutineId,
  parseToolInput,
  routineToolKind,
  sentBesideTerminal,
  suggestionPlace,
  suggestionWhen,
  upsertMessage,
  wallTimeInZone,
  zonedWallTimeToISO,
} from './routine-format.ts'
import type { Message } from './types.ts'

describe('describeCron', () => {
  it('names common schedules in words', () => {
    assert.equal(describeCron('0 9 * * 1-5'), 'Weekdays 09:00')
    assert.equal(describeCron('30 2 * * *'), 'Daily 02:30')
    assert.equal(describeCron('0 10 * * 0,6'), 'Weekends 10:00')
    assert.equal(describeCron('0 8 * * 1'), 'Mondays 08:00')
    assert.equal(describeCron('0 8 * * 1,3,5'), 'Mon, Wed, Fri 08:00')
    assert.equal(describeCron('0 9,17 * * *'), 'Daily 09:00, 17:00')
    assert.equal(describeCron('*/15 * * * *'), 'Every 15 min')
    assert.equal(describeCron('5 * * * *'), 'Hourly at :05')
    assert.equal(describeCron('0 6 1 * *'), 'Monthly on the 1st at 06:00')
  })

  it('treats 7 as Sunday', () => {
    assert.equal(describeCron('0 9 * * 7'), 'Sundays 09:00')
  })

  it('falls back to the expression', () => {
    assert.equal(describeCron('0 9 * 1 *'), 'Cron 0 9 * 1 *')
    assert.equal(describeCron('nonsense'), 'Cron nonsense')
  })
})

describe('durations', () => {
  it('parses Go style durations', () => {
    assert.equal(parseDuration('2h'), 7200)
    assert.equal(parseDuration('1h30m'), 5400)
    assert.equal(parseDuration('60m'), 3600)
    assert.equal(parseDuration('soon'), null)
  })

  it('reads them in words', () => {
    assert.equal(durationWords('60m'), '1 h')
    assert.equal(durationWords('15m'), '15 min')
    assert.equal(durationWords('48h'), '2 days')
    assert.equal(durationWords('90m'), '1h 30m')
  })
})

describe('formatWhen', () => {
  let now = Date.parse('2026-12-11T12:00:00Z')

  it('says today and tomorrow in the given zone', () => {
    assert.equal(formatWhen('2026-12-11T15:00:00Z', 'Europe/Stockholm', now), 'today 16:00')
    assert.equal(formatWhen('2026-12-12T08:00:00Z', 'Europe/Stockholm', now), 'tomorrow 09:00')
    assert.equal(formatWhen('2026-12-11T23:30:00Z', 'Europe/Stockholm', now), 'tomorrow 00:30')
    assert.equal(formatWhen('2026-12-11T23:30:00Z', 'UTC', now), 'today 23:30')
  })

  it('uses the weekday within a week and the date after that', () => {
    assert.equal(formatWhen('2026-12-14T08:00:00Z', 'UTC', now), 'Mon 08:00')
    assert.equal(formatWhen('2026-12-25T08:00:00Z', 'UTC', now), 'Dec 25, 08:00')
    assert.equal(formatWhen('2027-02-01T08:00:00Z', 'UTC', now), 'Feb 1, 2027, 08:00')
  })
})

describe('zoned wall times', () => {
  it('turns a wall time in a zone into an instant and back', () => {
    assert.equal(zonedWallTimeToISO('2026-12-11T16:00', 'Europe/Stockholm'), '2026-12-11T15:00:00.000Z')
    assert.equal(zonedWallTimeToISO('2026-07-01T16:00', 'Europe/Stockholm'), '2026-07-01T14:00:00.000Z')
    assert.equal(zonedWallTimeToISO('2026-12-11T09:30', 'America/New_York'), '2026-12-11T14:30:00.000Z')
    assert.equal(wallTimeInZone('2026-12-11T15:00:00Z', 'Europe/Stockholm'), '2026-12-11T16:00')
    assert.equal(zonedWallTimeToISO('tomorrow', 'UTC'), null)
  })
})

describe('describeTrigger and describeWhere', () => {
  let now = Date.parse('2026-12-11T12:00:00Z')

  it('prefers the server text', () => {
    assert.equal(describeTrigger({ kind: 'cron', cron: '0 9 * * 1-5', describe: 'Weekdays 09:00 CET' }, 'UTC', now), 'Weekdays 09:00 CET')
  })

  it('describes each kind', () => {
    assert.equal(describeTrigger({ kind: 'once', at: '2026-12-11T15:00:00Z' }, 'Europe/Stockholm', now), 'Once · today 16:00')
    assert.equal(describeTrigger({ kind: 'interval', every: '2h' }, 'UTC', now), 'Every 2 h')
    assert.equal(describeTrigger({ kind: 'webhook' }, 'UTC', now), 'Webhook')
  })

  it('describes the target', () => {
    assert.equal(describeWhere({ action: 'start', place: { kind: 'fork', sandbox: 'web' } }), 'new session in a fork of web')
    assert.equal(describeWhere({ action: 'start', place: { kind: 'template', template: 'web-stack' } }), 'new session from template web-stack')
    assert.equal(
      describeWhere({ action: 'message', session: { key: 'k', sandboxId: 's', sandboxName: 'salty', claudeId: 'c', title: 'Fix CI' } }),
      '“Fix CI” in salty',
    )
    assert.equal(describeWhere({ action: 'start', target: '→ this session' }), '→ this session')
  })
})

describe('routine tools in transcripts', () => {
  it('recognises the båt plugin tools only', () => {
    assert.equal(routineToolKind('mcp__bat__schedule'), 'schedule')
    assert.equal(routineToolKind('mcp__plugin_bat_bat__create_routine'), 'suggest')
    assert.equal(routineToolKind('mcp__other__schedule'), null)
    assert.equal(routineToolKind('mcp__bat__list_routines'), null)
    assert.equal(routineToolKind(undefined), null)
  })

  it('finds the routine id in the result text', () => {
    assert.equal(parseRoutineId('Scheduled routine rt_8f3k2 for 16:00 CET (15:00 UTC).'), 'rt_8f3k2')
    assert.equal(parseRoutineId('Suggested routine rt_ab-C_9; the user must add it.'), 'rt_ab-C_9')
    assert.equal(parseRoutineId('Could not schedule: at is in the past'), null)
  })

  it('reads tool input and describes suggestions', () => {
    let input = parseToolInput<{ prompt?: string }>('{"prompt":"check CI"}')
    assert.equal(input.prompt, 'check CI')
    assert.deepEqual(parseToolInput('not json'), {})
    assert.equal(suggestionWhen({ cron: '0 9 * * 1-5', timezone: 'Europe/Stockholm' }), 'Weekdays 09:00 Europe/Stockholm')
    assert.equal(suggestionWhen({ every: '2h' }), 'Every 2 h')
    assert.equal(suggestionPlace('new_session', 'salty'), 'fresh session in salty')
    assert.equal(suggestionPlace('fork', 'salty'), 'fork of salty')
    assert.equal(suggestionPlace('this_session', 'salty'), 'this session')
  })
})

function message(overrides: Partial<Message>): Message {
  return {
    id: 'm1',
    sessionKey: 'k',
    sandboxId: 's',
    claudeId: 'c',
    seq: 1,
    source: 'dashboard',
    kind: 'person',
    author: 'ana',
    text: 'hi',
    mode: 'queue',
    status: 'pending',
    createdAt: '2026-12-11T12:00:00Z',
    ...overrides,
  }
}

describe('mailbox helpers', () => {
  it('keeps messages ordered by sequence when they change', () => {
    let list = [message({ id: 'a', seq: 1 }), message({ id: 'b', seq: 3 })]
    list = upsertMessage(list, message({ id: 'c', seq: 2 }))
    assert.deepEqual(
      list.map((item) => item.id),
      ['a', 'c', 'b'],
    )
    list = upsertMessage(list, message({ id: 'a', seq: 1, status: 'delivered' }))
    assert.equal(list[0].status, 'delivered')
  })

  it('explains why a message waits', () => {
    assert.equal(messageStateText(message({ stateDetail: 'Claude is working' })), 'Claude is working')
    assert.equal(messageStateText(message({})), 'Waits for the current turn')
    assert.equal(messageStateText(message({ status: 'failed', error: 'sandbox is gone' })), 'Failed: sandbox is gone')
    assert.equal(messageStateText(message({ status: 'expired' })), 'Expired')
  })

  it('marks a person’s channel message as sent beside the terminal', () => {
    assert.equal(sentBesideTerminal({ route: 'channel', kind: 'person' }), true)
    assert.equal(sentBesideTerminal({ route: 'channel', kind: 'routine' }), false)
    assert.equal(sentBesideTerminal({ route: 'paste', kind: 'person' }), false)
  })

  it('labels where a transcript message came from', () => {
    assert.equal(fromLabel({ kind: 'routine', routine: 'check-ci' }), 'from routine · check-ci')
    assert.equal(fromLabel({ kind: 'person', sender: 'ana' }), 'from ana')
    assert.equal(fromLabel({ kind: 'slack', sender: 'Ana' }), 'from Slack · Ana')
    assert.equal(fromLabel(undefined), null)
  })
})

describe('githubWorkflow', () => {
  it('fires with an idempotency key and polls the run', () => {
    let workflow = githubWorkflow('https://bat.example.com/', 'qa')
    assert.match(workflow, /Idempotency-Key: \$\{\{ github\.run_id \}\}/)
    assert.match(workflow, /https:\/\/bat\.example\.com\/api\/v1\/runs\/\$\{\{ steps\.fire\.outputs\.run \}\}/)
    assert.match(workflow, /secrets\.BAT_ROUTINE_URL/)
  })
})
