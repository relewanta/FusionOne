import test from 'node:test'
import assert from 'node:assert/strict'
import { paymentNeedsAttention, refundNeedsAttention, paymentProblemReason, vpnNeedsOwnerAttention } from '../../src/components/admin/ownerOperationsModel.mjs'

test('only actionable payment states contribute to the attention counter', () => {
  for (const state of ['draft', 'pending', 'expired', 'cancelled', 'failed', 'fulfilled', 'refunded', 'purchased_scheduled']) {
    assert.equal(paymentNeedsAttention({ state, attempt_state: 'terminal' }), false, state)
  }
  assert.equal(paymentNeedsAttention({ state: 'draft', attempt_state: '' }), false)
  assert.equal(paymentNeedsAttention({ state: 'draft', attempt_state: 'unknown' }), true)
  for (const state of ['paid', 'access_pending', 'unknown', 'resolution_required']) {
    assert.equal(paymentNeedsAttention({ state }), true, state)
  }
})

test('refund attention ignores terminal requests and reasons describe actionable cases', () => {
  for (const state of ['confirmed', 'rejected', 'cancelled', 'completed', 'expired', 'failed', 'pending']) {
    assert.equal(refundNeedsAttention({ state }), false, state)
  }
  assert.equal(refundNeedsAttention({ state: 'requested' }), true)
  assert.equal(refundNeedsAttention({ state: 'unknown' }), true)
  assert.match(paymentProblemReason({ state: 'unknown' }), /сверки с провайдером/)
  assert.match(paymentProblemReason({ state: 'access_pending' }), /выдача покупки/)
})

test('temporary VPN observation failures stay in automatic retries, not owner attention', () => {
  for (const last_safe_error of ['native_observation_failed', 'native_patch_unknown', 'remote_outcome_unknown', 'reconcile_panel_read_timeout']) {
    assert.equal(vpnNeedsOwnerAttention({ phase: 'unknown', last_safe_error }), false, last_safe_error)
  }
  assert.equal(vpnNeedsOwnerAttention({ phase: 'unknown', check_status: 'state_conflict', last_safe_error: 'native_panel_state_conflict' }), true)
  assert.equal(vpnNeedsOwnerAttention({ phase: 'unknown', last_safe_error: 'native_panel_stock_observation_disabled' }), true)
  assert.equal(vpnNeedsOwnerAttention({ phase: 'unknown', last_safe_error: 'unclassified_failure' }), true)
  assert.equal(vpnNeedsOwnerAttention({ phase: 'inflight', last_safe_error: '' }), false)
})
