import { describe, expect, it } from 'vitest'
import { nextTick, reactive, ref } from 'vue'
import { createMiniappStartup } from '../../src/app/accountPageReady.js'
import { createAccountResource } from '../../src/features/account/composables/createAccountResource.js'
import { createBypassResource } from '../../src/composables/createBypassResource.js'

function deferred() {
  let resolve
  const promise = new Promise((done) => {
    resolve = done
  })
  return { promise, resolve }
}
function startup() {
  const state = {
    isLoading: ref(true),
    isAuthenticated: ref(false),
    loaded: ref(false),
    error: ref(''),
    profile: ref(null),
    config: ref(null),
    closedTestReadOnly: ref(false),
    showTrialPreparation: ref(false),
    closedTestRestrictedRoute: ref(false),
    route: reactive({ name: 'MiniDashboard' }),
  }
  return { ...state, ...createMiniappStartup(state) }
}

describe('Mini App startup', () => {
  it('keeps the loader through authentication, profile, dashboard and bypass requests', async () => {
    const s = startup(),
      me = deferred(),
      devices = deferred(),
      config = deferred(),
      traffic = deferred()
    const account = createAccountResource({
      getProfile: () => me.promise,
      getDevices: () => devices.promise,
      getConfig: () => config.promise,
    })
    const bypass = createBypassResource(() => traffic.promise)
    expect(s.loading.value).toBe(true)
    s.isAuthenticated.value = true
    s.isLoading.value = false
    await nextTick()
    expect(s.loading.value).toBe(true)
    s.profile.value = { user: { id: 'user', agreements_accepted: true } }
    s.config.value = {}
    s.loaded.value = true
    const accountRequest = account.load()
    const bypassRequest = bypass.load('user')
    await nextTick()
    expect(s.loading.value).toBe(true)
    me.resolve({ data: s.profile.value })
    devices.resolve({ data: { devices: [] } })
    config.resolve({ data: {} })
    await accountRequest
    await nextTick()
    expect(s.loading.value).toBe(true)
    traffic.resolve({
      data: {
        enabled: true,
        purchased_bytes: 10,
        used_bytes: 0,
        remaining_bytes: 10,
        packages: [],
      },
    })
    await bypassRequest
    s.pageReady()
    await nextTick()
    expect(s.loading.value).toBe(false)
    expect(bypass.initialized.value).toBe(true)
    account.dispose()
    bypass.dispose()
  })
  it('leaves the loader on an API error and does not return on background updates', async () => {
    const s = startup()
    s.isAuthenticated.value = true
    s.isLoading.value = false
    s.error.value = 'offline'
    await nextTick()
    expect(s.loading.value).toBe(false)
    s.error.value = ''
    s.loaded.value = true
    s.profile.value = { user: { agreements_accepted: true } }
    s.config.value = {}
    await nextTick()
    expect(s.loading.value).toBe(false)
  })
})
