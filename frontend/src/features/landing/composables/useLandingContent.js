import { computed, onScopeDispose, ref } from 'vue'
import { webApi } from '@/api'
import {
  publicLegalUrl,
  publicOffers,
  publicBypassOffers,
} from '../model/content'

export function useLandingContent() {
  const config = ref({})
  const status = ref('loading')
  const selectedId = ref('')
  let controller
  let disposed = false

  const offers = computed(() =>
    publicOffers(config.value.tariffs, status.value),
  )
  const bypassOffers = computed(() =>
    publicBypassOffers(config.value, status.value),
  )
  const selected = computed(
    () =>
      offers.value.find((offer) => offer.id === selectedId.value) ||
      offers.value[0] ||
      null,
  )
  const legalLinks = computed(() =>
    [
      {
        label: 'Условия обслуживания',
        href: publicLegalUrl(config.value.terms_url),
      },
      {
        label: 'Правила использования',
        href: publicLegalUrl(config.value.rules_url),
      },
      {
        label: 'Политика конфиденциальности',
        href: publicLegalUrl(config.value.privacy_url),
      },
    ].filter((link) => link.href),
  )
  const apps = computed(() => {
    const values = Array.isArray(config.value.vpn_apps)
      ? config.value.vpn_apps
      : []
    return values
      .filter((app) => app && typeof app.name === 'string')
      .slice(0, 3)
  })

  async function load() {
    controller?.abort()
    controller = new AbortController()
    const pending = controller
    status.value = 'loading'
    try {
      const { data } = await webApi.getConfig({ signal: pending.signal })
      if (disposed || pending !== controller) return
      config.value = data && typeof data === 'object' ? data : {}
      status.value = 'ready'
    } catch {
      if (!disposed && pending === controller && !pending.signal.aborted)
        status.value = 'error'
    }
  }

  load()
  onScopeDispose(() => {
    disposed = true
    controller?.abort()
  })
  return {
    config,
    status,
    offers,
    bypassOffers,
    selected,
    selectedId,
    legalLinks,
    apps,
    reload: load,
  }
}
