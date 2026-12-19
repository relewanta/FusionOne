import test from 'node:test'
import assert from 'node:assert/strict'
import { effectScope, ref, nextTick } from 'vue'
import { useLandingMetadata } from '../../src/features/landing/composables/useLandingMetadata.js'

test('reactive canonical/social tags clear stale origin and restore scoped values', async () => {
  const previous = globalThis.document
  const nodes = []
  const head = { append: (node) => nodes.push(node), querySelector: (selector) => nodes.find((n) => selector === (n.tag === 'link' ? `link[rel="${n.rel}"]` : `meta[${n.attribute}="${n.key}"]`)) }
  globalThis.document = { title: 'Previous title', head, createElement: (tag) => ({ tag, setAttribute(attribute, key) { this.attribute = attribute; this.key = key }, remove() { const i = nodes.indexOf(this); if (i >= 0) nodes.splice(i, 1) } }) }
  const brand = ref('Test VPN'), config = ref({ landing_url: 'https://public.example.test' }), scope = effectScope()
  try {
    scope.run(() => useLandingMetadata(brand, config))
    await nextTick()
    assert.equal(head.querySelector('link[rel="canonical"]').href, 'https://public.example.test/')
    config.value = {}
    await nextTick()
    assert.equal(head.querySelector('link[rel="canonical"]'), undefined)
    assert.equal(head.querySelector('meta[property="og:url"]').content, '')
    scope.stop()
    assert.equal(document.title, 'Previous title')
    assert.equal(head.querySelector('meta[property="og:image"]'), undefined)
  } finally { scope.stop(); globalThis.document = previous }
})
