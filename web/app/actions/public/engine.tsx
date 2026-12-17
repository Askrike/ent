import { on } from 'remix/component'
import type { Handle } from 'remix/component'
import { api, errorMessage } from './api.ts'
import { Icon } from './icons.tsx'
import { toast } from './toast.ts'
import { Spinner } from './ui.tsx'
import type { ClaudeSession } from './types.ts'
import { acpEnabled, engineOf, switchTarget, type SessionEngine } from './engine-format.ts'

export { acpEnabled }

export async function switchEngine(session: Pick<ClaudeSession, 'sandboxId' | 'id'>, engine: SessionEngine) {
  await api(`/api/v1/sandboxes/${encodeURIComponent(session.sandboxId)}/sessions/${encodeURIComponent(session.id)}/engine`, {
    method: 'POST',
    body: { engine },
  })
}

export function EngineSwitch(handle: Handle<{ session: ClaudeSession; onSwitched: (engine: SessionEngine) => void }>) {
  let optedIn = false
  let busy = false
  handle.queueTask(() => {
    optedIn = acpEnabled()
    handle.update()
  })
  async function run(target: SessionEngine) {
    if (busy) return
    busy = true
    handle.update()
    try {
      await switchEngine(handle.props.session, target)
      toast.success(target === 'acp' ? 'Continuing with ACP' : 'Continuing in the terminal')
      handle.props.onSwitched(target)
    } catch (error) {
      toast.error('Could not move the session', errorMessage(error))
    }
    busy = false
    handle.update()
  }
  return () => {
    let { session } = handle.props
    let target = switchTarget(session, optedIn)
    let label = engineOf(session) === 'acp' ? 'ACP' : null
    return (
      <>
        {label && (
          <span class="session-meta-item hide-sm" title="This session runs Claude Code over the Agent Client Protocol (experimental)">
            <Icon name="plug" size={13} />
            {label}
          </span>
        )}
        {target && (
          <button
            type="button"
            class="session-meta-item session-engine-switch hide-sm"
            title={target === 'terminal' ? 'Stop the ACP agent and resume this session as Claude Code in tmux, so the terminal can attach' : 'Stop Claude Code in tmux and continue this session over ACP (experimental)'}
            disabled={busy}
            mix={on('click', () => run(target))}
          >
            {busy ? <Spinner size={12} /> : <Icon name={target === 'terminal' ? 'terminal' : 'plug'} size={13} />}
            {target === 'terminal' ? 'Continue in terminal' : 'Continue with ACP'}
          </button>
        )}
      </>
    )
  }
}
