import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { rowLinkFor } from './row-links.ts'

function fakeElement(matches: Record<string, unknown>) {
  return { closest: (selector: string) => matches[selector] ?? null } as unknown as Element
}

const link = { href: 'https://ent.test/users/u1' }
const row = { querySelector: (selector: string) => (selector === 'a.row-link' ? link : null) }

describe('clickable table rows', () => {
  it('opens the row link when a plain cell is clicked', () => {
    assert.equal(rowLinkFor(fakeElement({ 'tr.clickable-row': row })), link)
  })

  it('leaves links, buttons and fields to handle their own clicks', () => {
    let interactive = 'a, button, input, select, textarea, label, summary, [role="button"], [contenteditable]'
    assert.equal(rowLinkFor(fakeElement({ [interactive]: {}, 'tr.clickable-row': row })), null)
  })

  it('ignores clicks outside clickable rows', () => {
    assert.equal(rowLinkFor(fakeElement({})), null)
    assert.equal(rowLinkFor(null), null)
  })
})
