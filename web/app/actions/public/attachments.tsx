import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { ApiError, failureMessage } from './api.ts'
import { Icon } from './icons.tsx'
import { splitAttachments, type SentFile } from './session-format.ts'
import { currentSessionSandbox, formatBytes, Lightbox } from './session-images.tsx'

export const maxAttachmentBytes = 50 << 20

type Status = 'waiting' | 'uploading' | 'ready' | 'failed'

export interface Attachment {
  id: number
  file: File
  name: string
  preview?: string
  status: Status
  progress: number
  sandboxId?: string
  path?: string
  error?: string
  request?: Promise<string>
}

let nextId = 0

function pastedName(file: File, index: number) {
  if (file.name && file.name !== 'image.png' && file.name !== 'image.jpeg') return file.name
  let extension = file.type.split('/')[1]?.replace('jpeg', 'jpg').replace(/[^a-z0-9]/g, '') || 'png'
  let stamp = new Date().toISOString().slice(0, 19).replace(/[-:]/g, '').replace('T', '-')
  return `pasted-${stamp}${index ? `-${index + 1}` : ''}.${extension}`
}

function upload(sandboxId: string, file: File, name: string, onProgress: (fraction: number) => void) {
  return new Promise<string>((resolve, reject) => {
    let request = new XMLHttpRequest()
    request.open('POST', `/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/uploads?name=${encodeURIComponent(name)}`)
    request.withCredentials = true
    request.setRequestHeader('Accept', 'application/json')
    request.upload.addEventListener('progress', (event) => {
      if (event.lengthComputable) onProgress(event.loaded / event.total)
    })
    request.addEventListener('load', () => {
      let data: { path?: string; error?: string } = {}
      try {
        data = JSON.parse(request.responseText)
      } catch {}
      if (request.status >= 200 && request.status < 300 && data.path) resolve(data.path)
      else reject(new ApiError(request.status, data.error ?? `Upload failed (${request.status})`))
    })
    request.addEventListener('error', () => reject(new ApiError(0, 'Could not reach the ent server.')))
    request.send(file)
  })
}

export class AttachmentList {
  items: Attachment[] = []
  private changed: () => void

  constructor(changed: () => void) {
    this.changed = changed
  }

  get uploading() {
    return this.items.some((item) => item.status === 'uploading')
  }

  add(files: File[], sandboxId?: string) {
    files.forEach((file, index) => {
      let name = pastedName(file, index)
      let tooLarge = file.size > maxAttachmentBytes
      let item: Attachment = {
        id: ++nextId,
        file,
        name,
        preview: file.type.startsWith('image/') && !tooLarge ? URL.createObjectURL(file) : undefined,
        status: tooLarge ? 'failed' : 'waiting',
        progress: 0,
        error: tooLarge ? `Larger than ${formatBytes(maxAttachmentBytes)}` : undefined,
      }
      this.items.push(item)
      if (sandboxId && !tooLarge) this.start(item, sandboxId).catch(() => {})
    })
    this.changed()
  }

  remove(id: number) {
    let item = this.items.find((candidate) => candidate.id === id)
    if (item?.preview) URL.revokeObjectURL(item.preview)
    this.items = this.items.filter((candidate) => candidate.id !== id)
    this.changed()
  }

  clear() {
    for (let item of this.items) if (item.preview) URL.revokeObjectURL(item.preview)
    this.items = []
    this.changed()
  }

  retry(id: number, sandboxId: string) {
    let item = this.items.find((candidate) => candidate.id === id)
    if (item && item.file.size <= maxAttachmentBytes) this.start(item, sandboxId).catch(() => {})
  }

