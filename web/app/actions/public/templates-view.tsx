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
import { every } from './poll.ts'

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
      every(30_000, handle.signal, () => {
        now = Date.now()
        handle.update()
      })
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
        <div class="page page-narrow templates-page">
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
              <CodeBlock code={'ent template save mossy-oak web-stack\nent new --from web-stack'} />
            </div>
          ) : (
            <ul class="card row-list template-list" aria-label="Templates">
              {templates.map((template) => (
                <li key={template.id} class="list-row template-row">
                  <span class="list-row-icon">
                    <Icon name="template" size={15} />
                  </span>
                  <div class="list-row-main">
                    <div class="list-row-title">
                      <span class="list-row-name truncate">{template.name}</span>
                      <TemplateState template={template} />
                    </div>
                    <div class="list-row-meta">
                      <span class="num">{versionLabel(template.version)}</span>
                      {hasSize(template) && <span class="list-row-size">{template.size || 'custom'}</span>}
                      {hasSize(template) && (
                        <span class="num">{sizeSummary({ cpus: template.cpus ?? 0, memoryMB: template.memoryMB ?? 0, diskGB: template.diskGB ?? 0 })}</span>
                      )}
                      {template.clean && <span>clean</span>}
                      {template.sourceName && (
                        <span class="truncate">
                          {'from '}
                          <a class="link" href={`/sandboxes/${encodeURIComponent(template.sourceName)}`}>
                            {template.sourceName}
                          </a>
                        </span>
                      )}
                      {template.nodeName &&
                        (admin ? (
                          <a class="truncate worker-cell" href={`/workers/${encodeURIComponent(template.nodeName)}`} title={template.nodeName}>
                            {template.nodeName}
                          </a>
                        ) : (
                          <span class="truncate worker-cell" title={template.nodeName}>
                            {template.nodeName}
                          </span>
                        ))}
                      <span class="list-row-optional" title={formatDate(template.updatedAt, handle.props.zone)}>updated {timeAgo(template.updatedAt, now)}</span>
                    </div>
                    {template.setup && (
                      <code class="template-setup truncate" title={template.setup}>
                        {template.setup}
                      </code>
                    )}
                    {template.error && (
                      <div class="list-row-note danger-text template-error" title={template.error}>
                        {template.state === 'failed' ? template.error : `Last save failed, ${versionLabel(template.version)} kept: ${template.error}`}
                      </div>
                    )}
                  </div>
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
                    {template.version > 0 && (
                      <a class="btn btn-sm" href={`/sandboxes?from=${encodeURIComponent(template.name)}`}>
                        <Icon name="plus" size={13} />
                        New sandbox
                      </a>
                    )}
                  </div>
                </li>
              ))}
            </ul>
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
