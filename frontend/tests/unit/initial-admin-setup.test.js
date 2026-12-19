import test from 'node:test'
import assert from 'node:assert/strict'
import vm from 'node:vm'
import fs from 'node:fs/promises'

test('initial setup is server-confirmed, not restored from browser storage', async () => {
  const storage = new Map([['admin_logged_in', 'true'], ['initial_setup', 'true']])
  const context = vm.createContext({
    localStorage: { getItem: k => storage.get(k) ?? null, setItem: (k, v) => storage.set(k, v), removeItem: k => storage.delete(k) },
  })
  let current = { id: 1, role: 'admin', login: 'owner', initial_setup: true }
  const vue = new vm.SyntheticModule(['ref', 'computed'], function () {
    this.setExport('ref', value => ({ value }))
    this.setExport('computed', read => ({ get value() { return read() } }))
  }, { context })
  const api = new vm.SyntheticModule(['adminAuthApi'], function () {
    this.setExport('adminAuthApi', {
      login: async () => ({ data: { success: true, mfa_setup_required: true, role: 'moderator', name: 'Helper' } }),
      me: async () => ({ data: current }),
      logout: async () => ({ data: { success: true } }),
    })
  }, { context })
  const session = new vm.SourceTextModule(await fs.readFile(new URL('../../src/composables/adminSession.js', import.meta.url), 'utf8'), { context })
  await session.link(() => vue)
  await session.evaluate()
  const auth = new vm.SourceTextModule(await fs.readFile(new URL('../../src/composables/useAuth.js', import.meta.url), 'utf8'), { context })
  await auth.link(name => name === 'vue' ? vue : name === '@/api' ? api : session)
  await auth.evaluate()
  const state = auth.namespace.useAuth()
  assert.equal(state.initialSetup.value, false)
  const login = await state.login({ login: 'helper', password: 'private' })
  assert.equal(login.mfa_setup_required, true)
  assert.equal(state.isLoggedIn.value, true)
  assert.equal(state.role.value, 'moderator')
  await state.validateSession()
  assert.equal(state.initialSetup.value, true)
  current = { ...current, initial_setup: false }
  await state.validateSession()
  assert.equal(state.initialSetup.value, false)
  current = { ...current, initial_setup: true }
  await state.validateSession()
  await state.logout()
  assert.equal(state.initialSetup.value, false)
  assert.equal(state.isLoggedIn.value, false)
})
