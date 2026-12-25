import { reachable } from './sandbox-actions.ts'
import { on, ref } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, ApiError, errorMessage } from './api.ts'
import { Icon } from './icons.tsx'
import { placeholderPort, snippetPort, suggestedPort } from './ports.ts'
import { toast } from './toast.ts'
import type { AccessUrl, ListeningPort, Port, Sandbox } from './types.ts'
import { CodeBlock, ErrorText, prefersAutofocus, Spinner, Switch, writeClipboard } from './ui.tsx'

const detectInterval = 5_000
const slowAfterMs = 300

async function copyFresh(load: () => Promise<string>) {
  if (typeof ClipboardItem !== 'undefined' && navigator.clipboard?.write) {
    let link = load()
    try {
      await navigator.clipboard.write([new ClipboardItem({ 'text/plain': link.then((url) => new Blob([url], { type: 'text/plain' })) })])
      return
    } catch {
      await writeClipboard(await link)
      return
    }
  }
  await writeClipboard(await load())
}

function baseUrl(port: Port) {
  return port.url.split('?')[0].replace(/\/$/, '')
}

function HomeWarning(handle: Handle<{ class?: string }>) {
  return () => (
    <span class={handle.props.class ? `badge warn ${handle.props.class}` : 'badge warn'} title="Anyone with the link can read every file in your home folder, including ~/.claude with your Claude login. Serve a project folder instead, for example python3 -m http.server -d dist.">
      <Icon name="alert" size={11} />
      Serves your home folder
    </span>
  )
}

