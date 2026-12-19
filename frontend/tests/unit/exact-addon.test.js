import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { exactAddonPreview } from '../../src/features/billing/model/exact-addon.js'
const f = JSON.parse(readFileSync(new URL('../../../testdata/t027-addon-money.json', import.meta.url)))
assert.equal(f.scope, 'synthetic_only')
for (const c of f.cases) test(c.id, () => {
  if (c.error) assert.throws(() => exactAddonPreview(c), { code: c.error })
  else {
    const result = exactAddonPreview(c)
    assert.deepEqual(result, { amount_minor: c.amount_minor, decision: c.decision })
    assert.ok(Object.isFrozen(result))
  }
})
test('reject Number precision, injected strings and inputs beyond signed64', () => {
  for (const value of [1, 9007199254740992, '1.1', '-1', '01', '1e3', '9223372036854775808', '1'.repeat(1000)]) {
    assert.throws(() => exactAddonPreview({ ...f.cases[0], quantity: value }), { code: 'invalid_input' })
  }
})
