import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { renamedSandboxUrl } from './renamed-sandbox.ts'

describe('renamedSandboxUrl', () => {
  let sandbox = { id: 'sb123', name: 'new-name' }

  it('sends an old sandbox link to the new name and keeps the tab', () => {
    assert.equal(renamedSandboxUrl(new URL('https://bat.test/sandboxes/old-name?tab=terminal'), 'old-name', sandbox), '/sandboxes/new-name?tab=terminal')
  })

  it('keeps the session part of an old session link', () => {
    assert.equal(renamedSandboxUrl(new URL('https://bat.test/sandboxes/old-name/sessions/abc'), 'old-name', sandbox), '/sandboxes/new-name/sessions/abc')
  })

  it('leaves links by the current name or the id alone', () => {
    assert.equal(renamedSandboxUrl(new URL('https://bat.test/sandboxes/new-name'), 'new-name', sandbox), null)
    assert.equal(renamedSandboxUrl(new URL('https://bat.test/sandboxes/sb123'), 'sb123', sandbox), null)
  })
})
