import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import vm from 'node:vm'
const read = (name) =>
  fs.readFileSync(new URL('../../src/' + name, import.meta.url), 'utf8')
import {
  operationPayload,
  operationLabels,
} from '../../src/components/admin/ownerOperationsModel.mjs'
import { initialOwnerOperationSection } from '../../src/components/admin/ownerOperationSections.mjs'
const script = (name) =>
  read('components/admin/' + name + '.vue')
    .split('<script setup>')[1]
    .split('</script>')[0]
const ref = (value) => ({ value })
async function endpoints() {
  const calls = [],
    context = vm.createContext({})
  const api = Object.fromEntries(
    ['get', 'post', 'put', 'delete'].map((method) => [
      method,
      async (...args) => {
        calls.push({ method, args })
        return {
          data: {
            revision: 'next-token',
            config: { enabled: false, squad_ids: [], revision: 'next-config' },
          },
        }
      },
    ]),
  )
  const module = new vm.SourceTextModule(read('api/endpoints/admin.js'), {
    context,
  })
  await module.link(
    () =>
      new vm.SyntheticModule(
        ['default', 'webApi'],
        function () {
          this.setExport('default', api)
          this.setExport('webApi', { invalidateConfig() {} })
        },
        { context },
      ),
  )
  await module.evaluate()
  return { calls, api, module }
}
function functionSource(source, name) {
  const m = source.match(new RegExp('(?:async )?function ' + name + '\\('))
  assert.ok(m)
  const tail = source.slice(m.index),
    next = tail.slice(1).search(/\n(?:async )?function /)
  return next < 0 ? tail : tail.slice(0, next + 1)
}

test('logo and team API preconditions preserve opaque tokens', async () => {
  const { module, calls } = await endpoints(),
    api = module.namespace.adminSettingsApi
  await api.uploadLogo('SYNTHETIC_IMAGE', 'snapshot-logo')
  await api.deleteTeamMember(12, 'snapshot-team')
  assert.equal(calls[0].args[1].expected_revision, 'snapshot-logo')
  assert.equal(calls[0].args[1].logo_base64, 'SYNTHETIC_IMAGE')
  assert.equal(calls[1].args[1].headers['If-Match'], 'snapshot-team')
})

test('logo receipt advances baseline token without erasing a settings draft', async () => {
  const { module, calls, api } = await endpoints(),
    emits = []
  const ctx = vm.createContext({
    uploading: ref(false),
    logoBase64: ref('SYNTHETIC_IMAGE'),
    fileName: ref('synthetic.png'),
    props: { revision: 'baseline-A' },
    adminSettingsApi: module.namespace.adminSettingsApi,
    emit: (...args) => emits.push(args),
    showToast() {},
  })
  const body = script('settings/LogoUploader')
  vm.runInContext(
    body.slice(body.indexOf('const submitLogo = async')) +
      '\nglobalThis.submit=submitLogo;',
    ctx,
  )
  await ctx.submit()
  assert.equal(calls[0].args[1].expected_revision, 'baseline-A')
  assert.deepEqual(emits[0], ['uploaded', 'next-token'])
  assert.equal(ctx.logoBase64.value, '')
  const parent = vm.createContext({
    revision: ref('baseline-A'),
    settings: ref({ app_name: 'unsaved draft' }),
    original: ref({ app_name: 'persisted' }),
  })
  const callback = script('AdminSettings').match(
    /function acceptLogoRevision\([^)]*\) \{[\s\S]*?\n\}/,
  )
  assert.ok(callback)
  vm.runInContext(callback[0], parent)
  parent.acceptLogoRevision('next-token')
  assert.equal(parent.revision.value, 'next-token')
  assert.equal(parent.settings.value.app_name, 'unsaved draft')
  assert.equal(parent.original.value.app_name, 'persisted')
  // An ambiguous receipt keeps the selected image for an explicit reload/retry.
  ctx.logoBase64.value = 'RETRY_IMAGE'
  api.post = async () => ({ data: { success: true } })
  emits.length = 0
  await ctx.submit()
  assert.equal(ctx.logoBase64.value, 'RETRY_IMAGE')
  assert.equal(emits.length, 0)
})

test('bypass save uses the loaded token and adopts the actual server snapshot', async () => {
  const { module, calls, api } = await endpoints()
  const ctx = vm.createContext({
    settingsBusy: ref(false),
    loaded: ref(true),
    configDirty: ref(true),
    settingsError: ref(''),
    message: ref(''),
    props: {},
    config: ref({ enabled: false, squad_ids: [], revision: 'baseline-A' }),
    savedConfig: ref({ enabled: false, squad_ids: [], revision: 'baseline-A' }),
    adminBypassApi: module.namespace.adminBypassApi,
    structuredClone,
    emit() {},
  })
  vm.runInContext(functionSource(script('AdminBypass'), 'saveConfig'), ctx)
  await ctx.saveConfig()
  assert.equal(calls[0].args[1].expected_revision, 'baseline-A')
  assert.equal(ctx.savedConfig.value.revision, 'next-config')
  assert.equal(ctx.config.value.revision, 'next-config')
  ctx.config.value.squad_ids = ['unsaved disabled selection']
  api.post = async () => {
    throw Error('conflict')
  }
  await ctx.saveConfig()
  assert.deepEqual(ctx.config.value.squad_ids, ['unsaved disabled selection'])
  assert.equal(ctx.savedConfig.value.revision, 'next-config')
  assert.equal(ctx.settingsError.value, 'conflict')
})

