import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { childrenOf, parentOf, sessionFamilies } from './session-family.ts'

const session = (id: string, parentId?: string, sandboxId = 'sb1', parentSandboxId?: string) => ({ id, sandboxId, parentId, parentSandboxId })

describe('sessionFamilies', () => {
  it('puts every descendant under its topmost listed ancestor', () => {
    let sessions = [session('grandchild', 'child'), session('root'), session('child', 'root'), session('alone')]
    let { families } = sessionFamilies(sessions)
    assert.deepEqual(
      families.map((family) => [family.root.id, family.members.map((member) => member.id)]),
      [
        ['root', ['grandchild', 'child']],
        ['alone', []],
      ],
    )
  })

  it('follows parents into other sandboxes', () => {
    let sessions = [session('child', 'parent', 'sb2', 'sb1'), session('parent'), session('stranger', 'parent', 'sb2')]
    let { families } = sessionFamilies(sessions)
    assert.deepEqual(
      families.map((family) => [family.root.id, family.members.map((member) => member.id)]),
      [
        ['parent', ['child']],
        ['stranger', []],
      ],
    )
  })

  it('treats a child whose parent is not listed as a root, and survives cycles', () => {
    let sessions = [session('orphan', 'gone'), session('a', 'b'), session('b', 'a')]
    let { families } = sessionFamilies(sessions)
    assert.deepEqual(
      families.map((family) => [family.root.id, family.members.length]),
      [
        ['orphan', 0],
        ['a', 0],
        ['b', 0],
      ],
    )
  })
})

describe('parentOf and childrenOf', () => {
  it('find the direct relatives only', () => {
    let sessions = [session('root'), session('child', 'root'), session('grandchild', 'child')]
    assert.equal(parentOf(sessions[2]!, sessions)?.id, 'child')
    assert.deepEqual(
      childrenOf(sessions[0]!, sessions).map((child) => child.id),
      ['child'],
    )
  })
})
