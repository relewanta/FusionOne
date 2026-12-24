import assert from 'node:assert/strict'
import test from 'node:test'
import {
  accountEntryPending,
  beginAccountEntry,
  completeLegacyOnboarding,
  finishAccountEntry,
  requiredAccountStep,
} from '../../src/app/accountEntry.js'
import { createUserRouteGuard } from '../../src/app/userRouteGuard.js'

test('account entry keeps the documents route until agreements are accepted', () => {
  assert.equal(
    requiredAccountStep(
      { user: { agreements_accepted: false, onboarding_completed: true } },
      { r1_checkout: true },
    ),
    '/onboarding',
  )
})

test('one account loader remains for the first entry and ignores later background routes', () => {
  beginAccountEntry()
  assert.equal(accountEntryPending.value, true)
  finishAccountEntry()
  beginAccountEntry()
  assert.equal(accountEntryPending.value, false)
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

test('unknown checkout config does not assume the legacy onboarding flow', () => {
  assert.equal(
    requiredAccountStep({
      user: { agreements_accepted: true, onboarding_completed: false },
    }),
    null,
  )
})

test('canonical R1 dashboard entry loads config before deciding legacy onboarding', async () => {
  let configChecks = 0
  const guard = createUserRouteGuard(
    async () => ({
      user: { agreements_accepted: true, onboarding_completed: false },
    }),
    {
      getConfig: async () => {
        configChecks += 1
        return { data: { r1_checkout: true } }
      },
      requiredStep: requiredAccountStep,
    },
  )

  assert.equal(
    await guard({ name: 'Dashboard', meta: { requiresUser: true }, query: {} }),
    true,
  )
  assert.equal(configChecks, 1)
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

test('legacy onboarding does not continue until the refreshed profile confirms it', async () => {
  await assert.rejects(
    completeLegacyOnboarding(
      async () => {},
      async () => ({
        data: {
          user: { agreements_accepted: true, onboarding_completed: false },
        },
      }),
    ),
    /Не удалось подтвердить завершение онбординга/,
  )
})
