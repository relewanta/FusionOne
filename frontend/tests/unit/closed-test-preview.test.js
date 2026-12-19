import test from 'node:test'
import assert from 'node:assert/strict'
import { closedTestPreview } from '../../src/miniapp/composables/closedTestPreview.js'

test('invited TEST presentation never changes consent or grants', () => {
  const profile = { user: { id: 'owned-fixture', agreements_accepted: false }, has_active_vpn: false }
  assert.equal(closedTestPreview({ closed_test_readonly: true, documents_ready: false }, profile), true)
  assert.equal(profile.user.agreements_accepted, false)
  assert.equal(profile.has_active_vpn, false)
})

test('ordinary, published and incomplete policies retain the consent gate', () => {
  const profile = { user: { id: 'owned-fixture' } }
  for (const config of [null, {}, { documents_ready: false }, { closed_test_readonly: 'true', documents_ready: false }, { closed_test_readonly: true, documents_ready: true }, { closed_test_readonly: true }]) {
    assert.equal(closedTestPreview(config, profile), false)
  }
  for (const value of [null, {}, { user: {} }, { user: { id: '' } }]) {
    assert.equal(closedTestPreview({ closed_test_readonly: true, documents_ready: false }, value), false)
  }
})
