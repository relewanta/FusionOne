import test from 'node:test'
import assert from 'node:assert/strict'
import { createAccountResource } from '../../src/features/account/composables/createAccountResource.js'
import {
  hasPaidSubscription,
  subscriptionState,
} from '../../src/features/account/model/access.js'
const response = (data) => ({ data })
function deferred() {
  let resolve
  const promise = new Promise((r) => {
    resolve = r
  })
  return { promise, resolve }
}

test('newer reload wins even when an old transport ignores cancellation', async () => {
  const old = deferred(),
    fresh = deferred()
  let n = 0
  const resource = createAccountResource({
    getProfile: () => (++n === 1 ? old.promise : fresh.promise),
    getDevices: async () => response({ devices: [] }),
    getConfig: async () => response({}),
  })
  const first = resource.load(),
    second = resource.load()
  fresh.resolve(response({ user: { id: 'fresh' } }))
  assert.equal(await second, true)
  old.resolve(response({ user: { id: 'old' } }))
  assert.equal(await first, false)
  assert.equal(resource.profile.value.user.id, 'fresh')
  assert.equal(resource.loading.value, false)
  resource.dispose()
})
test('partial failures preserve known data, while an identity change clears it', async () => {
  let fail = false,
    owner = 'one'
  const resource = createAccountResource({
    getProfile: async () => response({ user: { id: owner } }),
    getDevices: async () => {
      if (fail) throw new Error('devices offline')
      return response({ devices: [{ Name: 'Phone' }] })
    },
    getConfig: async () => {
      if (fail) throw new Error('config offline')
      return response({ tariffs: [{ id: 'month' }] })
    },
  })
  await resource.load()
  fail = true
  await resource.load()
  assert.equal(resource.devices.value.length, 1)
  assert.equal(resource.config.value.tariffs.length, 1)
  assert.equal(resource.partialErrors.value.length, 2)
  owner = 'two'
  await resource.load()
  assert.deepEqual(resource.devices.value, [])
  assert.deepEqual(resource.config.value, {})
  resource.dispose()
})
test('disposing an account cancels in-flight work and prevents stale commits', async () => {
  const pending = deferred()
  let signal
  const resource = createAccountResource({
    getProfile: (options) => {
      signal = options.signal
      return pending.promise
    },
    getDevices: async () => response({ devices: [] }),
    getConfig: async () => response({}),
  })
  const operation = resource.load()
  resource.dispose()
  assert(signal.aborted)
  pending.resolve(response({ user: { id: 'stale' } }))
  assert.equal(await operation, false)
  assert.equal(resource.profile.value, null)
  assert.equal(await resource.load(), false)
})

test('first-load failures remain unavailable instead of becoming empty data', async () => {
  const resource = createAccountResource({
    getProfile: async () => response({ user: { id: 'one' } }),
    getDevices: async () => {
      throw Error('offline')
    },
    getConfig: async () => {
      throw Error('offline')
    },
  })
  assert.equal(await resource.load(), true)
  assert.deepEqual(resource.devices.value, [])
  assert.equal(resource.devicesLoaded.value, false)
  assert.match(resource.devicesError.value.message, /offline/)
  assert.equal(resource.configLoaded.value, false)
  assert.match(resource.configError.value.message, /offline/)
  resource.dispose()
})

test('malformed resource responses are errors, not empty device or config states', async () => {
  const resource = createAccountResource({
    getProfile: async () => response({ user: { id: 'one' } }),
    getDevices: async () => response({}),
    getConfig: async () => response(null),
  })
  await resource.load()
  assert.equal(resource.devicesLoaded.value, false)
  assert.match(resource.devicesError.value.message, /неверный список устройств/)
  assert.equal(resource.configLoaded.value, false)
  assert.match(resource.configError.value.message, /неверные настройки/)
  resource.dispose()
})

test('R1 registered device count excludes pending rows using the API count', async () => {
  const resource = createAccountResource({
    getProfile: async () => response({ user: { id: 'one' } }),
    getDevices: async () =>
      response({
        used: 1,
        devices: [
          { id: 'one', state: 'registered' },
          { id: 'two', state: 'pending_apply' },
        ],
      }),
    getConfig: async () => response({}),
  })
  await resource.load()
  assert.equal(resource.devicesCount.value, 1)
  assert.equal(resource.devices.value.length, 2)
  resource.dispose()
})

test('paid-only actions require an active purchased subscription', () => {
  assert.equal(
    hasPaidSubscription({ has_active_vpn: true, has_bought: true }),
    true,
  )
  assert.equal(
    hasPaidSubscription({ has_active_vpn: true, has_bought: false }),
    false,
  )
  assert.equal(
    hasPaidSubscription({ has_active_vpn: false, has_bought: true }),
    false,
  )
  assert.equal(hasPaidSubscription(null), false)
})

test('subscription labels distinguish server-active, expired, paused and absent access', () => {
  const now = Date.parse('2026-01-01T00:00:00Z')
  assert.equal(
    subscriptionState({ has_active_vpn: true, has_bought: true }, now),
    'active',
  )
  assert.equal(
    subscriptionState({ has_active_vpn: true, has_bought: false }, now),
    'trial',
  )
  assert.equal(
    subscriptionState(
      {
        has_active_vpn: false,
        has_bought: true,
        user: { expire_at: '2025-12-31T23:59:59Z', is_active: true },
      },
      now,
    ),
    'expired',
  )
  assert.equal(
    subscriptionState(
      {
        has_active_vpn: false,
        has_bought: true,
        user: { expire_at: '2026-01-02T00:00:00Z', is_active: false },
      },
      now,
    ),
    'paused',
  )
  assert.equal(
    subscriptionState(
      { has_active_vpn: false, has_bought: false, user: {} },
      now,
    ),
    'none',
  )
  assert.equal(
    subscriptionState(
      {
        has_active_vpn: false,
        has_bought: true,
        user: { expire_at: 'invalid', is_active: false },
      },
      now,
    ),
    'unavailable',
  )
})
