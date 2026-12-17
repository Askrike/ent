import { on } from 'remix/component'
import type { Handle } from 'remix/component'

import { api, errorMessage } from './api.ts'
import { defaultGroup } from './capacity.ts'
import { formatMemory } from './format.ts'
import { Icon } from './icons.tsx'
import { subscribe } from './live.ts'
import type { JoinToken, Worker } from './types.ts'
import { CodeBlock, Dialog, ErrorText, lowercaseInPlace, Meter, namePattern, Spinner } from './ui.tsx'

const requirements = [
  'Linux, x86_64 or arm64',
  'KVM enabled (/dev/kvm)',
  'Root access (sudo)',
  'Outbound HTTPS to this server',
]

export function joinCommand(command: string, group: string) {
  return group && group !== defaultGroup && /^[a-z0-9-]+$/.test(group) ? `${command} --group ${group}` : command
}

export function AddWorkerDialog(handle: Handle<{ open: boolean; onClose: () => void; knownWorkerIds: string[] }>) {
  let token: JoinToken | null = null
  let error: string | null = null
  let connected: Worker | null = null
  let group = ''
  let wasOpen = false
  let session: AbortController | null = null

  async function start() {
    session?.abort()
    session = new AbortController()
    let signal = session.signal
    token = null
    error = null
    connected = null
    handle.update()
    let known = new Set(handle.props.knownWorkerIds)
    subscribe((event) => {
      if (event.type !== 'node') return
      let isOurs = token?.nodeId ? event.node.id === token.nodeId : !known.has(event.node.id)
      if (!isOurs && connected?.id !== event.node.id) return
      connected = event.node
      handle.update()
    }, signal)
    try {
      let created = await api<JoinToken>('/api/v1/join-tokens', { method: 'POST', signal })
      if (signal.aborted) return
      token = created
    } catch (caught) {
      if (signal.aborted) return
      error = errorMessage(caught)
    }
    handle.update()
  }

  handle.signal.addEventListener('abort', () => session?.abort())

  return () => {
    let { open } = handle.props
    if (open && !wasOpen) handle.queueTask(start)
    if (!open && wasOpen) {
      session?.abort()
      session = null
    }
    wasOpen = open
    let expiresMinutes = token ? Math.max(0, Math.round((Date.parse(token.expiresAt) - Date.now()) / 60000)) : 0
    let image = connected?.image

    return (
      <Dialog
        open={open}
        onClose={handle.props.onClose}
        wide
        icon="server"
        title="Add a worker"
        description="Turn any Linux server with KVM into capacity for your sandboxes. It connects back to this control plane over an outbound tunnel."
        footer={
          <>
            <span class="left hint">{token && !connected ? `This one-time token expires in ${expiresMinutes} min.` : ''}</span>
            {connected ? (
              <>
                <button type="button" class="btn btn-ghost" mix={on('click', start)}>
                  Add another
                </button>
                <a class="btn btn-primary" href={`/workers/${encodeURIComponent(connected.name)}`}>
                  View worker
                  <Icon name="arrowRight" size={14} />
                </a>
              </>
            ) : (
              <button type="button" class="btn" mix={on('click', () => handle.props.onClose())}>
                Close
              </button>
            )}
          </>
        }
      >
        <ol class="steps">
          <li>
            <span class="step-title">Check the requirements</span>
            <div class="requirements">
              {requirements.map((requirement) => (
                <div key={requirement} class="requirement">
                  <Icon name="check" size={14} />
                  {requirement}
                </div>
              ))}
            </div>
          </li>
          <li>
            <span class="step-title">Run this on the server</span>
            {error ? (
              <ErrorText message={error} />
            ) : token?.command ? (
              <CodeBlock code={joinCommand(token.command, group)} hero wrap />
            ) : (
              <div class="code hero">
                <span class="skeleton" style={{ height: '18px', width: '100%' }} />
              </div>
            )}
            <span class="hint">
              Installs ent, registers this server as a worker, and starts building the base sandbox image.
            </span>
            <label class="field">
              <span class="label">Group</span>
              <input
                class="input mono"
                value={group}
                placeholder={defaultGroup}
                pattern={namePattern} maxLength={40}
                title="Lowercase letters, digits and dashes, up to 40 characters, with at least one letter"
                autocomplete="off"
                autocapitalize="off"
                spellcheck={false}
                mix={on('input', (event) => {
                  group = lowercaseInPlace(event.currentTarget).trim()
                  handle.update()
                })}
              />
              <span class="hint">Optional. Sandboxes go to a worker in the group they ask for; leave it empty for the default group.</span>
            </label>
          </li>
          <li>
            <span class="step-title">Wait for it to connect</span>
            <div class={connected ? 'waiting connected' : 'waiting'} aria-live="polite">
              <div class="radar">
                <Icon name={connected ? 'check' : 'server'} size={16} />
              </div>
              <div class="spacer stack-sm">
                {connected ? (
                  <>
                    <div class="waiting-title">
                      <span class="mono">{connected.name}</span> connected
                    </div>
                    <div class="hint">
                      {connected.info.cpus} CPUs · {formatMemory(connected.info.memoryMB)} · {connected.info.cpuModel || connected.info.hostname}
                      {connected.info.kvm ? '' : ' · KVM not detected'}
                    </div>
                    {image && image.state === 'building' && (
                      <Meter label={image.step || 'Building base image'} icon="layers" value={image.progress} max={100} display={`${image.progress}%`} animated />
                    )}
                    {image?.state === 'ready' && <div class="hint">Base image ready. You can create sandboxes now.</div>}
                    {image?.state === 'error' && <ErrorText message={image.error || 'Building the base image failed.'} />}
                  </>
                ) : (
                  <>
                    <div class="waiting-title">Waiting for your server to connect…</div>
                    <div class="hint">This updates live as soon as the agent registers. Usually under a minute.</div>
                  </>
                )}
              </div>
              {!connected && token && <Spinner size={16} />}
            </div>
          </li>
        </ol>
      </Dialog>
    )
  }
}
