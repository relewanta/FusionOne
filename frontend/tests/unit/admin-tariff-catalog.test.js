import assert from 'node:assert/strict'
import test from 'node:test'
import {
  tariffDraft,
  tariffErrors,
} from '../../src/features/admin-tariffs/model/catalog.js'

const tariff = {
  id: '10000000-0000-4000-8000-000000000001',
  name: 'Тариф из каталога',
  description: '',
  price: 417.25,
  duration_days: 45,
  included_devices: 4,
  extra_device_price: 63.5,
  is_active: true,
  sort_order: 20,
  squad_uuids: ['20000000-0000-4000-8000-000000000001'],
  revision: 'r3',
}

test('new tariff drafts require operator supplied prices', () => {
  const draft = tariffDraft([])

  assert.equal(draft.price, '')
  assert.equal(draft.extra_device_price, '')
  assert.equal(draft.is_active, false)
  assert.ok(tariffErrors(draft).price)
  assert.ok(tariffErrors(draft).extra_device_price)
})

test('editing keeps server prices and copying starts hidden with those explicit prices', () => {
  const editing = tariffDraft([tariff], tariff)
  const copy = tariffDraft([tariff], tariff, true)

  assert.equal(editing.id, tariff.id)
  assert.equal(editing.price, tariff.price)
  assert.equal(editing.extra_device_price, tariff.extra_device_price)
  assert.equal(editing.is_active, true)
  assert.equal(copy.id === tariff.id, false)
  assert.equal(copy.price, tariff.price)
  assert.equal(copy.extra_device_price, tariff.extra_device_price)
  assert.equal(copy.is_active, false)
  assert.equal(copy.revision, '')
})
