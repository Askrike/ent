import { readFileSync } from 'node:fs'

import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

describe('dashboard stylesheet', () => {
  it('closes every block it opens, so no rule ends up inside an unrelated media query', () => {
    let css = readFileSync(new URL('./app.css', import.meta.url), 'utf8')
    let depth = 0
    let line = 1
    for (let char of css) {
      if (char === '\n') line++
      if (char === '{') depth++
      if (char === '}') depth--
      assert.ok(depth >= 0, `app.css closes a block that was never opened on line ${line}`)
    }
    assert.equal(depth, 0, 'app.css leaves a block open')
  })
})
