import assert from 'node:assert/strict'
import { describe, it } from 'node:test'

import { actionValues, isNotice, pendingActionKey, pageActionPath, pageApiPath, pageHref, pagesAt, sameOriginPath, sectionFieldValues, fieldKey, toastTone, toneClass, withoutQuery, withQuery } from './page-format.ts'
import type { PageRef } from './types.ts'

const refs: PageRef[] = [
  { extension: 'billing', id: 'plan', title: 'Billing', place: 'settings', path: '/settings/x/billing/plan' },
  { extension: 'billing', id: 'customers', title: 'Customers', place: 'admin', path: '/admin/x/billing/customers' },
  { extension: 'billing', id: 'credit', title: 'Credit', place: 'admin-user' },
]

describe('extension pages', () => {
  it('drops the one-time query keys a page asks to clear and keeps the rest', () => {
    assert.equal(withoutQuery('?ok=plan', ['ok']), '')
    assert.equal(withoutQuery('?ok=plan&tab=2', ['ok']), '?tab=2')
    assert.equal(withoutQuery('?tab=2', undefined), '?tab=2')
    assert.equal(withoutQuery('', ['ok']), '')
  })

  it('picks the pages of one place', () => {
    assert.deepEqual(pagesAt(refs, 'settings').map((page) => page.id), ['plan'])
    assert.deepEqual(pagesAt(refs, 'admin-user').map((page) => page.id), ['credit'])
    assert.deepEqual(pagesAt(undefined, 'admin'), [])
  })

  it('links to the path the server gives, or builds one', () => {
    assert.equal(pageHref(refs[1]), '/admin/x/billing/customers')
    assert.equal(pageHref({ extension: 'billing', id: 'plan', place: 'settings' }), '/settings/x/billing/plan')
  })

  it('calls the API of each place', () => {
    assert.equal(pageApiPath({ extension: 'billing', id: 'plan', place: 'settings' }), '/api/v1/pages/billing/plan')
    assert.equal(pageApiPath({ extension: 'billing', id: 'customers', place: 'admin' }), '/api/v1/admin/pages/billing/customers')
    assert.equal(pageActionPath({ extension: 'billing', id: 'credit', place: 'admin-user', subject: 'u 2' }, 'grant'), '/api/v1/admin/users/u%202/pages/billing/credit/actions/grant')
  })

  it('forwards the query of the dashboard URL', () => {
    assert.equal(withQuery('/api/v1/pages/a/b', '?ok=topup'), '/api/v1/pages/a/b?ok=topup')
    assert.equal(withQuery('/api/v1/pages/a/b', ''), '/api/v1/pages/a/b')
    assert.equal(withQuery('/api/v1/pages/a/b', '?'), '/api/v1/pages/a/b')
  })

  it('sends the field values over the button values', () => {
    assert.deepEqual(actionValues({ id: 'save', label: 'Save', values: { plan: 'pro', email: 'old' } }, { email: 'new@example.com' }), { plan: 'pro', email: 'new@example.com' })
    assert.deepEqual(actionValues({ id: 'save', label: 'Save' }, {}), {})
  })

  it('reads edited fields before the values the page came with', () => {
    let edited = new Map([[fieldKey(1, 'email'), 'typed@example.com']])
    let section = { fields: [{ name: 'email', label: 'Email', kind: 'email' as const, value: 'old@example.com' }, { name: 'note', label: 'Note', kind: 'text' as const }] }
    assert.deepEqual(sectionFieldValues(section, 1, edited), { email: 'typed@example.com', note: '' })
    assert.deepEqual(sectionFieldValues(section, 0, edited), { email: 'old@example.com', note: '' })
  })

  it('keeps only links to this site in the app', () => {
    let origin = 'https://ent.example.com'
    assert.equal(sameOriginPath('https://ent.example.com/users/u2?tab=x#y', origin), '/users/u2?tab=x#y')
    assert.equal(sameOriginPath('/users/u2', origin), '/users/u2')
    for (let href of ['https://evil.example.com/users', '//evil.example.com/x', '/\\evil.example.com', 'javascript:alert(1)', 'http://ent.example.com/x']) {
      assert.equal(sameOriginPath(href, origin), null, href)
    }
  })

  it('draws a toned section with only text as a notice', () => {
    assert.equal(isNotice({ tone: 'warning', text: 'Low balance' }), true)
    assert.equal(isNotice({ tone: 'warning', title: 'Balance', text: 'Low balance' }), true)
    assert.equal(isNotice({ text: 'Plain' }), false)
    assert.equal(isNotice({ tone: 'warning', text: 'Low', actions: [{ id: 'top-up', label: 'Top up' }] }), false)
  })

  it('maps tones to styles and toasts', () => {
    assert.equal(toneClass('warning'), 'warn')
    assert.equal(toneClass('error'), 'danger')
    assert.equal(toneClass(undefined), '')
    assert.equal(toastTone(undefined), 'success')
    assert.equal(toastTone('error'), 'error')
    assert.equal(toastTone('warning'), 'info')
  })
})

describe('pendingActionKey', () => {
  it('tells apart choices that share an action id but carry different values', () => {
    let twenty = pendingActionKey(1, { id: 'plan', label: 'Choose', values: { plan: '20' } })
    let hundred = pendingActionKey(1, { id: 'plan', label: 'Choose', values: { plan: '100' } })
    assert.notEqual(twenty, hundred)
    assert.equal(twenty, pendingActionKey(1, { id: 'plan', label: 'Choose', values: { plan: '20' } }))
  })

  it('tells apart the same action in two sections', () => {
    assert.notEqual(pendingActionKey(0, { id: 'save', label: 'Save' }), pendingActionKey(1, { id: 'save', label: 'Save' }))
  })
})
