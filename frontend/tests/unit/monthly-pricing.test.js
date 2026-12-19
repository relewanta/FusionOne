import test from 'node:test'
import assert from 'node:assert/strict'
import { monthlyPricing } from '../../src/features/billing/model/monthlyPricing.js'
const fixture = () => ({
  pricing: {
    currency: 'RUB',
    period_days: 30,
    period_seconds: 2592000,
    included_devices: 3,
    base_minor: 19900,
    extra_place_minor: 5000,
  },
  devices: 3,
  amount_minor: 19900,
})
test('server-confirmed recurring monthly prices and immutable preview', () => {
  for (const [devices, amount] of [
    [3, 19900],
    [4, 24900],
    [5, 29900],
    [6, 34900],
    [10, 54900],
  ]) {
    const p = fixture()
    p.devices = devices
    p.amount_minor = amount
    const view = monthlyPricing(p)
    assert.equal(view.extra_place_minor, 5000)
    assert.equal(view.period_seconds, 2592000)
    view.base_minor = 1
    assert.equal(p.pricing.base_minor, 19900)
  }
})
test('reject uncertain units, fractional cents, unsafe totals and inconsistent previews', () => {
  for (const mutate of [
    (p) => p.pricing.period_seconds++,
    (p) => (p.pricing.base_minor = 199.5),
    (p) => (p.pricing.extra_place_minor = -1),
    (p) => p.amount_minor++,
    (p) => (p.devices = 2),
    (p) => {
      p.devices = 11
      p.amount_minor = 59900
    },
    (p) => (p.devices = Number.MAX_SAFE_INTEGER),
    (p) => (p.pricing.currency = 'USD'),
  ]) {
    const p = fixture()
    mutate(p)
    assert.equal(monthlyPricing(p), null)
  }
  assert.equal(monthlyPricing(null), null)
})
