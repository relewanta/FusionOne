import test from 'node:test'
import assert from 'node:assert/strict'
import {
  publicOffers,
  publicHttpUrl,
} from '../../src/features/landing/model/content.js'

test('landing only advertises active, priced, complete offers in configured order', () => {
  const month = {
    id: 'month',
    is_active: true,
    price: 199,
    duration_days: 30,
    included_devices: 3,
    sort_order: 20,
  }
  const year = {
    ...month,
    id: 'year',
    price: 1790,
    duration_days: 365,
    sort_order: 10,
  }
  assert.deepEqual(
    publicOffers([
      year,
      { ...month, id: 'hidden', is_active: false },
      { ...month, id: 'draft', price: 0 },
      { ...month, price: null },
      { ...month, duration_days: NaN },
      null,
      month,
    ]),
    [year, month],
  )
  assert.deepEqual(publicOffers(null), [])
})

test('landing offers follow admin order before duration', () => {
  const long = {
    id: 'long',
    is_active: true,
    price: 1790,
    duration_days: 365,
    included_devices: 3,
    sort_order: 10,
  }
  const short = {
    id: 'short',
    is_active: true,
    price: 199,
    duration_days: 30,
    included_devices: 3,
    sort_order: 20,
  }
  assert.deepEqual(
    publicOffers([short, long]).map((plan) => plan.id),
    ['long', 'short'],
  )
})

test('landing legal links cannot use active URL schemes or malformed URLs', () => {
  for (const url of [
    'javascript:alert(1)',
    'data:text/html,test',
    '//evil.test',
    '',
    null,
    {},
    '/privacy',
  ])
    assert.equal(publicHttpUrl(url), '')
  assert.equal(
    publicHttpUrl('https://example.test/privacy'),
    'https://example.test/privacy',
  )
})
