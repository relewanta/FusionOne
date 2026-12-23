import test from 'node:test'
import assert from 'node:assert/strict'
import { orderTariffsByAdmin } from '../../src/features/billing/model/tariffOrder.js'

test('tariffs use admin order before duration without changing tariff values', () => {
  const shorter = {
    id: 'shorter',
    sort_order: 20,
    duration_days: 30,
    price: 199,
  }
  const longer = {
    id: 'longer',
    sort_order: 10,
    duration_days: 365,
    price: 1790,
  }

  const ordered = orderTariffsByAdmin([shorter, longer])

  assert.deepEqual(
    ordered.map((tariff) => tariff.id),
    ['longer', 'shorter'],
  )
  assert.equal(ordered[0].duration_days, 365)
  assert.equal(ordered[0].price, 1790)
  assert.deepEqual(orderTariffsByAdmin([shorter]), [shorter])
})

test('equal admin order uses duration, then ID as stable tie breaks', () => {
  const ordered = orderTariffsByAdmin([
    { id: 'b', sort_order: 10, duration_days: 30 },
    { id: 'z', sort_order: 10, duration_days: 30 },
    { id: 'a', sort_order: 10, duration_days: 90 },
    { id: 'first', sort_order: 5, duration_days: 365 },
  ])

  assert.deepEqual(
    ordered.map((tariff) => tariff.id),
    ['first', 'b', 'z', 'a'],
  )
})
