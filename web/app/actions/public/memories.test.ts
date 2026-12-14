import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { parseInline } from './markdown.ts'
import { deleteTarget, filterProjects, linkMemories, memoryAnchor, memoryLabel, memoryTitle, shortPath } from './memories.ts'
import type { ClaudeMemory } from './types.ts'

let dir = '/home/user/.claude/projects/-home-user-app/memory'

function memory(fields: Partial<ClaudeMemory>): ClaudeMemory {
  return { path: `${dir}/x.md`, scope: 'auto', content: '', size: 0, updatedAt: '2026-12-10T00:00:00Z', ...fields }
}

let budget = memory({ path: `${dir}/budget.md`, name: 'gcp-budget', type: 'project', content: 'Cap is $100. See [[deploys]].' })
let deploys = memory({ path: `${dir}/deploys.md`, name: 'deploys', type: 'feedback', content: 'Ship on Fridays.' })
let index = memory({ path: `${dir}/MEMORY.md`, type: 'index', content: '- [Budget](budget.md) — cap\n- [Gone](gone.md)' })

describe('linkMemories', () => {
  it('turns index links and [[name]] links into in-page anchors', () => {
    let siblings = [budget, deploys, index]
    assert.equal(linkMemories(index, siblings), `- [Budget](#${memoryAnchor(budget.path)}) — cap\n- [Gone](gone.md)`)
    assert.equal(linkMemories(budget, siblings), `Cap is $100. See [deploys](#${memoryAnchor(deploys.path)}).`)
  })

  it('produces links the markdown renderer turns into anchors', () => {
    let [link] = parseInline(linkMemories(memory({ content: '[[deploys]]' }), [deploys]))
    assert.equal(link.kind === 'link' && link.href, `#${memoryAnchor(deploys.path)}`)
  })

  it('leaves links to memories that do not exist alone', () => {
    assert.equal(linkMemories(memory({ content: 'See [[missing]].' }), [budget]), 'See [[missing]].')
  })
})

describe('labels', () => {
  it('names memories by their frontmatter and instructions by their path', () => {
    assert.equal(memoryTitle(budget), 'gcp-budget')
    assert.equal(memoryTitle(index), 'Index')
    assert.equal(memoryTitle(memory({ scope: 'project', path: '/home/user/app/CLAUDE.md' })), '~/app/CLAUDE.md')
    assert.equal(memoryLabel(budget), 'project')
    assert.equal(memoryLabel(memory({ scope: 'policy', path: '/etc/claude-code/CLAUDE.md' })), 'Set by Ent')
    assert.equal(shortPath('/home/user'), '~')
    assert.equal(shortPath('/home/username'), '/home/username')
  })
})

describe('filterProjects', () => {
  it('keeps only projects with matching memories', () => {
    let projects = [{ key: 'a', memories: [budget, deploys] }, { key: 'b', memories: [index] }]
    let found = filterProjects(projects, 'fridays')
    assert.equal(found.length, 1)
    assert.equal(found[0].memories.length, 1)
    assert.equal(found[0].memories[0].name, 'deploys')
  })
})

describe('deleteTarget', () => {
  it('allows deleting memories Claude saved, but not the index or CLAUDE.md files', () => {
    assert.deepEqual(deleteTarget(budget), { project: '-home-user-app', file: 'budget.md' })
    assert.equal(deleteTarget(index), null)
    assert.equal(deleteTarget(memory({ scope: 'user', path: '/home/user/.claude/CLAUDE.md' })), null)
  })
})
