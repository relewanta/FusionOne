import { computed, ref } from 'vue'
import { webApi } from '@/api'
import { productBrandName } from '@/features/landing/model/content'

const appName = ref('Калитка VPN')
const logoUrl = ref('/logo.png')
const logoFailed = ref(false)
let request = null

async function loadBranding(force = false) {
  if (request && !force) return request
  request = webApi
    .getConfig({ force })
    .then(({ data }) => {
      appName.value = productBrandName(data?.app_name)
      logoUrl.value = data?.app_logo_url || '/logo.png'
      document.title = appName.value
      const appleTitle = document.querySelector(
        'meta[name="apple-mobile-web-app-title"]',
      )
      if (appleTitle) appleTitle.content = appName.value
      logoFailed.value = false
      const favicon = document.querySelector('link[rel="icon"]')
      if (favicon) favicon.href = logoUrl.value
    })
    .catch(() => {
      // Keep safe defaults if the public configuration is temporarily unavailable.
    })
    .finally(() => {
      request = null
    })
  return request
}

export function useBranding() {
  loadBranding()
  return {
    name: computed(() => appName.value),
    logoUrl,
    logoFailed,
    refreshBranding: () => loadBranding(true),
  }
}
