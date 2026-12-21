import assert from 'node:assert/strict'
import test from 'node:test'
import { requiredAccountStep } from '../../src/app/accountEntry.js'

test('account entry keeps the documents route until agreements are accepted', () => {
  assert.equal(
    requiredAccountStep(
      { user: { agreements_accepted: false, onboarding_completed: true } },
      { r1_checkout: true },
    ),
    '/onboarding',
  )
})

test('account entry waits for onboarding in the legacy checkout flow', () => {
  assert.equal(
    requiredAccountStep(
      { user: { agreements_accepted: true, onboarding_completed: false } },
      { r1_checkout: false },
    ),
    '/onboarding',
  )
})

test('canonical R1 does not block account entry on legacy onboarding state', () => {
  assert.equal(
    requiredAccountStep(
      { user: { agreements_accepted: true, onboarding_completed: false } },
      { r1_checkout: true },
    ),
    null,
  )
})

test('account entry opens only after all active flow checks pass', () => {
  assert.equal(
    requiredAccountStep(
      { user: { agreements_accepted: true, onboarding_completed: true } },
      { r1_checkout: false },
    ),
    null,
  )
})
