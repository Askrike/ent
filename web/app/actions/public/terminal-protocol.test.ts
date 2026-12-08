import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { clipboardText } from './terminal-protocol.ts'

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
