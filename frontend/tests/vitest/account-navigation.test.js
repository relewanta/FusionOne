import { afterEach, describe, expect, it, vi } from 'vitest'
import { effectScope, nextTick, reactive } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAccountNavigation } from '../../src/features/account/composables/useAccountNavigation.js'

vi.mock('vue-router', () => ({ useRoute: vi.fn(), useRouter: vi.fn() }))

afterEach(() => vi.unstubAllGlobals())

describe('account navigation selection', () => {
  it('selects only primary sections and restores home after leaving purchases', async () => {
    const route = reactive({ query: {} })
    const router = { push: vi.fn() }
    vi.mocked(useRoute).mockReturnValue(route)
    vi.mocked(useRouter).mockReturnValue(router)
    vi.stubGlobal('document', { title: '' })
    vi.stubGlobal('window', { scrollTo: vi.fn() })
    const scope = effectScope()
    const navigation = scope.run(() => useAccountNavigation({ name: 'DEV' }))

    expect(navigation.navigationSection.value).toBe('overview')
    expect(navigation.activeNavigationIndex.value).toBe(0)
    for (const target of ['subscription', 'bypass', 'devices']) {
      route.query = { section: 'billing', target }
      await nextTick()
      expect(navigation.navigationSection.value).toBeNull()
      expect(navigation.activeNavigationIndex.value).toBe(-1)
    }
    route.query = { section: 'devices', target: 'device-extension' }
    await nextTick()
    expect(navigation.navigationSection.value).toBeNull()
    expect(navigation.activeNavigationIndex.value).toBe(-1)
    expect(navigation.sectionLink('overview').query.target).toBeUndefined()
    for (const [section, index] of [
      ['overview', 0],
      ['connect', 1],
      ['help', 2],
      ['profile', 3],
    ]) {
      route.query = { section }
      await nextTick()
      expect(navigation.navigationSection.value).toBe(section)
      expect(navigation.activeNavigationIndex.value).toBe(index)
    }
    scope.stop()
  })
})
