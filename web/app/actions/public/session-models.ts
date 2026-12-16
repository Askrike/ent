export interface ModelOption {
  value: string
  label: string
}

interface ModelFamily extends ModelOption {
  family: string
}

const modelFamilies: ModelFamily[] = [
  { value: 'claude-fable-5-2', family: 'fable', label: 'Fable 5.2' },
  { value: 'claude-opus-5-5', family: 'opus', label: 'Opus 5.5' },
  { value: 'claude-sonnet-5-5', family: 'sonnet', label: 'Sonnet 5.5' },
  { value: 'claude-haiku-5-5', family: 'haiku', label: 'Haiku 5.5' },
]

export const modelOptions: ModelOption[] = modelFamilies.map(({ value, label }) => ({ value, label }))

export const accountDefaultModel: ModelOption = { value: '', label: "Claude's default" }

export const sameModelSubagents: ModelOption = { value: '', label: 'Subagents as usual' }

function familyOf(model: string) {
  return modelFamilies.find((option) => new RegExp(`(^|[^a-z])${option.family}([^a-z]|$)`, 'i').test(model))
}

export function modelChoice(model: string | undefined) {
  if (!model) return ''
  return familyOf(model)?.value ?? model
}

export function modelLabel(model: string) {
  let known = modelOptions.find((option) => option.value === model)
  if (known) return known.label
  let family = familyOf(model)
  if (family && model === family.family) return family.label
  return family ? `${family.label} · ${model}` : model || accountDefaultModel.label
}

export function modelFamily(model: string | undefined) {
  if (!model) return ''
  return familyOf(model)?.value ?? ''
}

export function subagentLabel(model: string) {
  return model ? `${modelLabel(model)} subagents` : sameModelSubagents.label
}

export function subagentOptions(): ModelOption[] {
  return [sameModelSubagents, ...modelOptions.map((option) => ({ value: option.value, label: subagentLabel(option.value) }))]
}

export function modelVersion(model: string | undefined) {
  if (!model) return ''
  let match = model.match(/(opus|sonnet|haiku|fable)-(\d{1,2})(?:-(\d{1,2})(?!\d))?/i)
  if (!match) return model
  let name = match[1]!
  return `${name[0]!.toUpperCase()}${name.slice(1)} ${match[2]}${match[3] ? `.${match[3]}` : ''}`
}
