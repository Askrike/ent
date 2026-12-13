import { clientEntry } from 'remix/component'
import type { Handle } from 'remix/component'

import { Icon } from './icons.tsx'
import { LoginPanel } from './login-card.tsx'
import { siteName } from './session-format.ts'
import type { SiteLoginRequest } from './types.ts'

export const SiteLoginView = clientEntry(import.meta.url, function SiteLoginView(handle: Handle<{ request: SiteLoginRequest; now: number }>) {
  let request = handle.props.request

  return () => {
    let sandboxHref = `/sandboxes/${encodeURIComponent(request.sandboxName || request.sandboxId)}`
    return (
      <div class="page login-page">
        <nav class="breadcrumb" aria-label="Breadcrumb">
          <a href="/sandboxes">Sandboxes</a>
          <Icon name="chevronRight" size={13} />
          <a href={sandboxHref}>
            {request.sandboxName || request.sandboxId}
          </a>
        </nav>
        <h1 class="login-page-title">Sign in to {siteName(request.site)}</h1>
        <p class="login-page-sub">
          Claude in {request.sandboxName} asked for this
          {request.claudeId && (
            <>
              {' in '}
              <a href={`${sandboxHref}/sessions/${encodeURIComponent(request.claudeId)}`}>its conversation</a>
            </>
          )}
          . Claude never sees your cookies or passwords, only whether it worked and, if not, why.
        </p>
        <LoginPanel
          request={request}
          full
          now={handle.props.now}
          onChange={(next) => {
            request = next
            handle.update()
          }}
        />
      </div>
    )
  }
})
