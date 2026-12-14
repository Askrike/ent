import assert from 'node:assert/strict'
import { describe, it } from 'node:test'

import { linkWithoutPreviewToken, localPortLink } from './local-links.ts'

describe('localPortLink', () => {
  it('opens loopback ports of the session sandbox through the dashboard', () => {
    assert.equal(localPortLink('http://localhost:3000', 'sb1'), '/api/v1/sandboxes/sb1/ports/3000/open')
    assert.equal(localPortLink('http://127.0.0.1:8000/items/?q=1#x', 'sb1'), '/api/v1/sandboxes/sb1/ports/8000/open?path=%2Fitems%2F%3Fq%3D1%23x')
    assert.equal(localPortLink('http://[::1]:5173/', 'sb1'), '/api/v1/sandboxes/sb1/ports/5173/open')
  })
  it('leaves other links alone', () => {
    assert.equal(localPortLink('https://example.com:3000', 'sb1'), null)
    assert.equal(localPortLink('http://localhost', 'sb1'), null)
    assert.equal(localPortLink('http://localhost:3000', ''), null)
    assert.equal(localPortLink('not a url', 'sb1'), null)
  })
})

describe('linkWithoutPreviewToken', () => {
  it('drops the signed preview token from the text of a private link', () => {
    assert.equal(linkWithoutPreviewToken('https://sb1-8000.bat.example/?_bat=1797646751.7b72'), 'https://sb1-8000.bat.example/')
    assert.equal(linkWithoutPreviewToken('https://sb1-8000.bat.example/app?_bat=1.2&tab=x'), 'https://sb1-8000.bat.example/app?tab=x')
    assert.equal(linkWithoutPreviewToken('https://sb1-8000.ent.example/app?_ent=1.2&tab=x'), 'https://sb1-8000.ent.example/app?tab=x')
  })
  it('leaves links without a token alone', () => {
    assert.equal(linkWithoutPreviewToken('https://sb1-8000.bat.example/'), null)
    assert.equal(linkWithoutPreviewToken('not a url'), null)
  })
})
