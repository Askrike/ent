import { on } from 'remix/component'

import { Icon } from './icons.tsx'
import { fieldHint, inputAttributes } from './saved-logins.ts'
import type { LoginField } from './types.ts'

export function LoginFieldInput(
  entry: LoginField,
  options: { placeholder?: string; defaultValue?: string; disabled?: boolean; autofocus?: boolean; required?: boolean; optionalNote?: boolean; onRemove?: () => void } = {},
) {
  let { type, autocomplete } = inputAttributes(entry)
  let hidden = type === 'password'
  let totp = entry.kind === 'totp'
  let hint = fieldHint(entry)
  let props = {
    class: totp ? 'input mono' : 'input',
    name: `field:${entry.name}`,
    'aria-label': entry.label,
    required: options.required,
    autocomplete,
    autocapitalize: totp ? ('characters' as const) : ('off' as const),
    spellcheck: false,
    autofocus: options.autofocus,
    placeholder: options.placeholder ?? (totp ? 'JBSW Y3DP EHPK 3PXP' : undefined),
    defaultValue: options.defaultValue,
    disabled: options.disabled,
  }
  return (
    <label key={entry.name} class="field">
      <span class="label login-field-label">
        <span>
          {entry.label} {options.optionalNote && <span class="faint">optional</span>}
        </span>
        {options.onRemove && (
          <button
            type="button"
            class="link login-field-remove"
            aria-label={`Remove the ${entry.label} field`}
            mix={on('click', (event) => {
              event.preventDefault()
              options.onRemove?.()
            })}
          >
            Remove
          </button>
        )}
      </span>
      {hidden ? <input type="password" {...props} /> : <input type="text" {...props} />}
      {hint && <span class="hint">{hint}</span>}
    </label>
  )
}

export function AddFieldLink(label: string, onAdd: () => void) {
  return (
    <button type="button" class="link login-add-totp" mix={on('click', onAdd)}>
      <Icon name="plus" size={12} />
      {label}
    </button>
  )
}
