import { onScopeDispose, watch } from 'vue'
import { landingMetadata } from '../model/content.js'

export function useLandingMetadata(name, config) {
  const initialTitle = document.title
  const previous = new Map()
  const oldCanonical =
    document.head.querySelector('link[rel="canonical"]')?.href || ''
  function meta(attribute, key, content) {
    const selector = `meta[${attribute}="${key}"]`
    let element = document.head.querySelector(selector)
    if (!previous.has(selector))
      previous.set(selector, element ? element.content : null)
    if (!element) {
      element = document.createElement('meta')
      element.setAttribute(attribute, key)
      document.head.append(element)
    }
    element.content = content
  }
  watch(
    [name, config],
    ([brand]) => {
      const { title, description, url, image } = landingMetadata(
        brand,
        config.value,
      )
      document.title = title
      meta('name', 'description', description)
      meta('property', 'og:title', title)
      meta('property', 'og:description', description)
      meta('property', 'og:type', 'website')
      meta('property', 'og:url', url)
      meta('property', 'og:image', image)
      meta('name', 'twitter:card', 'summary')
      meta('name', 'twitter:title', title)
      meta('name', 'twitter:description', description)
      meta('name', 'twitter:image', image)
      let canonical = document.head.querySelector('link[rel="canonical"]')
      if (url) {
        if (!canonical) {
          canonical = document.createElement('link')
          canonical.rel = 'canonical'
          document.head.append(canonical)
        }
        canonical.href = url
      } else canonical?.remove()
    },
    { immediate: true, flush: 'post' },
  )
  onScopeDispose(() => {
    document.title = initialTitle
    let canonical = document.head.querySelector('link[rel="canonical"]')
    if (oldCanonical) {
      if (!canonical) {
        canonical = document.createElement('link')
        canonical.rel = 'canonical'
        document.head.append(canonical)
      }
      canonical.href = oldCanonical
    } else canonical?.remove()
    for (const [selector, value] of previous) {
      const element = document.head.querySelector(selector)
      if (value === null) element?.remove()
      else if (element) element.content = value
    }
  })
}
