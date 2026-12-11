import { on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { chooseFiles } from './attachments.tsx'
import { Icon } from './icons.tsx'
import { Dialog, Spinner } from './ui.tsx'

let cameraCheck: Promise<boolean> | null = null

function deviceHasCamera() {
  cameraCheck ??= (async () => {
    try {
      if (!navigator.mediaDevices?.enumerateDevices) return false
      let devices = await navigator.mediaDevices.enumerateDevices()
      return devices.some((device) => device.kind === 'videoinput')
    } catch {
      return false
    }
  })()
  return cameraCheck
}

function touchDevice() {
  return window.matchMedia('(pointer: coarse)').matches
}

function photoName() {
  let stamp = new Date().toISOString().slice(0, 19).replace(/[-:]/g, '').replace('T', '-')
  return `photo-${stamp}.jpg`
}

function nativeCamera(onFiles: (files: File[]) => void) {
  let input = document.createElement('input')
  input.type = 'file'
  input.accept = 'image/*'
  input.setAttribute('capture', 'environment')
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

function CameraDialog(handle: Handle<{ open: boolean; onClose: () => void; onPhoto: (file: File) => void }>) {
  let video: HTMLVideoElement | null = null
  let stream: MediaStream | null = null
  let cameras: MediaDeviceInfo[] = []
  let cameraIndex = 0
  let state: 'starting' | 'live' | 'taken' | 'failed' = 'starting'
  let error = ''
  let still: { url: string; blob: Blob } | null = null
  let wasOpen = false

  function stopStream() {
    stream?.getTracks().forEach((track) => track.stop())
    stream = null
  }

  function dropStill() {
    if (still) URL.revokeObjectURL(still.url)
    still = null
  }

  async function start() {
    stopStream()
    state = 'starting'
    handle.update()
    try {
      let deviceId = cameras[cameraIndex]?.deviceId
      stream = await navigator.mediaDevices.getUserMedia({
        video: deviceId ? { deviceId: { exact: deviceId }, width: { ideal: 1920 }, height: { ideal: 1080 } } : { width: { ideal: 1920 }, height: { ideal: 1080 } },
        audio: false,
      })
      if (!handle.props.open) {
        stopStream()
        return
      }
      cameras = (await navigator.mediaDevices.enumerateDevices()).filter((device) => device.kind === 'videoinput')
      let active = stream.getVideoTracks()[0]?.getSettings().deviceId
      let found = cameras.findIndex((camera) => camera.deviceId === active)
      if (found >= 0) cameraIndex = found
      state = 'live'
      handle.update()
      handle.queueTask(() => {
        if (video && stream) {
          video.srcObject = stream
          video.play().catch(() => {})
        }
      })
    } catch (caught) {
      state = 'failed'
      let name = caught instanceof DOMException ? caught.name : ''
      error =
        name === 'NotAllowedError'
          ? 'Camera access is blocked. Allow it in your browser’s site settings and try again.'
          : name === 'NotFoundError' || name === 'OverconstrainedError'
            ? 'No camera was found on this device.'
            : name === 'NotReadableError'
              ? 'The camera is in use by another app.'
              : 'Could not start the camera.'
      handle.update()
    }
  }

  function capture() {
    if (!video || !video.videoWidth) return
    let canvas = document.createElement('canvas')
    canvas.width = video.videoWidth
    canvas.height = video.videoHeight
    canvas.getContext('2d')?.drawImage(video, 0, 0)
    canvas.toBlob(
      (blob) => {
        if (!blob) return
        dropStill()
        still = { url: URL.createObjectURL(blob), blob }
        state = 'taken'
        stopStream()
        handle.update()
      },
      'image/jpeg',
      0.9,
    )
  }

  function close() {
    stopStream()
    dropStill()
    handle.props.onClose()
  }

  function usePhoto() {
    if (!still) return
    handle.props.onPhoto(new File([still.blob], photoName(), { type: 'image/jpeg' }))
    close()
  }

  handle.signal.addEventListener('abort', () => {
    stopStream()
    dropStill()
  })

  return () => {
    let { open } = handle.props
    if (open && !wasOpen) handle.queueTask(start)
    if (!open && wasOpen) {
      stopStream()
      dropStill()
    }
    wasOpen = open
    let facingUser = !/back|rear|environment/i.test(cameras[cameraIndex]?.label ?? '')
    return (
      <Dialog
        open={open}
        onClose={close}
        title="Take a photo"
        footer={
          state === 'taken' ? (
            <>
              <button
                type="button"
                class="btn"
                mix={on('click', () => {
                  dropStill()
                  start()
                })}
              >
                Retake
              </button>
              <button type="button" class="btn btn-primary" mix={on('click', usePhoto)}>
                Attach photo
              </button>
            </>
          ) : (
            <button type="button" class="btn" mix={on('click', close)}>
              Cancel
            </button>
          )
        }
      >
        <div class="camera-stage" data-state={state}>
          {state === 'taken' && still ? (
            <img class="camera-view" src={still.url} alt="Captured photo" />
          ) : state === 'failed' ? (
            <div class="camera-message">
              <Icon name="camera" size={22} />
              <p>{error}</p>
              <button type="button" class="btn btn-sm" mix={on('click', start)}>
                Try again
              </button>
            </div>
          ) : (
            <video
              class="camera-view"
              data-mirrored={facingUser ? '' : undefined}
              muted
              playsinline
              autoplay
              mix={ref((node) => {
                video = node
              })}
            />
          )}
          {state === 'starting' && (
            <div class="camera-message overlay">
              <Spinner size={18} />
              <p>Starting camera…</p>
            </div>
          )}
          {state === 'live' && (
            <div class="camera-controls">
              <button type="button" class="camera-shutter" aria-label="Take photo" title="Take photo" mix={on('click', capture)}>
                <span />
              </button>
              {cameras.length > 1 && (
                <button
                  type="button"
                  class="camera-switch"
                  aria-label="Switch camera"
                  title="Switch camera"
                  mix={on('click', () => {
                    cameraIndex = (cameraIndex + 1) % cameras.length
                    start()
                  })}
                >
                  <Icon name="switchCamera" size={18} />
                </button>
              )}
            </div>
          )}
        </div>
      </Dialog>
    )
  }
}

export function AttachMenu(
  handle: Handle<{
    onFiles: (files: File[]) => void
    variant: 'composer' | 'new-session'
    disabled?: boolean
    shortcut?: string
    showShortcut?: boolean
  }>,
) {
  let hasCamera = false
  let menuOpen = false
  let cameraOpen = false
  let root: HTMLElement | null = null
  let menuId = `attach-menu-${handle.id}`

  handle.queueTask(async () => {
    hasCamera = await deviceHasCamera()
    if (!handle.signal.aborted) handle.update()
    document.addEventListener(
      'pointerdown',
      (event) => {
        if (menuOpen && root && !root.contains(event.target as Node)) {
          menuOpen = false
          handle.update()
        }
      },
      { signal: handle.signal },
    )
  })

  function setMenu(next: boolean) {
    menuOpen = next
    handle.update()
    if (next) handle.queueTask(() => root?.querySelector<HTMLButtonElement>('.attach-option')?.focus())
  }

  function pickFiles() {
    setMenu(false)
    chooseFiles(handle.props.onFiles)
  }

  function takePhoto() {
    setMenu(false)
    if (touchDevice()) nativeCamera(handle.props.onFiles)
    else {
      cameraOpen = true
      handle.update()
    }
  }

  return () => {
    let { variant, disabled, shortcut, showShortcut } = handle.props
    return (
      <div
        class="attach"
        data-variant={variant}
        mix={[
          ref((node) => {
            root = node
          }),
          on('keydown', (event) => {
            if (!menuOpen) return
            if (event.key === 'Escape') {
              event.preventDefault()
              event.stopPropagation()
              setMenu(false)
              root?.querySelector<HTMLButtonElement>('.attach-trigger')?.focus()
            }
            if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
              event.preventDefault()
              let options = Array.from(root?.querySelectorAll<HTMLButtonElement>('.attach-option') ?? [])
              let index = options.indexOf(document.activeElement as HTMLButtonElement)
              options[(index + (event.key === 'ArrowDown' ? 1 : options.length - 1)) % options.length]?.focus()
            }
          }),
        ]}
      >
        <button
          type="button"
          class={variant === 'composer' ? 'composer-tool attach-trigger' : 'ns-attach attach-trigger'}
          aria-label={hasCamera ? 'Attach files or take a photo' : 'Attach files'}
          aria-haspopup={hasCamera ? 'menu' : undefined}
          aria-expanded={hasCamera ? (menuOpen ? 'true' : 'false') : undefined}
          aria-controls={menuOpen ? menuId : undefined}
          aria-pressed={variant === 'composer' && menuOpen ? 'true' : undefined}
          title={`Attach files or images (you can also paste or drop them)${shortcut ? ` (${shortcut})` : ''}`}
          aria-keyshortcuts={shortcut ? 'Alt+A' : undefined}
          disabled={disabled}
          mix={on('click', () => (hasCamera ? setMenu(!menuOpen) : pickFiles()))}
        >
          <Icon name="paperclip" size={variant === 'composer' ? 16 : 14} />
        </button>
        {shortcut && showShortcut && !disabled && <kbd class="ns-key ns-attach-key">{shortcut}</kbd>}
        {menuOpen && (
          <div class="attach-menu" id={menuId} role="menu" aria-label="Attach">
            <button type="button" role="menuitem" class="attach-option" mix={on('click', pickFiles)}>
              <Icon name="paperclip" size={15} />
              Upload files
            </button>
            <button type="button" role="menuitem" class="attach-option" mix={on('click', takePhoto)}>
              <Icon name="camera" size={15} />
              Take a photo
            </button>
          </div>
        )}
        <CameraDialog
          open={cameraOpen}
          onClose={() => {
            cameraOpen = false
            handle.update()
          }}
          onPhoto={(file) => handle.props.onFiles([file])}
        />
      </div>
    )
  }
}