  private start(item: Attachment, sandboxId: string) {
    if (item.sandboxId === sandboxId && item.request && item.status !== 'failed') return item.request
    item.sandboxId = sandboxId
    item.status = 'uploading'
    item.progress = 0
    item.path = undefined
    item.error = undefined
    let request = upload(sandboxId, item.file, item.name, (fraction) => {
      item.progress = fraction
      this.changed()
    }).then(
      (path) => {
        if (item.request !== request) return path
        item.path = path
        item.status = 'ready'
        if (item.preview) rememberSentThumbWidth(sandboxId, path, item.file)
        this.changed()
        return path
      },
      (error: unknown) => {
        if (item.request === request) {
          item.status = 'failed'
          item.error = failureMessage('Upload failed', error)
          this.changed()
        }
        throw error
      },
    )
    item.request = request
    this.changed()
    return request
  }

  async paths(sandboxId: string) {
    let tooLarge = this.items.find((item) => item.file.size > maxAttachmentBytes)
    if (tooLarge) throw new Error(`${tooLarge.name} is larger than ${formatBytes(maxAttachmentBytes)}. Remove it to send.`)
    try {
      return await Promise.all(this.items.map((item) => this.start(item, sandboxId)))
    } catch (error) {
      throw new Error(`Could not upload ${this.items.find((item) => item.status === 'failed')?.name ?? 'a file'}: ${error instanceof Error ? error.message : String(error)}`)
    }
  }
}

export function withAttachments(text: string, paths: string[]) {
  return [text.trim(), paths.join('\n')].filter(Boolean).join('\n\n')
}

export function clipboardFiles(event: ClipboardEvent) {
  let data = event.clipboardData
  if (!data || data.files.length === 0) return []
  let types = Array.from(data.types)
  if (types.includes('text/html') && types.includes('text/plain') && (data.getData('text/plain') ?? '').trim()) return []
  return Array.from(data.files)
}

export function carriesFiles(event: DragEvent) {
  return Array.from(event.dataTransfer?.types ?? []).includes('Files')
}

export function chooseFiles(onFiles: (files: File[]) => void) {
  let input = document.createElement('input')
  input.type = 'file'
  input.multiple = true
  input.style.display = 'none'
  input.addEventListener('change', () => {
    let files = Array.from(input.files ?? [])
    input.remove()
    if (files.length) onFiles(files)
  })
  input.addEventListener('cancel', () => input.remove())
  document.body.append(input)
  input.click()
}

export function watchPageDrops(signal: AbortSignal, onDragging: (dragging: boolean) => void, onFiles: (files: File[]) => void) {
  let depth = 0
  let reset = () => {
    depth = 0
    onDragging(false)
  }
  document.addEventListener(
    'dragenter',
    (event) => {
      if (!carriesFiles(event)) return
      event.preventDefault()
      if (depth++ === 0) onDragging(true)
    },
    { signal },
  )
  document.addEventListener(
    'dragover',
    (event) => {
      if (!carriesFiles(event)) return
      event.preventDefault()
      if (event.dataTransfer) event.dataTransfer.dropEffect = 'copy'
    },
    { signal },
  )
  document.addEventListener(
    'dragleave',
    (event) => {
      if (!carriesFiles(event)) return
      depth = Math.max(0, depth - 1)
      if (depth === 0) onDragging(false)
    },
    { signal },
  )
  document.addEventListener(
    'drop',
    (event) => {
      if (!carriesFiles(event)) return
      event.preventDefault()
      reset()
      let files = Array.from(event.dataTransfer?.files ?? [])
      if (files.length) onFiles(files)
    },
    { signal },
  )
  window.addEventListener('blur', reset, { signal })
}

