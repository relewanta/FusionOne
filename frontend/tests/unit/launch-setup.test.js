import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import vm from 'node:vm'

async function setup() {
  const source = fs
    .readFileSync(
      new URL('../../src/components/admin/R1LaunchSetup.vue', import.meta.url),
      'utf8',
    )
    .split('<script setup>')[1]
    .split('</script>')[0]
  const calls = []
  let n = 0
  const context = vm.createContext({
    crypto: { randomUUID: () => `fixture-${++n}` },
  })
  const mod = new vm.SourceTextModule(
    source + '\nexport { load, initialize, consent, publishCatalog, error };',
    { context },
  )
  await mod.link((specifier) =>
    specifier === 'vue'
      ? new vm.SyntheticModule(
          ['ref'],
          function () {
            this.setExport('ref', (value) => ({ value }))
          },
          { context },
        )
      : new vm.SyntheticModule(
          ['default'],
          function () {
            this.setExport('default', {
              post: async (url, body) => {
                calls.push({ url, body })
                return {}
              },
            })
          },
          { context },
        ),
  )
  await mod.evaluate()
  return { ui: mod.namespace, calls }
}
const file = (value) => ({
  target: { files: [{ size: 200, text: async () => JSON.stringify(value) }] },
})

test('owner setup uses guarded operations and never creates an invoice or opens sales', async () => {
  const { ui, calls } = await setup()
  await ui.load(
    file({
      initialize: {
        id: 'init',
        offer: { id: 'offer', base_minor: 19900, duration_days: 30 },
        bypass: [{ id: 'gb1' }, { id: 'gb2' }],
      },
    }),
    'catalog',
  )
  await ui.initialize()
  await ui.consent()
  await ui.publishCatalog()
  await ui.publishCatalog()
  assert.deepEqual(
    calls.map((x) => x.url),
    [
      '/admin/catalog/publication',
      '/admin/legal/paid-consent',
      '/admin/catalog/publication',
      '/admin/catalog/publication',
      '/admin/catalog/publication',
      '/admin/catalog/publication',
      '/admin/catalog/publication',
      '/admin/catalog/publication',
    ],
  )
  assert.equal(calls[2].body.offer.ID, calls[5].body.offer.ID)
  assert.equal(calls[3].body.bypass.ID, calls[6].body.bypass.ID)
  assert.ok(calls.every((x) => !/pay|orders/.test(x.url)))
})

test('malformed setup file is rejected before an operation', async () => {
  const { ui, calls } = await setup()
  await ui.load(file({ initialize: {} }), 'catalog')
  assert.ok(ui.error.value)
  assert.equal(calls.length, 0)
})
