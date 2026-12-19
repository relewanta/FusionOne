import test from 'node:test'
import assert from 'node:assert/strict'
import { registrySummary, unbindRequest } from '../../src/features/account/model/device-registry.js'
const owner = '00000000-0000-0000-0000-000000000001', id = '00000000-0000-0000-0000-000000000002'
const device = { id, retention_rank: 0, registered_at: '2028-01-01T00:00:00Z', revision: 1, slot: 1, state: 'registered', registered_via: ['ordinary', 'bypass'] }
const view = () => ({ schema_version: 1, owner_ref: owner, limit: 4, used: 1, devices: [device], next_limit: 3, next_at: '2028-03-01T00:00:00Z' })
test('one physical registry row uses one slot across ordinary/bypass', () => {
  const v = registrySummary(view(), owner); assert.equal(v.registered.length, 1); assert.equal(v.used, 1); assert.equal(v.limit, 4); assert.equal(v.next_limit, 3)
  assert.throws(() => registrySummary({ ...view(), devices: [device, device], used: 2 }, owner))
})
test('owner/stale unsafe revisions and count mismatch fail closed', () => {
  assert.throws(() => registrySummary(view(), 'another-owner'))
  assert.throws(() => registrySummary({ ...view(), used: 2 }, owner))
  assert.throws(() => registrySummary({ ...view(), devices: [{ ...device, revision: 9007199254740992 }] }, owner))
  assert.deepEqual(unbindRequest(device, id), { command_id: id, expected_revision: 1 })
  assert.throws(() => unbindRequest(device, 'not-an-id'))
})

test('saved retention priority and registration time are required for the displayed default', () => {
  const v = registrySummary(view(), owner)
  assert.equal(v.registered[0].retention_rank, 0)
  for (const rank of [undefined, -1, 0.5, Number.MAX_SAFE_INTEGER + 1]) {
    assert.throws(() => registrySummary({ ...view(), devices: [{ ...device, retention_rank: rank }] }, owner))
  }
  assert.throws(() => registrySummary({ ...view(), devices: [{ ...device, registered_at: 'invalid' }] }, owner))
})
