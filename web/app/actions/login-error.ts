const githubRefusalPrefix = 'GitHub did not sign you in: '

export const genericLoginError = 'Sign-in failed. Try again.'

const misconfigured = 'GitHub sign-in is misconfigured on this server. Ask the admin to check the GitHub App.'

const messagesByCode: Record<string, string> = {
  access_denied: 'GitHub sign-in was cancelled.',
  application_suspended: 'The båt GitHub App is suspended. Ask the admin of this server.',
  bad_verification_code: 'The sign-in attempt expired. Try again.',
  link_expired: 'This sign-in link was already used or has expired. Ask for a new one with bat dashboard-link, or sign in with GitHub.',
  incorrect_client_credentials: misconfigured,
  redirect_uri_mismatch: misconfigured,
  unauthorized_client: misconfigured,
}

export function loginErrorMessage(raw: string | null | undefined) {
  let text = raw?.trim()
  if (!text) return undefined
  let detail = text.startsWith(githubRefusalPrefix) ? text.slice(githubRefusalPrefix.length).trim() : text
  let code = detail.toLowerCase()
  if (Object.hasOwn(messagesByCode, code)) return messagesByCode[code]
  if (/^[\w.-]+$/.test(detail)) return genericLoginError
  return text.slice(0, 300)
}