test('team removal sends the selected row token and edited Vue scripts parse', async () => {
  const { module, calls } = await endpoints()
  const ctx = vm.createContext({
    deleting: ref(false),
    target: ref({ id: 8, revision: 'selected-A' }),
    deleteError: ref(''),
    team: ref([{ id: 8 }, { id: 9 }]),
    adminSettingsApi: module.namespace.adminSettingsApi,
    showToast() {},
  })
  const source = script('AdminTeam')
  vm.runInContext(
    source.slice(
      source.indexOf('async function remove('),
      source.indexOf('\nonMounted(', source.indexOf('async function remove(')),
    ),
    ctx,
  )
  await ctx.remove()
  assert.equal(calls[0].args[1].headers['If-Match'], 'selected-A')
  assert.equal(ctx.team.value.length, 1)
  assert.equal(ctx.target.value, null)
  for (const name of [
    'AdminSettings',
    'settings/LogoUploader',
    'AdminBypass',
    'AdminTeam',
  ])
    new vm.SourceTextModule(script(name))
})

test('sales settings use the backend global policy and tariffs have no scoped controls', () => {
  const settings = read('components/admin/AdminSettings.vue'),
    tariffs = read('components/admin/AdminTariffs.vue')
  assert.match(settings, /id: 'sales',[\s\S]*?title: 'Продажи'/)
  assert.match(
    settings,
    /activeCategory === 'sales'[\s\S]*?AdminOperations embedded section-only="sales"/,
  )
  assert.match(settings, /activeCategory\.value !== 'sales'/)
  assert.doesNotMatch(tariffs, /AdminOperations|sales-scope/)
  assert.doesNotMatch(
    read('components/admin/R1OwnerOperations.vue'),
    /salesScope/,
  )
})

test('embedded sales view ignores a stale hidden maintenance route', () => {
  assert.equal(
    initialOwnerOperationSection(
      'maintenance',
      ['sales', 'maintenance'],
      ['sales'],
    ),
    'sales',
  )
  assert.equal(
    initialOwnerOperationSection('maintenance', ['sales', 'maintenance'], null),
    'maintenance',
  )
})

test('unknown VPN resolution requires explicit T-092 stock risk and binds one attempt', () => {
  const ids = [
    '11111111-1111-4111-8111-111111111111',
    '22222222-2222-4222-8222-222222222222',
    '33333333-3333-4333-8333-333333333333',
  ]
  const form = {
    action: 'resolve_native_unknown',
    user_id: ids[0],
    identity_id: ids[1],
    attempt_id: ids[2],
    revision: '10',
    confirmation: 'ПОДТВЕРЖДАЮ СВЕРКУ PANEL',
    reason: 't092_panel_observation',
  }
  const payload = operationPayload(
    form,
    ['resolve_native_unknown'],
    '44444444-4444-4444-8444-444444444444',
  )
  assert.deepEqual(payload, {
    command_id: '44444444-4444-4444-8444-444444444444',
    action: 'resolve_native_unknown',
    reason: 't092_panel_observation',
    user_id: ids[0],
    identity_id: ids[1],
    attempt_id: ids[2],
    revision: '10',
    confirmation: 'T092_STOCK_OBSERVATION_ACCEPTED',
  })
  assert.throws(
    () =>
      operationPayload(
        { ...form, confirmation: '' },
        ['resolve_native_unknown'],
        '44444444-4444-4444-8444-444444444444',
      ),
    /сверку состояния Panel/,
  )
  assert.equal(
    operationLabels.resolve_native_unknown,
    'Повторно сверить состояние Panel',
  )
  const component = read('components/admin/R1OwnerOperationCommand.vue')
  const model = read('components/admin/ownerOperationsModel.mjs')
  assert.match(component, /Эта проверка только прочитает Panel/)
  assert.match(model, /T092_STOCK_OBSERVATION_ACCEPTED/)
  assert.match(
    read('components/admin/R1OwnerOperations.vue'),
    /Текущие проблемы/,
  )
  assert.match(
    read('components/admin/R1OwnerOperations.vue'),
    /История инцидентов/,
  )
  assert.match(
    read('components/admin/R1OwnerOperations.vue'),
    /Нет незавершённых VPN-операций/,
  )
  assert.match(
    read('components/admin/R1OwnerOperations.vue'),
    /last_safe_error/,
  )
  assert.match(
    component,
    /scrollIntoView\(\{\s*behavior:\s*'smooth',\s*block:\s*'center'\s*\}\)/,
  )
  assert.match(component, /preparePaymentReview/)
  assert.match(model, /T092_STOCK_OBSERVATION_ACCEPTED/)
  assert.match(component, /v-model="form.reason"/)
  new vm.SourceTextModule(script('R1OwnerOperationCommand'))
  new vm.SourceTextModule(script('R1OwnerOperations'))
})
