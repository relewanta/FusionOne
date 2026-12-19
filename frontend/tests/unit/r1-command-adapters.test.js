import test from 'node:test'
import assert from 'node:assert/strict'
import { useR1Checkout } from '../../src/features/billing/composables/useR1Checkout.js'
import { useR1DeviceCommands } from '../../src/features/account/composables/useR1DeviceCommands.js'

test('checkout adapter samples current channel and preserves immutable selection/grant', async () => {
  const calls = [], state = {}, owner = '00000000-0000-0000-0000-000000000001'
  let channel = 'web'
  const api = {
    getOrderOptions: async () => ({ data: { schema_version: 1, owner_ref: owner, conditions: { revision: '1' }, payments_available: true } }),
    getOrders: async () => ({ data: [] }),
    quoteOrder: async (selection, selectedChannel, grant) => { calls.push({ selection, selectedChannel, grant }); throw Error('synthetic unavailable') },
  }
  const c = useR1Checkout(() => channel, state, api); c.bind(owner)
  await c.load(); await c.select({ kind: 'ordinary_period', product_ref: owner, quantity: 3 }, 'grant')
  channel = 'miniapp'
  await c.select({ kind: 'ordinary_period', product_ref: owner, quantity: 3 }, 'grant')
  assert.equal(calls.length, 2); assert.deepEqual(calls.map(c => c.selectedChannel), ['web', 'miniapp'])
  assert.deepEqual(calls[0].selection, calls[1].selection); assert.equal(calls[1].grant, 'grant')
})
test('decrease adapter preserves server snapshot and retry command identity', async () => {
  const snapshot = { period_id: 'owned' }, command = { command_id: 'immutable', keep_device_ids: ['existing'] }, calls = []
  const c = useR1DeviceCommands({ getDeviceDecrease: async () => ({ data: snapshot }), cancelDeviceSlot: async body => calls.push(body) })
  assert.equal(await c.decrease(), snapshot); await c.saveDecrease(command); await c.saveDecrease(command)
  assert.equal(calls[0], command); assert.equal(calls[1], command)
})