export function Ports(handle: Handle<{ sandbox: Sandbox; tcpHost: string; onChange: (ports: Port[]) => void }>) {
  let error: string | null = null
  let pending = false
  let makePublic = false
  let makeTcp = false
  let typedPort: string | null = null
  let working = new Set<number>()
  let slowShares = new Set<number>()
  let wantedPublic = new Map<number, boolean>()
  let panel: HTMLElement | null = null
  let listening: ListeningPort[] | null = null
  let detectUnavailable: string | null = null
  let signedLinks = new Map<number, string>()
  let copied: number | null = null
  let copiedTimer: ReturnType<typeof setTimeout> | undefined

  async function detect() {
    if (detectUnavailable || !reachable(handle.props.sandbox) || document.hidden) return
    try {
      listening = (await api<ListeningPort[]>(`/api/v1/sandboxes/${handle.props.sandbox.id}/listening`, { signal: handle.signal })) ?? []
    } catch (caught) {
      if (handle.signal.aborted) return
      if (!(caught instanceof ApiError && caught.status === 501)) return
      detectUnavailable = caught.message
      listening = null
    }
    handle.update()
  }

  async function freshLink(port: number) {
    let access = await api<AccessUrl>(`/api/v1/sandboxes/${handle.props.sandbox.id}/ports/${port}/url`, { method: 'POST' })
    signedLinks.set(port, access.url)
    handle.update()
    return access.url
  }

  let linksLoading = new Set<number>()

  async function loadLinks() {
    for (let port of handle.props.sandbox.ports ?? []) {
      if (port.public || signedLinks.has(port.port) || linksLoading.has(port.port)) continue
      linksLoading.add(port.port)
      try {
        await freshLink(port.port)
      } catch {}
    }
  }

  function linkFor(port: Port) {
    return port.public ? port.url : signedLinks.get(port.port)
  }

  async function addTcp(port: Port) {
    if (working.has(port.port)) return
    working.add(port.port)
    handle.update()
    try {
      let result = await host(port.port, port.public, true)
      toast.success(`Port ${port.port} is at ${result.tcpAddress}`, 'Anyone with this address can connect, so protect the service itself, for example with a whitelist.')
    } catch (caught) {
      toast.error(`Could not give port ${port.port} a TCP address`, errorMessage(caught))
    }
    working.delete(port.port)
    handle.update()
  }

  async function copyTcp(port: Port) {
    if (!port.tcpAddress) return
    try {
      await writeClipboard(port.tcpAddress)
      toast.success(`Copied ${port.tcpAddress}`)
    } catch (caught) {
      toast.error('Could not copy the address', errorMessage(caught))
    }
  }

  handle.queueTask(() => {
    detect()
    loadLinks()
    let timer = setInterval(detect, detectInterval)
    let onVisible = () => {
      if (!document.hidden) detect()
    }
    document.addEventListener('visibilitychange', onVisible)
    handle.signal.addEventListener('abort', () => {
      clearInterval(timer)
      clearTimeout(copiedTimer)
      document.removeEventListener('visibilitychange', onVisible)
    })
  })

  async function host(port: number, isPublic: boolean, tcp = false) {
    let result = await api<Port>(`/api/v1/sandboxes/${handle.props.sandbox.id}/ports`, { method: 'POST', body: { port, public: isPublic, tcp } })
    if (!isPublic) signedLinks.set(port, result.url)
    let others = (handle.props.sandbox.ports ?? []).filter((existing) => existing.port !== port)
    handle.props.onChange([...others, result].sort((a, b) => a.port - b.port))
    return result
  }

  async function share(port: number, button: HTMLButtonElement) {
    if (working.has(port)) return
    working.add(port)
    let slowTimer = setTimeout(() => {
      slowShares.add(port)
      handle.update()
    }, slowAfterMs)
    let hadFocus = document.activeElement === button
    try {
      await host(port, false)
      toast.success(`Sharing port ${port}`, 'Only people with the signed link can open it. Copy it from the table.')
    } catch (caught) {
      toast.error(`Could not share port ${port}`, errorMessage(caught))
    }
    clearTimeout(slowTimer)
    working.delete(port)
    slowShares.delete(port)
    handle.update()
    if (hadFocus && !button.isConnected && (document.activeElement === document.body || document.activeElement === null)) {
      handle.queueTask(() => panel?.querySelector<HTMLElement>(`[data-copy-port="${port}"]`)?.focus({ preventScroll: true }))
    }
  }

  async function openPort(port: Port) {
    let popup = window.open('about:blank', '_blank')
    try {
      let url = await freshLink(port.port)
      if (popup) popup.location.href = url
      else window.open(url, '_blank', 'noopener')
    } catch (caught) {
      popup?.close()
      toast.error(`Could not open port ${port.port}`, errorMessage(caught))
    }
  }

  async function copyLink(port: Port) {
    try {
      await copyFresh(() => (port.public ? Promise.resolve(port.url) : freshLink(port.port)))
      copied = port.port
      clearTimeout(copiedTimer)
      copiedTimer = setTimeout(() => {
        copied = null
        handle.update()
      }, 1600)
      handle.update()
      if (!port.public) toast.success(`Copied the link to port ${port.port}`, 'It works for 7 days, until you stop hosting the port.')
    } catch (caught) {
      toast.error(`Could not copy the link to port ${port.port}`, errorMessage(caught))
    }
  }

  return () => {
    let { sandbox, tcpHost } = handle.props
    let ports = [...(sandbox.ports ?? [])].sort((a, b) => a.port - b.port)
    let hostedPorts = new Set(ports.map((port) => port.port))
    let listeners = new Map((listening ?? []).map((candidate) => [candidate.port, candidate]))
    let detected = (listening ?? []).filter((candidate) => !hostedPorts.has(candidate.port))
    let suggested = suggestedPort(listening, ports)
    let example = snippetPort(suggested, ports)
    let inputValue = typedPort ?? (suggested ? String(suggested) : '')
    let stopped = sandbox.state !== 'running'
    for (let known of [...signedLinks.keys(), ...linksLoading]) {
      if (hostedPorts.has(known)) continue
      signedLinks.delete(known)
      linksLoading.delete(known)
    }
    if (ports.some((port) => !port.public && !signedLinks.has(port.port) && !linksLoading.has(port.port))) handle.queueTask(loadLinks)
    return (
      <div class="stack" mix={ref((node) => (panel = node))}>
        <section class="card ports-card">
          <div class="card-header">
            <div>
              <h2 class="card-title">Hosted ports</h2>
              <p class="hint" style={{ marginTop: '4px' }}>
                Serve a port from inside the sandbox on its own URL. Private links carry a signed token that works for 7 days; public URLs are open to anyone.
                {tcpHost && ' A TCP address gives game servers, databases and other non-HTTP services a host:port that anyone who has it can connect to.'}
              </p>
            </div>
          </div>
          {ports.length === 0 ? (
            <div class="card-body">
              <p class="muted">
                {stopped
                  ? 'No ports hosted yet. Add one below; its link works once the sandbox is running.'
                  : detected.length > 0
                    ? 'No ports hosted yet. Share a detected port below, or add one by number.'
                    : 'No ports hosted yet. Add one below, or run this inside the sandbox:'}
              </p>
              {detected.length === 0 && !stopped && (
                <div style={{ marginTop: '12px', maxWidth: '420px' }}>
                  <CodeBlock code={`expose ${example}${makePublic ? ' --public' : ''}`} />
                </div>
              )}
            </div>
          ) : (
            <table class="table ports-table">
              <thead>
                <tr>
                  <th>Port</th>
                  <th>Access</th>
                  <th class="ports-url">URL</th>
                  <th class="actions">
                    <span class="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {ports.flatMap((port) => {
                  let listener = listeners.get(port.port)
                  let shownPublic = wantedPublic.get(port.port) ?? port.public
                  let link = linkFor(port)
                  return [
                    <tr key={port.port} class={[port.tcpAddress && 'has-tcp', listener?.servesHome && 'has-warn'].filter(Boolean).join(' ') || undefined}>
                      <td>
                        <div class="port-cell">
                          <span
                            class={!listening ? 'port-dot unknown' : listener ? 'port-dot live' : 'port-dot'}
                            title={!listening ? undefined : listener ? `Listening${listener.process ? ` (${listener.process})` : ''}` : `Nothing is listening on port ${port.port} yet`}
                          />
                          <span class="mono">{port.port}</span>
                          {listener?.process && (
                            <span class="muted small port-process" title={listener.process}>
                              {listener.process}
                            </span>
                          )}
                          {listener?.servesHome && <HomeWarning class="hide-sm" />}
                        </div>
                      </td>
                      <td>
                        <div class="row">
                          <Switch
                            checked={shownPublic}
                            label={`Make port ${port.port} public`}
                            onChange={async (checked) => {
                              if (working.has(port.port)) return
                              working.add(port.port)
                              wantedPublic.set(port.port, checked)
                              handle.update()
                              try {
                                await host(port.port, checked)
                                toast.success(`Port ${port.port} is now ${checked ? 'public' : 'private'}`)
                              } catch (caught) {
                                toast.error('Could not change access', errorMessage(caught))
                              }
                              working.delete(port.port)
                              wantedPublic.delete(port.port)
                              handle.update()
                            }}
                          />
                          <span class={shownPublic ? 'badge accent' : 'badge'} title={shownPublic ? 'Public' : 'Private'}>
                            <Icon name={shownPublic ? 'globe' : 'lock'} size={11} />
                            <span class="access-label hide-sm">
                              <span aria-hidden={shownPublic ? undefined : 'true'}>Public</span>
                              <span aria-hidden={shownPublic ? 'true' : undefined}>Private</span>
                            </span>
                          </span>
                        </div>
                      </td>
                      <td class="ports-url url-cell">
                        <div class="truncate">
                          {link ? (
                            <a href={link} target="_blank" rel="noopener" title={port.public ? link : 'Signed link, valid for 7 days'}>
                              {baseUrl(port)}
                            </a>
                          ) : (
                            <span class="mono small muted">{baseUrl(port)}</span>
                          )}
                        </div>
                      </td>
                      <td class="actions">
                        <div class="row-actions">
                          {tcpHost && !port.tcpAddress && (
                            <button
                              type="button"
                              class="btn btn-sm"
                              title="Give this port a public host:port address for services that do not speak HTTP, such as game servers"
                              aria-label={`Give port ${port.port} a public TCP address`}
                              disabled={working.has(port.port)}
                              mix={on('click', () => addTcp(port))}
                            >
                              <Icon name="plus" size={13} />
                              <span class="hide-md">TCP address</span>
                            </button>
                          )}
                          <button
                            type="button"
                            class="btn btn-sm"
                            title={port.public ? 'Copy the public URL' : 'Copy a signed link that works for 7 days'}
                            aria-label={`Copy the link to port ${port.port}`}
                            data-copy-port={port.port}
                            mix={on('click', () => copyLink(port))}
                          >
                            <Icon name={copied === port.port ? 'check' : 'copy'} size={13} />
                            <span class="hide-md">{copied === port.port ? 'Copied' : 'Copy link'}</span>
                          </button>
                          <a
                            class="btn btn-sm"
                            aria-label={`Open port ${port.port}`}
                            href={link ?? port.url}
                            target="_blank"
                            rel="noopener"
                            mix={on('click', (event) => {
                              if (link) return
                              event.preventDefault()
                              openPort(port)
                            })}
                          >
                            <Icon name="external" size={13} />
                            <span class="hide-md">Open</span>
                          </a>
                          <button
                            type="button"
                            class="icon-btn danger"
                            aria-label={`Stop hosting port ${port.port}`}
                            title={port.tcpAddress ? `Stop hosting and free ${port.tcpAddress}` : port.public ? 'Stop hosting' : 'Stop hosting and revoke its links'}
                            mix={on('click', async (event) => {
                              if (working.has(port.port)) return
                              let button = event.currentTarget
                              working.add(port.port)
                              handle.update()
                              try {
                                await api(`/api/v1/sandboxes/${sandbox.id}/ports/${port.port}`, { method: 'DELETE' })
                                signedLinks.delete(port.port)
                                handle.props.onChange((handle.props.sandbox.ports ?? []).filter((existing) => existing.port !== port.port))
                                toast.success(`Stopped hosting port ${port.port}`)
                              } catch (caught) {
                                toast.error(`Could not stop hosting port ${port.port}`, errorMessage(caught))
                              }
                              working.delete(port.port)
                              handle.update()
                              handle.queueTask(() => {
                                if (button.isConnected || (document.activeElement !== document.body && document.activeElement !== null)) return
                                let next = panel?.querySelector<HTMLElement>(`[data-share-port="${port.port}"]`) ?? (prefersAutofocus() ? panel?.querySelector<HTMLElement>('input[name=port]') : null)
                                next?.focus({ preventScroll: true })
                              })
                            })}
                          >
                            <Icon name="trash" size={14} />
                          </button>
                        </div>
                      </td>
                    </tr>,
                    listener?.servesHome && (
                      <tr key={`${port.port}-warn`} class={port.tcpAddress ? 'port-warn-row has-tcp' : 'port-warn-row'}>
                        <td colSpan={4}>
                          <HomeWarning />
                        </td>
                      </tr>
                    ),
                    port.tcpAddress && (
                      <tr key={`${port.port}-tcp`} class="port-tcp-row">
                        <td colSpan={4}>
                          <div class="port-cell">
                            <span class="badge accent" title="Anyone who has this address can connect, whatever the port’s access">
                              <Icon name="globe" size={11} />
                              Public TCP
                            </span>
                            <button type="button" class="btn btn-sm mono" title="Copy the TCP address" aria-label={`Copy the TCP address of port ${port.port}`} mix={on('click', () => copyTcp(port))}>
                              {port.tcpAddress}
                              <Icon name="copy" size={12} />
                            </button>
                          </div>
                        </td>
                      </tr>
                    ),
                  ]
                })}
              </tbody>
            </table>
          )}
          {detected.length > 0 && (
            <div class="detected-ports">
              <div class="detected-head">
                <span class="label">Detected</span>
                <span class="hint">Listening inside the sandbox, not shared yet</span>
              </div>
              <ul class="detected-list">
                {detected.map((candidate) => (
                  <li key={candidate.port}>
                    <span class="port-dot live" />
                    <span class="mono">{candidate.port}</span>
                    {candidate.process && <span class="muted small">{candidate.process}</span>}
                    {candidate.servesHome && <HomeWarning />}
                    <button type="button" class="btn btn-sm" data-share-port={candidate.port} disabled={slowShares.has(candidate.port)} mix={on('click', (event) => share(candidate.port, event.currentTarget))}>
                      {slowShares.has(candidate.port) ? <Spinner /> : <Icon name="lock" size={12} />}
                      Share
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          )}
          {stopped && ports.length > 0 && (
            <div class="card-body">
              <p class="hint">{sandbox.name} is {sandbox.state}. {ports.length === 1 ? 'Its link opens' : 'Their links open'} again once it is running.</p>
            </div>
          )}
          {detectUnavailable && (
            <div class="card-body">
              <p class="hint">{detectUnavailable}</p>
            </div>
          )}
          <div class="card-footer" style={{ justifyContent: 'flex-start' }}>
            <form
              class="ports-form"
              mix={on('submit', async (event) => {
                event.preventDefault()
                let port = Number(new FormData(event.currentTarget).get('port'))
                error = null
                let existing = (handle.props.sandbox.ports ?? []).find((hosted) => hosted.port === port)
                if (existing && !(makeTcp && !existing.tcpAddress)) {
                  toast.info(`Port ${port} is already hosted`, existing.public ? 'It is public. Change that with its switch in the table.' : 'Its signed link has not changed. Copy it from the table.')
                  typedPort = null
                  makePublic = false
                  makeTcp = false
                  handle.update()
                  handle.queueTask(() => panel?.querySelector<HTMLElement>(`[data-copy-port="${port}"]`)?.focus({ preventScroll: true }))
                  return
                }
                if (existing) {
                  typedPort = null
                  makePublic = false
                  makeTcp = false
                  await addTcp(existing)
                  return
                }
                pending = true
                handle.update()
                try {
                  let result = await host(port, makePublic, makeTcp)
                  if (result.tcpAddress) toast.success(`Port ${port} is at ${result.tcpAddress}`, 'Anyone with this address can connect, so protect the service itself, for example with a whitelist.')
                  else toast.success(`Hosting port ${port}`, makePublic ? 'Anyone with the URL can open it.' : 'Only people with the signed link can open it.')
                  typedPort = null
                  makePublic = false
                  makeTcp = false
                } catch (caught) {
                  error = errorMessage(caught)
                }
                pending = false
                handle.update()
              })}
            >
              <label class="field">
                <span class="label">Port</span>
                <input
                  class="input mono"
                  name="port"
                  type="number"
                  min={1}
                  max={65535}
                  required
                  placeholder={String(placeholderPort(suggested, ports) ?? '')}
                  value={inputValue}
                  mix={[
                    on('focus', (event) => {
                      let field = event.currentTarget
                      if (typedPort === null && field.value) setTimeout(() => field.select())
                    }),
                    on('input', (event) => {
                      typedPort = event.currentTarget.value
                      handle.update()
                    }),
                  ]}
                />
              </label>
              <label class="check" style={{ height: '36px' }}>
                <Switch
                  checked={makePublic}
                  label="Public"
                  onChange={(checked) => {
                    makePublic = checked
                    handle.update()
                  }}
                />
                Public
              </label>
              {tcpHost && (
                <label class="check" style={{ height: '36px' }} title="Also give it a public host:port address for game servers, databases and anything else that does not speak HTTP">
                  <Switch
                    checked={makeTcp}
                    label="TCP address"
                    onChange={(checked) => {
                      makeTcp = checked
                      handle.update()
                    }}
                  />
                  TCP address
                </label>
              )}
              <button type="submit" class="btn btn-primary" disabled={pending}>
                {pending ? <Spinner /> : <Icon name="plus" size={14} />}
                Host port
              </button>
            </form>
          </div>
        </section>
        <ErrorText message={error} />
        <section class="card">
          <div class="card-body grid-2">
            <div class="stack-sm">
              <span class="label">From your machine</span>
              <CodeBlock code={`ent host ${sandbox.name} ${example}${makePublic ? ' --public' : ''}${makeTcp ? ' --tcp' : ''}`} />
            </div>
            <div class="stack-sm">
              <span class="label">Inside the sandbox</span>
              <CodeBlock code={`expose ${example}${makePublic ? ' --public' : ''}${makeTcp ? ' --tcp' : ''}`} />
            </div>
          </div>
        </section>
      </div>
    )
  }
}
