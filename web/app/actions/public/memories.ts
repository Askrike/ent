import type { ClaudeMemory, ClaudeMemoryProject } from './types.ts'

const homeDir = '/home/user'

export function shortPath(path: string) {
  if (path === homeDir) return '~'
  return path.startsWith(`${homeDir}/`) ? `~${path.slice(homeDir.length)}` : path
}

function fileName(path: string) {
  return path.slice(path.lastIndexOf('/') + 1)
}

function folder(path: string) {
  return path.slice(0, path.lastIndexOf('/'))
}

export function memoryAnchor(path: string) {
  return `memory-${path.replace(/[^a-zA-Z0-9]+/g, '-').replace(/^-|-$/g, '')}`
}

export function memoryTitle(memory: ClaudeMemory) {
  if (memory.scope === 'auto') return memory.type === 'index' ? 'Index' : (memory.name ?? fileName(memory.path).replace(/\.md$/, ''))
  return shortPath(memory.path)
}

const scopeLabels: Record<ClaudeMemory['scope'], string> = {
  policy: 'Set by ent',
  user: 'All projects',
  project: 'Project',
  local: 'Only this sandbox',
  parent: 'Parent folder',
  auto: 'Memory',
}

export function memoryLabel(memory: ClaudeMemory) {
  if (memory.scope === 'auto' && memory.type) return memory.type === 'index' ? 'MEMORY.md' : memory.type.charAt(0).toUpperCase() + memory.type.slice(1)
  return scopeLabels[memory.scope]
}

export function isInstruction(memory: ClaudeMemory) {
  return memory.scope !== 'auto'
}

export function linkMemories(memory: ClaudeMemory, siblings: ClaudeMemory[]) {
  let dir = folder(memory.path)
  let byFile = new Map<string, string>()
  let byName = new Map<string, string>()
  for (let sibling of siblings) {
    if (sibling.scope !== 'auto' || folder(sibling.path) !== dir) continue
    byFile.set(fileName(sibling.path), sibling.path)
    if (sibling.name) byName.set(sibling.name, sibling.path)
  }
  return memory.content
    .replace(/\]\(([^)\s/]+\.md)\)/g, (match, file: string) => {
      let target = byFile.get(file)
      return target ? `](#${memoryAnchor(target)})` : match
    })
    .replace(/\[\[([^\]\n]+)\]\]/g, (match, name: string) => {
      let target = byName.get(name) ?? byFile.get(`${name}.md`)
      return target ? `[${name}](#${memoryAnchor(target)})` : match
    })
}

export function matchesQuery(memory: ClaudeMemory, query: string) {
  let needle = query.trim().toLowerCase()
  if (!needle) return true
  return [memory.path, memory.name, memory.description, memory.type, memory.content].some((field) => field?.toLowerCase().includes(needle))
}

export function filterProjects(projects: ClaudeMemoryProject[], query: string) {
  return projects
    .map((project) => ({ ...project, memories: project.memories.filter((memory) => matchesQuery(memory, query)) }))
    .filter((project) => project.memories.length > 0)
}

export function hasAutoMemory(project: ClaudeMemoryProject) {
  return project.memories.some((memory) => memory.scope === 'auto')
}

export function deleteTarget(memory: ClaudeMemory) {
  if (memory.scope !== 'auto' || memory.type === 'index') return null
  let match = /\/\.claude\/projects\/([^/]+)\/memory\/([^/]+\.md)$/.exec(memory.path)
  return match ? { project: match[1], file: match[2] } : null
}
