import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { autoStopOptions, autoStopSeconds, autoStopSummary, defaultAutoStopLabel, deletionNotice, humanAutoStop, idleNote } from './auto-stop.ts'

describe('auto-stop durations', () => {
  it('reads the server format', () => {
    assert.equal(autoStopSeconds('1h30m'), 5400)
    assert.equal(autoStopSeconds('2d'), 172800)
    assert.equal(autoStopSeconds('never'), 0)
  })

  it('says them like a person', () => {
    assert.equal(humanAutoStop(3600), '1 h')
    assert.equal(humanAutoStop(1800), '30 min')
    assert.equal(humanAutoStop(5400), '1 h 30 min')
    assert.equal(humanAutoStop(259200), '3 days')
  })

  it('keeps a custom value among the choices', () => {
    let values = autoStopOptions('90m').map((option) => option.value)
    assert.ok(values.includes('90m'))
    assert.equal(values[0], 'never')
    assert.ok(values.indexOf('90m') > values.indexOf('1h') && values.indexOf('90m') < values.indexOf('2h'))
  })
})

describe('autoStopSummary', () => {
  it('names where the setting comes from', () => {
    assert.equal(autoStopSummary({ autoStopSeconds: 3600, autoStopFrom: 'server' }), 'Stops after 1 h idle (server default)')
    assert.equal(autoStopSummary({ autoStopSeconds: 0, autoStopFrom: 'user' }), 'Never stops by itself (your default)')
    assert.equal(autoStopSummary({ autoStopSeconds: 7200, autoStopFrom: 'sandbox' }), 'Stops after 2 h idle')
  })
})

describe('defaultAutoStopLabel', () => {
  it('shows what the default works out to unless the sandbox overrides it', () => {
    assert.equal(defaultAutoStopLabel({ autoStopSeconds: 3600, autoStopFrom: 'server' }), 'Default (after 1 h idle)')
    assert.equal(defaultAutoStopLabel({ autoStopSeconds: 0, autoStopFrom: 'user' }), 'Default (never)')
    assert.equal(defaultAutoStopLabel({ autoStopSeconds: 600, autoStopFrom: 'sandbox' }), 'Default')
    assert.equal(defaultAutoStopLabel({ autoStopSeconds: 300, autoStopFrom: 'sandbox', autoStopDefaultSeconds: 0 }), 'Default (never)')
    assert.equal(defaultAutoStopLabel({ autoStopSeconds: 300, autoStopFrom: 'sandbox', autoStopDefaultSeconds: 7200 }), 'Default (after 2 h idle)')
  })
})

describe('idleNote', () => {
  let now = Date.parse('2026-12-14T12:00:00Z')

  it('shows how long a running sandbox has been idle', () => {
    assert.equal(idleNote({ state: 'running', idleSince: '2026-12-14T11:40:00Z', autoStopSeconds: 3600 }, now), 'Idle for 20 min')
    assert.equal(idleNote({ state: 'stopped', idleSince: '2026-12-14T11:40:00Z', autoStopSeconds: 3600 }, now), null)
    assert.equal(idleNote({ state: 'running', idleSince: '2026-12-14T11:40:00Z', autoStopSeconds: 0 }, now), null)
  })
})

describe('deletionNotice', () => {
  it('warns with the day of deletion', () => {
    assert.equal(deletionNotice({ state: 'stopped', deleteAt: '2026-12-28T09:00:00Z', deleteWarning: true }), 'Deleted on 28 Dec unless started')
  })

  it('stays quiet before the warning period and for running sandboxes', () => {
    assert.equal(deletionNotice({ state: 'stopped', deleteAt: '2026-12-28T09:00:00Z', deleteWarning: false }), null)
    assert.equal(deletionNotice({ state: 'running', deleteAt: '2026-12-28T09:00:00Z', deleteWarning: true }), null)
  })

  it('uses the viewer time zone for the day', () => {
    assert.equal(deletionNotice({ state: 'stopped', deleteAt: '2026-12-28T23:30:00Z', deleteWarning: true }, 'Asia/Tokyo'), 'Deleted on 29 Dec unless started')
  })
})
