import { cliQuote } from './format.ts'
import type { Size, Template } from './types.ts'

export function versionLabel(version: number | undefined) {
  return version && version > 0 ? `v${version}` : '—'
}

export function byTemplateName(a: Template, b: Template) {
  return a.name.localeCompare(b.name)
}

export function usableTemplates(templates: Template[]) {
  return templates.filter((template) => template.version > 0).sort(byTemplateName)
}

export type TemplateSizeChoice = { size: string } | { custom: { cpus: string; memoryGB: string; diskGB: string } }

export function templateSizeChoice(template: Template, sizes: Size[]): TemplateSizeChoice {
  let named = sizes.find(
    (option) =>
      option.name === template.size && option.cpus === template.cpus && option.memoryMB === template.memoryMB && option.diskGB === template.diskGB,
  )
  if (named) return { size: named.name }
  return {
    custom: {
      cpus: String(template.cpus ?? 1),
      memoryGB: String((template.memoryMB ?? 2048) / 1024),
      diskGB: String(template.diskGB ?? 20),
    },
  }
}

export function saveTemplateCommand(sandbox: string, name: string, setup: string) {
  let parts = ['ent template save', cliQuote(sandbox), cliQuote(name.trim() || sandbox)]
  if (setup.trim()) parts.push(`--setup ${cliQuote(setup.trim())}`)
  return parts.join(' ')
}

export function logTail(log: string | undefined, lines = 40) {
  if (!log) return ''
  return log.replace(/\s+$/, '').split('\n').slice(-lines).join('\n')
}
