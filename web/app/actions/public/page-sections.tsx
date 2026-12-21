import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorLink, errorMessage } from './api.ts'
import { Icon } from './icons.tsx'
import { parseMarkdown } from './markdown.ts'
import { actionValues, fieldKey, pendingActionKey, isNotice, pageActionPath, pageApiPath, sameOriginPath, sectionFieldValues, toastTone, toneClass, toneIcon, withQuery, type PageTarget } from './page-format.ts'
import { Markdown } from './session-markdown.tsx'
import { showToast } from './toast.ts'
import type { ExtensionPage, PageAction, PageActionResult, PageChoice, PageField, PageSection, PageStat, PageTable } from './types.ts'
import { ConfirmDialog, Dialog, Spinner, prefersAutofocus, slowAfterMs } from './ui.tsx'
import { leaveDocument } from './quiet-back.ts'

type Pressed = { section: number; action: PageAction; form: HTMLFormElement | null }

export function MarkdownText(handle: Handle<{ text: string; class?: string }>) {
  return () => (
    <div class={handle.props.class ? `md ${handle.props.class}` : 'md'}>
      <Markdown blocks={parseMarkdown(handle.props.text)} />
    </div>
  )
}

export function Stats(handle: Handle<{ stats: PageStat[] }>) {
  return () => (
    <div class="ext-stats">
      {handle.props.stats.map((stat, index) => (
        <div key={index} class="ext-stat">
          <span class="ext-stat-label">{stat.label}</span>
          <span class={`ext-stat-value ${toneClass(stat.tone)}`}>{stat.value}</span>
          {stat.note && <span class="ext-stat-note">{stat.note}</span>}
        </div>
      ))}
    </div>
  )
}

function rowLink(href: string) {
  let origin = typeof location === 'undefined' ? '' : location.origin
  let local = origin ? sameOriginPath(href, origin) : null
  return local ? { href: local } : { href, target: '_blank', rel: 'noopener noreferrer' }
}

