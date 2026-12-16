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

export function templateSizeChoice(template: Template, sizes: Size[], customSizes = true): TemplateSizeChoice {
  let named = sizes.find(
    (option) =>
      option.name === template.size && option.cpus === template.cpus && option.memoryMB === template.memoryMB && option.diskGB === template.diskGB,
  )
  if (named) return { size: named.name }
  if (!customSizes && sizes.length > 0) return { size: closestFixedSize(template, sizes).name }
  return {
    custom: {
      cpus: String(template.cpus ?? 1),
      memoryGB: String((template.memoryMB ?? 2048) / 1024),
      diskGB: String(template.diskGB ?? 20),
    },
  }
}

function closestFixedSize(template: Template, sizes: Size[]) {
  let roomy = sizes.filter(
    (option) => option.cpus >= (template.cpus ?? 0) && option.memoryMB >= (template.memoryMB ?? 0) && option.diskGB >= (template.diskGB ?? 0),
  )
  if (roomy.length > 0) return roomy.reduce((least, option) => (option.memoryMB < least.memoryMB ? option : least))
  return sizes.find((option) => option.name === template.size) ?? sizes.reduce((most, option) => (option.memoryMB > most.memoryMB ? option : most))
}

export function largestFixedSizeWithin(sizes: Size[], limit: { cpus: number; memoryMB: number; diskGB: number }) {
  let within = sizes.filter((option) => option.cpus <= limit.cpus && option.memoryMB <= limit.memoryMB && option.diskGB <= limit.diskGB)
  if (within.length === 0) return undefined
  return within.reduce((most, option) => (option.memoryMB > most.memoryMB ? option : most))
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
