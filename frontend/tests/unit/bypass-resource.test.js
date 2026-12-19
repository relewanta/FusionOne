import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createBypassResource } from '../../src/composables/createBypassResource.js'
const deferred = () => {
  let resolve
  const promise = new Promise((r) => {
    resolve = r
  })
  return { promise, resolve }
}
const response = (remaining = 10) => ({
  data: {
    enabled: true,
    purchased_bytes: Math.max(10, remaining),
    used_bytes: Math.max(10, remaining) - remaining,
    remaining_bytes: remaining,
    packages: [],
  },
})
test('tab changes reuse balance, background failures retain content, forced refresh updates it', async () => {
  let calls = 0,
    fail = false
  const slow = deferred()
  const r = createBypassResource(async () => {
    calls++
    if (fail) throw Error('offline')
    return calls === 1 ? slow.promise : response(20)
  })
  const first = r.load('alice')
  assert.equal(r.initialized.value, false)
  assert.equal(r.load('alice'), first)
  slow.resolve(response())
  await first
  assert.equal(r.view.value.remaining_bytes, 10)
  await r.load('alice')
  assert.equal(calls, 1)
  fail = true
  await r.load('alice', { force: true })
  assert.equal(r.view.value.remaining_bytes, 10)
  assert.equal(r.initialized.value, true)
  assert.equal(r.error.value, 'offline')
  fail = false
  await r.load('alice', { force: true })
  assert.equal(r.view.value.remaining_bytes, 20)
  assert.equal(r.error.value, '')
  r.dispose()
})
test('changing identity clears cached data and late responses cannot overwrite another user', async () => {
  const a = deferred(),
    b = deferred()
  let n = 0,
    oldSignal
  const r = createBypassResource(({ signal }) => {
    if (++n === 1) {
      oldSignal = signal
      return a.promise
    }
    return b.promise
  })
  const old = r.load('alice'),
    current = r.load('bob')
  assert.equal(oldSignal.aborted, true)
  assert.equal(r.view.value, null)
  b.resolve(response(2))
  await current
  a.resolve(response(100))
  await old
  assert.equal(r.view.value.remaining_bytes, 2)
  r.reset()
  assert.equal(r.view.value, null)
  assert.equal(r.initialized.value, false)
  r.dispose()
})
test('dispose cancels pending loads and prevents a late commit', async () => {
  const d = deferred()
  let signal
  const r = createBypassResource((opts) => {
    signal = opts.signal
    return d.promise
  })
  const p = r.load('alice')
  r.dispose()
  assert.equal(signal.aborted, true)
  d.resolve(response())
  await p
  assert.equal(r.view.value, null)
})
test('invalid byte totals are reported without replacing a known balance', async () => {
  let invalid = false
  const r = createBypassResource(async () =>
    invalid ? { data: { enabled: true, packages: [] } } : response(7),
  )
  await r.load('alice')
  invalid = true
  await r.load('alice', { force: true })
  assert.equal(r.view.value.remaining_bytes, 7)
  assert.match(r.error.value, /загрузить трафик/)
  r.dispose()
})
