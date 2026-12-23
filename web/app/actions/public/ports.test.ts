import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { placeholderPort, snippetPort, suggestedPort } from './ports.ts'

let hosted = (...ports: number[]) => ports.map((port) => ({ port, public: false, url: '' }))
let listening = (...ports: number[]) => ports.map((port) => ({ port, address: '0.0.0.0' }))

describe('suggestedPort', () => {
  it('picks the first listening port that is not shared yet', () => {
    assert.equal(suggestedPort(listening(3000, 8000), hosted(3000)), 8000)
    assert.equal(suggestedPort(listening(8000), hosted()), 8000)
  })

  it('suggests nothing when every listener is shared or detection failed', () => {
    assert.equal(suggestedPort(listening(8000), hosted(8000)), null)
    assert.equal(suggestedPort(null, hosted()), null)
  })
})

describe('snippetPort', () => {
  it('prefers the detected port, then the last hosted one, then 3000', () => {
    assert.equal(snippetPort(8000, hosted(5173)), 8000)
    assert.equal(snippetPort(null, hosted(5173, 9000)), 9000)
    assert.equal(snippetPort(null, hosted()), 3000)
  })
})

describe('placeholderPort', () => {
  it('prefers the suggested listening port', () => {
    assert.equal(placeholderPort(8000, hosted(3000)), 8000)
  })

  it('falls back to a common port that is not hosted yet', () => {
    assert.equal(placeholderPort(null, hosted()), 3000)
    assert.equal(placeholderPort(null, hosted(3000)), 5173)
    assert.equal(placeholderPort(null, hosted(3000, 5173)), 8000)
  })
})
