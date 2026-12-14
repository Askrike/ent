export interface ModelOption {
  value: string
  label: string
}

export const modelOptions: ModelOption[] = [
  { value: 'opus', label: 'Opus' },
  { value: 'sonnet', label: 'Sonnet' },
  { value: 'haiku', label: 'Haiku' },
]

export const accountDefaultModel: ModelOption = { value: '', label: "Claude's default" }

export function modelLabel(model: string) {
  let known = modelOptions.find((option) => option.value === model)
  if (known) return known.label
  let family = modelOptions.find((option) => model.includes(option.value))
  return family ? `${family.label} · ${model}` : model || accountDefaultModel.label
}

export function modelFamily(model: string | undefined) {
  if (!model) return ''
  return modelOptions.find((option) => model.includes(option.value))?.value ?? ''
}

export function modelVersion(model: string | undefined) {
  if (!model) return ''
  let match = model.match(/(opus|sonnet|haiku|fable)-(\d{1,2})(?:-(\d{1,2})(?!\d))?/i)
  if (!match) return model
  let name = match[1]!
  return `${name[0]!.toUpperCase()}${name.slice(1)} ${match[2]}${match[3] ? `.${match[3]}` : ''}`
}