export function dropZone(onDragging: (dragging: boolean) => void, onFiles: (files: File[]) => void) {
  let depth = 0
  return [
    on<HTMLDivElement, 'dragenter'>('dragenter', (event) => {
      if (!carriesFiles(event)) return
      event.preventDefault()
      if (depth++ === 0) onDragging(true)
    }),
    on<HTMLDivElement, 'dragover'>('dragover', (event) => {
      if (!carriesFiles(event)) return
      event.preventDefault()
      if (event.dataTransfer) event.dataTransfer.dropEffect = 'copy'
    }),
    on<HTMLDivElement, 'dragleave'>('dragleave', (event) => {
      if (!carriesFiles(event)) return
      depth = Math.max(0, depth - 1)
      if (depth === 0) onDragging(false)
    }),
    on<HTMLDivElement, 'drop'>('drop', (event) => {
      if (!carriesFiles(event)) return
      event.preventDefault()
      event.stopPropagation()
      depth = 0
      onDragging(false)
      let files = Array.from(event.dataTransfer?.files ?? [])
      if (files.length) onFiles(files)
    }),
  ]
}

function extensionOf(name: string) {
  let dot = name.lastIndexOf('.')
  return dot > 0 ? name.slice(dot + 1, dot + 5).toUpperCase() : 'FILE'
}

export function AttachmentStrip(handle: Handle<{ items: Attachment[]; onRemove: (id: number) => void; onRetry?: (id: number) => void }>) {
  let preview: Attachment | null = null

  function show(item: Attachment | null) {
    preview = item
    handle.update()
  }

  return () => {
    let { items, onRemove, onRetry } = handle.props
    if (preview && !items.includes(preview)) preview = null
    if (items.length === 0) return null
    return (
      <>
      <ul class="attachments" aria-label="Attached files">
        {items.map((item) => {
          let label = item.status === 'failed' ? `${item.name}: ${item.error ?? 'upload failed'}` : item.status === 'uploading' ? `${item.name}, uploading` : item.name
          return (
            <li
              key={item.id}
              class="attachment"
              data-kind={item.preview ? 'image' : 'file'}
              data-status={item.status}
              title={label}
              style={{ '--progress': `${Math.round(item.progress * 100)}%` }}
            >
              {item.preview ? (
                <button type="button" class="attachment-open" aria-label={`View ${item.name}`} mix={on('click', () => show(item))}>
                  <img class="attachment-thumb" src={item.preview} alt="" draggable={false} />
                </button>
              ) : (
                <span class="attachment-file">
                  <span class="attachment-ext">{extensionOf(item.name)}</span>
                  <span class="attachment-meta">
                    <AttachmentName name={item.name} />
                    <span class="attachment-size">{item.status === 'failed' ? item.error ?? 'Upload failed' : formatBytes(item.file.size)}</span>
                  </span>
                </span>
              )}
              {item.status === 'uploading' && <span class="attachment-progress" aria-hidden="true" />}
              {item.status === 'failed' && (
                <button
                  type="button"
                  class="attachment-failed"
                  aria-label={`Retry ${item.name}`}
                  title={`${item.error ?? 'Upload failed'}. Click to retry.`}
                  disabled={!onRetry || item.file.size > maxAttachmentBytes}
                  mix={on('click', () => onRetry?.(item.id))}
                >
                  <Icon name="alert" size={14} />
                </button>
              )}
              <button type="button" class="attachment-remove" aria-label={`Remove ${item.name}`} title="Remove" mix={on('click', () => onRemove(item.id))}>
                <Icon name="x" size={11} />
              </button>
            </li>
          )
        })}
      </ul>
      {preview?.preview && <Lightbox src={preview.preview} caption={preview.name} onClose={() => show(null)} />}
      </>
    )
  }
}

function sentFileUrl(sandboxId: string, file: SentFile) {
  return `/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/uploads/${file.dir}/${encodeURIComponent(file.name)}`
}

function isImageName(name: string) {
  return /\.(png|jpe?g|gif|webp)$/i.test(name)
}

const sentThumbHeight = 110
const sentThumbWidths = new Map<string, number>()

function sentThumbWidth(naturalWidth: number, naturalHeight: number) {
  if (!naturalWidth || !naturalHeight) return sentThumbHeight
  return Math.round(Math.min(258, Math.max(62, (sentThumbHeight * naturalWidth) / naturalHeight)))
}

