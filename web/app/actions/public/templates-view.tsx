import { clientEntry, on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { formatDate, sizeSummary, timeAgo } from './format.ts'
import { Icon } from './icons.tsx'
import { subscribe, upsert } from './live.ts'
import { byTemplateName, versionLabel } from './templates.ts'
import { toast } from './toast.ts'
import type { Template } from './types.ts'
import { CodeBlock, ConfirmDialog } from './ui.tsx'

function TemplateState(handle: Handle<{ template: Template }>) {
  return () => {
    let { template } = handle.props
    if (template.state === 'saving') {
      return (
        <span class="pill tone-creating" data-transitional="">
          <span class="dot" />
          {template.version > 0 ? `Saving v${template.version + 1}` : 'Saving'}
        </span>
      )
    }
    if (template.state === 'failed') {
      return (
        <span class="pill tone-error">
          <span class="dot" />
          Failed
        </span>
      )
    }
    return null
  }
}

function hasSize(template: Template) {
  return Boolean(template.cpus && template.memoryMB && template.diskGB)
}

export const TemplatesView = clientEntry(
  import.meta.url,
  function TemplatesView(handle: Handle<{ templates: Template[]; currentUserId: string; admin: boolean; now: number; zone: string }>) {
    let templates = [...handle.props.templates].sort(byTemplateName)
    let now = handle.props.now
    let deleting: Template | null = null

    handle.queueTask(() => {
      now = Date.now()
      subscribe((event) => {
        if (event.type === 'template') {
          let template = event.template
          if (template.userId && template.userId !== handle.props.currentUserId) return
          templates = upsert(templates, template, byTemplateName)
          now = Date.now()
          handle.update()
        } else if (event.type === 'template.deleted') {
          templates = templates.filter((template) => template.id !== event.deleted)
          handle.update()
        } else if (event.type === 'resync') {
          reload()
        }
      }, handle.signal)
      let timer = setInterval(() => {
        now = Date.now()
        handle.update()
      }, 30_000)
      handle.signal.addEventListener('abort', () => clearInterval(timer))
      handle.update()
    })

    async function reload() {
      try {
        templates = ((await api<Template[]>('/api/v1/templates')) ?? []).sort(byTemplateName)
        handle.update()
      } catch {}
    }

    async function remove(template: Template) {
      try {
        await api(`/api/v1/templates/${encodeURIComponent(template.id)}`, { method: 'DELETE' })
        templates = templates.filter((existing) => existing.id !== template.id)
        toast.success(`Deleted ${template.name}`, 'Sandboxes made from it keep running.')
      } catch (caught) {
        toast.error(`Could not delete ${template.name}`, errorMessage(caught))
      }
      deleting = null
      handle.update()
    }

    return () => {
      let { admin } = handle.props
      return (
        <div class="page templates-page">
          <div class="page-header">
            <div>
              <h1 class="page-title">Templates</h1>
              <p class="page-subtitle">Frozen copies of a prepared sandbox. New sandboxes and routine runs start from them in seconds.</p>
            </div>
          </div>

          {templates.length === 0 ? (
            <div class="card empty">
              <div class="empty-icon">
                <Icon name="template" size={24} />
              </div>
              <h2>No templates yet</h2>
              <p>
                Prepare a sandbox once: clone the repo, install dependencies and sign in where needed. Then open it and choose Save as template. Every
                sandbox made from the template starts from a copy of that disk, and an optional setup command brings it up to date on first boot.
              </p>
              <a class="btn btn-primary" href="/sandboxes">
                <Icon name="sandbox" size={15} />
                Go to sandboxes
              </a>
              <CodeBlock code={'bat template save salty-sloop web-stack\nbat new --from web-stack'} />
            </div>
          ) : (
            <div class="card table-card">
              <table class="table template-table">
                <thead>
                  <tr>
                    <th>Name</th>
                    <th>Version</th>
                    <th class="hide-sm">Source</th>
                    <th class="hide-md">Size</th>
                    <th class="hide-md worker-col">Worker</th>
                    <th class="hide-md">Setup</th>
                    <th class="hide-sm">Updated</th>
                    <th class="actions">
                      <span class="faint">Actions</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {templates.map((template) => (
                    <tr key={template.id}>
                      <td>
                        <div class="name-cell">
                          <div class="trigger-icon">
                            <Icon name="template" size={15} />
                          </div>
                          <div style={{ minWidth: 0 }}>
                            <div class="row">
                              <span class="name mono">{template.name}</span>
                              <TemplateState template={template} />
                            </div>
                            {template.error && (
                              <div class="sub template-error" title={template.error}>
                                {template.state === 'failed' ? template.error : `Last save failed, ${versionLabel(template.version)} kept: ${template.error}`}
                              </div>
                            )}
                          </div>
                        </div>
                      </td>
                      <td class="num nowrap">{versionLabel(template.version)}</td>
                      <td class="hide-sm nowrap">
                        {template.sourceName ? (
                          <a class="link mono" href={`/sandboxes/${encodeURIComponent(template.sourceName)}`}>
                            {template.sourceName}
                          </a>
                        ) : (
                          <span class="faint">—</span>
                        )}
                      </td>
                      <td class="hide-md">
                        {hasSize(template) ? (
                          <>
                            <div class="nowrap" style={{ textTransform: 'capitalize' }}>
                              {template.size || 'custom'}
                            </div>
                            <div class="sub num nowrap">{sizeSummary({ cpus: template.cpus ?? 0, memoryMB: template.memoryMB ?? 0, diskGB: template.diskGB ?? 0 })}</div>
                          </>
                        ) : (
                          <span class="faint">—</span>
                        )}
                      </td>
                      <td class="hide-md worker-col">
                        {!template.nodeName ? (
                          <span class="faint">—</span>
                        ) : admin ? (
                          <a class="muted truncate worker-cell" href={`/workers/${encodeURIComponent(template.nodeName)}`} title={template.nodeName}>
                            {template.nodeName}
                          </a>
                        ) : (
                          <span class="muted truncate worker-cell" title={template.nodeName}>
                            {template.nodeName}
                          </span>
                        )}
                      </td>
                      <td class="hide-md">
                        {template.setup ? (
                          <code class="template-setup truncate" title={template.setup}>
                            {template.setup}
                          </code>
                        ) : (
                          <span class="faint">None</span>
                        )}
                      </td>
                      <td class="hide-sm nowrap muted" title={formatDate(template.updatedAt, handle.props.zone)}>
                        {timeAgo(template.updatedAt, now)}
                      </td>
                      <td class="actions">
                        <div class="row-actions">
                          <button
                            type="button"
                            class="icon-btn danger"
                            title="Delete"
                            aria-label={`Delete ${template.name}`}
                            mix={on('click', () => {
                              deleting = template
                              handle.update()
                            })}
                          >
                            <Icon name="trash" size={15} />
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}

          <ConfirmDialog
            open={deleting !== null}
            title={`Delete ${deleting?.name ?? ''}?`}
            body="The saved disk is removed and new sandboxes can no longer start from it. Sandboxes already made from it are not affected. Routines that start from the template must be changed or deleted first."
            confirmLabel="Delete template"
            onClose={() => {
              deleting = null
              handle.update()
            }}
            onConfirm={async () => {
              if (deleting) await remove(deleting)
            }}
          />
        </div>
      )
    }
  },
)
