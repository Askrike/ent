import { on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { Icon } from './icons.tsx'
import type { SessionImage } from './types.ts'
import { quietBack } from './quiet-back.ts'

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
    let deferred = !image.data && !image.preview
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

const swipeDistance = 50
const tapSlop = 6
const maxZoomOverActualSize = 4
const wheelZoomRate = 0.002
const pinchWheelZoomRate = 0.01

type Point = { x: number; y: number }

function clamp(value: number, low: number, high: number) {
  return Math.min(Math.max(value, Math.min(low, high)), Math.max(low, high))
}

function distance(a: Point, b: Point) {
  return Math.hypot(a.x - b.x, a.y - b.y)
}

function midpoint(a: Point, b: Point) {
  return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }
}

export type Picture = { src: string; caption?: string }

export function Lightbox(
  handle: Handle<{ image?: SessionImage; images?: SessionImage[]; src?: string; caption?: string; pictures?: Picture[]; start?: number; onClose: () => void }>,
) {
  let element: HTMLDivElement | null = null
  let opener: Element | null = null
  let size = ''
  let historyKey = `lightbox-${handle.id}`
  let gallery: Picture[] = handle.props.images ? handle.props.images.map((image) => ({ src: imageSource(image) })) : (handle.props.pictures ?? [])
  let index = Math.max(0, handle.props.image && handle.props.images ? handle.props.images.indexOf(handle.props.image) : (handle.props.start ?? 0))
  let swipeStart: Point | null = null
  let picture: HTMLImageElement | null = null
  let scale = 1
  let offset = { x: 0, y: 0 }
  let paintedOffset = { x: 0, y: 0 }
  let pointers = new Map<number, Point>()
  let gesture: { scale: number; offset: Point; anchor: Point; spread: number } | null = null
  let pressStart: Point | null = null
  let dragged = false

  function zoomed() {
    return scale > 1.001
  }

  function actualSizeScale() {
    if (!picture || !picture.offsetWidth) return 1
    return picture.naturalWidth / picture.offsetWidth
  }

  function maxScale() {
    return Math.max(2, actualSizeScale() * maxZoomOverActualSize)
  }

  function zoomPercent() {
    let actual = actualSizeScale()
    return actual > 0 ? Math.round((scale / actual) * 100) : 100
  }

  function layoutCenter() {
    if (!picture) return { x: 0, y: 0 }
    let rect = picture.getBoundingClientRect()
    return { x: rect.left + rect.width / 2 - paintedOffset.x, y: rect.top + rect.height / 2 - paintedOffset.y }
  }

  function clampOffset() {
    if (!picture || !element || !zoomed()) {
      offset = { x: 0, y: 0 }
      return
    }
    let center = layoutCenter()
    let halfWidth = (picture.offsetWidth * scale) / 2
    let halfHeight = (picture.offsetHeight * scale) / 2
    offset = {
      x: clamp(offset.x, -(center.x - halfWidth), element.clientWidth - (center.x + halfWidth)),
      y: clamp(offset.y, -(center.y - halfHeight), element.clientHeight - (center.y + halfHeight)),
    }
  }

  function paint(animate = false) {
    if (!picture) return
    picture.style.transition = animate ? 'transform 180ms var(--ease)' : 'none'
    picture.style.transform = zoomed() ? `translate(${offset.x}px, ${offset.y}px) scale(${scale})` : ''
    paintedOffset = zoomed() ? { ...offset } : { x: 0, y: 0 }
    element?.toggleAttribute('data-zoomed', zoomed())
  }

  function zoomTo(next: number, around: Point, animate = false) {
    let previousZoomed = zoomed()
    let center = layoutCenter()
    let target = Math.min(Math.max(next, 1), maxScale())
    let ratio = target / scale
    offset = {
      x: around.x - center.x - ratio * (around.x - center.x - offset.x),
      y: around.y - center.y - ratio * (around.y - center.y - offset.y),
    }
    scale = target
    clampOffset()
    paint(animate)
    if (previousZoomed !== zoomed() || animate) handle.update()
    else updateZoomLabel()
  }

  function updateZoomLabel() {
    let label = element?.querySelector('.lightbox-zoom')
    if (label) label.textContent = `${zoomPercent()}%`
    else handle.update()
  }

  function resetZoom() {
    scale = 1
    offset = { x: 0, y: 0 }
    pointers.clear()
    gesture = null
    paint()
  }

  function toggleZoom(around: Point) {
    if (zoomed()) {
      zoomTo(1, around, true)
      return
    }
    let actual = actualSizeScale()
    zoomTo(actual > 1.25 ? actual : 2.5, around, true)
  }

  function startGesture() {
    let [first, second] = [...pointers.values()]
    if (!first) {
      gesture = null
      return
    }
    gesture = {
      scale,
      offset: { ...offset },
      anchor: second ? midpoint(first, second) : first,
      spread: second ? distance(first, second) : 0,
    }
  }

  function moveGesture() {
    let [first, second] = [...pointers.values()]
    if (!gesture || !first) return
    if (second && gesture.spread > 0) {
      let anchor = midpoint(first, second)
      scale = gesture.scale
      offset = { x: gesture.offset.x + anchor.x - gesture.anchor.x, y: gesture.offset.y + anchor.y - gesture.anchor.y }
      zoomTo(gesture.scale * (distance(first, second) / gesture.spread), anchor)
      return
    }
    if (!zoomed()) return
    offset = { x: gesture.offset.x + first.x - gesture.anchor.x, y: gesture.offset.y + first.y - gesture.anchor.y }
    clampOffset()
    paint()
  }

  function keepFocusInside(event: KeyboardEvent) {
    if (!element) return
    let stops = [...element.querySelectorAll<HTMLElement>('button')]
    if (stops.length === 0) return
    let at = stops.indexOf(document.activeElement as HTMLElement)
    let next = event.shiftKey ? (at <= 0 ? stops.length - 1 : at - 1) : (at + 1) % stops.length
    event.preventDefault()
    stops[next]!.focus()
  }

  function browsing() {
    return gallery.length > 1
  }

  function step(offset: number) {
    if (!browsing()) return
    index = (index + offset + gallery.length) % gallery.length
    size = ''
    resetZoom()
    preloadNeighbors()
    handle.update()
  }

  function preloadNeighbors() {
    if (!browsing()) return
    for (let offset of [1, -1]) {
      let neighbor = gallery[(index + offset + gallery.length) % gallery.length]
      if (neighbor) new Image().src = neighbor.src
    }
  }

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
    preloadNeighbors()
    element?.addEventListener(
      'wheel',
      (event) => {
        event.preventDefault()
        let pixels = event.deltaMode === 1 ? event.deltaY * 16 : event.deltaY
        let rate = event.ctrlKey ? pinchWheelZoomRate : wheelZoomRate
        zoomTo(scale * Math.exp(-pixels * rate), { x: event.clientX, y: event.clientY })
      },
      { passive: false, signal: handle.signal },
    )
    window.addEventListener(
      'resize',
      () => {
        resetZoom()
        handle.update()
      },
      { signal: handle.signal },
    )
  })
  handle.signal.addEventListener('abort', () => {
    if (ownsHistoryEntry()) quietBack()
    if (opener instanceof HTMLElement && opener.isConnected) opener.focus({ preventScroll: true })
  })

  return () => {
    let { image, onClose } = handle.props
    let shown = browsing() ? gallery[index] : undefined
    let source = shown?.src ?? handle.props.src ?? (image ? imageSource(image) : '')
    let caption = shown ? shown.caption : handle.props.caption
    let position = browsing() ? `${index + 1} / ${gallery.length}` : ''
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
            let middle = { x: window.innerWidth / 2, y: window.innerHeight / 2 }
            if (event.key === '+' || event.key === '=' || event.key === '-' || event.key === '0') {
              event.preventDefault()
              event.stopPropagation()
              if (event.key === '0') zoomTo(1, middle, true)
              else zoomTo(scale * (event.key === '-' ? 1 / 1.5 : 1.5), middle, true)
              return
            }
            if (event.key === 'ArrowLeft' || event.key === 'ArrowRight') {
              if (!browsing()) return
              event.preventDefault()
              event.stopPropagation()
              step(event.key === 'ArrowRight' ? 1 : -1)
              return
            }
            if (event.key === 'Tab') {
              keepFocusInside(event)
              return
            }
            if (event.key !== 'Escape') return
            event.preventDefault()
            event.stopPropagation()
            onClose()
          }),
          on('touchstart', (event) => {
            let touch = event.touches[0]
            swipeStart = event.touches.length === 1 && touch && !zoomed() ? { x: touch.clientX, y: touch.clientY } : null
          }),
          on('touchend', (event) => {
            let touch = event.changedTouches[0]
            if (!swipeStart || !touch || zoomed()) return
            let dx = touch.clientX - swipeStart.x
            let dy = touch.clientY - swipeStart.y
            swipeStart = null
            if (Math.abs(dx) < swipeDistance || Math.abs(dx) < Math.abs(dy) * 1.5) return
            event.preventDefault()
            step(dx < 0 ? 1 : -1)
          }),
        ]}
      >
        <figure class="lightbox-figure">
          <img
            src={source}
            alt={caption ? caption : 'Full size preview'}
            draggable={false}
            mix={[
              ref((node) => {
                picture = node
              }),
              on('load', (event) => {
                let { naturalWidth, naturalHeight } = event.currentTarget
                size = `${naturalWidth} × ${naturalHeight}`
                handle.update()
              }),
              on('pointerdown', (event) => {
                if (event.button !== 0) return
                event.preventDefault()
                if (pointers.size === 0) {
                  pressStart = { x: event.clientX, y: event.clientY }
                  dragged = false
                }
                pointers.set(event.pointerId, { x: event.clientX, y: event.clientY })
                if (pointers.size > 1) dragged = true
                event.currentTarget.setPointerCapture(event.pointerId)
                startGesture()
              }),
              on('pointermove', (event) => {
                if (!pointers.has(event.pointerId)) return
                pointers.set(event.pointerId, { x: event.clientX, y: event.clientY })
                if (pressStart && distance(pressStart, { x: event.clientX, y: event.clientY }) > tapSlop) dragged = true
                if (dragged) moveGesture()
              }),
              on('pointerup', (event) => {
                pointers.delete(event.pointerId)
                startGesture()
              }),
              on('pointercancel', (event) => {
                pointers.delete(event.pointerId)
                dragged = true
                startGesture()
              }),
              on('click', (event) => {
                event.stopPropagation()
                if (dragged) return
                toggleZoom({ x: event.clientX, y: event.clientY })
              }),
            ]}
          />
          {(caption || size || position) && (
            <figcaption class="lightbox-caption">
              {position && (
                <span class="lightbox-position" aria-live="polite">
                  {position}
                </span>
              )}
              {caption && <span class="lightbox-name">{caption}</span>}
              {size && <span class="lightbox-size">{size}</span>}
              {zoomed() && <span class="lightbox-zoom">{`${zoomPercent()}%`}</span>}
            </figcaption>
          )}
        </figure>
        {browsing() && (
          <button
            type="button"
            class="lightbox-step icon-btn"
            data-direction="previous"
            aria-label="Previous image"
            mix={on('click', (event) => {
              event.stopPropagation()
              step(-1)
            })}
          >
            <Icon name="chevronLeft" size={20} />
          </button>
        )}
        {browsing() && (
          <button
            type="button"
            class="lightbox-step icon-btn"
            data-direction="next"
            aria-label="Next image"
            mix={on('click', (event) => {
              event.stopPropagation()
              step(1)
            })}
          >
            <Icon name="chevronRight" size={20} />
          </button>
        )}
        <button type="button" class="lightbox-close icon-btn" aria-label="Close preview" mix={on('click', onClose)}>
          <Icon name="x" size={18} />
        </button>
      </div>
    )
  }
}

type OpenedImage = { image: SessionImage; images: SessionImage[]; id: number }

let showInHost: ((opened: OpenedImage | null) => void) | null = null
let openedCount = 0

export function LightboxHost(handle: Handle) {
  let opened: OpenedImage | null = null
  let show = (next: OpenedImage | null) => {
    opened = next
    handle.update()
  }
  showInHost = show
  handle.signal.addEventListener('abort', () => {
    if (showInHost === show) showInHost = null
  })
  let leaveClosedPreviewEntry = () => {
    if (!opened && history.state?.batLightbox) quietBack()
  }
  handle.queueTask(() => {
    leaveClosedPreviewEntry()
    window.addEventListener('popstate', () => setTimeout(leaveClosedPreviewEntry), { signal: handle.signal })
  })

  return () => (opened ? <Lightbox key={opened.id} image={opened.image} images={opened.images} onClose={() => show(null)} /> : null)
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
              if (showInHost) {
                showInHost({ image: opened, images, id: ++openedCount })
                return
              }
              preview = opened
              handle.update()
            }}
          />
        ))}
        {preview && (
          <Lightbox
            image={preview}
            images={images}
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