export function Table(handle: Handle<{ table: PageTable }>) {
  return () => {
    let { table } = handle.props
    if (table.rows.length === 0) return <p class="ext-table-empty muted">{table.empty || 'Nothing here yet.'}</p>
    return (
      <div class="ext-table">
        <table class="table">
          <thead>
            <tr>
              {table.columns.map((column, index) => (
                <th key={index} class={column.numeric ? 'num' : undefined}>
                  {column.label}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {table.rows.map((row, rowIndex) => {
              let link = row.href ? rowLink(row.href) : null
              let classes = [row.strong ? 'strong' : '', link ? 'clickable-row' : ''].filter(Boolean).join(' ')
              return (
                <tr key={rowIndex} class={classes || undefined}>
                  {row.cells.map((cell, cellIndex) => (
                    <td key={cellIndex} class={table.columns[cellIndex]?.numeric ? 'num' : undefined}>
                      {link && cellIndex === 0 ? (
                        <a class="row-link ext-row-link" {...link}>
                          {cell}
                        </a>
                      ) : (
                        cell
                      )}
                    </td>
                  ))}
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    )
  }
}

function buttonClass(action: PageAction, extra?: string) {
  let classes = ['btn']
  if (action.danger) classes.push(action.primary ? 'btn-danger-solid' : 'btn-danger')
  else if (action.primary) classes.push('btn-primary')
  if (extra) classes.push(extra)
  return classes.join(' ')
}

export function PageSections(handle: Handle<{ page: ExtensionPage; target: PageTarget; search?: string; nested?: boolean }>) {
  let page = handle.props.page
  let edited = new Map<string, string>()
  let pending: string | null = null
  let slow = false
  let slowTimer: ReturnType<typeof setTimeout> | undefined
  let confirming: Pressed | null = null

  if (typeof window !== 'undefined') {
    window.addEventListener(
      'pageshow',
      (event) => {
        if (!event.persisted || pending === null) return
        settle()
      },
      { signal: handle.signal },
    )
  }

  async function reload() {
    try {
      page = await api<ExtensionPage>(withQuery(pageApiPath(handle.props.target), handle.props.search ?? ''))
      edited.clear()
    } catch (caught) {
      showToast('error', errorMessage(caught))
    }
    handle.update()
  }

  function settle() {
    clearTimeout(slowTimer)
    pending = null
    slow = false
    handle.update()
  }

  async function perform(pressed: Pressed) {
    let key = pendingActionKey(pressed.section, pressed.action)
    pending = key
    slowTimer = setTimeout(() => {
      if (pending !== key) return
      slow = true
      handle.update()
    }, slowAfterMs)
    let leaving = false
    try {
      let values = actionValues(pressed.action, sectionFieldValues(page.sections[pressed.section], pressed.section, edited))
      let result = await api<PageActionResult>(pageActionPath(handle.props.target, pressed.action.id), { method: 'POST', body: { values } })
      if (result?.open) {
        leaving = true
        leaveDocument(result.open)
        return
      }
      if (result?.message) showToast(toastTone(result.tone), result.message)
      await reload()
    } catch (caught) {
      let link = errorLink(caught)
      showToast('error', errorMessage(caught), undefined, link && { href: link.href, label: link.label, document: true })
    } finally {
      if (!leaving && pending === key) settle()
    }
  }

  function press(section: number, action: PageAction, form: HTMLFormElement | null) {
    if (pending || action.disabled) return
    if (form && !form.reportValidity()) return
    let pressed = { section, action, form }
    if (action.confirm) {
      confirming = pressed
      handle.update()
      return
    }
    void perform(pressed)
  }

  function ActionButton(section: number, action: PageAction, extra?: string, label?: string) {
    let busy = slow && pending === pendingActionKey(section, action)
    return (
      <button
        key={action.id}
        type="button"
        class={buttonClass(action, extra)}
        disabled={action.disabled || (slow && pending !== null)}
        aria-busy={busy ? 'true' : undefined}
        aria-label={label}
        mix={on('click', (event) => press(section, action, event.currentTarget.form))}
      >
        {busy && <Spinner />}
        {action.label}
      </button>
    )
  }

  function Choices(section: number, choices: PageChoice[]) {
    return (
      <div class="ext-choices">
        {choices.map((choice, index) => (
          <div key={index} class={choice.current ? 'ext-choice current' : 'ext-choice'}>
            <div class="ext-choice-head">
              <span class="ext-choice-title">{choice.title}</span>
              {choice.current && <span class="badge accent">Current</span>}
            </div>
            {choice.detail && <p class="ext-choice-detail muted">{choice.detail}</p>}
            {choice.points && choice.points.length > 0 && (
              <ul class="ext-choice-points">
                {choice.points.map((point, pointIndex) => (
                  <li key={pointIndex}>
                    <Icon name="check" size={13} />
                    <span>{point}</span>
                  </li>
                ))}
              </ul>
            )}
            {choice.action && <div class="ext-choice-action">{ActionButton(section, choice.action, 'ext-choice-button', `${choice.action.label}: ${choice.title}`)}</div>}
          </div>
        ))}
      </div>
    )
  }

  function Fields(section: number, fields: PageField[]) {
    return (
      <div class="ext-fields">
        {fields.map((field) => {
          let key = fieldKey(section, field.name)
          let shared = {
            name: field.name,
            value: edited.get(key) ?? field.value ?? '',
            placeholder: field.placeholder,
            required: field.required,
            mix: [
              on('input', (event: Event & { currentTarget: HTMLInputElement }) => {
                edited.set(key, event.currentTarget.value)
                handle.update()
              }),
              on('keydown', (event: KeyboardEvent & { currentTarget: HTMLInputElement }) => {
                if (event.key !== 'Enter' || event.isComposing) return
                event.preventDefault()
                let action = defaultAction(page.sections[section])
                if (action) press(section, action, event.currentTarget.form)
              }),
            ],
          }
          return (
            <label key={field.name} class="field">
              <span class="label">{field.label}</span>
              {field.kind === 'number' ? (
                <input {...shared} class="input num" type="number" inputMode="decimal" step="any" autocomplete="off" />
              ) : field.kind === 'email' ? (
                <input {...shared} class="input" type="email" autocomplete="email" />
              ) : (
                <input {...shared} class="input" type="text" autocomplete="off" />
              )}
            </label>
          )
        })}
      </div>
    )
  }

  function defaultAction(section: PageSection) {
    let actions = (section.actions ?? []).filter((action) => !action.disabled)
    return actions.find((action) => action.primary && !action.danger) ?? (actions.length === 1 && !actions[0].danger ? actions[0] : undefined)
  }

  function Notice(section: PageSection) {
    return (
      <div class={`callout ext-notice ${toneClass(section.tone)}`} role={section.tone === 'error' || section.tone === 'warning' ? 'alert' : 'status'}>
        <Icon name={toneIcon(section.tone)} />
        <div class="stack-sm ext-notice-body">
          {section.title && <strong>{section.title}</strong>}
          <MarkdownText text={section.text ?? ''} />
        </div>
      </div>
    )
  }

  function Section(section: PageSection, index: number) {
    if (isNotice(section)) return <div key={index}>{Notice(section)}</div>
    let hasBody = Boolean(section.text || section.stats?.length || section.choices?.length || section.fields?.length || section.footnote)
    let tone = toneClass(section.tone)
    return (
      <section key={index} class={tone ? `card ext-section tone-${tone}` : 'card ext-section'}>
        <form
          class="ext-section-form"
          mix={on('submit', (event) => event.preventDefault())}
        >
          {(section.title || section.note) && (
            <div class="card-header ext-section-header">
              {section.title && <h2 class="card-title">{section.title}</h2>}
              {section.note && <span class="muted small ext-section-note">{section.note}</span>}
            </div>
          )}
          {(section.text || section.stats?.length) && (
            <div class="card-body ext-section-body">
              {section.text && <MarkdownText text={section.text} />}
              {section.stats && section.stats.length > 0 && <Stats stats={section.stats} />}
            </div>
          )}
          {section.table && <Table table={section.table} />}
          {(section.choices?.length || section.fields?.length || section.footnote) && (
            <div class="card-body ext-section-body">
              {section.choices && section.choices.length > 0 && Choices(index, section.choices)}
              {section.fields && section.fields.length > 0 && Fields(index, section.fields)}
              {section.footnote && <MarkdownText class="ext-footnote" text={section.footnote} />}
            </div>
          )}
          {section.actions && section.actions.length > 0 && (
            <div class={hasBody || section.table ? 'card-footer ext-actions' : 'card-body ext-actions'}>{section.actions.map((action) => ActionButton(index, action))}</div>
          )}
        </form>
      </section>
    )
  }

  function closeConfirm() {
    confirming = null
    handle.update()
  }

  async function confirmPressed() {
    let pressed = confirming
    confirming = null
    handle.update()
    if (pressed) await perform(pressed)
  }

  let shown = handle.props.page

  return () => {
    if (handle.props.page !== shown) {
      shown = handle.props.page
      page = shown
      edited.clear()
      clearTimeout(slowTimer)
      pending = null
      slow = false
      confirming = null
    }
    let asked = confirming
    return (
      <div class={handle.props.nested ? 'ext-page nested' : 'ext-page'}>
        {page.sections.length === 0 ? <p class="muted">Nothing to show here yet.</p> : page.sections.map((section, index) => Section(section, index))}
        <ConfirmDialog
          open={Boolean(asked?.action.danger)}
          title={asked?.action.label ?? ''}
          body={asked?.action.confirm ?? ''}
          confirmLabel={asked?.action.label ?? ''}
          confirmIcon="alert"
          onConfirm={confirmPressed}
          onClose={closeConfirm}
        />
        <Dialog
          open={Boolean(asked && !asked.action.danger)}
          onClose={closeConfirm}
          title={asked?.action.label ?? ''}
          footer={
            <>
              <button type="button" class="btn btn-ghost" mix={on('click', closeConfirm)}>
                Cancel
              </button>
              <button type="button" class="btn btn-primary" autofocus={prefersAutofocus()} mix={on('click', confirmPressed)}>
                {asked?.action.label}
              </button>
            </>
          }
        >
          <p class="muted">{asked?.action.confirm}</p>
        </Dialog>
      </div>
    )
  }
}
