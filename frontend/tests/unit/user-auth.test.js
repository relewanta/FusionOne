import test from 'node:test'
import assert from 'node:assert/strict'
import vm from 'node:vm'
import fs from 'node:fs/promises'

async function loadAuth({
  me = async () => ({ data: { user: { id: 'user-1' } } }),
  logout = async () => ({ data: { success: true } }),
} = {}) {
  const storage = new Map()
  const context = vm.createContext({
    localStorage: {
      getItem: (key) => storage.get(key) ?? null,
      setItem: (key, value) => storage.set(key, value),
      removeItem: (key) => storage.delete(key),
    },
  })
  const vue = new vm.SyntheticModule(
    ['ref', 'computed'],
    function () {
      this.setExport('ref', (value) => ({ value }))
      this.setExport('computed', (read) => ({
        get value() {
          return read()
        },
      }))
    },
    { context },
  )
  const api = new vm.SyntheticModule(
    ['userApi', 'userAuthApi'],
    function () {
      this.setExport('userApi', { getMe: me })
      this.setExport('userAuthApi', {
        sendCode: async () => ({ data: { success: true } }),
        verifyCode: async () => ({ data: { success: true } }),
        logout,
      })
    },
    { context },
  )
  const authModule = new vm.SourceTextModule(
    await fs.readFile(
      new URL('../../src/composables/useUserAuth.js', import.meta.url),
      'utf8',
    ),
    { context },
  )
  await authModule.link((name) => (name === 'vue' ? vue : api))
  await authModule.evaluate()
  return { auth: authModule.namespace.useUserAuth(), storage }
}

test('user route guard validates protected routes and preserves return query on expired sessions', async () => {
  const source = await fs.readFile(
    new URL('../../src/app/userRouteGuard.js', import.meta.url),
    'utf8',
  )
  const mod = await import(`data:text/javascript,${encodeURIComponent(source)}`)
  let checks = 0
  const guard = mod.createUserRouteGuard(async () => {
    checks += 1
  })
  assert.equal(await guard({ meta: {}, query: {} }), true)
  assert.equal(checks, 0)
  assert.equal(
    await guard({ meta: { requiresUser: true }, query: { order: 'order-1' } }),
    true,
  )
  assert.equal(checks, 1)

  const expired = mod.createUserRouteGuard(async () => {
    throw { status: 401 }
  })
  assert.deepEqual(
    await expired({
      meta: { requiresUser: true },
      query: { order: 'order-1' },
    }),
    {
      path: '/login',
      query: { order: 'order-1' },
    },
  )
  const unavailable = mod.createUserRouteGuard(async () => {
    throw { status: 503 }
  })
  assert.equal(
    await unavailable({ meta: { requiresUser: true }, query: {} }),
    true,
  )
})

test('user route guard sends accounts without consent to onboarding before dashboard entry', async () => {
  const source = await fs.readFile(
    new URL('../../src/app/userRouteGuard.js', import.meta.url),
    'utf8',
  )
  const mod = await import(`data:text/javascript,${encodeURIComponent(source)}`)
  let configChecks = 0
  let pending = false
  const guard = mod.createUserRouteGuard(
    async () => ({ user: { agreements_accepted: false } }),
    {
      getConfig: async () => {
        configChecks += 1
        return { data: { r1_checkout: true } }
      },
      requiredStep: (profile) =>
        profile.user.agreements_accepted ? null : '/onboarding',
      setPending: () => {
        pending = true
      },
    },
  )

  assert.deepEqual(
    await guard({ name: 'Dashboard', meta: { requiresUser: true }, query: {} }),
    { path: '/onboarding', query: {} },
  )
  assert.equal(configChecks, 0)
  assert.equal(pending, true)
})

test('user route guard restores the order destination after consent and session recovery', async () => {
  const source = await fs.readFile(
    new URL('../../src/app/userRouteGuard.js', import.meta.url),
    'utf8',
  )
  const mod = await import(`data:text/javascript,${encodeURIComponent(source)}`)
  const query = { order: 'order-1' }
  const accepted = mod.createUserRouteGuard(
    async () => ({
      user: { agreements_accepted: true, onboarding_completed: true },
    }),
    {
      getConfig: async () => ({ data: { r1_checkout: true } }),
      requiredStep: () => null,
      hasLoginHint: () => true,
      authDestination: (to) => `/orders/${to.query.order}`,
    },
  )
  assert.deepEqual(await accepted({ name: 'Login', query }), {
    path: '/orders/order-1',
    query,
  })

  const needsConsent = mod.createUserRouteGuard(
    async () => ({ user: { agreements_accepted: false } }),
    {
      requiredStep: () => '/onboarding',
      routeQuery: () => query,
    },
  )
  assert.deepEqual(
    await needsConsent({ name: 'Order', params: { id: 'order-1' }, query: {} }),
    { path: '/onboarding', query },
  )
})

