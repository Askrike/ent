import * as assert from 'remix/assert'
import { describe, it } from 'remix/test'

import { genericLoginError, loginErrorMessage } from './login-error.ts'

describe('loginErrorMessage', () => {
  it('turns OAuth error codes into sentences', () => {
    assert.equal(loginErrorMessage('access_denied'), 'GitHub sign-in was cancelled.')
    assert.equal(loginErrorMessage('GitHub did not sign you in: access_denied'), 'GitHub sign-in was cancelled.')
  })

  it('falls back to a generic message for unknown codes', () => {
    assert.equal(loginErrorMessage('whatever'), genericLoginError)
    assert.equal(loginErrorMessage('GitHub did not sign you in: some_new_code'), genericLoginError)
  })

  it('keeps the sentences the server sends', () => {
    assert.equal(loginErrorMessage('The sign-in attempt expired. Try again.'), 'The sign-in attempt expired. Try again.')
    assert.equal(loginErrorMessage('Not invited'), 'Not invited')
  })

  it('ignores an empty error', () => {
    assert.equal(loginErrorMessage(''), undefined)
    assert.equal(loginErrorMessage(null), undefined)
  })
})
