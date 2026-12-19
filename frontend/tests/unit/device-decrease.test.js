import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'
import { deviceDecreaseRequest } from '../../src/features/account/model/device-decrease.js'
const view = { can_schedule: true, current_limit: 10, period_id: 'period', period_revision: 4, anchor_version: 2, registry_hash: 'registry', devices: [1, 2, 3, 4].map(n => ({ id: String(n) })), plan: { revision: 1 } }
test('explicit kept devices and source preconditions, no client date or rights', () => {
  const kept = ['2', '3', '4'], request = deviceDecreaseRequest(view, 3, kept, 'command')
  assert.deepEqual(request.keep_device_ids, kept)
  assert.equal(request.period_revision, 4); assert.equal(request.expected_revision, 1)
  assert.equal('effective_at' in request, false); assert.equal('current_limit' in request, false)
  request.keep_device_ids.pop(); assert.equal(kept.length, 3)
})
test('missing/foreign/duplicate choice and already-paid target are rejected', () => {
  for (const ids of [[], ['1', '2', 'foreign'], ['1', '1', '2']]) assert.throws(() => deviceDecreaseRequest(view, 3, ids, 'command'))
  assert.throws(() => deviceDecreaseRequest({ ...view, fixed_target_limit: 5 }, 3, ['1', '2', '3'], 'command'))
})
async function evaluate(path, exportsFor) {
  const context = vm.createContext({ console })
  const source = new vm.SourceTextModule(readFileSync(new URL(path, import.meta.url), 'utf8'), { context })
  await source.link(specifier => {
    const values = exportsFor(specifier)
    return new vm.SyntheticModule(Object.keys(values), function () { for (const [key, value] of Object.entries(values)) this.setExport(key, value) }, { context })
  })
  await source.evaluate(); return source.namespace
}
test('actual API transport uses GET and POST with complete selection', async () => {
  const calls = [], client = { get: (...args) => calls.push(['GET', ...args]), post: (...args) => calls.push(['POST', ...args]) }
  const { userApi } = await evaluate('../../src/api/endpoints/account.js', () => ({ default: client, webApi: { invalidateConfig() {} } }))
  const request = deviceDecreaseRequest(view, 3, ['1', '2', '3'], 'command')
  userApi.getDeviceDecrease(); userApi.cancelDeviceSlot(request)
  assert.equal(calls[0][0], 'GET'); assert.equal(calls[1][0], 'POST'); assert.equal(calls[1][1], '/user/devices/cancel'); assert.equal(calls[1][2], request)
})
test('account action opens explicit selection without old bare-limit request', async () => {
  let posts = 0
  const { useAccountActions } = await evaluate('../../src/features/account/composables/useAccountActions.js', specifier => {
    if (specifier === 'vue') return { ref: value => ({ value }) }
    if (specifier === '@/api') return { userApi: { cancelDeviceSlot: () => posts++ } }
    if (specifier.includes('useCheckout')) return { useCheckout: () => ({}) }
    if (specifier.includes('format')) return { periodLabel() {}, deviceWord() {} }
    return { subscriptionQuote() {}, renewalDevices() {}, promoDiscountForTariff() {} }
  })
  const actions = useAccountActions({})
  actions.confirmDecreaseDeviceLimit(); assert.equal(actions.deviceDecreaseOpen.value, true); assert.equal(posts, 0)
})
