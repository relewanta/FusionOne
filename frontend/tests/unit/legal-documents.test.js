import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import vm from 'node:vm'

async function setup() {
  const source = fs
    .readFileSync(
      new URL(
        '../../src/components/admin/LegalDocumentsEditor.vue',
        import.meta.url,
      ),
      'utf8',
    )
    .split('<script setup>')[1]
    .split('</script>')[0]
  const calls = []
  const bundle = {
    seller: {
      name: '',
      form: 'self_employed',
      contact: '',
      settlement_process: '',
      manual_refund_process: '',
      approval_ref: '',
    },
    terms: '',
    rules: '',
    privacy: '',
  }
  const api = {
    get: async (url) => {
      calls.push({ method: 'get', url })
      return {
        data: url.endsWith('/draft')
          ? { bundle, revision: 'draft-revision' }
          : { items: [], current_revision: 4 },
      }
    },
    put: async (url, body) => {
      calls.push({ method: 'put', url, body })
      return { data: { revision: 'saved-revision' } }
    },
    post: async (url, body) => {
      calls.push({ method: 'post', url, body })
      return { data: { revision: 5, version: 'a'.repeat(64) } }
    },
  }
  let uuid = 0
  const context = vm.createContext({
    crypto: { randomUUID: () => `fixture-${++uuid}` },
    window: { location: { origin: 'https://service.example.test' } },
  })
  const mod = new vm.SourceTextModule(
    source +
      '\nexport { draft, dirty, canPublish, confirmed, draftRevision, history, saveDraft, publish, load };',
    { context },
  )
  await mod.link((specifier) =>
    specifier === 'vue'
      ? new vm.SyntheticModule(
          ['computed', 'onMounted', 'reactive', 'ref', 'watch'],
          function () {
            this.setExport('computed', (fn) => ({
              get value() {
                return fn()
              },
            }))
            this.setExport('onMounted', () => {})
            this.setExport('reactive', (value) => value)
            this.setExport('ref', (value) => ({ value }))
            this.setExport('watch', () => {})
          },
          { context },
        )
      : new vm.SyntheticModule(
          ['default'],
          function () {
            this.setExport('default', api)
          },
          { context },
        ),
  )
  await mod.evaluate()
  return { ui: mod.namespace, calls }
}

test('owner can save legal drafts with optimistic revision and no approved hash pin', async () => {
  const { ui, calls } = await setup()
  await ui.load()
  ui.draft.seller.name = 'Fixture seller'
  ui.draft.terms = 'Fixture terms'
  await ui.saveDraft()
  const saved = calls.find((call) => call.method === 'put')
  assert.equal(saved.url, '/admin/legal/draft')
  assert.equal(saved.body.expected_revision, 'draft-revision')
  assert.equal(saved.body.bundle.seller.approval_ref, '')
  assert.equal(ui.draftRevision.value, 'saved-revision')
  assert.equal(ui.dirty.value, false)
})

test('canonical editor is mounted in Settings > Documents, not launch setup', () => {
  const settings = fs.readFileSync(
    new URL('../../src/components/admin/AdminSettings.vue', import.meta.url),
    'utf8',
  )
  const launch = fs.readFileSync(
    new URL('../../src/components/admin/R1LaunchSetup.vue', import.meta.url),
    'utf8',
  )
  const legalStart = settings.indexOf(`v-else-if="activeCategory === 'legal'"`)
  const legalEnd = settings.indexOf('</fieldset>', legalStart)
  const legalSection = settings.slice(legalStart, legalEnd)

  assert.notEqual(legalStart, -1, 'the legal settings category is present')
  assert.ok(legalEnd > legalStart, 'the settings fieldset is closed')
  assert.match(legalSection, /<LegalDocumentsEditor\s*\/>/)
  assert.match(settings, /import LegalDocumentsEditor from '\.\/LegalDocumentsEditor\.vue'/)
  assert.doesNotMatch(launch, /LegalDocumentsEditor/)
})

test('publication requires a saved complete draft and explicit owner confirmation', async () => {
  const { ui, calls } = await setup()
  await ui.load()
  Object.assign(ui.draft.seller, {
    name: 'Fixture seller',
    contact: 'fixture@example.test',
    settlement_process: 'Fixture settlement',
    manual_refund_process: 'Fixture refund',
  })
  Object.assign(ui.draft, {
    terms: 'Fixture terms',
    rules: 'Fixture rules',
    privacy: 'Fixture privacy',
  })
  await ui.publish()
  assert.equal(
    calls.some((call) => call.method === 'post'),
    false,
    'unsaved draft cannot publish',
  )
  await ui.saveDraft()
  ui.confirmed.value = true
  await ui.publish()
  const publication = calls.find(
    (call) => call.method === 'post' && call.url === '/admin/legal/publication',
  )
  assert.equal(publication.body.confirmed, true)
  assert.equal(publication.body.command.ExpectedRevision, 4)
  assert.match(
    publication.body.bundle.seller.approval_ref,
    /^owner_ui_fixture-/,
  )
  assert.equal(publication.body.approved_legal, undefined)
})
