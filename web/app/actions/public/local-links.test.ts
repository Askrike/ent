import assert from 'node:assert/strict'
import { describe, it } from 'node:test'

import { inAppDestination, linkWithoutPreviewToken, localPortLink, textWithoutPreviewTokens } from './local-links.ts'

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
    assert.equal(linkWithoutPreviewToken('https://sb1-8000.ent.example/?_ent=1797646751.7b72'), 'https://sb1-8000.ent.example/')
    assert.equal(linkWithoutPreviewToken('https://sb1-8000.ent.example/app?_ent=1.2&tab=x'), 'https://sb1-8000.ent.example/app?tab=x')
  })
  it('leaves links without a token alone', () => {
    assert.equal(linkWithoutPreviewToken('https://sb1-8000.ent.example/'), null)
    assert.equal(linkWithoutPreviewToken('not a url'), null)
  })
})

describe('inAppDestination', () => {
  let plain = { button: 0, metaKey: false, ctrlKey: false, shiftKey: false, altKey: false }
  let link = (href: string) => ({ href, target: '', download: false, documentLoad: false })
  it('returns the path of a plain click on a link to another page of this server', () => {
    assert.equal(inAppDestination(plain, link('https://ent.example/settings/x/billing/billing?ok=1#plans'), 'https://ent.example/sandboxes'), '/settings/x/billing/billing?ok=1#plans')
    assert.equal(inAppDestination(plain, link('/settings'), 'https://ent.example/sandboxes?from=web'), '/settings')
  })
  it('leaves other origins, the same page, new tabs, downloads and document links to the browser', () => {
    assert.equal(inAppDestination(plain, link('https://github.com/apps/ent'), 'https://ent.example/sandboxes'), null)
    assert.equal(inAppDestination(plain, link('https://ent.example/sandboxes#help'), 'https://ent.example/sandboxes'), null)
    assert.equal(inAppDestination(plain, { ...link('/settings'), target: '_blank' }, 'https://ent.example/sandboxes'), null)
    assert.equal(inAppDestination(plain, { ...link('/files/a.txt'), download: true }, 'https://ent.example/sandboxes'), null)
    assert.equal(inAppDestination(plain, { ...link('/logout'), documentLoad: true }, 'https://ent.example/sandboxes'), null)
  })
  it('leaves modified and middle clicks to the browser', () => {
    assert.equal(inAppDestination({ ...plain, metaKey: true }, link('/settings'), 'https://ent.example/sandboxes'), null)
    assert.equal(inAppDestination({ ...plain, ctrlKey: true }, link('/settings'), 'https://ent.example/sandboxes'), null)
    assert.equal(inAppDestination({ ...plain, shiftKey: true }, link('/settings'), 'https://ent.example/sandboxes'), null)
    assert.equal(inAppDestination({ ...plain, button: 1 }, link('/settings'), 'https://ent.example/sandboxes'), null)
  })
})

describe('textWithoutPreviewTokens', () => {
  it('drops the signed token from preview links in running text', () => {
    assert.equal(
      textWithoutPreviewTokens('Open https://sb1-8101.example.com/?_ent=1798.f85 (served from ~/site). Then https://sb1-80.example.com/a?x=1&_ent=9.ab.'),
      'Open https://sb1-8101.example.com/ (served from ~/site). Then https://sb1-80.example.com/a?x=1.',
    )
  })
  it('leaves other links and text alone', () => {
    assert.equal(textWithoutPreviewTokens('see https://example.com/?q=1, ok'), 'see https://example.com/?q=1, ok')
    assert.equal(textWithoutPreviewTokens('no links'), 'no links')
  })
})