function rememberSentThumbWidth(sandboxId: string, path: string, file: File) {
  let sent = splitAttachments(path).files[0]
  if (!sent || typeof createImageBitmap !== 'function') return
  let src = sentFileUrl(sandboxId, sent)
  createImageBitmap(file).then(
    (bitmap) => {
      if (!sentThumbWidths.has(src)) sentThumbWidths.set(src, sentThumbWidth(bitmap.width, bitmap.height))
      bitmap.close()
    },
    () => {},
  )
}

function SentThumb(handle: Handle<{ src: string; name: string; onOpen: () => void }>) {
  let failed = false
  return () => {
    let { src, name, onOpen } = handle.props
    if (failed) return <SentChip name={name} />
    return (
      <button type="button" class="attachment sent" data-kind="image" title={name} aria-label={`Open ${name}`} mix={on('click', onOpen)}>
        <img
          class="attachment-thumb"
          src={src}
          alt=""
          loading="lazy"
          style={{ width: `${sentThumbWidths.get(src) ?? sentThumbHeight}px` }}
          mix={[
            on('load', (event) => {
              let image = event.currentTarget
              let width = sentThumbWidth(image.naturalWidth, image.naturalHeight)
              if (sentThumbWidths.get(src) === width) return
              sentThumbWidths.set(src, width)
              handle.update()
            }),
            on('error', () => {
              failed = true
              handle.update()
            }),
          ]}
        />
      </button>
    )
  }
}

const keptNameEnd = 12

function AttachmentName(handle: Handle<{ name: string }>) {
  return () => {
    let { name } = handle.props
    if (name.length <= keptNameEnd + 4) return <span class="attachment-name">{name}</span>
    return (
      <span class="attachment-name">
        <span class="attachment-name-start">{name.slice(0, -keptNameEnd)}</span>
        <span class="attachment-name-end">{name.slice(-keptNameEnd)}</span>
      </span>
    )
  }
}

function SentChip(handle: Handle<{ name: string; href?: string }>) {
  return () => {
    let { name, href } = handle.props
    let body = (
      <span class="attachment-file">
        <span class="attachment-ext">{extensionOf(name)}</span>
        <span class="attachment-meta">
          <AttachmentName name={name} />
          <span class="attachment-size">{href ? 'Download' : 'Attached file'}</span>
        </span>
      </span>
    )
    return href ? (
      <a class="attachment sent" data-kind="file" href={href} download={name} title={`Download ${name}`}>
        {body}
      </a>
    ) : (
      <span class="attachment sent" data-kind="file" title={name}>
        {body}
      </span>
    )
  }
}

export function SentAttachments(handle: Handle<{ files: SentFile[] }>) {
  let preview: { src: string; name: string } | null = null
  return () => {
    let { files } = handle.props
    let sandboxId = currentSessionSandbox()
    let pictures = sandboxId ? files.filter((file) => isImageName(file.name)).map((file) => ({ src: sentFileUrl(sandboxId, file), caption: file.name })) : []
    return (
      <div class="attachments sent-attachments">
        {files.map((file) => {
          let href = sandboxId ? sentFileUrl(sandboxId, file) : undefined
          if (href && isImageName(file.name)) {
            return (
              <SentThumb
                key={file.dir + file.name}
                src={href}
                name={file.name}
                onOpen={() => {
                  preview = { src: href!, name: file.name }
                  handle.update()
                }}
              />
            )
          }
          return <SentChip key={file.dir + file.name} name={file.name} href={href} />
        })}
        {preview && (
          <Lightbox
            src={preview.src}
            caption={preview.name}
            pictures={pictures}
            start={Math.max(0, pictures.findIndex((picture) => picture.src === preview?.src))}
            onClose={() => {
              preview = null
              handle.update()
            }}
          />
        )}
      </div>
    )
  }
}
