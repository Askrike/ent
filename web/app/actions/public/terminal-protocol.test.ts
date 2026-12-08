import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { clipboardText, terminalPath } from './terminal-protocol.ts'

describe('terminalPath', () => {
  it('reattaches to the same shell at the browser terminal size', () => {
    assert.equal(terminalPath('sb 1', 30, 100, false), '/api/v1/sandboxes/sb%201/terminal?rows=30&cols=100')
  })

  it('asks for a fresh shell only when the user starts one', () => {
    assert.equal(terminalPath('sb1', 24, 80, true), '/api/v1/sandboxes/sb1/terminal?rows=24&cols=80&fresh=1')
  })
})

describe('clipboardText', () => {
  it('decodes what tmux copies into the clipboard', () => {
    assert.equal(clipboardText(`c;${Buffer.from('héllo wörld\n').toString('base64')}`), 'héllo wörld\n')
    assert.equal(clipboardText(`;${Buffer.from('plain').toString('base64')}`), 'plain')
  })

  it('ignores clipboard queries and broken payloads', () => {
    assert.equal(clipboardText('c;?'), null)
    assert.equal(clipboardText('c;'), null)
    assert.equal(clipboardText('c;not base64!'), null)
  })
})
