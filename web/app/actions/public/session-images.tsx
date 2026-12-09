import { on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { Icon } from './icons.tsx'
import type { SessionImage } from './types.ts'

let imageBase = ''

let sessionSandboxId = ''

export function currentSessionSandbox() {
  return sessionSandboxId
}

export function setImageBase(sandboxId: string, sessionId: string) {
  sessionSandboxId = sandboxId
  imageBase = `/api/v1/sandboxes/${encodeURIComponent(sandboxId)}/sessions/${encodeURIComponent(sessionId)}/images/`
}

export function setSharedImageBase(token: string) {
  imageBase = `/api/v1/shared/${encodeURIComponent(token)}/images/`
}

export function imageSource(image: SessionImage) {
  if (image.data) return `data:${image.mediaType};base64,${image.data}`
  return `${imageBase}${encodeURIComponent(image.ref)}`
}

export function formatBytes(bytes: number) {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

function SessionImageThumb(handle: Handle<{ image: SessionImage; small?: boolean; onOpen: (image: SessionImage) => void }>) {
  let requested = false
  let failed = false

  return () => {
    let { image, small, onOpen } = handle.props
    let deferred = !image.data
    if (deferred && !requested) {
      return (
        <button
          type="button"
          class={small ? 'image-load small' : 'image-load'}
          aria-label={`Load image, ${formatBytes(image.size)}`}
          mix={on('click', (event) => {
            event.stopPropagation()
            requested = true
            failed = false
            handle.update()
          })}
        >
          <Icon name="download" size={small ? 14 : 18} />
          <span class="image-load-title">{small ? formatBytes(image.size) : 'Load image'}</span>
          {!small && <span class="image-load-size">{formatBytes(image.size)} · too large to preview automatically</span>}
        </button>
      )
    }
    if (failed) {
      return (
        <button
          type="button"
          class={small ? 'image-load small' : 'image-load'}
          mix={on('click', (event) => {
            event.stopPropagation()
            failed = false
            handle.update()
          })}
        >
          <Icon name="alert" size={small ? 14 : 18} />
          <span class="image-load-title">Could not load image</span>
          {!small && <span class="image-load-size">Click to retry</span>}
        </button>
      )
    }
    return (
      <button
        type="button"
        class="image-thumb"
        aria-label="Open image"
        mix={on('click', (event) => {
          event.stopPropagation()
          onOpen(image)
        })}
      >
        <img
          src={imageSource(image)}
          alt="Screenshot"
          loading={deferred ? undefined : 'lazy'}
          mix={on('error', () => {
            failed = true
            handle.update()
          })}
        />
      </button>
    )
  }
}

export function Lightbox(handle: Handle<{ image?: SessionImage; src?: string; caption?: string; onClose: () => void }>) {
  let element: HTMLDivElement | null = null
  let opener: Element | null = null
  let size = ''
  let historyKey = `lightbox-${handle.id}`

  function ownsHistoryEntry() {
    return history.state?.batLightbox === historyKey
  }

  handle.queueTask(() => {
    opener = document.activeElement
    try {
      element?.showPopover()
    } catch {}
    element?.focus({ preventScroll: true })
    history.pushState({ ...history.state, batLightbox: historyKey }, '')
    window.addEventListener(
      'popstate',
      () => {
        if (!ownsHistoryEntry()) handle.props.onClose()
      },
      { signal: handle.signal },
    )
  })
  handle.signal.addEventListener('abort', () => {
    if (ownsHistoryEntry()) history.back()
    if (opener instanceof HTMLElement && opener.isConnected) opener.focus({ preventScroll: true })
  })

  return () => {
    let { image, src, caption, onClose } = handle.props
    let source = src ?? (image ? imageSource(image) : '')
    return (
      <div
        class="lightbox"
        popover="manual"
        role="dialog"
        aria-modal="true"
        aria-label={caption ? `Preview of ${caption}` : 'Image preview'}
        tabindex={-1}
        mix={[
          ref((node) => {
            element = node
          }),
          on('click', (event) => {
            event.stopPropagation()
            onClose()
          }),
          on('keydown', (event) => {
            if (event.key !== 'Escape') return
            event.preventDefault()
            event.stopPropagation()
            onClose()
          }),
        ]}
      >
        <figure class="lightbox-figure">
          <img
            src={source}
            alt={caption ? caption : 'Full size preview'}
            mix={on('load', (event) => {
              let { naturalWidth, naturalHeight } = event.currentTarget
              size = `${naturalWidth} × ${naturalHeight}`
              handle.update()
            })}
          />
          {(caption || size) && (
            <figcaption class="lightbox-caption">
              {caption && <span class="lightbox-name">{caption}</span>}
              {size && <span class="lightbox-size">{size}</span>}
            </figcaption>
          )}
        </figure>
        <button type="button" class="lightbox-close icon-btn" aria-label="Close preview" mix={on('click', onClose)}>
          <Icon name="x" size={18} />
        </button>
      </div>
    )
  }
}

export function ImageStrip(handle: Handle<{ images: SessionImage[]; small?: boolean; limit?: number }>) {
  let preview: SessionImage | null = null

  return () => {
    let { images, small, limit } = handle.props
    let shown = limit ? images.slice(-limit) : images
    if (shown.length === 0) return null
    return (
      <div class={small ? 'image-strip small' : 'image-strip'}>
        {shown.map((image, index) => (
          <SessionImageThumb
            key={image.ref || index}
            image={image}
            small={small}
            onOpen={(opened) => {
              preview = opened
              handle.update()
            }}
          />
        ))}
        {preview && (
          <Lightbox
            image={preview}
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

export function visibleResultText(text: string | undefined, images: SessionImage[] | undefined) {
  if (!images?.length) return text ?? ''
  return (text ?? '')
    .split('\n')
    .filter((line) => line.trim() !== '[image]')
    .join('\n')
    .trim()
}
