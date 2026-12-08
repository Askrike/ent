import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { logTail, saveTemplateCommand, templateSizeChoice, usableTemplates, versionLabel } from './templates.ts'
import type { Template } from './types.ts'

function template(overrides: Partial<Template>): Template {
  return {
    id: 'tp1',
    name: 'web-stack',
    version: 1,
    state: 'ready',
    userId: 'u1',
    size: 'medium',
    cpus: 4,
    memoryMB: 8192,
    diskGB: 50,
    createdAt: '2026-12-08T10:00:00Z',
    updatedAt: '2026-12-08T10:00:00Z',
    ...overrides,
  }
}

const sizes = [
  { name: 'small', cpus: 2, memoryMB: 4096, diskGB: 20 },
  { name: 'medium', cpus: 4, memoryMB: 8192, diskGB: 50 },
]

describe('versionLabel', () => {
  it('shows saved versions and a dash before the first save', () => {
    assert.equal(versionLabel(3), 'v3')
    assert.equal(versionLabel(0), '—')
    assert.equal(versionLabel(undefined), '—')
  })
})

describe('usableTemplates', () => {
  it('keeps every template with a saved version, even while a new version saves or after one failed, sorted by name', () => {
    let list = usableTemplates([
      template({ id: 'a', name: 'zeta' }),
      template({ id: 'b', name: 'alpha', version: 0, state: 'saving' }),
      template({ id: 'c', name: 'beta', version: 2, error: 'copy failed' }),
      template({ id: 'd', name: 'gamma', version: 0, state: 'failed' }),
      template({ id: 'e', name: 'delta', version: 4, state: 'saving' }),
    ])
    assert.deepEqual(
      list.map((item) => item.name),
      ['beta', 'delta', 'zeta'],
    )
  })
})

describe('templateSizeChoice', () => {
  it('picks the named size when the template matches it', () => {
    assert.deepEqual(templateSizeChoice(template({}), sizes), { size: 'medium' })
  })

  it('falls back to a custom size with the template resources', () => {
    assert.deepEqual(templateSizeChoice(template({ size: 'custom', cpus: 3, memoryMB: 3072, diskGB: 30 }), sizes), {
      custom: { cpus: '3', memoryGB: '3', diskGB: '30' },
    })
  })
})

describe('saveTemplateCommand', () => {
  it('quotes the setup command and defaults the name to the sandbox', () => {
    assert.equal(saveTemplateCommand('salty-sloop', '', ''), 'bat template save salty-sloop salty-sloop')
    assert.equal(
      saveTemplateCommand('salty-sloop', 'web-stack', 'cd ~/app && git pull'),
      "bat template save salty-sloop web-stack --setup 'cd ~/app && git pull'",
    )
  })
})

describe('logTail', () => {
  it('keeps the last lines without trailing whitespace', () => {
    assert.equal(logTail('a\nb\nc\n\n', 2), 'b\nc')
    assert.equal(logTail(undefined), '')
  })
})