test('user route guard keeps unaccepted accounts on onboarding before dashboard entry', async () => {
  const source = await fs.readFile(
    new URL('../../src/app/userRouteGuard.js', import.meta.url),
    'utf8',
  )
  const mod = await import(`data:text/javascript,${encodeURIComponent(source)}`)
  let configChecks = 0
  let pending = false
  const guard = mod.createUserRouteGuard(
    async () => ({ user: { agreements_accepted: false } }),
    {
      getConfig: async () => {
        configChecks += 1
        return { data: { r1_checkout: true } }
      },
      requiredStep: (profile) =>
        profile.user.agreements_accepted ? null : '/onboarding',
      setPending: () => {
        pending = true
      },
    },
  )

  assert.deepEqual(
    await guard({ name: 'Dashboard', meta: { requiresUser: true }, query: {} }),
    { path: '/onboarding', query: {} },
  )
  assert.equal(configChecks, 0)
  assert.equal(pending, true)
})

test('user route guard retains order return context through consent and session recovery', async () => {
  const source = await fs.readFile(
    new URL('../../src/app/userRouteGuard.js', import.meta.url),
    'utf8',
  )
  const mod = await import(`data:text/javascript,${encodeURIComponent(source)}`)
  const query = { order: 'order-1' }
  const accepted = mod.createUserRouteGuard(
    async () => ({
      user: { agreements_accepted: true, onboarding_completed: true },
    }),
    {
      getConfig: async () => ({ data: { r1_checkout: true } }),
      requiredStep: () => null,
      hasLoginHint: () => true,
      authDestination: (to) => `/orders/${to.query.order}`,
    },
  )
  assert.deepEqual(await accepted({ name: 'Login', query }), {
    path: '/orders/order-1',
    query,
  })

  const needsConsent = mod.createUserRouteGuard(
    async () => ({ user: { agreements_accepted: false } }),
    {
      requiredStep: () => '/onboarding',
      routeQuery: () => query,
    },
  )
  assert.deepEqual(
    await needsConsent({ name: 'Order', params: { id: 'order-1' }, query: {} }),
    { path: '/onboarding', query },
  )
})

test('user session validation clears stale client state only after server rejection', async () => {
  const { auth, storage } = await loadAuth()
  await auth.validateSession()
  assert.equal(auth.isLoggedIn.value, true)
  assert.equal(storage.get('user_logged_in'), 'true')

  const expired = Object.assign(new Error('expired'), { status: 401 })
  const state = await loadAuth({
    me: async () => {
      throw expired
    },
  })
  state.auth.isLoggedIn.value = true
  state.storage.set('user_logged_in', 'true')
  await assert.rejects(
    state.auth.validateSession(),
    (error) => error.status === 401,
  )
  assert.equal(state.auth.isLoggedIn.value, false)
  assert.equal(state.storage.has('user_logged_in'), false)
})

test('failed logout keeps the local session hint until the server confirms revocation', async () => {
  const failure = Object.assign(new Error('temporarily unavailable'), {
    status: 503,
  })
  const state = await loadAuth({
    logout: async () => {
      throw failure
    },
  })
  state.auth.isLoggedIn.value = true
  state.storage.set('user_logged_in', 'true')
  await assert.rejects(state.auth.logout(), (error) => error.status === 503)
  assert.equal(state.auth.isLoggedIn.value, true)
  assert.equal(state.storage.get('user_logged_in'), 'true')

  const expired = Object.assign(new Error('expired'), { status: 401 })
  const expiredSession = await loadAuth({
    logout: async () => {
      throw expired
    },
  })
  expiredSession.auth.isLoggedIn.value = true
  expiredSession.storage.set('user_logged_in', 'true')
  await assert.rejects(
    expiredSession.auth.logout(),
    (error) => error.status === 401,
  )
  assert.equal(expiredSession.auth.isLoggedIn.value, false)
  assert.equal(expiredSession.storage.has('user_logged_in'), false)

  const success = await loadAuth()
  success.auth.isLoggedIn.value = true
  success.storage.set('user_logged_in', 'true')
  await success.auth.logout()
  assert.equal(success.auth.isLoggedIn.value, false)
  assert.equal(success.storage.has('user_logged_in'), false)
})
