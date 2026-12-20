import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import {
  capMatters,
  foldSkippedRuns,
  createdDirectly,
  deliveryProblem,
  heldByTerminalDraft,
  describeCron,
  describeEvery,
  describeTrigger,
  describeWhen,
  routineLabel,
  titleFromPrompt,
  describeWhere,
  durationWords,
  formatWhen,
  fromLabel,
  githubWorkflow,
  parseDuration,
  parseRoutineId,
  parseToolInput,
  routineToolKind,
  scheduledInstant,
  scheduledInstantFromResult,
  suggestionPlace,
  suggestionWhen,
  upsertMessage,
  waitingMessages,
  wallTimeInZone,
  zonedWallTimeToISO,
} from './routine-format.ts'
import type { Message } from './types.ts'

describe('describeCron', () => {
  it('names common schedules in words', () => {
    assert.equal(describeCron('0 9 * * 1-5'), 'Every weekday at 09:00')
    assert.equal(describeCron('30 2 * * *'), 'Every day at 02:30')
    assert.equal(describeCron('0 10 * * 0,6'), 'Every weekend day at 10:00')
    assert.equal(describeCron('0 8 * * 1'), 'Every Monday at 08:00')
    assert.equal(describeCron('0 8 * * 1,3,5'), 'Every Mon, Wed and Fri at 08:00')
    assert.equal(describeCron('0 9,17 * * *'), 'Every day at 09:00 and 17:00')
    assert.equal(describeCron('*/15 * * * *'), 'Every 15 minutes')
    assert.equal(describeCron('5 * * * *'), 'Every hour at :05')
    assert.equal(describeCron('5 */2 * * *'), 'Every 2 hours at :05')
    assert.equal(describeCron('0 6 1 * *'), 'Every month on the 1st at 06:00')
    assert.equal(describeCron('0 6 1,15 * *'), 'Every month on the 1st and 15th at 06:00')
    assert.equal(describeCron('0 6 1-7 * *'), 'Every month on the 1st–7th at 06:00')
  })

  it('words months and date ranges', () => {
    assert.equal(describeCron('15 11 1-24 12 *'), 'Every day at 11:15, Dec 1–24')
    assert.equal(describeCron('0 9 * 12 *'), 'Every day at 09:00 in December')
    assert.equal(describeCron('0 9 1 1,7 *'), 'Every month on the 1st at 09:00 in Jan and Jul')
    assert.equal(describeCron('0 9 25 dec *'), 'Every year on Dec 25 at 09:00')
    assert.equal(describeCron('0 9 * 6-8 1-5'), 'Every weekday at 09:00 in Jun–Aug')
  })

  it('treats 7 as Sunday', () => {
    assert.equal(describeCron('0 9 * * 7'), 'Every Sunday at 09:00')
  })

  it('falls back to the expression only when there are no words for it', () => {
    assert.equal(describeCron('0 9 */2 * *'), 'Custom schedule (cron 0 9 */2 * *)')
    assert.equal(describeCron('nonsense'), 'Custom schedule (cron nonsense)')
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
    assert.equal(durationWords('60m'), '1h')
    assert.equal(durationWords('15m'), '15m')
    assert.equal(durationWords('48h'), '2 days')
    assert.equal(durationWords('90m'), '1h 30m')
    assert.equal(describeEvery('2h'), 'Every 2 hours')
    assert.equal(describeEvery('1h'), 'Every hour')
    assert.equal(describeEvery('30m'), 'Every 30 minutes')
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

  it('describes each kind in words', () => {
    assert.equal(describeTrigger({ kind: 'once', at: '2026-12-11T15:00:00Z' }, 'Europe/Stockholm', now), 'Once, today 16:00')
    assert.equal(describeTrigger({ kind: 'interval', every: '2h' }, 'UTC', now), 'Every 2 hours')
    assert.equal(describeTrigger({ kind: 'webhook' }, 'UTC', now), 'When its link is called')
    assert.equal(describeTrigger({ kind: 'cron', cron: '0 9 * * 1-5', describe: 'cron 0 9 * * 1-5 UTC' }, 'UTC', now), 'Every weekday at 09:00')
  })

  it('names the zone only when the routine has its own', () => {
    let routine = { timezone: 'Europe/Stockholm', triggers: [{ id: 't', kind: 'cron' as const, cron: '0 9 * * 1-5', enabled: true }] }
    assert.equal(describeWhen(routine, 'Europe/Stockholm', now), 'Every weekday at 09:00')
    assert.equal(describeWhen(routine, 'UTC', now), 'Every weekday at 09:00 (GMT+1)')
    assert.equal(describeWhen({ timezone: 'UTC', triggers: [] }, 'UTC', now), 'Only when run by hand')
  })

  it('describes the target', () => {
    assert.equal(describeWhere({ action: 'start', place: { kind: 'sandbox', sandbox: 'sb_1' }, placeName: 'web' }), 'in web')
    assert.equal(describeWhere({ action: 'start', place: { kind: 'fork', sandbox: 'web' } }), 'in a fresh copy of web')
    assert.equal(describeWhere({ action: 'start', place: { kind: 'template', template: 'web-stack' } }), 'in a new sandbox from web-stack')
    assert.equal(
      describeWhere({ action: 'message', session: { key: 'k', sandboxId: 's', sandboxName: 'salty', claudeId: 'c', title: 'Fix CI' } }),
      'messages “Fix CI” in salty',
    )
  })
})

describe('routine names', () => {
  it('prefers the title, then a reminder line, then the slug in words', () => {
    assert.equal(routineLabel({ title: 'Check CI on main', name: 'check-ci-on-main', prompt: 'x', action: 'start', triggers: [] }), 'Check CI on main')
    assert.equal(routineLabel({ name: 'djulkalendern-daily', prompt: 'x', action: 'start', triggers: [] }), 'Djulkalendern daily')
    assert.equal(
      routineLabel({ name: 'merge-412-at-1600', prompt: 'Merge PR #412 if its checks are green, otherwise tell me which failed.', action: 'message', reminder: true, triggers: [] }),
      'Reminder: Merge PR #412 if its checks are green, otherwise…',
    )
    assert.equal(routineLabel({ name: 'standup', prompt: 'Reminder: standup in ten minutes', action: 'message', reminder: true, triggers: [] }), 'Reminder: standup in ten minutes')
  })

  it('makes a name from the prompt', () => {
    assert.equal(titleFromPrompt('check CI on main. If anything is red, tell me.'), 'Check CI on main')
    assert.equal(titleFromPrompt(''), '')
    assert.equal(titleFromPrompt('Reply with only the word ok, then call report_run with pass.'), 'Reply with only the word ok')
    assert.equal(titleFromPrompt('Run the tests, fix them'), 'Run the tests, fix them')
    assert.equal(titleFromPrompt('Go, and then check every single open pull request in the repository'), 'Go, and then check every single open…')
  })
})

describe('runs per day', () => {
  it('shows a daily cap only when the schedule could exceed it', () => {
    let policy = { overlap: 'skip' as const, catchup: 'once' as const, maxRunsPerDay: 48, timeout: '60m', pauseAfterFailures: 3 }
    assert.equal(capMatters(policy, [{ kind: 'cron', cron: '0 9 * * 1-5' }]), false)
    assert.equal(capMatters(policy, [{ kind: 'cron', cron: '*/15 * * * *' }]), true)
    assert.equal(capMatters(policy, [{ kind: 'interval', every: '30m' }]), false)
    assert.equal(capMatters(policy, [{ kind: 'webhook' }]), true)
  })
})

describe('routine tools in transcripts', () => {
  it('recognises the ent plugin tools only', () => {
    assert.equal(routineToolKind('mcp__ent__schedule'), 'schedule')
    assert.equal(routineToolKind('mcp__plugin_ent_ent__create_routine'), 'suggest')
    assert.equal(routineToolKind('mcp__plugin_ent_ent__schedule'), 'schedule')
    assert.equal(routineToolKind('mcp__ent__create_routine'), 'suggest')
    assert.equal(routineToolKind('mcp__other__schedule'), null)
    assert.equal(routineToolKind('mcp__ent__list_routines'), null)
    assert.equal(routineToolKind(undefined), null)
  })

  it('finds the routine id in the result text', () => {
    assert.equal(parseRoutineId('Scheduled routine rt_8f3k2 for 16:00 CET (15:00 UTC).'), 'rt_8f3k2')
    assert.equal(parseRoutineId('Suggested routine rt_ab-C_9; the user must add it.'), 'rt_ab-C_9')
    assert.equal(parseRoutineId('Scheduled reminder (routine rt_8f3k2) for 16:00 CET.'), 'rt_8f3k2')
    assert.equal(parseRoutineId('Could not schedule: at is in the past'), null)
    assert.equal(createdDirectly('Created routine rt_ab (Check CI): every weekday.'), true)
    assert.equal(createdDirectly('Suggested routine rt_ab (Check CI): every weekday.'), false)
  })

  it('reads tool input and describes suggestions', () => {
    let input = parseToolInput<{ prompt?: string }>('{"prompt":"check CI"}')
    assert.equal(input.prompt, 'check CI')
    assert.deepEqual(parseToolInput('not json'), {})
    assert.equal(suggestionWhen({ cron: '0 9 * * 1-5', timezone: 'UTC' }), 'Every weekday at 09:00 (UTC)')
    assert.equal(suggestionWhen({ every: '2h' }), 'Every 2 hours')
    assert.equal(suggestionPlace('new_session', 'salty'), 'in salty')
    assert.equal(suggestionPlace('fork', 'salty'), 'in a fresh copy of salty')
    assert.equal(suggestionPlace('this_session', 'salty'), 'in this session')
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

  it('lists waiting messages in the order Claude gets them', () => {
    let list = [
      message({ id: 'a', seq: 1 }),
      message({ id: 'b', seq: 2 }),
      message({ id: 'done', seq: 3, status: 'delivered' }),
      message({ id: 'now', seq: 4, mode: 'interrupt' }),
      message({ id: 'going', seq: 5, status: 'delivering' }),
    ]
    assert.deepEqual(
      waitingMessages(list).map((item) => item.id),
      ['going', 'now', 'a', 'b'],
    )
  })

  it('knows a message held by text typed in the terminal', () => {
    assert.equal(heldByTerminalDraft({ status: 'pending', stateDetail: 'waiting for the terminal draft' }), true)
    assert.equal(heldByTerminalDraft({ status: 'pending', stateDetail: 'Claude is working' }), false)
  })

  it('labels where a transcript message came from', () => {
    assert.equal(fromLabel({ kind: 'routine', routine: 'check-ci' }), 'from routine · Check ci')
    assert.equal(fromLabel({ kind: 'routine', routine: 'Check CI on main' }), 'from routine · Check CI on main')
    assert.equal(fromLabel({ kind: 'routine', routine: 'us-routines-manual', sender: 'us-routines-manual' }), 'from routine · Us routines manual')
    assert.equal(fromLabel({ kind: 'routine', routine: 'check-ci', sender: 'Nightly CI check' }), 'from routine · Nightly CI check')
    assert.equal(fromLabel({ kind: 'reminder' }), 'from reminder')
    assert.equal(fromLabel({ kind: 'session', sender: 'A1 ready' }), 'Message from A1 ready')
    assert.equal(fromLabel({ kind: 'session' }), 'Message from another session')
    assert.equal(fromLabel({ kind: 'person', sender: 'ana' }), 'from ana')
    assert.equal(fromLabel({ kind: 'slack', sender: 'Ana' }), 'from Slack · Ana')
    assert.equal(fromLabel(undefined), null)
  })
})

describe('githubWorkflow', () => {
  it('fires with an idempotency key and polls the run', () => {
    let workflow = githubWorkflow('https://ent.example.com/', 'qa')
    assert.match(workflow, /Idempotency-Key: \$\{\{ github\.run_id \}\}/)
    assert.match(workflow, /https:\/\/ent\.example\.com\/api\/v1\/runs\/\$\{\{ steps\.fire\.outputs\.run \}\}/)
    assert.match(workflow, /secrets\.ENT_ROUTINE_URL/)
    assert.doesNotMatch(workflow, /X-Hub-Signature-256/)
  })

  it('signs the body when the webhook needs a signature', () => {
    let workflow = githubWorkflow('https://ent.example.com/', 'qa', true)
    assert.match(workflow, /secrets\.ENT_ROUTINE_SECRET/)
    assert.match(workflow, /openssl dgst -sha256 -hmac "\$ROUTINE_SECRET"/)
    assert.match(workflow, /-H "X-Hub-Signature-256: sha256=\$signature"/)
    assert.match(workflow, /--data "\$body"/)
  })
})

describe('scheduledInstant', () => {
  it('reads a time without an offset as wall time in the zone the reminder was set in', () => {
    assert.equal(scheduledInstant({ at: '2026-12-14T06:50:00', timezone: 'Europe/Stockholm' }, 'UTC'), '2026-12-14T05:50:00.000Z')
  })

  it('falls back to the viewer zone when the reminder named none', () => {
    assert.equal(scheduledInstant({ at: '2026-07-01T09:00' }, 'Europe/Stockholm'), '2026-07-01T07:00:00.000Z')
  })

  it('keeps an explicit offset', () => {
    assert.equal(scheduledInstant({ at: '2026-12-14T06:50:00+01:00', timezone: 'America/New_York' }, 'UTC'), '2026-12-14T05:50:00.000Z')
  })

  it('gives nothing for relative times it cannot place', () => {
    assert.equal(scheduledInstant({ at: 'in 2h' }, 'UTC'), undefined)
  })
})

describe('deliveryProblem', () => {
  it('shows why a queued message cannot be delivered and leaves ordinary waiting quiet', () => {
    assert.equal(deliveryProblem({ status: 'pending', stateDetail: "There's no room to start web right now. Stop a sandbox you aren't using, or try again in a few minutes." }), "There's no room to start web right now. Stop a sandbox you aren't using, or try again in a few minutes.")
    assert.equal(deliveryProblem({ status: 'pending', stateDetail: 'could not start web: Your plan has ended. Open billing: https://ent.example/settings' }), 'Could not start web: Your plan has ended. Open billing: https://ent.example/settings')
    assert.equal(deliveryProblem({ status: 'pending', stateDetail: "web can't start right now because the machine it runs on is offline. Try again in a few minutes." }), "web can't start right now because the machine it runs on is offline. Try again in a few minutes.".replace(/^w/, 'W'))
    assert.equal(deliveryProblem({ status: 'pending', stateDetail: 'starting web' }), '')
    assert.equal(deliveryProblem({ status: 'pending', stateDetail: 'waiting for web to start' }), '')
    assert.equal(deliveryProblem({ status: 'delivering', stateDetail: 'could not start web: x' }), '')
  })
})

describe('scheduledInstantFromResult', () => {
  let text = (when: string, zone: string) => `Scheduled reminder (routine rt_ax8dwjujfx) for ${when}, 1 day 5 hours from now, in ${zone}. At that time ent will send the prompt to this session.`

  it('reads the time the server echoed in the user time zone', () => {
    assert.equal(scheduledInstantFromResult(text('Sat 19 Dec 09:00 CET (08:00 UTC)', "the user's time zone Europe/Stockholm"), '2026-12-18T02:10:00Z'), '2026-12-19T08:00:00.000Z')
  })

  it('reads a time given in UTC and an explicit zone', () => {
    assert.equal(scheduledInstantFromResult(text('Sat 19 Dec 09:00 UTC', 'UTC'), '2026-12-18T02:10:00Z'), '2026-12-19T09:00:00.000Z')
    assert.equal(scheduledInstantFromResult(text('Fri 18 Dec 20:30 EST (01:30 UTC)', 'the time zone America/New_York'), '2026-12-18T02:10:00Z'), '2026-12-19T01:30:00.000Z')
  })

  it('rolls over into the next year', () => {
    assert.equal(scheduledInstantFromResult(text('Fri 1 Jan 09:00 CET (08:00 UTC)', "the user's time zone Europe/Stockholm"), '2026-12-30T10:00:00Z'), '2027-01-01T08:00:00.000Z')
  })

  it('returns nothing for other text', () => {
    assert.equal(scheduledInstantFromResult('Created routine rt_abc', '2026-12-18T02:10:00Z'), undefined)
    assert.equal(scheduledInstantFromResult(undefined, undefined), undefined)
  })
})

describe('run history', () => {
  it('folds a burst of skipped calls into one row and keeps the runs around it', () => {
    let run = (id: string, status: string, reason?: string) => ({ id, status, reason }) as unknown as Parameters<typeof foldSkippedRuns>[0][number]
    let folded = foldSkippedRuns([
      run('a', 'skipped', 'the previous run is still going'),
      run('b', 'skipped', 'the previous run is still going'),
      run('c', 'skipped', 'the previous run is still going'),
      run('d', 'succeeded'),
      run('e', 'skipped', 'the routine is paused'),
      run('f', 'skipped', 'the previous run is still going'),
    ])
    assert.deepEqual(
      folded.map((entry) => [entry.run.id, entry.alsoSkipped]),
      [['a', 2], ['d', 0], ['e', 0], ['f', 0]],
    )
  })
})
