import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import vm from 'node:vm'

const source = (path) =>
  fs.readFileSync(new URL(`../../src/${path}`, import.meta.url), 'utf8')

function switchFixture(api) {
  const component = source('components/admin/TrialSwitch.vue')
  const registration = source(
    'components/admin/settings/RegistrationSettings.vue',
  )
  const script = component
    .split('<script setup>')[1]
    .split('</script>')[0]
    .replace("import { ref, onMounted } from 'vue'", '')
    .replace("import api from '@/api'", '')
  const context = vm.createContext({
    api,
    crypto: { randomUUID: () => 'synthetic-command-id' },
    onMounted: (callback) => {
      context.mounted = callback
    },
    ref: (value) => ({ value }),
  })
  vm.runInContext(
    `${script}\nglobalThis.testSwitch = { state, busy, error, load, toggle }`,
    context,
  )
  return {
    component,
    registration,
    context,
    control: context.testSwitch,
  }
}

test('registration displays the authoritative switch, not a settings draft', () => {
  const registration = source(
    'components/admin/settings/RegistrationSettings.vue',
  )
  assert.match(registration, /<TrialSwitch\s*\/>/)
  assert.doesNotMatch(registration, /settings\.trial_enabled/)
})

test('trial switch writes through its revisioned endpoint and reloads saved state', async () => {
  const calls = []
  let saved = { enabled: false, revision: 4 }
  const api = {
    get: async (path) => {
      calls.push(['get', path])
      return { data: saved }
    },
    post: async (path, body) => {
      calls.push(['post', path, body])
      saved = { enabled: body.enabled, revision: 5 }
    },
  }
  const { control, context } = switchFixture(api)
  await context.mounted()
  assert.deepEqual({ ...control.state.value }, { enabled: false, revision: 4 })

  await control.toggle()

  assert.deepEqual(JSON.parse(JSON.stringify(calls)), [
    ['get', '/admin/trial-switch'],
    [
      'post',
      '/admin/trial-switch',
      { id: 'synthetic-command-id', enabled: true, revision: 4 },
    ],
    ['get', '/admin/trial-switch'],
  ])
  assert.deepEqual({ ...control.state.value }, { enabled: true, revision: 5 })
  assert.equal(control.error.value, '')

  const reloaded = switchFixture(api)
  await reloaded.context.mounted()
  assert.deepEqual(
    { ...reloaded.control.state.value },
    { enabled: true, revision: 5 },
  )
})

test('missing stored state clears stale UI and disables the switch', async () => {
  const api = {
    get: async () => {
      throw Object.assign(new Error('missing configuration'), { status: 409 })
    },
    post: async () => assert.fail('must not write without loaded revision'),
  }
  const { control, context } = switchFixture(api)
  control.state.value = { enabled: true, revision: 4 }

  await context.mounted()

  assert.equal(control.state.value, null)
  assert.match(
    control.error.value,
    /не удалось прочитать сохранённое состояние/i,
  )
  await control.toggle()
  assert.equal(control.state.value, null)
})
