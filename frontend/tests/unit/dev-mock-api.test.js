import assert from 'node:assert/strict'
import test from 'node:test'
import { Readable } from 'node:stream'
import {
  createDevMockApiPlugin,
  mockProfile,
  mockWebConfig,
} from '../visual-preview/dev-mock-api.js'
import { publicConfig } from '../visual-preview/fixtures.js'

function createMockCaller() {
  const plugin = createDevMockApiPlugin()
  let handler
  plugin.configureServer({ middlewares: { use: (next) => (handler = next) } })
  return async (method, url, scenario, body) => {
    const request = Readable.from(
      body ? [Buffer.from(JSON.stringify(body))] : [],
    )
    request.url = url
    request.method = method
    request.headers = {
      cookie: `fusion_dev_scenario=${scenario}`,
      'content-type': 'application/json',
    }
    return new Promise((resolve) => {
      const response = {
        statusCode: 200,
        setHeader() {},
        end(raw) {
          resolve({ status: this.statusCode, data: JSON.parse(raw) })
        },
      }
      handler(request, response, () => resolve({ status: 404, data: null }))
    })
  }
}

test('DEV Mock API runs only in the Vite development server', () => {
  assert.equal(createDevMockApiPlugin().apply, 'serve')
})

test('DEV device registry and purchase options use the same current limit', async () => {
  const callMock = createMockCaller()
  const devices = await callMock('GET', '/api/user/devices', 'active')
  const options = await callMock('GET', '/api/user/order-options', 'active')
  const profile = await callMock('GET', '/api/user/me', 'active')
  assert.equal(devices.data.limit, options.data.conditions.current.devices)
  assert.equal(devices.data.limit, profile.data.user.devices_count)
})

test('DEV Mock API matches the canonical R1 config and keeps a legacy onboarding case', () => {
  assert.equal(mockWebConfig('active').r1_checkout, true)
  assert.equal(mockWebConfig('consent').r1_checkout, true)
  assert.equal(mockWebConfig('onboarding').r1_checkout, false)
})

test('DEV Mock API provides purchase options and an estimate for the R1 billing flow', async () => {
  const callMock = createMockCaller()
  const options = await callMock('GET', '/api/user/order-options', 'active')
  const estimate = await callMock(
    'POST',
    '/api/user/orders/preview',
    'active',
    {
      kind: 'ordinary_period',
      product_ref: 'quarter',
      quantity: 4,
      owner_ref: 'preview-user-001',
      currency: 'RUB',
      revision: 1,
    },
  )
  const moreDevices = await callMock(
    'POST',
    '/api/user/orders/preview',
    'active',
    {
      kind: 'ordinary_period',
      product_ref: 'quarter',
      quantity: 5,
      owner_ref: 'preview-user-001',
      currency: 'RUB',
      revision: 1,
    },
  )

  assert.equal(options.status, 200)
  assert.equal(options.data.offers[1].id, 'quarter')
  assert.equal(options.data.conditions.current.source_kind, 'paid')
  assert.equal(options.data.maximum_devices, 10)
  assert.equal(estimate.status, 200)
  assert.equal(estimate.data.owner_ref, 'preview-user-001')
  assert.equal(estimate.data.base_amount_minor, 53910)
  assert.equal(estimate.data.extra_devices_amount_minor, 4500)
  assert.equal(estimate.data.amount_minor, 58410)
  assert.equal(moreDevices.data.extra_devices_amount_minor, 9000)
  assert.equal(moreDevices.data.amount_minor, 62910)
})

test('canonical consent state may have accepted agreements and incomplete legacy onboarding', () => {
  const profile = mockProfile({ consented: true, onboarded: false }, 'consent')

  assert.equal(profile.user.agreements_accepted, true)
  assert.equal(profile.user.onboarding_completed, false)
})

test('DEV Mock API follows the production consent and profile response contract', async () => {
  const callMock = createMockCaller()
  const config = await callMock('GET', '/api/web/config', 'consent')
  const initialProfile = await callMock('GET', '/api/user/me', 'consent')
  const staleConsent = await callMock(
    'POST',
    '/api/user/agreements/accept',
    'consent',
    {
      version: 'b'.repeat(64),
      source: 'web',
    },
  )
  const acceptedConsent = await callMock(
    'POST',
    '/api/user/agreements/accept',
    'consent',
    {
      version: publicConfig.legal_version,
      source: 'web',
    },
  )
  const acceptedProfile = await callMock('GET', '/api/user/me', 'consent')

  assert.equal(config.status, 200)
  assert.equal(config.data.r1_checkout, true)
  assert.equal(initialProfile.status, 200)
  assert.equal(initialProfile.data.user.agreements_accepted, false)
  assert.equal(initialProfile.data.user.onboarding_completed, false)
  assert.equal(staleConsent.status, 409)
  assert.equal(staleConsent.data.error, 'legal_version_changed')
  assert.equal(acceptedConsent.status, 200)
  assert.equal(acceptedConsent.data.trial_pending, false)
  assert.equal(acceptedProfile.data.user.agreements_accepted, true)
  assert.equal(acceptedProfile.data.user.onboarding_completed, false)
})

test('DEV Mock API enforces the consent middleware on legacy onboarding completion', async () => {
  const rejected = await createMockCaller()(
    'POST',
    '/api/user/onboarding/complete',
    'consent',
  )

  assert.equal(rejected.status, 403)
  assert.equal(rejected.data.code, 'agreements_required')
})
