import type { Handle } from 'remix/component'

import { CodeBlock, Dialog } from './ui.tsx'

export function ResumeDialog(handle: Handle<{ open: boolean; sandbox: string; sessionId: string; onClose: () => void }>) {
  return () => {
    let { open, sandbox, sessionId, onClose } = handle.props
    return (
      <Dialog
        open={open}
        onClose={onClose}
        title="Resume in terminal"
        description="Run this on your own computer to open the session in your terminal. If Claude is still running you join it live, otherwise it picks up where it left off."
        icon="terminal"
      >
        <div class="share-body">
          <CodeBlock code={`bat sessions -s ${sandbox} ${sessionId.slice(0, 8)}`} />
          <p class="share-note">
            It runs in tmux inside the sandbox, so press ctrl-b d to detach and Claude keeps working. You need the bat CLI, signed in to this server.
          </p>
        </div>
      </Dialog>
    )
  }
}
