import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { decodeOrderQuote, decodeOrderRequest, decodeOrderError } from '../../src/api/contracts/order-v1.js'
const fixtures = JSON.parse(readFileSync(new URL('../../../testdata/p007-order-contracts.json', import.meta.url)))
assert.equal(fixtures.scope, 'synthetic_only')
assert.ok(fixtures.cases.length > 0)
assert.equal(new Set(fixtures.cases.map(c => c.id)).size, fixtures.cases.length)
for (const c of fixtures.cases) test(c.id, () => {
  const decode = { quote: decodeOrderQuote, request: decodeOrderRequest, error: decodeOrderError }[c.type]
  assert.equal(typeof decode, 'function')
  if (c.want === 'ok') {
    const value = decode(c.raw, c.context)
    assert.ok(Object.isFrozen(value))
    if (value.allowed_actions) assert.ok(Object.isFrozen(value.allowed_actions))
  } else assert.throws(() => decode(c.raw, c.context), { code: c.want })
})
