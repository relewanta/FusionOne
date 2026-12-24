import { createSSRApp } from 'vue'
import { renderToString } from 'vue/server-renderer'
import { expect, it } from 'vitest'
import AppIcon from '../../src/miniapp/components/AppIcon.vue'

it('renders the back arrow instead of the unknown icon fallback', async () => {
  const arrow = await renderToString(
    createSSRApp(AppIcon, { name: 'arrow-left' }),
  )
  const fallback = await renderToString(
    createSSRApp(AppIcon, { name: 'unknown-icon' }),
  )
  expect(arrow).toContain('<svg')
  expect(arrow).not.toEqual(fallback)
})
