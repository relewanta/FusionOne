import { createSSRApp } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { renderToString } from 'vue/server-renderer'
import { describe, expect, it } from 'vitest'
import R1OwnerOperations from '../../src/components/admin/R1OwnerOperations.vue'
import { isVisibleOwnerOperationSection } from '../../src/components/admin/ownerOperationSections.mjs'

describe('Settings → Sales', () => {
  it('renders the backend sales switch when the URL contains a hidden section', async () => {
    expect(isVisibleOwnerOperationSection('maintenance', ['sales'])).toBe(false)
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/admin', component: R1OwnerOperations }],
    })
    await router.push('/admin?ops=maintenance&section=sales')
    await router.isReady()

    const app = createSSRApp(R1OwnerOperations, {
      data: {
        schema_version: 1,
        actions: ['sales_change'],
        sales: [{ Scope: 'all', Mode: 'paused', Revision: 4 }],
      },
      loading: false,
      allowedSections: ['sales', 'maintenance'],
      visibleSections: ['sales'],
      compact: true,
    })
    app.use(router)

    const markup = await renderToString(app)
    expect(markup).toContain('role="switch"')
    expect(markup).toContain('aria-label="Восстановить продажи"')
    expect(markup).toContain('Продажи приостановлены')
  })

  it('explains why the switch is unavailable when the API omits global sales state', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/admin', component: R1OwnerOperations }],
    })
    await router.push('/admin?section=sales&ops=sales')
    await router.isReady()

    const app = createSSRApp(R1OwnerOperations, {
      data: { schema_version: 1, actions: ['sales_change'], sales: [] },
      loading: false,
      allowedSections: ['sales', 'maintenance'],
      visibleSections: ['sales'],
      compact: true,
    })
    app.use(router)

    const markup = await renderToString(app)
    expect(markup).toContain('Backend не вернул глобальную политику продаж')
    expect(markup).toContain('Повторить загрузку')
    expect(markup).not.toContain('role="switch"')
  })
})
