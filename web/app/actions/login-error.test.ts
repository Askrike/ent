import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { genericLoginError, loginErrorFromCookies, loginErrorMessage } from './login-error.ts'

describe('loginErrorMessage', () => {
  it('turns OAuth error codes into sentences', () => {
    assert.equal(loginErrorMessage('access_denied'), 'GitHub sign-in was cancelled.')
    assert.equal(loginErrorMessage('GitHub did not sign you in: access_denied'), 'GitHub sign-in was cancelled.')
  })

  it('falls back to a generic message for unknown codes', () => {
    assert.equal(loginErrorMessage('whatever'), genericLoginError)
    assert.equal(loginErrorMessage('GitHub did not sign you in: some_new_code'), genericLoginError)
  })

  it('keeps the sentences the server sends in its cookie', () => {
    assert.equal(loginErrorMessage('failed', 'The sign-in attempt expired. Try again.'), 'The sign-in attempt expired. Try again.')
    assert.equal(loginErrorMessage('failed', 'Not invited'), 'Not invited')
    assert.equal(loginErrorMessage('failed', 'GitHub did not sign you in: access_denied'), 'GitHub sign-in was cancelled.')
  })

  it('never shows text that only came in the link', () => {
    assert.equal(loginErrorMessage('Your account is locked. Call +1 555 0100 to unlock it.'), genericLoginError)
    assert.equal(loginErrorMessage('failed'), genericLoginError)
  })

  it('reads the server sentence from the cookie header', () => {
    let encoded = Buffer.from('Not invited').toString('base64url')
    assert.equal(loginErrorFromCookies(`a=1; ent_login_error=${encoded}; b=2`), 'Not invited')
    assert.equal(loginErrorFromCookies('a=1'), undefined)
    assert.equal(loginErrorFromCookies(null), undefined)
  })

  it('ignores an empty error', () => {
    assert.equal(loginErrorMessage(''), undefined)
    assert.equal(loginErrorMessage(null), undefined)
  })
})
