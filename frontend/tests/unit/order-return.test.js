import test from 'node:test'
import assert from 'node:assert/strict'
import { resumeOrder, orderRoute, authDestination, orderFromPath, orderAuthURL, orderConsentURL, miniOrderURL, holdPaymentTab, showPaymentPage } from '../../src/features/billing/model/orderReturn.js'
const id = '90000000-0000-4000-8000-000000000002'
test('fixed owned order route and auth/consent resume retain only UUID', () => {
  assert.equal(orderRoute(id), `/orders/${id}`); assert.equal(authDestination(id), `/orders/${id}`)
  assert.equal(orderFromPath(`/orders/${id}`), id); assert.equal(orderFromPath(`/orders/${id}/`), id)
  assert.equal(orderAuthURL(id), `/login?order=${id}`); assert.equal(orderConsentURL(id), `/onboarding?order=${id}`)
  assert.equal(miniOrderURL(id), `/app/billing?order=${id}`)
})
test('external redirects, encoded traversal, nil IDs and query arrays cannot become destinations', () => {
  for (const value of ['https://evil.test', '//evil.test', '../dashboard', id + '?redirect=https://evil.test', id + '%2f..', null, [id], '00000000-0000-0000-0000-000000000000']) {
    assert.equal(resumeOrder(value), ''); assert.equal(orderRoute(value), null); assert.equal(authDestination(value), '/dashboard'); assert.equal(orderAuthURL(value), '/login')
  }
  assert.equal(orderFromPath(`/orders/${id}/other`), ''); assert.equal(orderFromPath('/orders/https://evil.test'), '')
})


test('mobile checkout stays on the app until the existing invoice URL is ready', () => {
  const opened = []
  globalThis.window = {
    open: () => { throw new Error('unexpected blank tab') },
    location: { assign: (url) => opened.push(url) },
  }
  try {
    assert.equal(holdPaymentTab('web'), null)
    showPaymentPage('web', null, null)
    assert.deepEqual(opened, [])
    showPaymentPage('web', 'https://pay.example.test/invoice#token', null)
    assert.deepEqual(opened, ['https://pay.example.test/invoice#token'])
    window.Telegram = { WebApp: { openLink: (url) => opened.push(url) } }
    showPaymentPage('miniapp', 'https://pay.example.test/mini', null)
    assert.equal(opened[1], 'https://pay.example.test/mini')
  } finally {
    delete globalThis.window
  }
})
