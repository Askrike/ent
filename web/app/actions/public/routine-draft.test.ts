import assert from 'node:assert/strict'
import { describe, it } from 'node:test'

import { cronProblem, customTime, intervalProblem } from './routine-draft.ts'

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
